package desktop

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/egoist/mygo"

	"media-fetcher/core/auth"
	"media-fetcher/core/booksource"
	"media-fetcher/core/downloader"
	"media-fetcher/core/extractor"
	"media-fetcher/core/extractor/bluesky"
	"media-fetcher/core/extractor/lofter"
	"media-fetcher/core/extractor/tiktok"
	mediacore "media-fetcher/core/media"
	"media-fetcher/pkg/vault"
)

type DesktopService struct {
	accountMu       sync.Mutex
	accountUses     map[string]int
	credService     *auth.CredentialService
	registry        *extractor.Registry
	bookSourcesMu   sync.RWMutex
	bookSources     *mediacore.BookSources
	bookSourcesDir  string
	discoveryMu     sync.Mutex
	discoveryCancel context.CancelFunc
	win             *mygo.Window

	// 下载状态
	downloadMu        sync.Mutex
	downloadSettings  DownloadSettings
	downloadTasks     []*queuedDownload
	usedDownloadIDs   map[string]struct{}
	downloadsStopping bool
	queueReadOnly     bool
	budget            *downloader.Budget
	// 预览缓存与短 TTL 内存解析快照（绝不持久化签名 URL）
	previewCache       sync.Map
	previewMu          sync.Mutex
	previewKeys        []previewKey
	snapshotMu         sync.Mutex
	snapshot           *extractSnapshot
	lofterPreviews     map[string]bool
	lofterImageCheck   *lofterImageCheck
	snapshotGeneration uint64
	snapshotTimer      *time.Timer
	tiktokPending      context.CancelFunc
	snapshotTTL        time.Duration
	snapshotNow        func() time.Time
	historyDir         string
	historyMu          sync.Mutex
	viewerMu           sync.Mutex
	viewerSessions     map[string]*localViewSession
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
	taskSummaries         map[string]taskCompletionSummary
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

	reg := mediacore.NewRegistry(credService)

	historyDir, err := historyDirectory()
	if err != nil {
		return nil, err
	}
	sourcesDir := filepath.Join(filepath.Dir(historyDir), "book-sources")
	service := &DesktopService{
		historyDir:     historyDir,
		bookSourcesDir: sourcesDir,
		credService:    credService,
		registry:       reg,
	}
	sources, sourceErr := mediacore.LoadDefaultBookSources(
		sourcesDir,
		booksource.Options{AllowTunFakeIPFunc: service.allowBookSourceTun},
	)
	if sourceErr != nil {
		log.Printf("读取本地书源失败: %v", sourceErr)
	}
	service.bookSources = sources
	reg.Register(&dynamicBookSources{service: service})
	if err := service.loadDownloadQueue(); err != nil {
		log.Printf("读取下载队列失败: %v", err)
	}
	return service, nil
}

func (s *DesktopService) SetWindow(w *mygo.Window) {
	s.win = w
	s.setupClipboardWatch(w)
	s.setupWindowLifecycle(w)
	s.downloadMu.Lock()
	s.scheduleDownloadsLocked()
	s.downloadMu.Unlock()
}

// MediaInfoResponse 发送给前端的媒体信息响应结构体
type MediaInfoResponse struct {
	BookSource       *extractor.BookSourceWork   `json:"bookSource,omitempty"`
	Article          *extractor.ArticleWork      `json:"article,omitempty"`
	LofterWork       *extractor.LofterWork       `json:"lofterWork,omitempty"`
	LofterCollection *extractor.LofterCollection `json:"lofterCollection,omitempty"`
	Type             extractor.MediaType         `json:"type"`
	MediaItems       []extractor.MediaItem       `json:"mediaItems"`
	UnavailableMedia int                         `json:"unavailableMedia"`
	Episodes         []extractor.Episode         `json:"episodes"`
	SourceURL        string                      `json:"sourceUrl"`
	SeasonTitle      string                      `json:"seasonTitle"`
	EpisodeTitle     string                      `json:"episodeTitle"`
	SiteID           string                      `json:"siteId"`
	ID               string                      `json:"id"`
	Title            string                      `json:"title"`
	Author           string                      `json:"author"`
	CoverURL         string                      `json:"coverUrl"`
	IsAnonymous      bool                        `json:"isAnonymous"`
	UsedAccountID    string                      `json:"usedAccountId"`
	VideoStreams     []extractor.VideoStream     `json:"videoStreams"`
	AudioStreams     []extractor.AudioStream     `json:"audioStreams"`
	Images           []extractor.ImageItem       `json:"images"`
}

