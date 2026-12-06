package desktop

import (
	"context"
	"errors"
	"path/filepath"

	"media-fetcher/core/extractor/lofter"
	"media-fetcher/core/extractor/quark"
	mediacore "media-fetcher/core/media"
	"media-fetcher/pkg/fsutil"
)

func validateDownload(p DownloadParams, site string) error {
	hasVideo := p.VideoID >= 0 || p.VideoKey != ""
	hasAudio := p.AudioID >= 0 || p.AudioKey != ""
	if p.FileDownload != nil {
		if site != quark.SiteID || p.Mode != "file" || len(p.FileDownload.Selections) == 0 || hasVideo || hasAudio ||
			p.BookArchive != nil || p.ArticleArchive != nil || p.LofterArchive != nil ||
			p.AudioFormat != "" || len(p.MediaSelections) != 0 || len(p.SelectedImage) != 0 {
			return errors.New("网盘文件下载参数与资源不匹配")
		}
		return nil
	}
	if p.BookArchive != nil {
		if (site != mediacore.BookSourceSite && !mediacore.IsNativeBookSite(site)) || p.Mode != "archive" || hasVideo || hasAudio || p.AccountID != "" || p.LofterArchive != nil || p.ArticleArchive != nil ||
			p.AudioFormat != "" || len(p.MediaSelections) != 0 || len(p.SelectedImage) != 0 || !mediacore.ValidBookIdentity(p.MediaID) {
			return errors.New("书源归档参数与资源不匹配")
		}
		return mediacore.ValidateBookArchive(*p.BookArchive)
	}
	if p.ArticleArchive != nil {
		if p.Mode != "archive" || hasVideo || hasAudio || p.LofterArchive != nil ||
			p.AudioFormat != "" || len(p.MediaSelections) != 0 || len(p.SelectedImage) != 0 {
			return errors.New("文章归档参数与资源不匹配")
		}
		return mediacore.ValidateArticleArchive(*p.ArticleArchive)
	}
	if p.LofterArchive != nil {
		if site != lofter.SiteID || p.Mode != "archive" || hasVideo || hasAudio ||
			p.AudioFormat != "" || len(p.MediaSelections) != 0 || len(p.SelectedImage) != 0 {
			return errors.New("作品归档参数与资源不匹配")
		}
		return mediacore.ValidateLofterArchive(*p.LofterArchive)
	}
	if mediacore.IsCollectionSite(site) {
		if p.Mode == "complete" && !hasVideo && !hasAudio && len(p.SelectedImage) == 0 && p.AccountID == "" && p.AudioFormat == "" {
			return mediacore.ValidateSelections(p.MediaSelections, site)
		}
		return errors.New("下载请求与所选媒体不匹配")
	}
	if len(p.MediaSelections) != 0 {
		return errors.New("下载请求与平台不匹配")
	}
	switch p.Mode {
	case "images":
		if len(p.SelectedImage) > 0 && !hasAudio && !hasVideo && p.AudioFormat == "" {
			seen := make(map[int]bool, len(p.SelectedImage))
			for _, index := range p.SelectedImage {
				if index <= 0 || seen[index] {
					return errors.New("无效的图片选择")
				}
				seen[index] = true
			}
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
	return &outputFailure{cause}
}
