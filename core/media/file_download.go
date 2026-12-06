package media

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"media-fetcher/core/downloader"
	"media-fetcher/core/extractor"
	"media-fetcher/core/extractor/quark"
	"media-fetcher/pkg/fsutil"
)

const (
	fileShareChunkSize  int64 = 4 << 20 // 4 MiB 分块，复用公共 Range 并行与断点恢复引擎
	maxFileURLRefreshes       = 2
)

// ClassifyLocalFileKind 按真实文件扩展名分类本地资源，不将未知文件强行伪装为媒体或文章。
func ClassifyLocalFileKind(path string) string {
	switch strings.ToLower(filepath.Ext(path)) {
	case ".mp4", ".m4v", ".webm", ".mkv", ".mov":
		return "video"
	case ".m4a", ".aac", ".mp3", ".opus", ".ogg", ".flac", ".wav":
		return "audio"
	case ".jpg", ".jpeg", ".png", ".webp", ".gif", ".avif", ".bmp":
		return "image"
	case ".epub", ".txt", ".md", ".docx":
		return "document"
	default:
		return "file"
	}
}

// FileShareItemOutput 描述单个已安全发布的网盘文件产物。
type FileShareItemOutput struct {
	File      extractor.FileItem
	FinalPath string
	Kind      string
	Size      int64
}

// FileShareCallbacks 汇报批量网盘文件任务的单文件进度与交付结果。
type FileShareCallbacks struct {
	OnExpanded func(files []extractor.FileItem)
	OnProgress func(file extractor.FileItem, downloaded, total int64)
	OnDone     func(out FileShareItemOutput)
	OnError    func(file extractor.FileItem, err error)
}

func isExpiredDownloadStatus(err error) bool {
	var status *downloader.HTTPStatusError
	if !errors.As(err, &status) {
		return false
	}
	return status.Code == http.StatusUnauthorized || status.Code == http.StatusForbidden || status.Code == http.StatusGone
}

func fileWorkSubdir(workDir, fileID string) (string, error) {
	sum := sha256.Sum256([]byte(fileID))
	sub := "file-" + hex.EncodeToString(sum[:8])
	if workDir != "" {
		return downloader.WorkSubdirectory(workDir, sub)
	}
	return os.MkdirTemp("", "mfetch-file-*")
}

// ensureSafeParentDir 逐段创建目标子目录并核验物理路径未通过符号链接或重解析点越界。
func ensureSafeParentDir(outputRoot, targetPath string) error {
	absRoot, err := filepath.Abs(outputRoot)
	if err != nil {
		return err
	}
	targetDir := filepath.Dir(targetPath)
	rel, err := filepath.Rel(absRoot, targetDir)
	if err != nil || strings.HasPrefix(rel, "..") || filepath.IsAbs(rel) {
		return quark.ErrUnsafePath
	}
	if err := os.MkdirAll(targetDir, 0755); err != nil {
		return err
	}
	realRoot, err1 := filepath.EvalSymlinks(absRoot)
	realDir, err2 := filepath.EvalSymlinks(targetDir)
	if err1 == nil && err2 == nil {
		realRel, relErr := filepath.Rel(realRoot, realDir)
		if relErr != nil || strings.HasPrefix(realRel, "..") || filepath.IsAbs(realRel) {
			return quark.ErrUnsafePath
		}
	}
	return nil
}

// DownloadFileShare 复用现有公共下载引擎（Range 206、检查点断点恢复、限速与 PublishUnique）
// 执行通用网盘单文件、多文件及多级文件夹下载，并保留原始目录层级。
func DownloadFileShare(
	ctx context.Context,
	fse extractor.FileShareExtractor,
	rawURL, accountID, outputDir string,
	opts extractor.FileDownloadOptions,
	workDir string,
	completed map[string]bool,
	cb FileShareCallbacks,
) (BatchResult, error) {
	if fse == nil {
		return BatchResult{}, extractor.ErrUnsupportedMedia
	}
	files, err := fse.ExpandFileSelections(ctx, rawURL, opts.Passcode, accountID, opts.Selections)
	if err != nil {
		return BatchResult{}, err
	}
	if cb.OnExpanded != nil {
		cb.OnExpanded(files)
	}

	var (
		res      BatchResult
		firstErr error
	)
	for i, file := range files {
		if err := ctx.Err(); err != nil {
			res.Pending = len(files) - i
			return res, err
		}
		if completed[file.ID] {
			res.Succeeded++
			continue
		}

		finalTarget, pathErr := quark.SafeTargetPath(outputDir, file.RelativePath)
		if pathErr != nil {
			res.Failed++
			if firstErr == nil {
				firstErr = pathErr
			}
			if cb.OnError != nil {
				cb.OnError(file, pathErr)
			}
			continue
		}

		publishedPath, actualSize, dlErr := downloadOneSharedFile(
			ctx, fse, rawURL, accountID, outputDir, finalTarget, file, opts, workDir, cb.OnProgress,
		)
		if dlErr != nil {
			if ctx.Err() != nil {
				res.Pending = len(files) - i
				return res, ctx.Err()
			}
			res.Failed++
			if firstErr == nil {
				firstErr = dlErr
			}
			if cb.OnError != nil {
				cb.OnError(file, dlErr)
			}
			// 账号失效、需要转存确认或网盘空间不足属于全局阻断，立即中止剩余文件，保留已成功文件。
			if errors.Is(dlErr, extractor.ErrCredentialExpired) ||
				errors.Is(dlErr, extractor.ErrTransferRequired) ||
				errors.Is(dlErr, extractor.ErrCloudCapacityExceeded) {
				res.Pending = len(files) - i - 1
				return res, dlErr
			}
			continue
		}

		res.Succeeded++
		if cb.OnDone != nil {
			cb.OnDone(FileShareItemOutput{
				File:      file,
				FinalPath: publishedPath,
				Kind:      ClassifyLocalFileKind(publishedPath),
				Size:      actualSize,
			})
		}
	}
	return res, firstErr
}

