package app

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"media-fetcher/core/archive"
	"media-fetcher/core/auth"
	"media-fetcher/core/extractor"
	"media-fetcher/core/extractor/lofter"
	"media-fetcher/core/extractor/tiktok"
	mediacore "media-fetcher/core/media"
	"media-fetcher/pkg/vault"
)

type pendingTempCleanup struct {
	SiteID     string
	AccountID  string
	TempDirFID string
}

// QuarkQRSession 夸克网盘前端二维码会话信息。
type QuarkQRSession struct {
	QRCodeKey string `json:"qrcodeKey"`
	URL       string `json:"url"`
}

// BaiduQRSession 百度网盘前端二维码会话信息。
type BaiduQRSession struct {
	QRCodeKey    string `json:"qrcodeKey"`
	URL          string `json:"url"`
	ImageDataURL string `json:"imageDataUrl,omitempty"`
}

// XunleiQRSession 迅雷云盘前端二维码会话信息。
type XunleiQRSession struct {
	QRCodeKey string `json:"qrcodeKey"`
	URL       string `json:"url"`
}

func (s *AppService) quarkQRCoordinator() *auth.QuarkQRLoginCoordinator {
	s.quarkQRMu.Lock()
	defer s.quarkQRMu.Unlock()
	if s.quarkQR == nil {
		s.quarkQR = auth.NewQuarkQRLoginCoordinator(s.credService)
	}
	return s.quarkQR
}

func (s *AppService) baiduQRCoordinator() *auth.BaiduQRLoginCoordinator {
	s.baiduQRMu.Lock()
	defer s.baiduQRMu.Unlock()
	if s.baiduQR == nil {
		s.baiduQR = auth.NewBaiduQRLoginCoordinator(s.credService)
	}
	return s.baiduQR
}

func (s *AppService) xunleiQRCoordinator() *auth.XunleiQRLoginCoordinator {
	s.xunleiQRMu.Lock()
	defer s.xunleiQRMu.Unlock()
	if s.xunleiQR == nil {
		s.xunleiQR = auth.NewXunleiQRLoginCoordinator(s.credService)
	}
	return s.xunleiQR
}

// GenerateQuarkQRCode 生成夸克网盘官方扫码登录二维码。
func (s *AppService) GenerateQuarkQRCode() (QuarkQRSession, error) {
	if !s.GetPlatformCapabilities().CredentialStorage {
		return QuarkQRSession{}, vault.ErrVaultNotSupported
	}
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
func (s *AppService) PollQuarkQRCode(qrcodeKey string) (PollResult, error) {
	coord := s.quarkQRCoordinator()
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	res, err := coord.PollStatus(ctx, qrcodeKey)
	if err != nil {
		return PollResult{}, classifyMediaError(err)
	}
	return mapQRPollResult(res), nil
}

// GenerateBaiduQRCode 生成百度网盘官方 Passport 扫码登录二维码。
func (s *AppService) GenerateBaiduQRCode() (BaiduQRSession, error) {
	if !s.GetPlatformCapabilities().CredentialStorage {
		return BaiduQRSession{}, vault.ErrVaultNotSupported
	}
	coord := s.baiduQRCoordinator()
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	sess, err := coord.GenerateQRCode(ctx)
	if err != nil {
		return BaiduQRSession{}, classifyMediaError(err)
	}
	return BaiduQRSession{
		QRCodeKey:    sess.QRCodeKey,
		URL:          sess.URL,
		ImageDataURL: sess.ImageDataURL,
	}, nil
}

// PollBaiduQRCode 读取百度网盘扫码登录会话状态，确认后写入加密凭证库。
func (s *AppService) PollBaiduQRCode(qrcodeKey string) (PollResult, error) {
	coord := s.baiduQRCoordinator()
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	res, err := coord.PollStatus(ctx, qrcodeKey)
	if err != nil {
		return PollResult{}, classifyMediaError(err)
	}
	return mapQRPollResult(res), nil
}

// GenerateXunleiQRCode 生成迅雷云盘官方 OAuth2 设备授权扫码二维码。
func (s *AppService) GenerateXunleiQRCode() (XunleiQRSession, error) {
	if !s.GetPlatformCapabilities().CredentialStorage {
		return XunleiQRSession{}, vault.ErrVaultNotSupported
	}
	coord := s.xunleiQRCoordinator()
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	sess, err := coord.GenerateQRCode(ctx)
	if err != nil {
		return XunleiQRSession{}, classifyMediaError(err)
	}
	return XunleiQRSession{
		QRCodeKey: sess.QRCodeKey,
		URL:       sess.URL,
	}, nil
}

// PollXunleiQRCode 轮询迅雷云盘扫码授权状态，确认后加密写入凭证库。
func (s *AppService) PollXunleiQRCode(qrcodeKey string) (PollResult, error) {
	coord := s.xunleiQRCoordinator()
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	res, err := coord.PollQRCode(ctx, qrcodeKey)
	if err != nil {
		return PollResult{}, classifyMediaError(err)
	}
	return mapQRPollResult(res), nil
}

func mapQRPollResult(res *auth.PollResult) PollResult {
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
	}
}

