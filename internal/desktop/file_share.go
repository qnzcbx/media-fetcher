package desktop

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync/atomic"
	"time"

	"media-fetcher/core/auth"
	"media-fetcher/core/extractor"
	"media-fetcher/core/extractor/lofter"
	"media-fetcher/core/extractor/tiktok"
	mediacore "media-fetcher/core/media"
)

// QuarkQRSession 夸克网盘前端二维码会话信息。
type QuarkQRSession struct {
	QRCodeKey string `json:"qrcodeKey"`
	URL       string `json:"url"`
}

func (s *DesktopService) quarkQRCoordinator() *auth.QuarkQRLoginCoordinator {
	s.quarkQRMu.Lock()
	defer s.quarkQRMu.Unlock()
	if s.quarkQR == nil {
		s.quarkQR = auth.NewQuarkQRLoginCoordinator(s.credService)
	}
	return s.quarkQR
}

// GenerateQuarkQRCode 生成夸克网盘官方扫码登录二维码。
func (s *DesktopService) GenerateQuarkQRCode() (QuarkQRSession, error) {
	coord := s.quarkQRCoordinator()
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	sess, err := coord.GenerateQRCode(ctx)
	if err != nil {
		return QuarkQRSession{}, classifyMediaError(err)
	}
	return QuarkQRSession{
		QRCodeKey: sess.QRCodeKey,
		URL:       sess.URL,
	}, nil
}

// PollQuarkQRCode 轮询夸克网盘扫码状态，确认后写入加密凭证库。
func (s *DesktopService) PollQuarkQRCode(qrcodeKey string) (PollResult, error) {
	coord := s.quarkQRCoordinator()
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	res, err := coord.PollStatus(ctx, qrcodeKey)
	if err != nil {
		return PollResult{}, classifyMediaError(err)
	}
	var acc *SafeAccount
	if res.AccountInfo != nil {
		acc = &SafeAccount{
			SiteID:    res.AccountInfo.SiteID,
			AccountID: res.AccountInfo.AccountID,
			Name:      res.AccountInfo.Name,
			AvatarURL: res.AccountInfo.AvatarURL,
			Status:    string(res.AccountInfo.Status),
			IsActive:  res.AccountInfo.IsActive,
		}
	}
	return PollResult{
		State:   string(res.State),
		Message: res.Message,
		Account: acc,
	}, nil
}

// ExtractWithPasscode 支持可选提取码的通用解析入口，兼容所有现有平台与网盘分享链接。
func (s *DesktopService) ExtractWithPasscode(urlStr string, accountID string, passcode string) (MediaInfoResponse, error) {
	generation := s.resetExtractSnapshot()
	ext, err := s.registry.Find(urlStr)
	if err != nil {
		return MediaInfoResponse{}, classifyMediaError(err)
	}

	finish := s.useAccount(ext.SiteID(), accountID)
	defer finish()
	ctx, cancel := context.WithTimeout(context.Background(), 180*time.Second)
	defer cancel()

	options := extractor.ExtractOptions{
		AccountID:   accountID,
		RequireAuth: false,
		Passcode:    strings.TrimSpace(passcode),
	}
	var media *extractor.MediaInfo
	if ext.SiteID() == tiktok.SiteID {
		if !s.setTikTokPending(generation, cancel) {
			return MediaInfoResponse{}, classifyMediaError(context.Canceled)
		}
		batch := tiktok.NewDownloadBatch(urlStr)
		media, err = batch.Extract(ctx, options)
		if err != nil || !s.saveTikTokPreview(generation, batch) {
			batch.Close()
			s.clearTikTokPending(generation)
			if err == nil {
				err = context.Canceled
			}
		}
	} else {
		media, err = ext.Extract(ctx, urlStr, options)
		if err == nil {
			if media.LofterWork != nil {
				lofter.ProbeImageSizes(ctx, media.Images, s.credService.GetAnonymousClient(lofter.SiteID))
			}
			if media.BookSource != nil {
				if srcs := s.currentBookSources(); srcs != nil {
					srcs.AttachAlternatives(media.BookSource)
				}
			}
			s.saveExtractSnapshotForGeneration(generation, urlStr, accountID, media)
		}
	}
	if err != nil {
		return MediaInfoResponse{}, classifyMediaError(err)
	}

	return MediaInfoResponse{
		BookSource:       media.BookSource,
		Article:          media.Article,
		LofterWork:       media.LofterWork,
		LofterCollection: media.LofterCollection,
		FileShare:        media.FileShare,
		Type:             media.Type,
		MediaItems:       media.MediaItems,
		UnavailableMedia: media.UnavailableMedia,
		Episodes:         media.Episodes,
		SourceURL:        media.SourceURL,
		SeasonTitle:      media.SeasonTitle,
		EpisodeTitle:     media.EpisodeTitle,
		SiteID:           media.SiteID,
		ID:               media.ID,
		Title:            media.Title,
		Author:           media.Author,
		CoverURL:         media.CoverURL,
		IsAnonymous:      media.IsAnonymous,
		UsedAccountID:    media.UsedAccountID,
		VideoStreams:     media.VideoStreams,
		AudioStreams:     media.AudioStreams,
		Images:           media.Images,
	}, nil
}

