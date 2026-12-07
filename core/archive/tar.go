package archive

import (
	"archive/tar"
	"compress/bzip2"
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/klauspost/compress/zstd"
	"github.com/ulikunitz/xz"

	"media-fetcher/pkg/fsutil"
)

func openTarStream(archivePath string, format Format) (*tar.Reader, func() error, error) {
	f, err := os.Open(archivePath)
	if err != nil {
		return nil, nil, err
	}
	switch format {
	case FormatTar:
		return tar.NewReader(f), f.Close, nil
	case FormatTarGz:
		gr, err := gzip.NewReader(f)
		if err != nil {
			_ = f.Close()
			return nil, nil, fmt.Errorf("%w: %v", ErrCorruptArchive, err)
		}
		return tar.NewReader(gr), func() error { return errors.Join(gr.Close(), f.Close()) }, nil
	case FormatTarBz2:
		return tar.NewReader(bzip2.NewReader(f)), f.Close, nil
	case FormatTarXz:
		xr, err := xz.NewReader(f)
		if err != nil {
			_ = f.Close()
			return nil, nil, fmt.Errorf("%w: %v", ErrCorruptArchive, err)
		}
		return tar.NewReader(xr), f.Close, nil
	case FormatTarZst:
		zr, err := zstd.NewReader(f)
		if err != nil {
			_ = f.Close()
			return nil, nil, fmt.Errorf("%w: %v", ErrCorruptArchive, err)
		}
		return tar.NewReader(zr), func() error { zr.Close(); return f.Close() }, nil
	default:
		_ = f.Close()
		return nil, nil, ErrUnsupportedFormat
	}
}