func (s *DesktopService) Extract(urlStr string, accountID string) (MediaInfoResponse, error) {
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
		BookSource: media.BookSource,
		Article:    media.Article,
		Type:       media.Type, LofterWork: media.LofterWork, LofterCollection: media.LofterCollection,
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

type previewKey struct {
	site string
	url  string
}

func (s *DesktopService) FetchPreviewBase64(imgUrl string, siteId string) (string, error) {
	return s.fetchPreviewBase64(context.Background(), imgUrl, siteId)
}

func (s *DesktopService) fetchPreviewBase64(ctx context.Context, imgUrl string, siteId string) (string, error) {
	if siteId == tiktok.SiteID {
		batch := s.tiktokPreview()
		if batch == nil {
			return "", extractor.ErrResourceExpired
		}
		data, declared, err := batch.Preview(ctx, imgUrl)
		if err != nil {
			return "", err
		}
		return previewDataURL(declared, data)
	}

	normalized := mediacore.PreviewURL(siteId, imgUrl)
	if normalized == "" {
		return "", extractor.ErrAPIDenied
	}
	target, err := url.Parse(normalized)
	if err != nil {
		return "", err
	}
	external := siteId == lofter.SiteID && !lofter.CDNHost(target.Hostname())
	if external && !s.hasLofterPreview(normalized) {
		return "", extractor.ErrAPIDenied
	}
	key := previewKey{siteId, normalized}
	if val, ok := s.previewCache.Load(key); ok {
		return val.(string), nil
	}
	switch siteId {
	case "lofter":
		if lofter.CDNHost(target.Hostname()) {
			q := target.Query()
			q.Set("imageView", "")
			q.Set("thumbnail", "400x0")
			target.RawQuery = q.Encode()
		}
	case "bilibili":
		if !strings.Contains(target.Path, "@") {
			target.Path += "@400w.jpg"
		}
	}

	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target.String(), nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("User-Agent", "Mozilla/5.0")
	if siteId == "bilibili" || siteId == "lofter" && lofter.CDNHost(target.Hostname()) {
		req.Header.Set("Referer", "https://www."+siteId+".com")
	}
	client := mediacore.PreviewClient(siteId, normalized, s.credService)
	defer client.CloseIdleConnections()
	resp, err := client.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	preview, err := readPreview(resp)
	if err != nil {
		return "", err
	}
	if external && !s.hasLofterPreview(normalized) {
		return "", extractor.ErrResourceExpired
	}
	s.storePreview(key, preview)
	return preview, nil
}

func readPreview(resp *http.Response) (string, error) {
	if resp.StatusCode != http.StatusOK {
		return "", extractor.ErrAPIDenied
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, (2<<20)+1))
	if err != nil {
		return "", err
	}
	return previewDataURL(resp.Header.Get("Content-Type"), data)
}

func (s *DesktopService) storePreview(key previewKey, data string) {
	s.previewMu.Lock()
	defer s.previewMu.Unlock()
	if _, ok := s.previewCache.Load(key); !ok {
		if len(s.previewKeys) == 32 {
			s.previewCache.Delete(s.previewKeys[0])
			s.previewKeys = s.previewKeys[1:]
		}
		s.previewKeys = append(s.previewKeys, key)
	}
	s.previewCache.Store(key, data)
}

func previewDataURL(declared string, data []byte) (string, error) {
	if len(data) > 2<<20 {
		return "", errors.New("预览图片过大")
	}
	contentType, err := checkedPreviewType(declared, data)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("data:%s;base64,%s", contentType, base64.StdEncoding.EncodeToString(data)), nil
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
	BookArchive     *mediacore.BookArchiveOptions    `json:"BookArchive,omitempty"`
	ArticleArchive  *mediacore.ArticleArchiveOptions `json:"ArticleArchive,omitempty"`
	LofterArchive   *mediacore.LofterArchiveOptions  `json:"LofterArchive,omitempty"`
	relatedFiles    []string
	MediaSelections []mediacore.MediaSelection
	Mode            string
	AudioFormat     string
	PreviewURLs     []string
	CoverPreview    string
	previews        map[string]string
	snapshot        *extractSnapshot
	result          *mediacore.BatchResult
	completed       map[string]bool
	workDir         string
	cover           func() string
	TaskID          string
	Title           string
	MediaID         string
	SpeedLimit      int64
	URL             string
	AccountID       string
	OutputDir       string
	VideoID         int
	VideoCodec      string
	VideoKey        string
	AudioID         int
	AudioKey        string
	SelectedImage   []int
	ImageKeys       map[int]string `json:"ImageKeys,omitempty"`
}

