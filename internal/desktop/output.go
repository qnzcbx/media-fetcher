package desktop

import (
	"context"
	"errors"
	"path/filepath"

	"media-fetcher/core/extractor/bluesky"
	"media-fetcher/core/extractor/instagram"
	"media-fetcher/core/extractor/tiktok"
	"media-fetcher/pkg/fsutil"
)

func validateDownload(p DownloadParams) error {
	hasVideo := p.VideoID >= 0 || p.VideoKey != ""
	hasAudio := p.AudioID >= 0 || p.AudioKey != ""
	if selected := p.collection(); len(selected) > 0 {
		if p.Mode == "complete" && !hasVideo && !hasAudio && len(p.SelectedImage) == 0 && p.AccountID == "" && p.AudioFormat == "" {
			if len(p.TwitterMedia) > 0 && len(p.MediaSelections) == 0 {
				return validateMediaSelections(selected, "twitter")
			}
			if len(p.TwitterMedia) == 0 {
				if instagram.CleanSource(p.URL) != "" {
					return validateMediaSelections(selected, instagram.SiteID)
				}
				if tiktok.CleanSource(p.URL) != "" {
					return validateMediaSelections(selected, tiktok.SiteID)
				}
				return validateMediaSelections(selected, bluesky.SiteID)
			}
		}
		return errors.New("下载请求与所选媒体不匹配")
	}
	switch p.Mode {
	case "images":
		if len(p.SelectedImage) > 0 && !hasAudio && !hasVideo && p.AudioFormat == "" {
			return nil
		}
	case "complete":
		if hasVideo && hasAudio && p.AudioFormat == "" && len(p.SelectedImage) == 0 {
			return nil
		}
	case "video":
		if hasVideo && !hasAudio && p.AudioFormat == "" && len(p.SelectedImage) == 0 {
			return nil
		}
	case "audio":
		if !hasVideo && hasAudio && (p.AudioFormat == "original" || p.AudioFormat == "m4a" || p.AudioFormat == "mp3") && len(p.SelectedImage) == 0 {
			return nil
		}
	}
	return errors.New("下载模式与所选资源或输出格式不匹配")
}

// publishUnique 为公共发布能力保留桌面端的目录校验及错误提示。
func publishUnique(ctx context.Context, src, dst string) (string, error) {
	dir := filepath.Dir(dst)
	if _, err := (&DesktopService{}).resolveDownloadDirectory(dir); err != nil {
		return "", &outputFailure{err}
	}
	final, err := fsutil.PublishUnique(ctx, src, dst)
	if err != nil {
		return "", publishDirectoryError(dir, err)
	}
	return final, nil
}

// publishDirectoryError 为发布期间失效的目标目录保留可读提示。
func publishDirectoryError(dir string, cause error) error {
	if _, err := (&DesktopService{}).resolveDownloadDirectory(dir); err != nil {
		return &outputFailure{err}
	}
	return cause
}
