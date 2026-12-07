package archive

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"unicode/utf8"

	yekazip "github.com/yeka/zip"
	"golang.org/x/text/encoding/simplifiedchinese"

	"media-fetcher/pkg/fsutil"
)

func decodeZipEntryName(raw string, flags uint16) string {
	// 若未标记 UTF-8（Bit 11）且原始字节不是合法 UTF-8，按中文 Windows 常见 GB18030 解码。
	if flags&0x800 == 0 && !utf8.ValidString(raw) {
		if decoded, err := simplifiedchinese.GB18030.NewDecoder().String(raw); err == nil && utf8.ValidString(decoded) {
			return decoded
		}
	}
	return raw
}

func openZipReader(vol *VolumeSet) (*yekazip.Reader, io.Closer, error) {
	if vol.Kind == "zip-z" {
		return nil, nil, fmt.Errorf("%w：暂不支持多磁盘 .z01/.zip 跨盘索引格式，请使用标准 .zip 或 .zip.001 分卷", ErrUnsupportedFormat)
	}
	if vol.IsMultiVolume {
		mv, err := openMultiVolumeReaderAt(vol.Volumes)
		if err != nil {
			return nil, nil, err
		}
		zr, err := yekazip.NewReader(mv, mv.Size())
		if err != nil {
			_ = mv.Close()
			if errors.Is(err, yekazip.ErrFormat) || errors.Is(err, io.ErrUnexpectedEOF) {
				return nil, nil, fmt.Errorf("%w: %v", ErrCorruptArchive, err)
			}
			return nil, nil, err
		}
		return zr, mv, nil
	}
	rc, err := yekazip.OpenReader(vol.EntryPath)
	if err != nil {
		if errors.Is(err, yekazip.ErrFormat) || errors.Is(err, io.ErrUnexpectedEOF) {
			return nil, nil, fmt.Errorf("%w: %v", ErrCorruptArchive, err)
		}
		return nil, nil, err
	}
	return &rc.Reader, rc, nil
}