// ListShareDirectory 按目录 ID 与页码懒加载网盘分享子目录。
func (s *DesktopService) ListShareDirectory(urlStr string, accountID string, passcode string, parentID string, page int) (extractor.FileDirectoryPage, error) {
	ext, err := s.registry.Find(urlStr)
	if err != nil {
		return extractor.FileDirectoryPage{}, classifyMediaError(err)
	}
	fse, ok := ext.(extractor.FileShareExtractor)
	if !ok {
		return extractor.FileDirectoryPage{}, classifyMediaError(extractor.ErrUnsupportedMedia)
	}

	finish := s.useAccount(ext.SiteID(), accountID)
	defer finish()
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	dirPage, err := fse.ListShareDirectory(ctx, urlStr, strings.TrimSpace(passcode), accountID, parentID, page)
	if err != nil {
		return extractor.FileDirectoryPage{}, classifyMediaError(err)
	}
	return *dirPage, nil
}

func (s *DesktopService) doFileShareDownload(ctx context.Context, params DownloadParams, ext extractor.Extractor) error {
	fse, ok := ext.(extractor.FileShareExtractor)
	if !ok || params.FileDownload == nil {
		return extractor.ErrUnsupportedMedia
	}

	opts := *params.FileDownload
	createdAt := time.Now()
	var (
		warnings  atomic.Int32
		doneIndex atomic.Int32
	)
	result, err := mediacore.DownloadFileShare(
		ctx,
		fse,
		params.URL,
		params.AccountID,
		params.OutputDir,
		opts,
		params.workDir,
		params.completed,
		mediacore.FileShareCallbacks{
			OnExpanded: func(files []extractor.FileItem) {
				if len(files) == 0 {
					return
				}
				for _, file := range files {
					if params.completed[file.ID] {
						continue
					}
					s.emitDownload(params.TaskID, file.ID, ProgressInfo{
						Stage:        "file",
						Total:        max(int64(0), file.Size),
						OverallTotal: max(int64(0), file.Size),
						Message:      file.Name,
					})
				}
			},
			OnProgress: func(file extractor.FileItem, downloaded, total int64) {
				s.emitDownload(params.TaskID, file.ID, ProgressInfo{
					Stage:             "file",
					Downloaded:        downloaded,
					Total:             total,
					OverallDownloaded: downloaded,
					OverallTotal:      total,
					Message:           file.Name,
				})
			},
			OnDone: func(out mediacore.FileShareItemOutput) {
				idx := int(doneIndex.Add(1))
				recordParams := params
				recordParams.URL = mediacore.CleanSource(params.URL)
				recordParams.CoverPreview = ""
				recordParams.PreviewURLs = nil
				media := &extractor.MediaInfo{
					SiteID: ext.SiteID(),
					Title:  out.File.Name,
				}
				if s.completeDownload(context.WithoutCancel(ctx), recordParams, media, out.File.ID, out.Kind, out.FinalPath, idx, false, createdAt.Add(-time.Duration(idx))) {
					warnings.Add(1)
				}
			},
			OnError: func(file extractor.FileItem, itemErr error) {
				if ctx.Err() == nil && !errors.Is(itemErr, context.Canceled) {
					s.emitItemError(params.TaskID, file.ID, itemErr)
				}
			},
		},
	)
	result.HistoryWarnings = int(warnings.Load())
	if params.result != nil {
		*params.result = result
	}
	return err
}

func formatHumanBytes(n int64) string {
	const (
		kb = 1024.0
		mb = kb * 1024
		gb = mb * 1024
		tb = gb * 1024
	)
	v := float64(n)
	switch {
	case v >= tb:
		return fmt.Sprintf("%.2f TB", v/tb)
	case v >= gb:
		return fmt.Sprintf("%.2f GB", v/gb)
	case v >= mb:
		return fmt.Sprintf("%.1f MB", v/mb)
	case v >= kb:
		return fmt.Sprintf("%.1f KB", v/kb)
	default:
		return fmt.Sprintf("%d B", n)
	}
}
