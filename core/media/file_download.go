package media

import (
	"context"
	"crypto/rand"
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
	case ".jpg", ".jpeg", ".png", ".webp", ".gif", ".avif", ".bmp", ".heic", ".heif":
		return "image"
	case ".epub", ".txt", ".md", ".docx":
		return "document"
	default:
		return "file"
	}
}

// FileShareItemOutput 描述单个已安全发布的网盘文件产物。
type FileShareItemOutput struct {
	File              extractor.FileItem
	FinalPath         string
	Kind              string
	Size              int64
	CleanupFailed     bool
	CleanupError      string
	CleanupAccountID  string
	CleanupTempDirFID string
}

// FileShareCallbacks 汇报批量网盘文件任务的单文件进度与交付结果。
type FileShareCallbacks struct {
	OnExpanded     func(files []extractor.FileItem)
	OnProgress     func(file extractor.FileItem, downloaded, total int64)
	OnDone         func(out FileShareItemOutput)
	OnError        func(file extractor.FileItem, err error)
	OnCleanupError func(file extractor.FileItem, accountID, tempDirFID string, err error)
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

// DownloadFileShare 复用现有公共下载引擎（Range 206、检查点断点恢复、限速与 os.Root 边界发布）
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
	if strings.TrimSpace(opts.TaskID) == "" {
		var b [6]byte
		_, _ = rand.Read(b[:])
		opts.TaskID = "run-" + hex.EncodeToString(b[:])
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

		cleanRel, pathErr := fsutil.ValidateLogicalRelativePath(file.RelativePath)
		if pathErr == nil {
			_, pathErr = fsutil.SafeTargetPath(outputDir, cleanRel)
		}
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

		publishedPath, actualSize, cleanupErr, cleanupTempFID, dlErr := downloadOneSharedFile(
			ctx, fse, rawURL, accountID, outputDir, cleanRel, file, opts, workDir, cb.OnProgress,
		)
		if dlErr != nil {
			if cleanupErr != nil && cleanupTempFID != "" && cb.OnCleanupError != nil {
				// 失败或取消路径若云端临时副本清理也失败，保留清理告警与定向重试目标，同时不掩盖原始下载失败/取消原因。
				cb.OnCleanupError(file, accountID, cleanupTempFID, cleanupErr)
			}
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
			out := FileShareItemOutput{
				File:      file,
				FinalPath: publishedPath,
				Kind:      ClassifyLocalFileKind(publishedPath),
				Size:      actualSize,
			}
			if cleanupErr != nil && cleanupTempFID != "" {
				out.CleanupFailed = true
				out.CleanupError = cleanupErr.Error()
				out.CleanupAccountID = accountID
				out.CleanupTempDirFID = cleanupTempFID
			}
			cb.OnDone(out)
		}
	}
	return res, firstErr
}

func downloadOneSharedFile(
	ctx context.Context,
	fse extractor.FileShareExtractor,
	rawURL, accountID, outputRoot, cleanRel string,
	file extractor.FileItem,
	opts extractor.FileDownloadOptions,
	workDir string,
	onProgress func(extractor.FileItem, int64, int64),
) (publishedPath string, actualSize int64, cleanupErr error, failedTempDirFID string, err error) {
	stageDir, err := fileWorkSubdir(workDir, file.ID)
	if err != nil {
		return "", 0, nil, "", fmt.Errorf("%w: %w", downloader.ErrOutputFailed, err)
	}
	ephemeralStage := workDir == ""
	if ephemeralStage {
		defer os.RemoveAll(stageDir)
	}

	var (
		lastErr        error
		tempDirToClean string
		cleanupHandled bool
	)
	defer func() {
		if tempDirToClean != "" && !cleanupHandled {
			if cErr := fse.CleanupTransfer(context.WithoutCancel(ctx), accountID, tempDirToClean); cErr != nil {
				cleanupErr = cErr
				failedTempDirFID = tempDirToClean
			}
		}
	}()
	for attempt := 0; attempt <= maxFileURLRefreshes; attempt++ {
		if err := ctx.Err(); err != nil {
			return "", 0, nil, "", err
		}
		if attempt > 0 {
			// 刷新时清空内存旧 token，强制重新核验分享中该文件的最新身份与大小。
			file.ShareToken = ""
		}
		plan, client, err := fse.ResolveFileDownload(ctx, rawURL, accountID, file, opts)
		if err != nil {
			return "", 0, nil, "", err
		}
		if plan.TempTransferDirFID != "" {
			tempDirToClean = plan.TempTransferDirFID
		}
		if file.Size > 0 && plan.Size > 0 && plan.Size != file.Size {
			return "", 0, nil, "", fmt.Errorf("%w：刷新后文件大小与原选择不一致，拒绝拼接", extractor.ErrResourceExpired)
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
			return "", 0, nil, "", dlErr
		}

		info, statErr := os.Stat(stagedPath)
		if statErr != nil || !info.Mode().IsRegular() {
			return "", 0, nil, "", fmt.Errorf("%w：暂存文件不可读", downloader.ErrOutputFailed)
		}
		if expectedSize > 0 && info.Size() != expectedSize {
			_ = os.Remove(stagedPath)
			return "", 0, nil, "", fmt.Errorf("%w：实收大小 %d 与声明大小 %d 不一致", downloader.ErrIncompleteDownload, info.Size(), expectedSize)
		}

		published, pubErr := fsutil.PublishUniqueInRoot(ctx, outputRoot, cleanRel, stagedPath)
		if pubErr != nil {
			return "", 0, nil, "", fmt.Errorf("%w: %w", downloader.ErrOutputFailed, pubErr)
		}
		if !ephemeralStage {
			_ = os.RemoveAll(stageDir)
		}
		// 本地文件已安全落盘后再执行云端临时副本清理；即使云端清理失败，本地下载仍保持成功并返回明确告警与重试目标。
		if tempDirToClean != "" {
			cleanupHandled = true
			if cErr := fse.CleanupTransfer(context.WithoutCancel(ctx), accountID, tempDirToClean); cErr != nil {
				return published, info.Size(), cErr, tempDirToClean, nil
			}
		}
		return published, info.Size(), nil, "", nil
	}
	return "", 0, nil, "", lastErr
}