func downloadOneSharedFile(
	ctx context.Context,
	fse extractor.FileShareExtractor,
	rawURL, accountID, outputRoot, finalTarget string,
	file extractor.FileItem,
	opts extractor.FileDownloadOptions,
	workDir string,
	onProgress func(extractor.FileItem, int64, int64),
) (string, int64, error) {
	stageDir, err := fileWorkSubdir(workDir, file.ID)
	if err != nil {
		return "", 0, fmt.Errorf("%w: %w", downloader.ErrOutputFailed, err)
	}
	ephemeralStage := workDir == ""
	if ephemeralStage {
		defer os.RemoveAll(stageDir)
	}

	var (
		lastErr        error
		tempDirToClean string
	)
	defer func() {
		if tempDirToClean != "" {
			// 仅清理本次临时中转创建的专属子目录；本地文件已安全落盘时，云端清理网络抖动不影响下载结果。
			_ = fse.CleanupTransfer(context.WithoutCancel(ctx), accountID, tempDirToClean)
		}
	}()
	for attempt := 0; attempt <= maxFileURLRefreshes; attempt++ {
		if err := ctx.Err(); err != nil {
			return "", 0, err
		}
		if attempt > 0 {
			// 刷新时清空内存旧 token，强制重新核验分享中该文件的最新身份与大小。
			file.ShareToken = ""
		}
		plan, client, err := fse.ResolveFileDownload(ctx, rawURL, accountID, file, opts)
		if err != nil {
			return "", 0, err
		}
		if plan.TempTransferDirFID != "" {
			tempDirToClean = plan.TempTransferDirFID
		}
		if file.Size > 0 && plan.Size > 0 && plan.Size != file.Size {
			return "", 0, fmt.Errorf("%w：刷新后文件大小与原选择不一致，拒绝拼接", extractor.ErrResourceExpired)
		}
		expectedSize := plan.Size
		if expectedSize <= 0 {
			expectedSize = file.Size
		}

		dlOpts := downloader.DownloadOptions{
			OutputDir:    stageDir,
			Filename:     "payload.bin",
			Headers:      plan.Headers,
			ExpectedSize: expectedSize,
			Resume:       !ephemeralStage,
			OnProgress: func(downloaded, total int64) {
				if total <= 0 {
					total = expectedSize
				}
				if onProgress != nil {
					onProgress(file, downloaded, total)
				}
			},
		}
		if plan.SupportsRange && (expectedSize <= 0 || expectedSize > fileShareChunkSize/2) {
			dlOpts.ChunkSize = fileShareChunkSize
		}

		stagedPath, dlErr := downloader.New(client).Download(ctx, client, plan.URL, dlOpts)
		if dlErr != nil {
			lastErr = dlErr
			if isExpiredDownloadStatus(dlErr) && attempt < maxFileURLRefreshes {
				continue
			}
			return "", 0, dlErr
		}

		info, statErr := os.Stat(stagedPath)
		if statErr != nil || !info.Mode().IsRegular() {
			return "", 0, fmt.Errorf("%w：暂存文件不可读", downloader.ErrOutputFailed)
		}
		if expectedSize > 0 && info.Size() != expectedSize {
			_ = os.Remove(stagedPath)
			return "", 0, fmt.Errorf("%w：实收大小 %d 与声明大小 %d 不一致", downloader.ErrIncompleteDownload, info.Size(), expectedSize)
		}

		if err := ensureSafeParentDir(outputRoot, finalTarget); err != nil {
			return "", 0, fmt.Errorf("%w: %w", downloader.ErrOutputFailed, err)
		}
		published, pubErr := fsutil.PublishUnique(ctx, stagedPath, finalTarget)
		if pubErr != nil {
			return "", 0, fmt.Errorf("%w: %w", downloader.ErrOutputFailed, pubErr)
		}
		if !ephemeralStage {
			_ = os.RemoveAll(stageDir)
		}
		return published, info.Size(), nil
	}
	return "", 0, lastErr
}
