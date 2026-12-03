package desktop

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo"

	"media-fetcher/core/auth"
	"media-fetcher/core/downloader"
	"media-fetcher/core/extractor"
	"media-fetcher/core/extractor/bilibili"
	"media-fetcher/core/extractor/bluesky"
	"media-fetcher/core/extractor/instagram"
	"media-fetcher/core/extractor/lofter"
	"media-fetcher/core/extractor/tiktok"
	"media-fetcher/core/extractor/twitter"
	"media-fetcher/core/extractor/youtube"
	"media-fetcher/pkg/vault"
)

type DesktopService struct {
	accountMu   sync.Mutex
	accountUses map[string]int
	credService *auth.CredentialService
	registry    *extractor.Registry
	win         *mygo.Window

	// 下载状态
	downloadMu     sync.Mutex
	cancelDownload context.CancelFunc
	activeDownload bool
	downloadDone   chan struct{}
	// 预览缓存与短 TTL 内存解析快照（绝不持久化签名 URL）
	previewCache       sync.Map
	previewMu          sync.Mutex
	previewKeys        []string
	snapshotMu         sync.Mutex
	snapshot           *extractSnapshot
	snapshotGeneration uint64
	snapshotTimer      *time.Timer
	tiktokPending      context.CancelFunc
	snapshotTTL        time.Duration
	snapshotNow        func() time.Time
	historyDir         string
	historyMu          sync.Mutex
	thumbnailJobs      map[string]*thumbnailJob // 由 historyMu 保护。
	fileMu             sync.Mutex
	deletePlans        map[string]deleteSnapshot
	recycleFile        func(string) error

	// 原生剪贴板状态（后台仅记录变化序号，不持续读取剪贴板内容）
	clipboardMu       sync.Mutex
	clipboardImpl     clipboardBackend
	clipboardSleep    func(time.Duration)
	clipboardSeq      uint64
	clipboardDirty    bool
	clipboardWatching bool
	clipboardOff      []func()

	// 系统托盘、窗口生命周期与原生通知状态
	lifecycleMu           sync.Mutex
	lifecycleInited       bool
	closeBehavior         string
	downloadNotifications bool
	downloadDirPref       string
	viewingDownloads      bool
	allowQuit             bool
	sessionEnding         bool
	quittingNow           bool
	tray                  trayHandle
	trayAvailable         bool
	trayOff               []func()
	windowLifecycleOff    []func()
	windowSuspended       bool
	lastTrayTooltip       string
	lastTrayStage         string
	lastTrayTipAt         time.Time
	currentTaskSummary    taskCompletionSummary
	notifiedTasks         map[string]bool
	trayFactory           func() (trayHandle, error)
	notifierImpl          notifierBackend
	windowCtrl            windowController
	quitFunc              func()
	appFocusFunc          func()
	lifecycleEmitHook     func(LifecycleEvent)
}

func NewDesktopService() (*DesktopService, error) {
	v := vault.NewDefaultVault()
	credService, err := auth.NewCredentialService("", v)
	if err != nil {
		return nil, fmt.Errorf("init cred service failed: %v", err)
	}

	reg := extractor.NewRegistry()
	reg.Register(bilibili.New(credService))
	reg.Register(youtube.New())
	reg.Register(twitter.New(credService))
	reg.Register(bluesky.New())
	reg.Register(instagram.New())
	reg.Register(tiktok.New())
	reg.Register(lofter.New(credService))

	historyDir, err := historyDirectory()
	if err != nil {
		return nil, err
	}
	return &DesktopService{
		historyDir:  historyDir,
		credService: credService,
		registry:    reg,
	}, nil
}

func (s *DesktopService) SetWindow(w *mygo.Window) {
	s.win = w
	s.setupClipboardWatch(w)
	s.setupWindowLifecycle(w)
}

