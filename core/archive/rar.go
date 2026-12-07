package archive

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/nwaples/rardecode/v2"

	"media-fetcher/pkg/fsutil"
)

func rarEntryFromHeader(h *rardecode.FileHeader) Entry {
	mode := h.Mode()
	size := h.UnPackedSize
	if h.IsDir {
		size = 0
	} else if h.UnKnownSize {
		size = -1
	}
	compSize := h.PackedSize
	if compSize < 0 {
		compSize = -1
	}
	var modUnix int64
	if !h.ModificationTime.IsZero() {
		modUnix = h.ModificationTime.Unix()
	}
	entry := buildScannedEntry(h.Name, h.IsDir, mode, size, compSize, modUnix, h.Encrypted || h.HeaderEncrypted)
	switch h.LinkType {
	case rardecode.LinkTypeUnixSymlink, rardecode.LinkTypeWindowsSymlink, rardecode.LinkTypeWindowsJunction:
		entry.Kind = EntryKindSymlink
		entry.Extractable = false
		entry.UnsafeReason = "包含符号链接或目录联接"
	case rardecode.LinkTypeHardLink:
		entry.Kind = EntryKindHardlink
		entry.Extractable = false
		entry.UnsafeReason = "包含硬链接条目"
	}
	return entry
}

func scanRarEntries(ctx context.Context, vol *VolumeSet, password string, limits Limits) ([]Entry, bool, bool, bool, int64, error) {
	if err := ctx.Err(); err != nil {
		return nil, false, false, false, 0, err
	}
	var opts []rardecode.Option
	if password != "" {
		opts = append(opts, rardecode.Password(password))
	}
	files, err := rardecode.List(vol.EntryPath, opts...)
	if err != nil {
		classified := classifyRarError(err, password)
		if errors.Is(classified, ErrPasswordRequired) {
			return nil, true, true, false, -1, nil
		}
		return nil, false, false, false, 0, classified
	}
	if len(files) > limits.MaxEntries {
		return nil, false, false, false, 0, fmt.Errorf("%w：条目数量 %d 超过上限 %d", ErrResourceLimitExceeded, len(files), limits.MaxEntries)
	}

	entries := make([]Entry, 0, len(files))
	anyEncrypted := false
	solid := false
	var totalUncompressed int64
	unknownTotal := false
	for _, f := range files {
		if err := ctx.Err(); err != nil {
			return nil, false, false, false, 0, err
		}
		if f.HeaderEncrypted || f.Encrypted {
			anyEncrypted = true
		}
		if f.Solid {
			solid = true
		}
		entry := rarEntryFromHeader(&f.FileHeader)
		if entry.Kind == EntryKindFile {
			if entry.Size < 0 {
				unknownTotal = true
			} else if !unknownTotal {
				totalUncompressed += entry.Size
			}
		}
		entries = append(entries, entry)
	}
	if unknownTotal {
		totalUncompressed = -1
	}
	return entries, anyEncrypted, false, solid, totalUncompressed, nil
}

func extractRar(ctx context.Context, vol *VolumeSet, root *os.Root, opts ExtractOptions, limits Limits, selector *entrySelector) (*ExtractResult, error) {
	var rarOpts []rardecode.Option
	if opts.Password != "" {
		rarOpts = append(rarOpts, rardecode.Password(opts.Password))
	}

	// 先通过 List 预检条目数、危险路径、目标体积与磁盘空间，避免边写边发现恶意条目或爆盘。
	listed, err := rardecode.List(vol.EntryPath, rarOpts...)
	if err != nil {
		return nil, classifyRarError(err, opts.Password)
	}
	if len(listed) > limits.MaxEntries {
		return nil, fmt.Errorf("%w：条目数量 %d 超过上限 %d", ErrResourceLimitExceeded, len(listed), limits.MaxEntries)
	}
	matchedCount := 0
	var totalBytes int64
	unknownTotal := false
	solid := false
	for _, f := range listed {
		if f.Solid {
			solid = true
		}
		entry := rarEntryFromHeader(&f.FileHeader)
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
			if entry.Size < 0 {
				unknownTotal = true
			} else if !unknownTotal {
				totalBytes += entry.Size
				if totalBytes > limits.MaxTotalBytes {
					return nil, fmt.Errorf("%w：解压总体积超出上限", ErrResourceLimitExceeded)
				}
			}
		}
		matchedCount++
	}
	if matchedCount == 0 {
		return nil, ErrEmptySelection
	}
	if !unknownTotal {
		if err := checkDiskSpace(opts.DestinationDir, totalBytes, limits); err != nil {
			return nil, err
		}
	} else {
		totalBytes = -1
	}

	rc, err := rardecode.OpenReader(vol.EntryPath, rarOpts...)
	if err != nil {
		return nil, classifyRarError(err, opts.Password)
	}
	defer rc.Close()

	res := &ExtractResult{OutputDir: opts.DestinationDir}
	var extractedBytes int64
	completed := 0
	for {
		if err := ctx.Err(); err != nil {
			return res, err
		}
		hdr, err := rc.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return res, classifyRarError(err, opts.Password)
		}
		entry := rarEntryFromHeader(hdr)
		if !selector.Matches(entry) {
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
				Indeterminate:    solid && totalBytes <= 0,
			})
			continue
		}
		if hdr.Encrypted && opts.Password == "" {
			return res, ErrPasswordRequired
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
					CurrentEntry:     entry.Path,
					CompletedEntries: completed,
					TotalEntries:     matchedCount,
					ExtractedBytes:   extractedBytes,
					TotalBytes:       totalBytes,
					Indeterminate:    solid && totalBytes <= 0,
				})
			},
		}
		finalRel, written, writeErr := fsutil.WriteUniqueInRoot(ctx, root, entry.Path, lr)
		if writeErr != nil {
			return res, classifyRarError(writeErr, opts.Password)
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
			Indeterminate:    solid && totalBytes <= 0,
		})
	}
	return res, nil
}

func classifyRarError(err error, password string) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) ||
		errors.Is(err, ErrResourceLimitExceeded) || errors.Is(err, ErrUnsafeArchivePath) ||
		errors.Is(err, ErrDiskSpaceInsufficient) {
		return err
	}
	if errors.Is(err, rardecode.ErrBadPassword) {
		if password == "" {
			return ErrPasswordRequired
		}
		return ErrPasswordInvalid
	}
	if os.IsNotExist(err) {
		return fmt.Errorf("%w: %v", ErrMissingVolume, err)
	}
	msg := strings.ToLower(err.Error())
	if strings.Contains(msg, "password") || strings.Contains(msg, "encrypted") {
		if password == "" {
			return ErrPasswordRequired
		}
		return ErrPasswordInvalid
	}
	if errors.Is(err, rardecode.ErrUnknownVersion) || errors.Is(err, rardecode.ErrUnknownFilter) {
		return fmt.Errorf("%w: %v", ErrUnsupportedCrypto, err)
	}
	if errors.Is(err, rardecode.ErrNoSig) || errors.Is(err, rardecode.ErrCorruptBlockHeader) ||
		errors.Is(err, rardecode.ErrShortFile) || errors.Is(err, rardecode.ErrUnexpectedArcEnd) ||
		errors.Is(err, rardecode.ErrBadFileChecksum) || errors.Is(err, io.ErrUnexpectedEOF) {
		return fmt.Errorf("%w: %v", ErrCorruptArchive, err)
	}
	return mapFSUtilError(err)
}