func tarEntryFromHeader(h *tar.Header) (Entry, bool) {
	// 忽略仅表示压缩包根自身的 "." / "./" 目录头和 PAX 扩展头。
	trimmed := strings.TrimSpace(strings.ReplaceAll(h.Name, `\`, "/"))
	if trimmed == "." || trimmed == "./" || h.Typeflag == tar.TypeXHeader || h.Typeflag == tar.TypeXGlobalHeader || h.Typeflag == tar.TypeGNULongName || h.Typeflag == tar.TypeGNULongLink {
		return Entry{}, false
	}
	switch h.Typeflag {
	case tar.TypeDir:
		return buildScannedEntry(h.Name, true, h.FileInfo().Mode(), 0, -1, h.ModTime.Unix(), false), true
	case tar.TypeReg, tar.TypeRegA:
		return buildScannedEntry(h.Name, false, h.FileInfo().Mode(), h.Size, -1, h.ModTime.Unix(), false), true
	case tar.TypeSymlink:
		e := buildScannedEntry(h.Name, false, os.ModeSymlink, 0, -1, h.ModTime.Unix(), false)
		e.Kind = EntryKindSymlink
		e.Extractable = false
		e.UnsafeReason = "包含符号链接条目"
		return e, true
	case tar.TypeLink:
		e := buildScannedEntry(h.Name, false, 0, 0, -1, h.ModTime.Unix(), false)
		e.Kind = EntryKindHardlink
		e.Extractable = false
		e.UnsafeReason = "包含硬链接条目"
		return e, true
	default:
		e := buildScannedEntry(h.Name, false, os.ModeDevice, 0, -1, h.ModTime.Unix(), false)
		e.Kind = EntryKindSpecial
		e.Extractable = false
		e.UnsafeReason = "包含设备或特殊文件条目"
		return e, true
	}
}

func scanTarEntries(ctx context.Context, archivePath string, format Format, limits Limits) ([]Entry, int64, error) {
	if err := ctx.Err(); err != nil {
		return nil, 0, err
	}
	tr, closeFn, err := openTarStream(archivePath, format)
	if err != nil {
		return nil, 0, err
	}
	defer closeFn()

	var entries []Entry
	var totalUncompressed int64
	for {
		if err := ctx.Err(); err != nil {
			return nil, 0, err
		}
		hdr, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, 0, fmt.Errorf("%w: %v", ErrCorruptArchive, err)
		}
		entry, keep := tarEntryFromHeader(hdr)
		if !keep {
			continue
		}
		entries = append(entries, entry)
		if len(entries) > limits.MaxEntries {
			return nil, 0, fmt.Errorf("%w：条目数量超过上限 %d", ErrResourceLimitExceeded, limits.MaxEntries)
		}
		if entry.Kind == EntryKindFile && entry.Size > 0 {
			totalUncompressed += entry.Size
		}
	}
	return entries, totalUncompressed, nil
}

func extractTar(ctx context.Context, vol *VolumeSet, format Format, root *os.Root, opts ExtractOptions, limits Limits, selector *entrySelector) (*ExtractResult, error) {
	// 第一遍流式预检：确保所有待解压条目路径安全、无链接条目且在资源/磁盘限额内。
	allEntries, _, err := scanTarEntries(ctx, vol.EntryPath, format, limits)
	if err != nil {
		return nil, err
	}
	var matchedCount int
	var totalBytes int64
	for _, entry := range allEntries {
		if !selector.Matches(entry) {
			continue
		}
		if !entry.Extractable {
			return nil, fmt.Errorf("%w：%s（%s）", ErrUnsafeArchivePath, entry.RawPath, entry.UnsafeReason)
		}
		if entry.Kind == EntryKindFile {
			if entry.Size > limits.MaxFileBytes {
				return nil, fmt.Errorf("%w：文件 %s 体积超出上限", ErrResourceLimitExceeded, entry.Path)
			}
			totalBytes += entry.Size
			if totalBytes > limits.MaxTotalBytes {
				return nil, fmt.Errorf("%w：解压总体积超出上限", ErrResourceLimitExceeded)
			}
		}
		matchedCount++
	}
	if matchedCount == 0 {
		return nil, ErrEmptySelection
	}
	if err := checkDiskSpace(opts.DestinationDir, totalBytes, limits); err != nil {
		return nil, err
	}

	tr, closeFn, err := openTarStream(vol.EntryPath, format)
	if err != nil {
		return nil, err
	}
	defer closeFn()

	res := &ExtractResult{OutputDir: opts.DestinationDir}
	var extractedBytes int64
	completed := 0
	for {
		if err := ctx.Err(); err != nil {
			return res, err
		}
		hdr, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return res, fmt.Errorf("%w: %v", ErrCorruptArchive, err)
		}
		entry, keep := tarEntryFromHeader(hdr)
		if !keep || !selector.Matches(entry) {
			continue
		}
		if !entry.Extractable {
			return res, fmt.Errorf("%w：%s（%s）", ErrUnsafeArchivePath, entry.RawPath, entry.UnsafeReason)
		}
		if entry.Kind == EntryKindDirectory {
			if err := fsutil.EnsureSafeDirInRoot(root, entry.Path); err != nil {
				return res, mapFSUtilError(err)
			}
			completed++
			reportProgress(opts.OnProgress, ExtractProgress{
				CurrentEntry:     entry.Path,
				CompletedEntries: completed,
				TotalEntries:     matchedCount,
				ExtractedBytes:   extractedBytes,
				TotalBytes:       totalBytes,
			})
			continue
		}

		lr := &guardedReader{
			ctx:           ctx,
			r:             tr,
			maxFileBytes:  limits.MaxFileBytes,
			maxTotalBytes: limits.MaxTotalBytes,
			archiveBytes:  vol.TotalSize,
			maxRatio:      limits.MaxExpandRatio,
			totalWritten:  &extractedBytes,
			onChunk: func(n int64) {
				reportProgress(opts.OnProgress, ExtractProgress{
					CurrentEntry:     entry.Path,
					CompletedEntries: completed,
					TotalEntries:     matchedCount,
					ExtractedBytes:   extractedBytes,
					TotalBytes:       totalBytes,
				})
			},
		}
		finalRel, written, writeErr := fsutil.WriteUniqueInRoot(ctx, root, entry.Path, lr)
		if writeErr != nil {
			return res, mapFSUtilError(writeErr)
		}
		completed++
		res.ExtractedCount++
		res.TotalBytes += written
		res.ExtractedFiles = append(res.ExtractedFiles, joinOutputPath(opts.DestinationDir, finalRel))
		reportProgress(opts.OnProgress, ExtractProgress{
			CurrentEntry:     entry.Path,
			CompletedEntries: completed,
			TotalEntries:     matchedCount,
			ExtractedBytes:   extractedBytes,
			TotalBytes:       totalBytes,
		})
	}
	return res, nil
}

func scanGzipEntry(vol *VolumeSet) ([]Entry, error) {
	f, err := os.Open(vol.EntryPath)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	gr, err := gzip.NewReader(f)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrCorruptArchive, err)
	}
	defer gr.Close()

	rawName := strings.TrimSpace(gr.Header.Name)
	if rawName == "" {
		rawName = strings.TrimSuffix(filepath.Base(vol.EntryPath), filepath.Ext(vol.EntryPath))
		if rawName == "" {
			rawName = "extracted.bin"
		}
	} else {
		// GZIP 头部 Name 可能带源机器路径，仅提取安全文件名段或校验原名
		rawName = filepath.Base(strings.ReplaceAll(rawName, `\`, "/"))
	}
	var modUnix int64
	if !gr.Header.ModTime.IsZero() {
		modUnix = gr.Header.ModTime.Unix()
	}
	// GZIP 头部不存储可靠 64 位原文件大小，显式标为 -1（未知）。
	entry := buildScannedEntry(rawName, false, 0644, -1, vol.TotalSize, modUnix, false)
	return []Entry{entry}, nil
}

func extractGzip(ctx context.Context, vol *VolumeSet, root *os.Root, opts ExtractOptions, limits Limits, selector *entrySelector) (*ExtractResult, error) {
	entries, err := scanGzipEntry(vol)
	if err != nil {
		return nil, err
	}
	entry := entries[0]
	if !selector.Matches(entry) {
		return nil, ErrEmptySelection
	}
	if !entry.Extractable {
		return nil, fmt.Errorf("%w：%s（%s）", ErrUnsafeArchivePath, entry.RawPath, entry.UnsafeReason)
	}

	f, err := os.Open(vol.EntryPath)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	gr, err := gzip.NewReader(f)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrCorruptArchive, err)
	}
	defer gr.Close()

	res := &ExtractResult{OutputDir: opts.DestinationDir}
	var extractedBytes int64
	lr := &guardedReader{
		ctx:           ctx,
		r:             gr,
		maxFileBytes:  limits.MaxFileBytes,
		maxTotalBytes: limits.MaxTotalBytes,
		archiveBytes:  vol.TotalSize,
		maxRatio:      limits.MaxExpandRatio,
		totalWritten:  &extractedBytes,
		onChunk: func(n int64) {
			reportProgress(opts.OnProgress, ExtractProgress{
				CurrentEntry:     entry.Path,
				CompletedEntries: 0,
				TotalEntries:     1,
				ExtractedBytes:   extractedBytes,
				TotalBytes:       -1,
				Indeterminate:    true,
			})
		},
	}
	finalRel, written, writeErr := fsutil.WriteUniqueInRoot(ctx, root, entry.Path, lr)
	if writeErr != nil {
		return res, mapFSUtilError(writeErr)
	}
	res.ExtractedCount = 1
	res.TotalBytes = written
	res.ExtractedFiles = []string{joinOutputPath(opts.DestinationDir, finalRel)}
	reportProgress(opts.OnProgress, ExtractProgress{
		CurrentEntry:     entry.Path,
		CompletedEntries: 1,
		TotalEntries:     1,
		ExtractedBytes:   extractedBytes,
		TotalBytes:       written,
		Indeterminate:    false,
	})
	return res, nil
}