// MediaInfoResponse 发送给前端的媒体信息响应结构体
type MediaInfoResponse struct {
	MediaItems       []extractor.MediaItem   `json:"mediaItems"`
	UnavailableMedia int                     `json:"unavailableMedia"`
	Episodes         []extractor.Episode     `json:"episodes"`
	SourceURL        string                  `json:"sourceUrl"`
	SeasonTitle      string                  `json:"seasonTitle"`
	EpisodeTitle     string                  `json:"episodeTitle"`
	SiteID           string                  `json:"siteId"`
	ID               string                  `json:"id"`
	Title            string                  `json:"title"`
	Author           string                  `json:"author"`
	CoverURL         string                  `json:"coverUrl"`
	IsAnonymous      bool                    `json:"isAnonymous"`
	UsedAccountID    string                  `json:"usedAccountId"`
	VideoStreams     []extractor.VideoStream `json:"videoStreams"`
	AudioStreams     []extractor.AudioStream `json:"audioStreams"`
	Images           []extractor.ImageItem   `json:"images"`
}

func (s *DesktopService) Extract(urlStr string, accountID string) (MediaInfoResponse, error) {
	generation := s.resetExtractSnapshot()
	ext, err := s.registry.Find(urlStr)
	if err != nil {
		return MediaInfoResponse{}, fmt.Errorf("找不到对应的解析器: %v", err)
	}

	finish := s.useAccount(ext.SiteID(), accountID)
	defer finish()
	ctx, cancel := context.WithTimeout(context.Background(), 180*time.Second)
	defer cancel()

	options := extractor.ExtractOptions{
		AccountID:   accountID,
		RequireAuth: false,
	}
	var media *extractor.MediaInfo
	if ext.SiteID() == tiktok.SiteID {
		if !s.setTikTokPending(generation, cancel) {
			return MediaInfoResponse{}, context.Canceled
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
			s.saveExtractSnapshotForGeneration(generation, urlStr, accountID, media)
		}
	}
	if err != nil {
		return MediaInfoResponse{}, fmt.Errorf("解析失败: %v", err)
	}

	return MediaInfoResponse{
		MediaItems: media.MediaItems, UnavailableMedia: media.UnavailableMedia,
		Episodes: media.Episodes, SourceURL: media.SourceURL, SeasonTitle: media.SeasonTitle, EpisodeTitle: media.EpisodeTitle,
		SiteID:        media.SiteID,
		ID:            media.ID,
		Title:         media.Title,
		Author:        media.Author,
		CoverURL:      media.CoverURL,
		IsAnonymous:   media.IsAnonymous,
		UsedAccountID: media.UsedAccountID,
		VideoStreams:  media.VideoStreams,
		AudioStreams:  media.AudioStreams,
		Images:        media.Images,
	}, nil
}

type SafeAccount struct {
	SiteID    string `json:"siteId"`
	AccountID string `json:"accountId"`
	Name      string `json:"name"`
	AvatarURL string `json:"avatarUrl"`
	Status    string `json:"status"`
	IsActive  bool   `json:"isActive"`
}

func (s *DesktopService) GetAccounts() []SafeAccount {
	accounts := s.credService.ListAccounts("")
	var res []SafeAccount
	for _, a := range accounts {
		res = append(res, SafeAccount{
			SiteID:    a.SiteID,
			AccountID: a.AccountID,
			Name:      a.Name,
			AvatarURL: a.AvatarURL,
			Status:    string(a.Status),
			IsActive:  a.IsActive,
		})
	}
	return res
}

