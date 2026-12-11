package app

import (
	"bytes"
	"cmp"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo"
	"media-fetcher/core/downloader"
	"media-fetcher/core/ebook"
)

const viewerScheme = "mfetchmedia"
const viewerTTL = 30 * time.Minute
const maxViewerHEICEdge = 4096

var renderHEIC = downloader.RenderHEICToJPEG

type LocalView struct {
	Token string   `json:"token"`
	Kind  string   `json:"kind"`
	URLs  []string `json:"urls"`
	Index int      `json:"index"`
	Book  bool     `json:"book"`
}

type localAsset struct {
	recordID  string
	filePath  string
	identity  string
	mimeType  string
	data      []byte
	bookImage string
}

type localViewSession struct {
	record     DownloadRecord
	assets     []localAsset
	files      map[*os.File]struct{}
	ctx        context.Context
	cancel     context.CancelFunc
	expiry     time.Time
	book       *ebook.Book
	bookFile   *os.File
	bookImages map[string]int
}

var localMediaTypes = map[string]string{
	".mp4": "video/mp4", ".m4v": "video/mp4", ".webm": "video/webm", ".mkv": "video/x-matroska",
	".m4a": "audio/mp4", ".aac": "audio/aac", ".mp3": "audio/mpeg", ".opus": "audio/ogg",
	".ogg": "audio/ogg", ".flac": "audio/flac", ".wav": "audio/wav", ".ac3": "audio/ac3", ".eac3": "audio/eac3",
	".jpg": "image/jpeg", ".jpeg": "image/jpeg", ".png": "image/png", ".webp": "image/webp",
	".gif": "image/gif", ".avif": "image/avif", ".bmp": "image/bmp",
	".heic": "image/heic", ".heif": "image/heif",
}

func RegisterLocalViewerProtocol(s *AppService) error {
	if runtime.GOOS != "windows" && runtime.GOOS != "android" {
		return nil
	}
	return mygo.Protocol.HandleFunc(viewerScheme, s.serveLocalResource)
}

func viewerURL(token string, index int) string {
	origin := "http://" + viewerScheme + ".localhost"
	if runtime.GOOS == "android" {
		origin = "https://" + viewerScheme + ".localhost"
	}
	return origin + "/" + token + "/" + strconv.Itoa(index)
}