var ProgressEvent = mygo.NewEvent[ProgressInfo]("progress")

type ProgressInfo struct {
	BytesPerSecond    int64                  `json:"bytesPerSecond"`
	NetworkBytes      int64                  `json:"networkBytes"`
	CompletedItems    int                    `json:"completedItems"`
	ArchiveReady      int                    `json:"archiveReady"`
	ArchiveTotal      int                    `json:"archiveTotal"`
	ArchiveFailed     int                    `json:"archiveFailed,omitempty"`
	ArchiveSkipped    int                    `json:"archiveSkipped,omitempty"`
	OverallDownloaded int64                  `json:"overallDownloaded"`
	OverallTotal      int64                  `json:"overallTotal"`
	TaskID            string                 `json:"taskId"`
	ItemID            string                 `json:"itemId"`
	Record            *DownloadRecord        `json:"record,omitempty"`
	Stage             string                 `json:"stage"` // "video", "audio", "muxing", "done", "error"
	Downloaded        int64                  `json:"downloaded"`
	Total             int64                  `json:"total"`
	Message           string                 `json:"message"`
	FinalPath         string                 `json:"finalPath"`
	Result            *mediacore.BatchResult `json:"result,omitempty"`
	ErrorCode         string                 `json:"errorCode,omitempty"`
	ErrorDetail       string                 `json:"errorDetail,omitempty"`
	PauseReason       string                 `json:"pauseReason,omitempty"` // "user" | "network" | "rate_limit" | "chapter_failed" | "partial_blocked" | "source_changed" | "disk"
	CanResume         bool                   `json:"canResume,omitempty"`
	CanExportPartial  bool                   `json:"canExportPartial,omitempty"`
}

func (s *DesktopService) StartDownload(params DownloadParams) (startErr error) {
	defer func() {
		if startErr != nil {
			startErr = classifyMediaError(startErr)
		}
	}()
	directory, err := s.ValidateDownloadDirectory(params.OutputDir)
	if err != nil {
		return &outputFailure{err}
	}
	params.OutputDir = directory
	if len(params.CoverPreview) > base64.StdEncoding.EncodedLen(2<<20)+128 {
		params.CoverPreview = ""
	}
	if params.TaskID == "" {
		params.TaskID = newDownloadID()
	}
	if !taskIDPattern.MatchString(params.TaskID) || params.SpeedLimit < 0 || params.SpeedLimit > 1<<30 {
		return errors.New("无效的下载任务标识或限速")
	}
	ext, err := s.registry.Find(params.URL)
	if err != nil {
		return err
	}
	if err := validateDownload(params, ext.SiteID()); err != nil {
		return err
	}
	params.Title = strings.TrimSpace(params.Title)
	if r := []rune(params.Title); len(r) > 300 {
		params.Title = string(r[:300])
	}
	params.SelectedImage = slices.Clone(params.SelectedImage)
	if params.Mode == "images" && len(params.PreviewURLs) == len(params.SelectedImage) {
		ordered := slices.Clone(params.SelectedImage)
		slices.Sort(ordered)
		params.ImageKeys = make(map[int]string, len(ordered))
		for i, index := range ordered {
			params.ImageKeys[index] = imageSourceKey(params.PreviewURLs[i])
		}
	}
	params.MediaSelections = slices.Clone(params.MediaSelections)
	if params.BookArchive != nil {
		opt := *params.BookArchive
		opt.ChapterIDs = slices.Clone(opt.ChapterIDs)
		params.BookArchive = &opt
	}
	if params.ArticleArchive != nil {
		archive := *params.ArticleArchive
		params.ArticleArchive = &archive
	}
	if params.LofterArchive != nil {
		archive := *params.LofterArchive
		archive.WorkIDs = slices.Clone(archive.WorkIDs)
		params.LofterArchive = &archive
	}
	previews := make(map[string]string)
	for _, key := range params.PreviewURLs[:min(len(params.PreviewURLs), 32)] {
		if value, ok := s.previewCache.Load(previewKey{ext.SiteID(), mediacore.PreviewURL(ext.SiteID(), key)}); ok {
			previews[key] = value.(string)
		}
	}
	params.previews = previews
	if params.BookArchive != nil {
		if m, _, _ := s.cachedBookSnapshot(params.URL); m != nil {
			params.snapshot = &extractSnapshot{siteID: ext.SiteID(), canonicalURL: m.SourceURL, media: m}
		}
	} else {
		params.snapshot = s.lookupExtractSnapshot(ext.SiteID(), params.URL, params.AccountID)
	}
	if params.MediaID == "" && params.snapshot != nil {
		params.MediaID = params.snapshot.media.ID
	}
	return s.enqueueDownload(params, ext)
}