func (s *DesktopService) FetchPreviewBase64(imgUrl string, siteId string) (string, error) {
	if siteId == tiktok.SiteID {
		batch := s.tiktokPreview()
		if batch == nil {
			return "", extractor.ErrResourceExpired
		}
		data, declared, err := batch.Preview(context.Background(), imgUrl)
		if err != nil {
			return "", err
		}
		contentType, err := checkedPreviewType(declared, data)
		if err != nil {
			return "", errors.New("无法识别 TikTok 封面")
		}
		return fmt.Sprintf("data:%s;base64,%s", contentType, base64.StdEncoding.EncodeToString(data)), nil
	}
	if siteId == "twitter" && !twitter.IsCoverURL(imgUrl) {
		return "", errors.New("X 封面地址不受支持")
	}
	if siteId == bluesky.SiteID && !bluesky.IsCoverURL(imgUrl) {
		return "", errors.New("Bluesky 封面地址不受支持")
	}
	if siteId == instagram.SiteID && !instagram.IsMediaURL(imgUrl) {
		return "", errors.New("Instagram 封面地址不受支持")
	}
	if val, ok := s.previewCache.Load(imgUrl); ok {
		return val.(string), nil
	}

	targetURL := imgUrl
	if siteId == "lofter" {
		u, err := url.Parse(imgUrl)
		if err == nil {
			q := u.Query()
			q.Set("imageView", "")
			q.Set("thumbnail", "400x0")
			u.RawQuery = q.Encode()
			targetURL = u.String()
		}
	} else if siteId == "bilibili" {
		if !strings.Contains(imgUrl, "@") {
			targetURL = imgUrl + "@400w.jpg"
		}
	}

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	req, err := http.NewRequestWithContext(ctx, "GET", targetURL, nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("User-Agent", "Mozilla/5.0")
	if siteId == "lofter" {
		req.Header.Set("Referer", "https://www.lofter.com")
	} else if siteId == "bilibili" {
		req.Header.Set("Referer", "https://www.bilibili.com")
	}

	var client *http.Client
	if siteId == bluesky.SiteID {
		client = bluesky.PreviewClient()
	} else if siteId == instagram.SiteID {
		client = instagram.MediaClient(10 * time.Second)
	} else {
		client = s.credService.GetAnonymousClient(siteId)
	}
	if client == nil {
		client = &http.Client{Timeout: 10 * time.Second}
	}

	if siteId == "twitter" {
		client.CheckRedirect = func(req *http.Request, via []*http.Request) error {
			if len(via) >= 5 || !twitter.IsCoverURL(req.URL.String()) {
				return errors.New("X 封面跳转超出 CDN 边界")
			}
			return nil
		}
	}
	resp, err := client.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("bad status: %d", resp.StatusCode)
	}

	b, err := io.ReadAll(io.LimitReader(resp.Body, (2<<20)+1))
	if err != nil {
		return "", err
	}

	if len(b) > 2<<20 {
		return "", errors.New("预览图片过大")
	}
	contentType := resp.Header.Get("Content-Type")
	if siteId == bluesky.SiteID || siteId == instagram.SiteID {
		contentType, err = checkedPreviewType(contentType, b)
		if err != nil {
			return "", errors.New("无法识别平台封面")
		}
	}
	if contentType == "" {
		contentType = "image/jpeg"
	}
	b64 := fmt.Sprintf("data:%s;base64,%s", contentType, base64.StdEncoding.EncodeToString(b))
	s.previewMu.Lock()
	if len(s.previewKeys) >= 32 {
		s.previewCache.Delete(s.previewKeys[0])
		s.previewKeys = s.previewKeys[1:]
	}
	if _, ok := s.previewCache.Load(imgUrl); !ok {
		s.previewKeys = append(s.previewKeys, imgUrl)
	}
	s.previewCache.Store(imgUrl, b64)
	s.previewMu.Unlock()
	return b64, nil
}

// BiliQRSession Bilibili 前端二维码会话信息
type BiliQRSession struct {
	QRCodeKey string `json:"qrcodeKey"`
	URL       string `json:"url"`
}

func (s *DesktopService) GenerateBiliQRCode() (BiliQRSession, error) {
	coord := auth.NewBilibiliQRLoginCoordinator(s.credService)
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	sess, err := coord.GenerateQRCode(ctx)
	if err != nil {
		return BiliQRSession{}, err
	}
	return BiliQRSession{
		QRCodeKey: sess.QRCodeKey,
		URL:       sess.URL,
	}, nil
}

type PollResult struct {
	State   string       `json:"state"`
	Message string       `json:"message"`
	Account *SafeAccount `json:"account,omitempty"`
}