// ExtractWithPasscode 支持可选提取码的通用解析入口，兼容所有现有平台与网盘分享链接。
func (s *AppService) ExtractWithPasscode(urlStr string, accountID string, passcode string) (MediaInfoResponse, error) {
	generation := s.resetExtractSnapshot()
	ext, targetURL, err := s.registry.FindSharedURL(urlStr)
	if err != nil {
		return MediaInfoResponse{}, classifyMediaError(err)
	}
	passcode = strings.TrimSpace(passcode)
	if _, ok := ext.(extractor.FileShareExtractor); ok && passcode == "" {
		passcode = extractor.SharePasscode(urlStr, targetURL)
	}
	urlStr = targetURL

	finish := s.useAccount(ext.SiteID(), accountID)
	defer finish()
	ctx, cancel := context.WithTimeout(context.Background(), 180*time.Second)
	defer cancel()

	options := extractor.ExtractOptions{
		AccountID:   accountID,
		RequireAuth: false,
		Passcode:    passcode,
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
func (s *AppService) ListShareDirectory(urlStr string, accountID string, passcode string, parentID string, page int) (extractor.FileDirectoryPage, error) {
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

func (s *AppService) doFileShareDownload(ctx context.Context, params DownloadParams, ext extractor.Extractor) error {
	fse, ok := ext.(extractor.FileShareExtractor)
	if !ok || params.FileDownload == nil {
		return extractor.ErrUnsupportedMedia
	}

	opts := *params.FileDownload
	opts.TaskID = params.TaskID
	// 网盘临时中转由全局下载设置统一控制（默认开启，优先直链、仅在需要时临时中转并在结束后清理本次副本）。
	allowTempTransfer := s.GetDownloadSettings().CloudTempTransfer
	if allowTempTransfer {
		opts.ConfirmTransfer = true
		opts.CleanupTempTransfer = true
		opts.TransferDirName = ""
	} else {
		opts.ConfirmTransfer = false
		opts.CleanupTempTransfer = false
		opts.TransferDirName = ""
	}
	createdAt := time.Now()
	var (
		warnings     atomic.Int32
		doneIndex    atomic.Int32
		publishedMu  sync.Mutex
		publishedOut []string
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
				recordID := params.TaskID + "-" + out.File.ID
				if out.CleanupFailed && out.CleanupTempDirFID != "" {
					s.recordPendingTempCleanup(recordID, pendingTempCleanup{
						SiteID:     ext.SiteID(),
						AccountID:  out.CleanupAccountID,
						TempDirFID: out.CleanupTempDirFID,
					})
					s.emitDownload(params.TaskID, out.File.ID, ProgressInfo{
						Stage:   "file",
						Message: "文件已下载，网盘临时副本清理失败。",
					})
				}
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
				publishedMu.Lock()
				publishedOut = append(publishedOut, out.FinalPath)
				publishedMu.Unlock()
			},
			OnError: func(file extractor.FileItem, itemErr error) {
				if ctx.Err() == nil && !errors.Is(itemErr, context.Canceled) {
					s.emitItemError(params.TaskID, file.ID, itemErr)
				}
			},
			OnCleanupError: func(file extractor.FileItem, accID, tempDirFID string, _ error) {
				recordID := params.TaskID + "-" + file.ID
				s.recordPendingTempCleanup(recordID, pendingTempCleanup{
					SiteID:     ext.SiteID(),
					AccountID:  accID,
					TempDirFID: tempDirFID,
				})
				// 保留原下载失败/取消状态，仅补充网盘临时副本清理失败的非覆盖告警。
				s.emitDownload(params.TaskID, file.ID, ProgressInfo{
					Stage:   "file",
					Message: "下载未完成，且网盘临时副本清理失败，可稍后重试清理。",
				})
			},
		},
	)
	result.HistoryWarnings = int(warnings.Load())
	if params.result != nil {
		*params.result = result
	}
	// 若用户显式勾选了“下载完成后自动解压”，仅在所需压缩包/分卷齐备后触发独立异步解压：
	// 解压失败或需要密码绝不影响本次下载成功状态，也绝不删除原压缩包。
	if opts.AutoExtract && len(publishedOut) > 0 && ctx.Err() == nil {
		s.triggerAutoExtract(publishedOut)
	}
	return err
}

func (s *AppService) recordPendingTempCleanup(recordID string, target pendingTempCleanup) {
	if recordID == "" || target.TempDirFID == "" {
		return
	}
	s.tempCleanupMu.Lock()
	if s.pendingTempCleanups == nil {
		s.pendingTempCleanups = make(map[string]pendingTempCleanup)
	}
	s.pendingTempCleanups[recordID] = target
	s.tempCleanupMu.Unlock()
}

// RetryTempTransferCleanup 针对网盘临时副本清理失败的记录发起定向重试清理（仅限该记录绑定的专属临时目录与原账号）。
func (s *AppService) RetryTempTransferCleanup(recordID string) error {
	recordID = strings.TrimSpace(recordID)
	if recordID == "" {
		return errors.New("缺少下载记录标识")
	}
	s.tempCleanupMu.Lock()
	target, ok := s.pendingTempCleanups[recordID]
	s.tempCleanupMu.Unlock()
	if !ok {
		return nil
	}
	var fse extractor.FileShareExtractor
	if s.registry != nil {
		for _, ext := range s.registry.All() {
			if ext.SiteID() == target.SiteID {
				fse, _ = ext.(extractor.FileShareExtractor)
				break
			}
		}
	}
	if fse == nil {
		return errors.New("当前站点不支持重试清理临时副本")
	}
	finish := s.useAccount(target.SiteID, target.AccountID)
	defer finish()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	if err := fse.CleanupTransfer(ctx, target.AccountID, target.TempDirFID); err != nil {
		return classifyMediaError(err)
	}
	s.tempCleanupMu.Lock()
	delete(s.pendingTempCleanups, recordID)
	s.tempCleanupMu.Unlock()
	return nil
}

func (s *AppService) triggerAutoExtract(paths []string) {
	seenEntry := make(map[string]bool)
	for _, p := range paths {
		if !archive.IsKnownArchiveFilename(p) {
			continue
		}
		vol, err := archive.ResolveVolumeSet(p)
		if err != nil || len(vol.MissingVolumes) > 0 {
			continue
		}
		if seenEntry[vol.EntryPath] {
			continue
		}
		seenEntry[vol.EntryPath] = true
		_, _ = s.StartArchiveExtract(ArchiveExtractParams{
			ArchivePath: vol.EntryPath,
			Mode:        string(archive.DestinationSibling),
		})
	}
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