func scanZipEntries(ctx context.Context, vol *VolumeSet, limits Limits) ([]Entry, bool, int64, error) {
	if err := ctx.Err(); err != nil {
		return nil, false, 0, err
	}
	zr, closer, err := openZipReader(vol)
	if err != nil {
		return nil, false, 0, err
	}
	defer closer.Close()

	if len(zr.File) > limits.MaxEntries {
		return nil, false, 0, fmt.Errorf("%w：条目数量 %d 超过上限 %d", ErrResourceLimitExceeded, len(zr.File), limits.MaxEntries)
	}
	entries := make([]Entry, 0, len(zr.File))
	var anyEncrypted bool
	var totalUncompressed int64
	for _, f := range zr.File {
		if err := ctx.Err(); err != nil {
			return nil, false, 0, err
		}
		rawName := decodeZipEntryName(f.Name, f.Flags)
		isDir := f.FileInfo().IsDir() || strings.HasSuffix(rawName, "/") || strings.HasSuffix(rawName, `\`)
		mode := f.Mode()
		enc := f.IsEncrypted()
		if enc {
			anyEncrypted = true
		}
		size := int64(f.UncompressedSize64)
		compSize := int64(f.CompressedSize64)
		if isDir {
			size = 0
		} else {
			totalUncompressed += size
		}
		entry := buildScannedEntry(rawName, isDir, mode, size, compSize, f.ModTime().Unix(), enc)
		entries = append(entries, entry)
	}
	return entries, anyEncrypted, totalUncompressed, nil
}

func extractZip(ctx context.Context, vol *VolumeSet, root *os.Root, opts ExtractOptions, limits Limits, selector *entrySelector) (*ExtractResult, error) {
	zr, closer, err := openZipReader(vol)
	if err != nil {
		return nil, err
	}
	defer closer.Close()

	if len(zr.File) > limits.MaxEntries {
		return nil, fmt.Errorf("%w：条目数量 %d 超过上限 %d", ErrResourceLimitExceeded, len(zr.File), limits.MaxEntries)
	}

	type planItem struct {
		file  *yekazip.File
		entry Entry
	}
	var planned []planItem
	var totalBytes int64
	for _, f := range zr.File {
		rawName := decodeZipEntryName(f.Name, f.Flags)
		isDir := f.FileInfo().IsDir() || strings.HasSuffix(rawName, "/") || strings.HasSuffix(rawName, `\`)
		entry := buildScannedEntry(rawName, isDir, f.Mode(), int64(f.UncompressedSize64), int64(f.CompressedSize64), f.ModTime().Unix(), f.IsEncrypted())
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
		planned = append(planned, planItem{file: f, entry: entry})
	}
	if len(planned) == 0 {
		return nil, ErrEmptySelection
	}
	if err := checkDiskSpace(opts.DestinationDir, totalBytes, limits); err != nil {
		return nil, err
	}

	res := &ExtractResult{OutputDir: opts.DestinationDir}
	var extractedBytes int64
	for i, item := range planned {
		if err := ctx.Err(); err != nil {
			return res, err
		}
		if item.entry.Kind == EntryKindDirectory {
			if err := fsutil.EnsureSafeDirInRoot(root, item.entry.Path); err != nil {
				return res, mapFSUtilError(err)
			}
			reportProgress(opts.OnProgress, ExtractProgress{
				CurrentEntry:     item.entry.Path,
				CompletedEntries: i + 1,
				TotalEntries:     len(planned),
				ExtractedBytes:   extractedBytes,
				TotalBytes:       totalBytes,
			})
			continue
		}

		if item.file.IsEncrypted() {
			if opts.Password == "" {
				return res, ErrPasswordRequired
			}
			item.file.SetPassword(opts.Password)
		}
		rc, openErr := item.file.Open()
		if openErr != nil {
			return res, classifyZipError(openErr, item.file.IsEncrypted(), opts.Password)
		}

		lr := &guardedReader{
			ctx:           ctx,
			r:             rc,
			maxFileBytes:  limits.MaxFileBytes,
			maxTotalBytes: limits.MaxTotalBytes,
			archiveBytes:  vol.TotalSize,
			maxRatio:      limits.MaxExpandRatio,
			totalWritten:  &extractedBytes,
			onChunk: func(n int64) {
				reportProgress(opts.OnProgress, ExtractProgress{
					CurrentEntry:     item.entry.Path,
					CompletedEntries: i,
					TotalEntries:     len(planned),
					ExtractedBytes:   extractedBytes,
					TotalBytes:       totalBytes,
				})
			},
		}
		finalRel, written, writeErr := fsutil.WriteUniqueInRoot(ctx, root, item.entry.Path, lr)
		closeErr := rc.Close()
		if writeErr != nil {
			return res, classifyZipError(writeErr, item.file.IsEncrypted(), opts.Password)
		}
		if closeErr != nil {
			return res, classifyZipError(closeErr, item.file.IsEncrypted(), opts.Password)
		}
		res.ExtractedCount++
		res.TotalBytes += written
		res.ExtractedFiles = append(res.ExtractedFiles, joinOutputPath(opts.DestinationDir, finalRel))
		reportProgress(opts.OnProgress, ExtractProgress{
			CurrentEntry:     item.entry.Path,
			CompletedEntries: i + 1,
			TotalEntries:     len(planned),
			ExtractedBytes:   extractedBytes,
			TotalBytes:       totalBytes,
		})
	}
	return res, nil
}

func classifyZipError(err error, encrypted bool, password string) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) ||
		errors.Is(err, ErrResourceLimitExceeded) || errors.Is(err, ErrUnsafeArchivePath) ||
		errors.Is(err, ErrDiskSpaceInsufficient) {
		return err
	}
	if errors.Is(err, yekazip.ErrAlgorithm) {
		return fmt.Errorf("%w: %v", ErrUnsupportedCrypto, err)
	}
	msg := strings.ToLower(err.Error())
	if encrypted {
		if password == "" {
			return ErrPasswordRequired
		}
		if errors.Is(err, yekazip.ErrChecksum) || strings.Contains(msg, "password") ||
			strings.Contains(msg, "authentication") || strings.Contains(msg, "flate") ||
			strings.Contains(msg, "corrupt") || strings.Contains(msg, "unexpected eof") {
			return ErrPasswordInvalid
		}
	}
	if errors.Is(err, yekazip.ErrChecksum) || errors.Is(err, yekazip.ErrFormat) || errors.Is(err, io.ErrUnexpectedEOF) {
		return fmt.Errorf("%w: %v", ErrCorruptArchive, err)
	}
	return mapFSUtilError(err)
}