func (s *DesktopService) PollBiliQRCode(qrcodeKey string) (PollResult, error) {
	coord := auth.NewBilibiliQRLoginCoordinator(s.credService)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	res, err := coord.PollStatus(ctx, qrcodeKey)
	if err != nil {
		return PollResult{}, err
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

type DownloadParams struct {
	TwitterMedia    []MediaSelection
	MediaSelections []MediaSelection
	Mode            string
	AudioFormat     string
	PreviewURLs     []string
	CoverPreview    string
	previews        map[string]string
	snapshot        *extractor.MediaInfo
	TaskID          string
	URL             string
	AccountID       string
	OutputDir       string
	VideoID         int
	VideoCodec      string
	VideoKey        string
	AudioID         int
	AudioKey        string
	SelectedImage   []int
}

func (p DownloadParams) collection() []MediaSelection {
	if len(p.TwitterMedia) > 0 {
		return p.TwitterMedia
	}
	return p.MediaSelections
}

var ProgressEvent = mygo.NewEvent[ProgressInfo]("progress")

type ProgressInfo struct {
	OverallDownloaded int64           `json:"overallDownloaded"`
	OverallTotal      int64           `json:"overallTotal"`
	TaskID            string          `json:"taskId"`
	ItemID            string          `json:"itemId"`
	Record            *DownloadRecord `json:"record,omitempty"`
	Stage             string          `json:"stage"` // "video", "audio", "muxing", "done", "error"
	Downloaded        int64           `json:"downloaded"`
	Total             int64           `json:"total"`
	Message           string          `json:"message"`
	FinalPath         string          `json:"finalPath"`
}

func (s *DesktopService) StartDownload(params DownloadParams) error {
	directory, err := s.ValidateDownloadDirectory(params.OutputDir)
	if err != nil {
		return err
	}
	params.OutputDir = directory
	if err := validateDownload(params); err != nil {
		return err
	}
	if len(params.CoverPreview) > base64.StdEncoding.EncodedLen(2<<20)+128 {
		params.CoverPreview = ""
	}
	previews := make(map[string]string)
	for _, key := range params.PreviewURLs[:min(len(params.PreviewURLs), 32)] {
		if value, ok := s.previewCache.Load(key); ok {
			previews[key] = value.(string)
		}
	}
	params.previews = previews
	s.downloadMu.Lock()
	if s.activeDownload {
		s.downloadMu.Unlock()
		return fmt.Errorf("当前已有任务正在下载或取消中，请稍后再试")
	}

	if params.TaskID != "" && !taskIDPattern.MatchString(params.TaskID) {
		s.downloadMu.Unlock()
		return errors.New("无效的下载任务标识")
	}
	ext, err := s.registry.Find(params.URL)
	if err != nil {
		s.downloadMu.Unlock()
		return err
	}
	if (ext.SiteID() == "twitter") != (len(params.TwitterMedia) > 0) ||
		(ext.SiteID() == bluesky.SiteID || ext.SiteID() == instagram.SiteID || ext.SiteID() == tiktok.SiteID) != (len(params.MediaSelections) > 0) {
		s.downloadMu.Unlock()
		return errors.New("下载请求与平台不匹配")
	}
	params.snapshot = s.lookupExtractSnapshot(ext.SiteID(), params.URL, params.AccountID)
	finish := s.useAccount(ext.SiteID(), params.AccountID)
	ctx, cancel := context.WithCancel(context.Background())
	doneCh := make(chan struct{})
	s.cancelDownload = cancel
	s.activeDownload = true
	s.downloadDone = doneCh
	s.resetTaskCompletion(params.TaskID)
	s.updateTrayDownloadProgress(ProgressInfo{Stage: "starting"})
	s.downloadMu.Unlock()

	go func() {
		defer finish()
		defer close(doneCh)
		var err error
		if len(params.collection()) > 0 {
			err = s.doMediaCollectionDownload(ctx, params, ext)
		} else {
			err = s.doDownload(ctx, params)
		}
		stage, message := "finished", ""
		if err != nil {
			if errors.Is(err, context.Canceled) || ctx.Err() != nil {
				stage = "cancelled"
			} else {
				stage = "error"
				message = "下载失败，请重试"
				var outputErr *outputFailure
				if errors.As(err, &outputErr) {
					message = outputErr.Error()
				}
			}
		}
		cancel()
		s.downloadMu.Lock()
		s.cancelDownload = nil
		s.activeDownload = false
		if s.downloadDone == doneCh {
			s.downloadDone = nil
		}
		s.emitDownload(params.TaskID, "", ProgressInfo{Stage: stage, Message: message})
		s.resetTrayTooltip()
		summary := s.takeTaskCompletion(params.TaskID)
		s.downloadMu.Unlock()
		if stage == "finished" && summary.Count > 0 {
			s.notifyTaskCompleted(summary)
		}
	}()

	return nil
}

func (s *DesktopService) emitDownload(taskID, itemID string, info ProgressInfo) {
	switch info.Stage {
	case "video", "audio", "images", "muxing", "remuxing", "transcoding", "publishing":
		s.updateTrayDownloadProgress(info)
	}
	if s.win == nil {
		return
	}
	info.TaskID, info.ItemID = taskID, itemID
	ProgressEvent.Emit(s.win, info)
}

func (s *DesktopService) CancelDownload() {
	s.downloadMu.Lock()
	defer s.downloadMu.Unlock()
	if s.cancelDownload != nil {
		s.cancelDownload()
		s.updateTrayDownloadProgress(ProgressInfo{Stage: "cancelling"})
	}
}

func selectMediaTracks(media *extractor.MediaInfo, params DownloadParams) (*extractor.VideoStream, *extractor.AudioStream, error) {
	var targetVideo *extractor.VideoStream
	var targetAudio *extractor.AudioStream

	if params.VideoID >= 0 || params.VideoKey != "" {
		for i := range media.VideoStreams {
			vs := media.VideoStreams[i]
			matched := false
			if params.VideoKey != "" && vs.StreamKey != "" {
				matched = vs.StreamKey == params.VideoKey && (params.VideoCodec == "" || vs.Codec == params.VideoCodec)
			} else if params.VideoID >= 0 {
				matched = vs.ID == params.VideoID && vs.Codec == params.VideoCodec
			}
			if matched {
				if targetVideo != nil {
					return nil, nil, fmt.Errorf("视频轨道标识存在冲突，请重新解析")
				}
				vCopy := vs
				targetVideo = &vCopy
			}
		}
		if targetVideo == nil {
			return nil, nil, fmt.Errorf("所选视频画质或编码已失效，请重新解析")
		}
	}

	if params.AudioID >= 0 || params.AudioKey != "" {
		for i := range media.AudioStreams {
			as := media.AudioStreams[i]
			matched := false
			if params.AudioKey != "" && as.StreamKey != "" {
				matched = as.StreamKey == params.AudioKey
			} else if params.AudioID >= 0 {
				matched = as.ID == params.AudioID && (params.AudioKey == "" || params.AudioKey == strconv.Itoa(as.ID)+"|"+as.Codec+"|"+as.Kind)
			}
			if matched {
				if targetAudio != nil {
					return nil, nil, fmt.Errorf("音轨标识存在冲突，请重新解析")
				}
				aCopy := as
				targetAudio = &aCopy
			}
		}
		if targetAudio == nil {
			return nil, nil, fmt.Errorf("所选音质已失效，请重新解析")
		}
	}

	return targetVideo, targetAudio, nil
}

func (s *DesktopService) doDownload(ctx context.Context, params DownloadParams) error {
	ext, err := s.registry.Find(params.URL)
	if err != nil {
		return fmt.Errorf("找不到解析器: %v", err)
	}

	var media *extractor.MediaInfo
	usedSnapshot := false
	if params.Mode != "images" {
		snap := params.snapshot
		if snap == nil {
			snap = s.lookupExtractSnapshot(ext.SiteID(), params.URL, params.AccountID)
		}
		if snap != nil {
			snapImagesOnly := len(snap.Images) > 0 && len(snap.VideoStreams) == 0 && len(snap.AudioStreams) == 0
			if !snapImagesOnly {
				if tv, ta, selErr := selectMediaTracks(snap, params); selErr == nil {
					now := s.now()
					expiring := (tv != nil && isSignedURLExpiringSoon(tv.URL, now)) ||
						(ta != nil && isSignedURLExpiringSoon(ta.URL, now))
					if !expiring {
						media = snap
						usedSnapshot = true
					}
				}
			}
		}
	}

	if media == nil {
		media, err = ext.Extract(ctx, params.URL, extractor.ExtractOptions{
			AccountID: params.AccountID,
		})
		if err != nil {
			return fmt.Errorf("解析失败: %v", err)
		}
	}

	imagesOnly := len(media.Images) > 0 && len(media.VideoStreams) == 0 && len(media.AudioStreams) == 0
	if (params.Mode == "images") != imagesOnly {
		return errors.New("资源类型已变化，请重新解析")
	}
	createdAt := time.Now()
	complete := func(itemID, kind, path string, resourceID int, animated bool) {
		s.completeDownload(ctx, params, media, itemID, kind, path, resourceID, animated, createdAt)
	}
	client := s.credService.GetAnonymousClient(media.SiteID)
	if media.UsedAccountID != "" {
		c, err := s.credService.GetClient(media.SiteID, media.UsedAccountID)
		if err != nil {
			return fmt.Errorf("%w: 下载账号会话不可用", extractor.ErrCredentialExpired)
		}
		client = c
	}

	if client != nil {
		c := *client
		c.Timeout = 0
		client = &c
	}
	d := downloader.New(client)

	outputDir, err := s.ValidateDownloadDirectory(params.OutputDir)
	if err != nil {
		return err
	}

	// 创建独立临时工作目录
	workDir, err := os.MkdirTemp("", "media-fetcher-work-*")
	if err != nil {
		return fmt.Errorf("创建临时工作目录失败: %v", err)
	}
	defer os.RemoveAll(workDir)

	// LOFTER 图片下载逻辑
	if imagesOnly {
		var imagesToDownload []extractor.ImageItem
		if len(params.SelectedImage) > 0 {
			selectedMap := make(map[int]bool)
			for _, idx := range params.SelectedImage {
				selectedMap[idx] = true
			}
			for _, img := range media.Images {
				if selectedMap[img.Index] {
					imagesToDownload = append(imagesToDownload, img)
				}
			}
		} else {
			imagesToDownload = media.Images
		}

		if len(imagesToDownload) == 0 {
			return fmt.Errorf("未选择任何要下载的图片")
		}

		for i, img := range imagesToDownload {
			itemID := strconv.Itoa(img.Index)
			if err := ctx.Err(); err != nil {
				return err
			}
			filename := fmt.Sprintf("%s_%s", media.ID, img.Filename)
			if img.Filename == "" {
				filename = fmt.Sprintf("%s_%03d.jpg", media.ID, img.Index)
			}
			opts := downloader.DownloadOptions{
				OutputDir: workDir,
				Filename:  filename,
				OnProgress: func(downloaded, total int64) {
					s.emitDownload(params.TaskID, itemID, ProgressInfo{
						Stage:      "images",
						Downloaded: downloaded,
						Total:      total,
						Message:    fmt.Sprintf("下载进度: %d/%d", i+1, len(imagesToDownload)),
					})
				},
			}

			path, dlErr := d.Download(ctx, nil, img.URL, opts)
			if dlErr != nil && len(img.BackupURLs) > 0 {
				for _, backupURL := range img.BackupURLs {
					path, dlErr = d.Download(ctx, nil, backupURL, opts)
					if dlErr == nil {
						break
					}
				}
			}
			if dlErr == nil {
				s.emitDownload(params.TaskID, itemID, ProgressInfo{Stage: "publishing"})
				path, dlErr = publishUnique(ctx, path, filepath.Join(outputDir, filepath.Base(path)))
			}
			if dlErr != nil {
				if ctx.Err() != nil {
					return ctx.Err()
				}
				message := "图片下载失败"
				var outputErr *outputFailure
				if errors.As(dlErr, &outputErr) {
					message = outputErr.Error()
				}
				s.emitDownload(params.TaskID, itemID, ProgressInfo{Stage: "item-error", Message: message})
				continue
			}
			complete(itemID, "image", path, img.Index, false)
		}

		return nil
	}

	var downloadedVideo, downloadedAudio string
	var targetVideo *extractor.VideoStream
	var targetAudio *extractor.AudioStream
	title := downloader.SanitizeFilename(media.Title)
	if title == "media_download" {
		title = media.ID
	}

	for attempt := 0; attempt < 2; attempt++ {
		targetVideo, targetAudio, err = selectMediaTracks(media, params)
		if err != nil {
			return err
		}

		aggregate := trackProgress{}
		completeMode := targetVideo != nil && targetAudio != nil
		if completeMode {
			aggregate.total[0] = probeTrackSize(ctx, client, targetVideo.URL, targetVideo.Size, targetVideo.Headers)
			aggregate.total[1] = probeTrackSize(ctx, client, targetAudio.URL, targetAudio.Size, targetAudio.Headers)
		}
		progress := func(track int, stage string, downloaded, total int64) {
			overallDownloaded, overallTotal := downloaded, total
			if completeMode {
				overallDownloaded, overallTotal = aggregate.update(track, downloaded, total)
			}
			s.emitDownload(params.TaskID, "media", ProgressInfo{Stage: stage, Downloaded: downloaded, Total: total, OverallDownloaded: overallDownloaded, OverallTotal: overallTotal})
		}

		downloadedVideo, downloadedAudio = "", ""
		var trackErr error
		var errPrefix string

		if targetVideo != nil {
			opts := downloader.DownloadOptions{
				OutputDir:    workDir,
				Filename:     "video.tmp",
				Headers:      targetVideo.Headers,
				ChunkSize:    targetVideo.ChunkSize,
				ExpectedSize: targetVideo.Size,
				OnProgress:   func(downloaded, total int64) { progress(0, "video", downloaded, total) },
			}

			var dlErr error
			downloadedVideo, dlErr = d.Download(ctx, nil, targetVideo.URL, opts)
			if dlErr != nil {
				if len(targetVideo.BackupURLs) > 0 {
					for _, backupURL := range targetVideo.BackupURLs {
						downloadedVideo, dlErr = d.Download(ctx, nil, backupURL, opts)
						if dlErr == nil {
							break
						}
					}
				}
				if dlErr != nil {
					trackErr = dlErr
					errPrefix = "视频下载失败"
				}
			}
		}

		if trackErr == nil && targetAudio != nil {
			opts := downloader.DownloadOptions{
				OutputDir:    workDir,
				Filename:     "audio.tmp",
				Headers:      targetAudio.Headers,
				ChunkSize:    targetAudio.ChunkSize,
				ExpectedSize: targetAudio.Size,
				OnProgress:   func(downloaded, total int64) { progress(1, "audio", downloaded, total) },
			}
			var dlErr error
			downloadedAudio, dlErr = d.Download(ctx, nil, targetAudio.URL, opts)
			if dlErr != nil {
				if len(targetAudio.BackupURLs) > 0 {
					for _, backupURL := range targetAudio.BackupURLs {
						downloadedAudio, dlErr = d.Download(ctx, nil, backupURL, opts)
						if dlErr == nil {
							break
						}
					}
				}
				if dlErr != nil {
					trackErr = dlErr
					errPrefix = "音频下载失败"
				}
			}
		}

		if trackErr == nil {
			break
		}

		// 若本次复用了短 TTL 内存快照且远端拒绝/区间异常，则失效快照并单次回退重新解析；
		// 重新解析后若仍失败（如持续 403 访问受限），直接返回真实错误，绝不把所有 403 视作 URL 过期。
		if usedSnapshot && attempt == 0 && ctx.Err() == nil && shouldRetryWithFreshExtract(trackErr) {
			s.ClearExtractSnapshot()
			_ = os.Remove(filepath.Join(workDir, "video.tmp"))
			_ = os.Remove(filepath.Join(workDir, "audio.tmp"))
			fresh, freshErr := ext.Extract(ctx, params.URL, extractor.ExtractOptions{
				AccountID: params.AccountID,
			})
			if freshErr != nil {
				return fmt.Errorf("解析失败: %v", freshErr)
			}
			freshImagesOnly := len(fresh.Images) > 0 && len(fresh.VideoStreams) == 0 && len(fresh.AudioStreams) == 0
			if (params.Mode == "images") != freshImagesOnly {
				return errors.New("资源类型已变化，请重新解析")
			}
			media = fresh
			usedSnapshot = false
			title = downloader.SanitizeFilename(media.Title)
			if title == "media_download" {
				title = media.ID
			}
			continue
		}

		return fmt.Errorf("%s: %v", errPrefix, trackErr)
	}

	format, kind, resourceID := "mp4", "video", params.VideoID
	var staged string
	if downloadedVideo != "" && downloadedAudio != "" {
		format, err = downloader.ResolveVideoContainerFromFiles(ctx, targetVideo.Codec, targetAudio.Codec, downloadedVideo, downloadedAudio)
		if err != nil {
			return &outputFailure{err}
		}
		staged = filepath.Join(workDir, "output."+format)
		s.emitDownload(params.TaskID, "media", ProgressInfo{Stage: "muxing"})
		if err := downloader.MuxVideoAudio(ctx, "", downloadedVideo, downloadedAudio, staged); err != nil {
			return &outputFailure{err}
		}
	} else {
		input := downloadedVideo
		if input == "" {
			input = downloadedAudio
			format, kind, resourceID = "m4a", "audio", params.AudioID
			if params.AudioFormat == "original" {
				format, err = downloader.OriginalAudioFormat(ctx, input)
				if err != nil {
					return &outputFailure{err}
				}
			}
			if params.AudioFormat == "mp3" {
				format = "mp3"
			}
		} else {
			format, err = downloader.ResolveVideoContainerFromFiles(ctx, targetVideo.Codec, "", downloadedVideo, "")
			if err != nil {
				return &outputFailure{err}
			}
		}
		if input == "" {
			return errors.New("未下载任何内容")
		}
		staged, err = downloader.PrepareSingleTrack(ctx, input, filepath.Join(workDir, "output."+format), format, func(stage string) {
			s.emitDownload(params.TaskID, "media", ProgressInfo{Stage: stage})
		})
		if err != nil {
			return &outputFailure{err}
		}
	}
	s.emitDownload(params.TaskID, "media", ProgressInfo{Stage: "publishing"})
	finalOut, err := publishUnique(ctx, staged, filepath.Join(outputDir, title+"."+format))
	if err != nil {
		return fmt.Errorf("文件发布失败: %w", err)
	}
	complete("media", kind, finalOut, resourceID, false)

	return nil
}

type outputFailure struct{ error }

// completeDownload 持久化单个输出并通知下载图库。
func (s *DesktopService) completeDownload(ctx context.Context, params DownloadParams, media *extractor.MediaInfo, itemID, kind, path string, resourceID int, animated bool, createdAt time.Time) {
	var fileSize int64
	if info, err := os.Stat(path); err == nil {
		fileSize = info.Size()
	}
	record := DownloadRecord{
		ID: params.TaskID + "-" + itemID, TaskID: params.TaskID, SiteID: media.SiteID, Kind: kind,
		Title: media.Title, Animated: animated, SourceURL: cleanSource(params.URL), FinalPath: path, CreatedAt: createdAt,
		CompletedAt: time.Now(), Status: "done", ResourceID: resourceID, Codec: params.VideoCodec,
		FileSize: fileSize,
	}
	if kind == "audio" {
		if probe, err := downloader.ProbeMedia(ctx, path); err == nil && len(probe.Streams) == 1 {
			record.Codec = probe.Streams[0].Codec
		}
	}

	if info, err := os.Stat(path); err == nil {
		record.FileIdentity = fileIdentity(info)
	}
	record.Format = strings.TrimPrefix(strings.ToLower(filepath.Ext(path)), ".")
	if kind != "image" || animated {
		if probe, err := downloader.ProbeMedia(ctx, path); err == nil {
			record.DurationSeconds = probe.Seconds()
			if media.SiteID == bluesky.SiteID && kind == "video" {
				for _, track := range probe.Streams {
					if track.Type == "video" {
						record.Codec = track.Codec
						break
					}
				}
			}
		}
	}
	cover := params.CoverPreview
	if cover == "" {
		cover = params.previews[media.CoverURL]
	}
	if cover == "" && kind == "video" && media.CoverURL != "" {
		if cached, ok := s.previewCache.Load(media.CoverURL); ok {
			cover = cached.(string)
		}
	}
	if kind == "image" {
		for _, img := range media.Images {
			if img.Index == resourceID {
				cover = params.previews[img.URL]
				break
			}
		}
	}

	message := ""
	if params.TaskID != "" {
		var err error
		record, err = s.saveRecord(ctx, record, cover)
		if err != nil {
			message = "文件已下载，历史记录保存失败"
		}
	}
	s.recordTaskCompletion(params.TaskID, record.ID, record.Title, kind)
	s.emitDownload(params.TaskID, itemID, ProgressInfo{Stage: "done", FinalPath: path, Record: &record, Message: message})
}
