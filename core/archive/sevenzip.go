package archive

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/bodgit/sevenzip"

	"media-fetcher/pkg/fsutil"
)

func openSevenZipReader(vol *VolumeSet, password string) (*sevenzip.Reader, io.Closer, error) {
	mv, err := openMultiVolumeReaderAt(vol.Volumes)
	if err != nil {
		return nil, nil, err
	}
	var zr *sevenzip.Reader
	if password != "" {
		zr, err = sevenzip.NewReaderWithPassword(mv, mv.Size(), password)
	} else {
		zr, err = sevenzip.NewReader(mv, mv.Size())
	}
	if err != nil {
		_ = mv.Close()
		return nil, nil, classifySevenZipError(err, password)
	}
	return zr, mv, nil
}

func scanSevenZipEntries(ctx context.Context, vol *VolumeSet, password string, limits Limits) ([]Entry, bool, bool, bool, int64, error) {
	if err := ctx.Err(); err != nil {
		return nil, false, false, false, 0, err
	}
	zr, closer, err := openSevenZipReader(vol, password)
	if err != nil {
		if errors.Is(err, ErrPasswordRequired) {
			return nil, true, true, false, -1, nil
		}
		return nil, false, false, false, 0, err
	}
	defer closer.Close()

	if len(zr.File) > limits.MaxEntries {
		return nil, false, false, false, 0, fmt.Errorf("%w：条目数量 %d 超过上限 %d", ErrResourceLimitExceeded, len(zr.File), limits.MaxEntries)
	}
	entries := make([]Entry, 0, len(zr.File))
	streamCounts := make(map[int]int)
	var totalUncompressed int64
	solid := false
	for _, f := range zr.File {
		if err := ctx.Err(); err != nil {
			return nil, false, false, false, 0, err
		}
		isDir := f.FileInfo().IsDir() || strings.HasSuffix(f.Name, "/") || strings.HasSuffix(f.Name, `\`)
		size := int64(f.UncompressedSize)
		if isDir {
			size = 0
		} else {
			totalUncompressed += size
			streamCounts[f.Stream]++
			if streamCounts[f.Stream] > 1 {
				solid = true
			}
		}
		entry := buildScannedEntry(f.Name, isDir, f.Mode(), size, -1, f.Modified.Unix(), false)
		entries = append(entries, entry)
	}

	// 若未提供密码，对第一个非空普通文件做 1 字节只读探测以识别“文件加密但目录头未加密”的 .7z。
	encrypted := false
	if password == "" {
		for _, f := range zr.File {
			if f.FileInfo().IsDir() || f.UncompressedSize == 0 {
				continue
			}
			rc, openErr := f.Open()
			if openErr != nil {
				if isSevenZipEncryptedErr(openErr) {
					encrypted = true
				}
				break
			}
			var probe [1]byte
			_, readErr := rc.Read(probe[:])
			_ = rc.Close()
			if readErr != nil && isSevenZipEncryptedErr(readErr) {
				encrypted = true
			}
			break
		}
		if encrypted {
			for i := range entries {
				if entries[i].Kind == EntryKindFile {
					entries[i].Encrypted = true
				}
			}
		}
	}
	return entries, encrypted, false, solid, totalUncompressed, nil
}

func extractSevenZip(ctx context.Context, vol *VolumeSet, root *os.Root, opts ExtractOptions, limits Limits, selector *entrySelector) (*ExtractResult, error) {
	zr, closer, err := openSevenZipReader(vol, opts.Password)
	if err != nil {
		return nil, err
	}
	defer closer.Close()

	if len(zr.File) > limits.MaxEntries {
		return nil, fmt.Errorf("%w：条目数量 %d 超过上限 %d", ErrResourceLimitExceeded, len(zr.File), limits.MaxEntries)
	}

	type planItem struct {
		file  *sevenzip.File
		entry Entry
	}
	var planned []planItem
	var totalBytes int64
	streamCounts := make(map[int]int)
	solid := false
	for _, f := range zr.File {
		isDir := f.FileInfo().IsDir() || strings.HasSuffix(f.Name, "/") || strings.HasSuffix(f.Name, `\`)
		size := int64(f.UncompressedSize)
		if isDir {
			size = 0
		}
		entry := buildScannedEntry(f.Name, isDir, f.Mode(), size, -1, f.Modified.Unix(), false)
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
			streamCounts[f.Stream]++
			if streamCounts[f.Stream] > 1 {
				solid = true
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
				Indeterminate:    solid && totalBytes <= 0,
			})
			continue
		}

		rc, openErr := item.file.Open()
		if openErr != nil {
			return res, classifySevenZipError(openErr, opts.Password)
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
					Indeterminate:    solid && totalBytes <= 0,
				})
			},
		}
		finalRel, written, writeErr := fsutil.WriteUniqueInRoot(ctx, root, item.entry.Path, lr)
		closeErr := rc.Close()
		if writeErr != nil {
			return res, classifySevenZipError(writeErr, opts.Password)
		}
		if closeErr != nil {
			return res, classifySevenZipError(closeErr, opts.Password)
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
			Indeterminate:    solid && totalBytes <= 0,
		})
	}
	return res, nil
}

func isSevenZipEncryptedErr(err error) bool {
	if err == nil {
		return false
	}
	var re *sevenzip.ReadError
	if errors.As(err, &re) && re.Encrypted {
		return true
	}
	var reVal sevenzip.ReadError
	if errors.As(err, &reVal) && reVal.Encrypted {
		return true
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "password") || strings.Contains(msg, "encrypted") || strings.Contains(msg, "aes")
}

func classifySevenZipError(err error, password string) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) ||
		errors.Is(err, ErrResourceLimitExceeded) || errors.Is(err, ErrUnsafeArchivePath) ||
		errors.Is(err, ErrDiskSpaceInsufficient) {
		return err
	}
	if isSevenZipEncryptedErr(err) {
		if password == "" {
			return ErrPasswordRequired
		}
		return ErrPasswordInvalid
	}
	msg := strings.ToLower(err.Error())
	if strings.Contains(msg, "unsupported") || strings.Contains(msg, "method") {
		return fmt.Errorf("%w: %v", ErrUnsupportedCrypto, err)
	}
	if strings.Contains(msg, "checksum") || strings.Contains(msg, "not a valid") ||
		errors.Is(err, io.ErrUnexpectedEOF) || errors.Is(err, io.EOF) {
		return fmt.Errorf("%w: %v", ErrCorruptArchive, err)
	}
	return mapFSUtilError(err)
}