func (s *DesktopService) sendDownloadEvent(info ProgressInfo) {
	if s.win != nil {
		ProgressEvent.Emit(s.win, info)
	}
}

func (s *DesktopService) emitDownload(taskID, itemID string, info ProgressInfo) {
	info.TaskID, info.ItemID = taskID, itemID
	s.updateTaskProgress(info)
}

func (s *DesktopService) doDownload(ctx context.Context, params DownloadParams) error {
	ext, err := s.registry.Find(params.URL)
	if err != nil {
		return fmt.Errorf("找不到解析器: %w", err)
	}

	var media *extractor.MediaInfo
	var usedSnapshot *extractSnapshot
	if params.Mode != "images" {
		snap := params.snapshot
		if snap != nil && s.now().Before(snap.expiresAt) {
			snapImagesOnly := len(snap.media.Images) > 0 && len(snap.media.VideoStreams) == 0 && len(snap.media.AudioStreams) == 0
			if !snapImagesOnly {
				if tv, ta, selErr := downloader.SelectTracks(snap.media, params.VideoID, params.VideoCodec, params.VideoKey, params.AudioID, params.AudioKey); selErr == nil {
					now := s.now()
					expiring := (tv != nil && isSignedURLExpiringSoon(tv.URL, now)) ||
						(ta != nil && isSignedURLExpiringSoon(ta.URL, now))
					if !expiring {
						media = snap.media
						usedSnapshot = snap
					}
				}
			}
		}
	}

	if media == nil {
		media, err = ext.Extract(ctx, params.URL, extractor.ExtractOptions{
			AccountID: params.AccountID, RequireAuth: params.AccountID != "",
		})
		if err != nil {
			return fmt.Errorf("解析失败: %w", err)
		}
	}

	if params.MediaID != "" && media.ID != params.MediaID {
		return extractor.ErrResourceExpired
	}
	if params.AccountID != "" && media.UsedAccountID != params.AccountID {
		return extractor.ErrCredentialExpired
	}
	imagesOnly := len(media.Images) > 0 && len(media.VideoStreams) == 0 && len(media.AudioStreams) == 0
	if (params.Mode == "images") != imagesOnly {
		return errors.New("资源类型已变化，请重新解析")
	}
	createdAt := time.Now()
	published := params.completed
	complete := func(itemID, kind, path string, resourceID int, animated bool, at time.Time) bool {
		return s.completeDownload(context.WithoutCancel(ctx), params, media, itemID, kind, path, resourceID, animated, at)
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
	workDir, cleanup, err := downloader.ResourceWorkspace(ctx, "media")
	if err != nil {
		return &outputFailure{fmt.Errorf("创建临时工作目录失败: %w", err)}
	}
	defer cleanup()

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
			return extractor.ErrResourceExpired
		}
		for _, index := range params.SelectedImage {
			if !slices.ContainsFunc(imagesToDownload, func(item extractor.ImageItem) bool { return item.Index == index }) {
				imagesToDownload = append(imagesToDownload, extractor.ImageItem{Index: index})
			}
		}

		var warnings atomic.Int32
		result, err := mediacore.RunItemsParallel(ctx, len(imagesToDownload), 2, func(i int) error {
			img := imagesToDownload[i]
			itemID := strconv.Itoa(img.Index)
			if published[itemID] {
				return nil
			}
			if img.URL == "" || params.ImageKeys[img.Index] != "" && params.ImageKeys[img.Index] != imageSourceKey(img.URL) {
				s.emitItemError(params.TaskID, itemID, extractor.ErrResourceExpired)
				return extractor.ErrResourceExpired
			}
			itemDir := filepath.Join(workDir, itemID)
			if err := os.Mkdir(itemDir, 0700); err != nil && !errors.Is(err, os.ErrExist) {
				return err
			}
			if err := safeLocalPath(itemDir); err != nil {
				return err
			}
			opts := downloader.DownloadOptions{
				OutputDir: itemDir,
				OnProgress: func(downloaded, total int64) {
					s.emitDownload(params.TaskID, itemID, ProgressInfo{
						Stage: "images", Downloaded: downloaded, Total: total,
						Message: fmt.Sprintf("下载进度: %d/%d", i+1, len(imagesToDownload)),
					})
				},
			}
			fetchImage := d.DownloadImage
			if media.LofterWork != nil {
				fetchImage = mediacore.LofterImageDownloader(s.credService.GetAnonymousClient(lofter.SiteID))
			}
			path, err := fetchImage(ctx, media.ID, img, opts)
			if err == nil {
				s.emitDownload(params.TaskID, itemID, ProgressInfo{Stage: "publishing"})
				path, err = publishUnique(ctx, path, filepath.Join(outputDir, filepath.Base(path)))
			}
			if err != nil {
				if ctx.Err() == nil {
					s.emitItemError(params.TaskID, itemID, err)
				}
				return err
			}
			if complete(itemID, "image", path, img.Index, false, createdAt.Add(-time.Duration(i))) {
				warnings.Add(1)
			}
			return nil
		})
		result.HistoryWarnings = int(warnings.Load())
		if params.result != nil {
			*params.result = result
		}
		return err
	}

	if published["media"] {
		if params.result != nil {
			*params.result = mediacore.BatchResult{Succeeded: 1}
		}
		return nil
	}
	var files downloader.TrackFiles
	var targetVideo *extractor.VideoStream
	var targetAudio *extractor.AudioStream
	title := downloader.SanitizeFilename(media.Title)
	if title == "media_download" {
		title = downloader.SanitizeFilename(media.ID)
	}

	for attempt := 0; attempt < 2; attempt++ {
		targetVideo, targetAudio, err = downloader.SelectTracks(media, params.VideoID, params.VideoCodec, params.VideoKey, params.AudioID, params.AudioKey)
		if err != nil {
			return err
		}

		aggregate := trackProgress{}
		completeMode := targetVideo != nil && targetAudio != nil
		if completeMode {
			aggregate.total[0] = targetVideo.Size
			aggregate.total[1] = targetAudio.Size
		}
		progress := func(track int, stage string, downloaded, total int64) {
			overallDownloaded, overallTotal := downloaded, total
			if completeMode {
				overallDownloaded, overallTotal = aggregate.update(track, downloaded, total)
			}
			s.emitDownload(params.TaskID, "media", ProgressInfo{Stage: stage, Downloaded: downloaded, Total: total, OverallDownloaded: overallDownloaded, OverallTotal: overallTotal})
		}

		var trackErr error
		files, trackErr = d.DownloadTracks(ctx, workDir, targetVideo, targetAudio, func(stage string, n, total int64) {
			track := 0
			if stage == "audio" {
				track = 1
			}
			progress(track, stage, n, total)
		})

		if trackErr == nil {
			break
		}

		// 若本次复用了短 TTL 内存快照且远端拒绝/区间异常，则失效快照并单次回退重新解析；
		// 重新解析后若仍失败（如持续 403 访问受限），直接返回真实错误，绝不把所有 403 视作 URL 过期。
		if attempt == 0 && ctx.Err() == nil && (usedSnapshot != nil || params.MediaID != "") && shouldRetryWithFreshExtract(trackErr) {
			if usedSnapshot != nil {
				s.invalidateUsedSnapshot(usedSnapshot)
			}
			fresh, freshErr := ext.Extract(ctx, params.URL, extractor.ExtractOptions{
				AccountID: params.AccountID, RequireAuth: params.AccountID != "",
			})
			if freshErr != nil {
				return fmt.Errorf("解析失败: %w", freshErr)
			}
			freshImagesOnly := len(fresh.Images) > 0 && len(fresh.VideoStreams) == 0 && len(fresh.AudioStreams) == 0
			if (params.Mode == "images") != freshImagesOnly {
				return errors.New("资源类型已变化，请重新解析")
			}
			if fresh.ID != media.ID || fresh.UsedAccountID != media.UsedAccountID {
				return extractor.ErrResourceExpired
			}
			media = fresh
			usedSnapshot = nil
			title = downloader.SanitizeFilename(media.Title)
			if title == "media_download" {
				title = downloader.SanitizeFilename(media.ID)
			}
			continue
		}

		return trackErr
	}

	kind, resourceID := "video", params.VideoID
	if files.Video == "" {
		kind, resourceID = "audio", params.AudioID
	}
	s.emitDownload(params.TaskID, "media", ProgressInfo{Stage: "processing"})
	staged, format, err := files.Prepare(ctx, workDir, params.AudioFormat, func(stage string) {
		s.emitDownload(params.TaskID, "media", ProgressInfo{Stage: stage})
	})
	if err != nil {
		return &outputFailure{err}
	}
	s.emitDownload(params.TaskID, "media", ProgressInfo{Stage: "publishing"})
	finalOut, err := publishUnique(ctx, staged, filepath.Join(outputDir, title+"."+format))
	if err != nil {
		return &outputFailure{err}
	}
	warning := complete("media", kind, finalOut, resourceID, false, createdAt)
	if params.result != nil {
		*params.result = mediacore.BatchResult{Succeeded: 1}
		if warning {
			params.result.HistoryWarnings = 1
		}
	}
	return nil
}