func (s *AppService) OpenLocalView(id string) (LocalView, error) {
	if runtime.GOOS != "windows" && runtime.GOOS != "android" {
		return LocalView{}, errors.New("应用内查看目前支持 Windows 和 Android")
	}
	s.fileMu.Lock()
	defer s.fileMu.Unlock()
	records, err := s.DownloadHistory()
	if err != nil {
		return LocalView{}, err
	}
	index := slices.IndexFunc(records, func(r DownloadRecord) bool { return r.ID == id })
	if index < 0 || records[index].Status != "done" {
		return LocalView{}, errors.New("找不到已完成的下载记录")
	}
	record := records[index]
	main := localAsset{recordID: id, filePath: record.FinalPath, identity: record.FileIdentity, mimeType: mediaType(record)}
	file, err := s.openLocalAsset(main)
	if err != nil {
		return LocalView{}, err
	}
	file.Close()
	if main.mimeType == "" && (record.Kind != "document" || !supportedDocument(record.FinalPath)) {
		return LocalView{}, errors.New("此文件格式暂不支持应用内查看")
	}

	view := LocalView{Kind: record.Kind, URLs: []string{}, Book: record.Kind == "document" && strings.EqualFold(filepath.Ext(record.FinalPath), ".epub")}
	if record.Kind == "image" && strings.HasPrefix(main.mimeType, "video/") {
		view.Kind = "video" // 平台将部分动图保存为无声 MP4。
	}
	assets := []localAsset{main}
	if view.Kind == "image" {
		assets, view.Index = s.imageGroup(record, records, main)
	}
	var nonce [24]byte
	if _, err := rand.Read(nonce[:]); err != nil {
		return LocalView{}, err
	}
	view.Token = hex.EncodeToString(nonce[:])
	if record.Kind != "document" {
		for i := range assets {
			view.URLs = append(view.URLs, viewerURL(view.Token, i))
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	s.viewerMu.Lock()
	defer s.viewerMu.Unlock()
	now := s.now()
	for key, existing := range s.viewerSessions {
		if !now.Before(existing.expiry) {
			s.closeLocalSessionLocked(key, existing)
		}
	}
	if len(s.viewerSessions) >= 4 {
		cancel()
		return LocalView{}, errors.New("请关闭已有查看页面后重试")
	}
	if s.viewerSessions == nil {
		s.viewerSessions = make(map[string]*localViewSession)
	}
	s.viewerSessions[view.Token] = &localViewSession{record: record, assets: assets, ctx: ctx, cancel: cancel, expiry: now.Add(viewerTTL)}
	return view, nil
}

func mediaType(record DownloadRecord) string {
	typ := localMediaTypes[strings.ToLower(filepath.Ext(record.FinalPath))]
	if record.Kind == "audio" && typ == "video/webm" {
		return "audio/webm"
	}
	if strings.HasPrefix(typ, record.Kind+"/") || record.Kind == "image" && record.Animated && typ == "video/mp4" {
		return typ
	}
	return ""
}

func (s *AppService) imageGroup(record DownloadRecord, records []DownloadRecord, main localAsset) ([]localAsset, int) {
	if len(record.BundleResources) != 0 {
		// 归档已有显式归属，生成时使用零填充的图片序号。
		assets := []localAsset{main}
		names := make([]string, 0, len(record.BundleResources))
		for name := range record.BundleResources {
			names = append(names, name)
		}
		slices.Sort(names)
		for _, name := range names {
			if asset, ok := bundleImage(record, name); ok {
				assets = append(assets, asset)
			}
		}
		return assets, 0
	}
	if record.TaskID == "" || record.SourceURL == "" {
		return []localAsset{main}, 0
	}
	var group []DownloadRecord
	for _, r := range records {
		if r.TaskID == record.TaskID && r.SourceURL == record.SourceURL && r.SiteID == record.SiteID &&
			r.Status == "done" && r.Kind == "image" && strings.HasPrefix(mediaType(r), "image/") {
			group = append(group, r)
		}
	}
	slices.SortStableFunc(group, func(a, b DownloadRecord) int {
		if order := cmp.Compare(a.ResourceID, b.ResourceID); order != 0 {
			return order
		}
		return a.CreatedAt.Compare(b.CreatedAt)
	})
	assets := make([]localAsset, 0, len(group))
	index := 0
	for _, r := range group {
		if r.ID == record.ID {
			index = len(assets)
		}
		assets = append(assets, localAsset{recordID: r.ID, filePath: r.FinalPath, identity: r.FileIdentity, mimeType: mediaType(r)})
	}
	return assets, index
}

func bundleImage(record DownloadRecord, rel string) (localAsset, bool) {
	identity := record.BundleResources[rel]
	typ := localMediaTypes[strings.ToLower(filepath.Ext(rel))]
	if identity == "" || !strings.HasPrefix(typ, "image/") || !fs.ValidPath(rel) || strings.Contains(rel, "\\") || !filepath.IsLocal(filepath.FromSlash(rel)) {
		return localAsset{}, false
	}
	return localAsset{recordID: record.ID, filePath: filepath.Join(filepath.Dir(record.FinalPath), filepath.FromSlash(rel)), identity: identity, mimeType: typ}, true
}

func (s *AppService) openLocalAsset(asset localAsset) (*os.File, error) {
	if !filepath.IsAbs(asset.filePath) || s.isProtectedDownloadPath(asset.filePath) {
		return nil, errors.New("本地文件路径不可用")
	}
	before, err := os.Lstat(asset.filePath)
	if os.IsNotExist(err) {
		return nil, errors.New("本地文件已移动或删除")
	}
	if err != nil || !before.Mode().IsRegular() || safeLocalPath(asset.filePath) != nil {
		return nil, errors.New("本地文件不可用")
	}
	if asset.identity == "" || asset.identity != fileIdentity(before) {
		return nil, errors.New("文件身份无法确认，可能已被替换或修改")
	}
	f, err := os.Open(asset.filePath)
	if err != nil {
		return nil, errors.New("无法读取本地文件")
	}
	opened, err := f.Stat()
	if err != nil || !os.SameFile(before, opened) || fileIdentity(opened) != asset.identity {
		f.Close()
		return nil, errors.New("读取时文件已变化")
	}
	return f, nil
}

func (s *AppService) localSessionLocked(token string) *localViewSession {
	session := s.viewerSessions[token]
	if session == nil {
		return nil
	}
	now := s.now()
	if !now.Before(session.expiry) {
		s.closeLocalSessionLocked(token, session)
		return nil
	}
	session.expiry = now.Add(viewerTTL)
	return session
}

// RenewLocalView 维持已打开页面的查看权限，不恢复已过期或撤销的会话。
func (s *AppService) RenewLocalView(token string) bool {
	s.viewerMu.Lock()
	defer s.viewerMu.Unlock()
	return s.localSessionLocked(token) != nil
}

func (s *AppService) CloseLocalView(token string) {
	s.viewerMu.Lock()
	defer s.viewerMu.Unlock()
	if session := s.viewerSessions[token]; session != nil {
		s.closeLocalSessionLocked(token, session)
	}
}

func (s *AppService) closeLocalSessionLocked(token string, session *localViewSession) {
	session.cancel()
	for file := range session.files {
		file.Close()
	}
	delete(s.viewerSessions, token)
}

func (s *AppService) openSessionAsset(session *localViewSession, asset localAsset) (*os.File, error) {
	s.viewerMu.Lock()
	defer s.viewerMu.Unlock()
	if session.ctx.Err() != nil {
		return nil, errors.New("查看权限已失效")
	}
	file, err := s.openLocalAsset(asset)
	if err != nil {
		return nil, err
	}
	if session.files == nil {
		session.files = make(map[*os.File]struct{})
	}
	session.files[file] = struct{}{}
	return file, nil
}

func (s *AppService) closeSessionAsset(session *localViewSession, file *os.File) {
	file.Close()
	s.viewerMu.Lock()
	delete(session.files, file)
	s.viewerMu.Unlock()
}

func (s *AppService) revokeLocalViews(recordID string) {
	s.viewerMu.Lock()
	defer s.viewerMu.Unlock()
	for token, session := range s.viewerSessions {
		if recordID == "" || session.record.ID == recordID ||
			slices.ContainsFunc(session.assets, func(asset localAsset) bool { return asset.recordID == recordID }) {
			s.closeLocalSessionLocked(token, session)
		}
	}
}

func (s *AppService) serveLocalResource(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; sandbox")
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	if r.URL.Host != "localhost" || r.URL.RawPath != "" || r.URL.RawQuery != "" {
		http.NotFound(w, r)
		return
	}
	token, rawIndex, ok := strings.Cut(strings.TrimPrefix(r.URL.Path, "/"), "/")
	index, err := strconv.Atoi(rawIndex)
	if !ok || len(token) != 48 || err != nil || index < 0 || rawIndex != strconv.Itoa(index) {
		http.NotFound(w, r)
		return
	}
	s.viewerMu.Lock()
	session := s.localSessionLocked(token)
	if session == nil || index >= len(session.assets) || session.assets[index].mimeType == "" {
		s.viewerMu.Unlock()
		http.NotFound(w, r)
		return
	}
	asset := session.assets[index]
	s.viewerMu.Unlock()
	var reader io.ReadSeeker
	if asset.bookImage != "" {
		select {
		case bookReadSlots <- struct{}{}:
			defer func() { <-bookReadSlots }()
		case <-r.Context().Done():
			return
		case <-session.ctx.Done():
			w.WriteHeader(http.StatusGone)
			return
		}
		if !validBookFile(session) {
			w.WriteHeader(http.StatusGone)
			return
		}
		raw, mime, err := session.book.Image(asset.bookImage)
		if err != nil {
			http.NotFound(w, r)
			return
		}
		asset.mimeType = mime
		reader = bytes.NewReader(raw)
	} else if asset.data != nil {
		reader = bytes.NewReader(asset.data)
	} else if asset.mimeType == "image/heic" || asset.mimeType == "image/heif" {
		// Windows WebView2 默认无法直接渲染 HEIC/HEIF，按需在内存中通过随包 FFmpeg 转码为 JPEG 展示，不改动磁盘原文件。
		f, err := s.openSessionAsset(session, asset)
		if err != nil {
			http.Error(w, err.Error(), http.StatusGone)
			return
		}
		s.closeSessionAsset(session, f)
		decoded, err := renderHEIC(r.Context(), asset.filePath, maxViewerHEICEdge)
		if err != nil {
			http.Error(w, "HEIC 图像解码失败，请使用外部程序打开", http.StatusInternalServerError)
			return
		}
		// 解码完成后再次核验文件身份，防止查看期间原文件被替换。
		checkF, err := s.openSessionAsset(session, asset)
		if err != nil {
			http.Error(w, err.Error(), http.StatusGone)
			return
		}
		s.closeSessionAsset(session, checkF)
		asset.mimeType = "image/jpeg"
		s.viewerMu.Lock()
		if cur := s.viewerSessions[token]; cur == session && index < len(cur.assets) {
			cur.assets[index].data = decoded
			cur.assets[index].mimeType = "image/jpeg"
		}
		s.viewerMu.Unlock()
		reader = bytes.NewReader(decoded)
	} else {
		f, err := s.openSessionAsset(session, asset)
		if err != nil {
			http.Error(w, err.Error(), http.StatusGone)
			return
		}
		defer s.closeSessionAsset(session, f)
		stopRequest := context.AfterFunc(r.Context(), func() { f.Close() })
		defer stopRequest()
		reader = f
	}
	if session.ctx.Err() != nil || r.Context().Err() != nil {
		w.WriteHeader(http.StatusGone)
		return
	}
	w.Header().Set("Content-Type", asset.mimeType)
	http.ServeContent(w, r, "", time.Time{}, reader)
}

func (s *AppService) OpenLocalDocumentLink(raw string) error {
	if !validReaderLink(raw) {
		return errors.New("此链接不可打开")
	}
	return mygo.Shell.OpenExternal(raw)
}

func (s *AppService) OpenLocalImageFile(token string, index int) error {
	if !s.GetPlatformCapabilities().ExternalFiles {
		return errors.New("Android 私有图片可在应用内查看")
	}
	s.fileMu.Lock()
	defer s.fileMu.Unlock()
	s.viewerMu.Lock()
	session := s.localSessionLocked(token)
	if session == nil || session.record.Kind != "image" || index < 0 || index >= len(session.assets) {
		s.viewerMu.Unlock()
		return errors.New("图片查看权限已失效")
	}
	asset := session.assets[index]
	s.viewerMu.Unlock()
	file, err := s.openLocalAsset(asset)
	if err != nil {
		return err
	}
	file.Close()
	return mygo.Shell.OpenPath(asset.filePath)
}