// 图片身份在入队时从解析结果生成，避免图片重排后用另一张替代。
func imageSourceKey(raw string) string {
	if raw == "" {
		return ""
	}
	u, err := url.Parse(raw)
	if err == nil && lofter.CDNHost(u.Hostname()) {
		query := u.Query()
		for _, key := range []string{"signature", "token", "expires", "auth_key"} {
			query.Del(key)
		}
		u.RawQuery, u.Fragment = query.Encode(), ""
		raw = u.String()
	}
	hash := sha256.Sum256([]byte(raw))
	return hex.EncodeToString(hash[:])
}

type outputFailure struct{ error }

func (e *outputFailure) Unwrap() error { return e.error }

// completeDownload 持久化单个输出并通知下载图库。
func (s *DesktopService) completeDownload(ctx context.Context, params DownloadParams, media *extractor.MediaInfo, itemID, kind, path string, resourceID int, animated bool, createdAt time.Time) bool {
	var fileSize int64
	if info, err := os.Stat(path); err == nil {
		fileSize = info.Size()
	}
	record := DownloadRecord{
		ID: params.TaskID + "-" + itemID, TaskID: params.TaskID, SiteID: media.SiteID, Kind: kind,
		Title: media.Title, Animated: animated, SourceURL: mediacore.CleanSource(params.URL), FinalPath: path, CreatedAt: createdAt,
		CompletedAt: time.Now(), Status: "done", ResourceID: resourceID, Codec: params.VideoCodec,
		FileSize: fileSize,
	}
	if info, err := os.Stat(path); err == nil {
		record.FileIdentity = fileIdentity(info)
	}
	if len(params.relatedFiles) != 0 {
		record.BundleResources = make(map[string]string, len(params.relatedFiles))
		for _, rel := range params.relatedFiles {
			file := filepath.Join(filepath.Dir(path), filepath.FromSlash(rel))
			if info, err := os.Lstat(file); err == nil {
				record.BundleResources[rel] = fileIdentity(info)
			} else {
				record.BundleResources[rel] = ""
			}
		}
	}
	record.Format = strings.TrimPrefix(strings.ToLower(filepath.Ext(path)), ".")
	receipt := ""
	if params.workDir != "" && validTaskReceipt(params, record) {
		name := receiptName(record.ID)
		if raw, err := json.Marshal(record); err == nil && publishHistoryFile(params.workDir, name, raw) == nil {
			receipt = filepath.Join(params.workDir, name)
		}
	}
	if kind == "audio" || kind == "video" || animated {
		if probe, err := downloader.ProbeMedia(ctx, path); err == nil {
			record.DurationSeconds = probe.Seconds()
			if kind == "audio" && len(probe.Streams) == 1 {
				record.Codec = probe.Streams[0].Codec
			}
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
	if cover == "" && params.cover != nil {
		cover = params.cover()
	}
	if cover == "" && kind != "document" {
		cover = params.previews[media.CoverURL]
	}
	if cover == "" && kind == "video" && media.CoverURL != "" {
		if cached, ok := s.previewCache.Load(previewKey{media.SiteID, mediacore.PreviewURL(media.SiteID, media.CoverURL)}); ok {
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
		} else if receipt != "" {
			_ = os.Remove(receipt)
		}
	}
	s.recordTaskCompletion(params.TaskID, record.ID, record.Title, kind)
	s.emitDownload(params.TaskID, itemID, ProgressInfo{Stage: "done", FinalPath: path, Record: &record, Message: message})
	return message != ""
}

func receiptName(id string) string {
	sum := sha256.Sum256([]byte(id))
	return ".receipt-" + hex.EncodeToString(sum[:]) + ".json"
}
