package xunlei

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"path"
	"strconv"
	"strings"
	"sync"
	"time"

	"media-fetcher/core/auth"
	"media-fetcher/core/extractor"
	"media-fetcher/pkg/fsutil"
)

const (
	defaultPanBase         = "https://api-pan.xunlei.com"
	defaultAuthBase        = auth.XunleiAuthBase
	defaultWebUA           = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36"
	defaultPageSize        = 100
	maxPagesPerDir         = 100
	maxExpandDepth         = 16
	maxExpandFiles         = 5000
	defaultTempTransferDir = "MFetch 临时转存"
	rootDirID              = "/"
)

// flexInt64 兼容迅雷接口在文件大小与配额字段中返回 JSON 字符串或数字的情况。
type flexInt64 int64

func (f *flexInt64) UnmarshalJSON(data []byte) error {
	s := strings.TrimSpace(string(data))
	if s == "" || s == "null" || s == `""` {
		*f = 0
		return nil
	}
	if len(s) >= 2 && s[0] == '"' && s[len(s)-1] == '"' {
		var str string
		if err := json.Unmarshal(data, &str); err != nil {
			return err
		}
		str = strings.TrimSpace(str)
		if str == "" {
			*f = 0
			return nil
		}
		v, err := strconv.ParseInt(str, 10, 64)
		if err != nil {
			return err
		}
		*f = flexInt64(v)
		return nil
	}
	v, err := strconv.ParseInt(s, 10, 64)
	if err != nil {
		return err
	}
	*f = flexInt64(v)
	return nil
}

type shareSession struct {
	shareID       string
	passcode      string
	passCodeToken string
	title         string
	source        string
	fetchedAt     time.Time
	// pageTokens[dirID][pageIndex(1-based)] = 请求该页所需的 page_token（第 1 页为 ""）
	pageTokens map[string]map[int]string
}

type transferredEntry struct {
	restoredFileID string
	tempDirID      string
}

type tempDirState string

const (
	tempDirActive   tempDirState = "active"
	tempDirCleaning tempDirState = "cleaning"
	tempDirFailed   tempDirState = "failed"
)

type tempDirOwnership struct {
	accountID string
	taskID    string
	shareID   string
	fileID    string
	state     tempDirState
}

// Extractor 实现纯 Go 原生迅雷云盘公开分享浏览、递归目录展开、隔离临时转存、下载计划生成与清理。
type Extractor struct {
	credService  *auth.CredentialService
	panBase      string
	authBase     string
	allowAnyHost bool // 仅用于本地可控 HTTP 单元测试

	mu                sync.Mutex
	shareSessions     map[string]*shareSession    // key: accountID + "\x00" + shareID + "\x00" + passcode
	transferred       map[string]transferredEntry // key: 严格区分账号、任务、清理模式、分享与文件 ID
	createdTempDirs   map[string]tempDirOwnership // 仅记录本实例新建的临时子目录归属及清理状态
	cleanupRetryDelay time.Duration
	cleanupTimeout    time.Duration
}

func New(credService *auth.CredentialService) *Extractor {
	return &Extractor{
		credService:       credService,
		panBase:           defaultPanBase,
		authBase:          defaultAuthBase,
		shareSessions:     make(map[string]*shareSession),
		transferred:       make(map[string]transferredEntry),
		createdTempDirs:   make(map[string]tempDirOwnership),
		cleanupRetryDelay: 350 * time.Millisecond,
		cleanupTimeout:    12 * time.Second,
	}
}

// SetTestEndpoints 仅供单元测试重定向到本地可控 HTTP 服务。
func (e *Extractor) SetTestEndpoints(panBase, authBase string) {
	e.panBase = strings.TrimRight(panBase, "/")
	e.authBase = strings.TrimRight(authBase, "/")
	e.allowAnyHost = true
	e.cleanupRetryDelay = 10 * time.Millisecond
	e.cleanupTimeout = 3 * time.Second
}

func (*Extractor) SiteID() string { return SiteID }

func (*Extractor) Match(rawURL string) bool {
	_, ok := ParseShareURL(rawURL)
	return ok
}

type xunleiFileDTO struct {
	ID            string    `json:"id"`
	ParentID      string    `json:"parent_id"`
	Kind          string    `json:"kind"`
	Name          string    `json:"name"`
	Size          flexInt64 `json:"size"`
	MimeType      string    `json:"mime_type"`
	FileExtension string    `json:"file_extension"`
	ModifiedTime  string    `json:"modified_time"`
	Hash          string    `json:"hash"`
}

type xunleiShareResp struct {
	ShareStatus   string          `json:"share_status"`
	Title         string          `json:"title"`
	PassCodeToken string          `json:"pass_code_token"`
	Files         []xunleiFileDTO `json:"files"`
	NextPageToken string          `json:"next_page_token"`
}

type xunleiAPIError struct {
	APIPath          string
	HTTPStatus       int
	ErrorCode        int    `json:"error_code"`
	Err              string `json:"error"`
	ErrorDescription string `json:"error_description"`
}

func (e *xunleiAPIError) Error() string {
	msg := strings.TrimSpace(e.ErrorDescription)
	if msg == "" {
		msg = strings.TrimSpace(e.Err)
	}
	if msg == "" {
		msg = fmt.Sprintf("HTTP %d", e.HTTPStatus)
	}
	if e.APIPath != "" {
		return fmt.Sprintf("xunlei api [%s]: %s (code=%d, err=%s)", e.APIPath, msg, e.ErrorCode, e.Err)
	}
	return fmt.Sprintf("xunlei api: %s (code=%d)", msg, e.ErrorCode)
}

func (e *Extractor) resolveAccountClient(accountID string) (string, *http.Client, error) {
	if e.credService == nil {
		return "", nil, auth.ErrNoActiveAccount
	}
	accID := strings.TrimSpace(accountID)
	if accID == "" {
		acc, err := e.credService.GetActiveAccount(SiteID)
		if err != nil {
			return "", nil, auth.ErrNoActiveAccount
		}
		accID = acc.AccountID
	}
	client, err := e.credService.GetClient(SiteID, accID)
	if err != nil {
		return "", nil, auth.ErrNoActiveAccount
	}
	return accID, client, nil
}

func (e *Extractor) doPanJSON(
	ctx context.Context,
	client *http.Client,
	method, apiPath string,
	query url.Values,
	bodyObj any,
	out any,
) error {
	bundle, err := auth.ReadXunleiTokens(client)
	if err != nil {
		return err
	}
	// 访问令牌临近过期前主动续期一次
	if bundle.AccessToken == "" || (bundle.ExpiresAt > 0 && time.Now().Unix() >= bundle.ExpiresAt-60) {
		refreshed, rErr := auth.RefreshXunleiToken(ctx, client, e.authBase, bundle)
		if rErr != nil {
			return fmt.Errorf("%w: %v", auth.ErrNoActiveAccount, rErr)
		}
		bundle = refreshed
	}
	// 缺少或临近过期 captcha_token 时主动初始化一次
	action := strings.ToLower(method) + ":" + apiPath
	if bundle.CaptchaToken == "" || (bundle.CaptchaExpiresAt > 0 && time.Now().Unix() >= bundle.CaptchaExpiresAt-30) {
		if _, cErr := auth.RefreshXunleiCaptcha(ctx, client, e.authBase, action, bundle); cErr != nil {
			if errors.Is(cErr, auth.ErrXunleiCaptchaChallenge) {
				return cErr
			}
		}
	}

	var rawBody []byte
	if bodyObj != nil {
		rawBody, err = json.Marshal(bodyObj)
		if err != nil {
			return err
		}
	}

	reqURL := e.panBase + apiPath
	if len(query) > 0 {
		reqURL += "?" + query.Encode()
	}

	didRefreshToken := false
	didRefreshCaptcha := false
	for attempt := 0; attempt < 3; attempt++ {
		var bodyReader io.Reader
		if len(rawBody) > 0 {
			bodyReader = bytes.NewReader(rawBody)
		}
		req, err := http.NewRequestWithContext(ctx, method, reqURL, bodyReader)
		if err != nil {
			return err
		}
		req.Header.Set("User-Agent", defaultWebUA)
		req.Header.Set("Accept", "application/json")
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Origin", auth.XunleiPanOrigin)
		req.Header.Set("Referer", auth.XunleiPanOrigin+"/")
		req.Header.Set("Authorization", "Bearer "+bundle.AccessToken)
		req.Header.Set("X-Device-Id", bundle.DeviceID)
		req.Header.Set("X-Client-Id", bundle.ClientID)
		req.Header.Set("X-Client-Version", bundle.ClientVersion)
		if bundle.CaptchaToken != "" {
			req.Header.Set("X-Captcha-Token", bundle.CaptchaToken)
		}

		resp, err := client.Do(req)
		if err != nil {
			return fmt.Errorf("xunlei: 请求接口 %s 失败: %w", apiPath, err)
		}
		data, readErr := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
		_ = resp.Body.Close()
		if readErr != nil {
			return readErr
		}

		if resp.StatusCode >= 200 && resp.StatusCode < 300 {
			if out == nil || len(bytes.TrimSpace(data)) == 0 {
				return nil
			}
			if err := json.Unmarshal(data, out); err != nil {
				return fmt.Errorf("xunlei: 解析响应 %s 失败: %w", apiPath, err)
			}
			return nil
		}

		apiErr := &xunleiAPIError{APIPath: apiPath, HTTPStatus: resp.StatusCode}
		_ = json.Unmarshal(data, apiErr)
		errKey := strings.ToLower(strings.TrimSpace(apiErr.Err))

		// 受限单次刷新 access_token
		if (resp.StatusCode == http.StatusUnauthorized || errKey == "unauthenticated" || errKey == "token_expired") && !didRefreshToken && bundle.RefreshToken != "" {
			didRefreshToken = true
			if refreshed, rErr := auth.RefreshXunleiToken(ctx, client, e.authBase, bundle); rErr == nil {
				bundle = refreshed
				continue
			}
			return fmt.Errorf("%w: 迅雷登录已过期，请重新扫码登录", auth.ErrNoActiveAccount)
		}

		// 受限单次刷新 captcha_token
		if (errKey == "captcha_invalid" || apiErr.ErrorCode == 9) && !didRefreshCaptcha {
			didRefreshCaptcha = true
			if _, cErr := auth.RefreshXunleiCaptcha(ctx, client, e.authBase, action, bundle); cErr == nil {
				continue
			} else if errors.Is(cErr, auth.ErrXunleiCaptchaChallenge) {
				return cErr
			}
		}

		if resp.StatusCode == http.StatusUnauthorized || errKey == "unauthenticated" {
			return fmt.Errorf("%w: 迅雷登录已失效，请重新扫码登录", auth.ErrNoActiveAccount)
		}
		return apiErr
	}
	return errors.New("xunlei: 请求重试次数已达上限")
}

func sessionCacheKey(accountID, shareID, passcode string) string {
	return accountID + "\x00" + shareID + "\x00" + passcode
}

func (e *Extractor) getSession(accountID, shareID, passcode string) *shareSession {
	e.mu.Lock()
	defer e.mu.Unlock()
	s := e.shareSessions[sessionCacheKey(accountID, shareID, passcode)]
	if s == nil || time.Since(s.fetchedAt) > 20*time.Minute {
		return nil
	}
	return s
}

func (e *Extractor) putSession(accountID string, s *shareSession) {
	if s == nil {
		return
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if s.pageTokens == nil {
		s.pageTokens = make(map[string]map[int]string)
	}
	e.shareSessions[sessionCacheKey(accountID, s.shareID, s.passcode)] = s
}

func (e *Extractor) setPageToken(accountID, shareID, passcode, dirID string, page int, token string) {
	if page <= 1 || token == "" {
		return
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	s := e.shareSessions[sessionCacheKey(accountID, shareID, passcode)]
	if s == nil {
		return
	}
	if s.pageTokens == nil {
		s.pageTokens = make(map[string]map[int]string)
	}
	if s.pageTokens[dirID] == nil {
		s.pageTokens[dirID] = make(map[int]string)
	}
	s.pageTokens[dirID][page] = token
}

func (e *Extractor) getPageToken(accountID, shareID, passcode, dirID string, page int) string {
	if page <= 1 {
		return ""
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	s := e.shareSessions[sessionCacheKey(accountID, shareID, passcode)]
	if s == nil || s.pageTokens == nil || s.pageTokens[dirID] == nil {
		return ""
	}
	return s.pageTokens[dirID][page]
}

func mapShareStatusError(status string) error {
	switch strings.ToUpper(strings.TrimSpace(status)) {
	case "", "OK":
		return nil
	case "PASS_CODE_EMPTY", "PASS_CODE_NEED":
		return extractor.ErrPasscodeRequired
	case "PASS_CODE_ERROR":
		return extractor.ErrPasscodeInvalid
	case "EXPIRED":
		return errors.New("xunlei: 该分享链接已过期")
	case "DELETED", "NOT_FOUND", "SHARE_NOT_FOUND":
		return errors.New("xunlei: 该分享链接不存在或已被取消")
	case "VIOLATION", "BANNED", "AUDIT_FAILED":
		return errors.New("xunlei: 该分享因违规已无法访问")
	default:
		return fmt.Errorf("xunlei: 分享当前不可访问 (%s)", status)
	}
}

func dtoToFileItem(dto xunleiFileDTO, parentDirID string) extractor.FileItem {
	kind := extractor.FileKindFile
	if strings.EqualFold(strings.TrimSpace(dto.Kind), "drive#folder") {
		kind = extractor.FileKindDirectory
	}
	name := strings.TrimSpace(dto.Name)
	ext := strings.TrimPrefix(strings.ToLower(strings.TrimSpace(dto.FileExtension)), ".")
	if ext == "" && kind == extractor.FileKindFile {
		ext = strings.TrimPrefix(strings.ToLower(path.Ext(name)), ".")
	}
	var modAt int64
	if strings.TrimSpace(dto.ModifiedTime) != "" {
		if t, err := time.Parse(time.RFC3339, strings.TrimSpace(dto.ModifiedTime)); err == nil {
			modAt = t.Unix()
		}
	}
	size := int64(dto.Size)
	if kind == extractor.FileKindDirectory {
		size = 0
	}
	// 根目录分享条目中 dto.ParentID 可能是分享者个人网盘内的私有上级目录 ID，
	// 若直接传给 /drive/v1/share/detail 会触发 403 permission_denied (code=7)，
	// 因此统一使用当前分享目录树中的 parentDirID。
	return extractor.FileItem{
		ID:           strings.TrimSpace(dto.ID),
		ParentID:     parentDirID,
		Name:         name,
		Kind:         kind,
		Size:         size,
		MIMEType:     strings.TrimSpace(dto.MimeType),
		Extension:    ext,
		ModifiedAt:   modAt,
		Hash:         strings.TrimSpace(dto.Hash),
		Downloadable: kind == extractor.FileKindFile,
		AccessState:  extractor.FileAccessReady,
	}
}

func (e *Extractor) fetchShareRoot(ctx context.Context, client *http.Client, accountID string, parsed ParsedShare, passcode, pageToken string) (*xunleiShareResp, *shareSession, error) {
	q := url.Values{
		"share_id":       {parsed.ShareID},
		"pass_code":      {passcode},
		"limit":          {strconv.Itoa(defaultPageSize)},
		"thumbnail_size": {"SIZE_LARGE"},
	}
	if pageToken != "" {
		q.Set("page_token", pageToken)
	}
	var resp xunleiShareResp
	if err := e.doPanJSON(ctx, client, http.MethodGet, "/drive/v1/share", q, nil, &resp); err != nil {
		return nil, nil, err
	}
	if statusErr := mapShareStatusError(resp.ShareStatus); statusErr != nil {
		return &resp, nil, statusErr
	}

	title := strings.TrimSpace(resp.Title)
	if title == "" {
		if len(resp.Files) == 1 && strings.TrimSpace(resp.Files[0].Name) != "" {
			title = strings.TrimSpace(resp.Files[0].Name)
		} else {
			title = "迅雷云盘分享 " + parsed.ShareID
		}
	}

	sess := e.getSession(accountID, parsed.ShareID, passcode)
	if sess == nil {
		sess = &shareSession{
			shareID:    parsed.ShareID,
			passcode:   passcode,
			source:     parsed.CanonicalURL,
			pageTokens: make(map[string]map[int]string),
		}
	}
	if strings.TrimSpace(resp.PassCodeToken) != "" {
		sess.passCodeToken = strings.TrimSpace(resp.PassCodeToken)
	}
	sess.title = title
	sess.fetchedAt = time.Now()
	e.putSession(accountID, sess)
	return &resp, sess, nil
}

// Extract 解析迅雷云盘公开分享首屏信息。
// 注意：迅雷 /drive/v1/share 强制要求登录态，无活动账号时返回 NeedsLogin=true 引导扫码登录。
func (e *Extractor) Extract(ctx context.Context, rawURL string, opts extractor.ExtractOptions) (*extractor.MediaInfo, error) {
	parsed, ok := ParseShareURL(rawURL)
	if !ok {
		return nil, errors.New("xunlei: 无效的迅雷云盘分享链接")
	}
	passcode := strings.TrimSpace(opts.Passcode)
	if passcode == "" {
		passcode = parsed.Passcode
	}

	accountID, client, err := e.resolveAccountClient(opts.AccountID)
	if err != nil {
		if opts.RequireAuth {
			return nil, fmt.Errorf("%w：需要登录迅雷云盘账号", extractor.ErrCredentialExpired)
		}
		work := &extractor.FileShareWork{
			SiteID:      SiteID,
			ShareID:     parsed.ShareID,
			Title:       "迅雷云盘分享",
			RootID:      rootDirID,
			SourceURL:   parsed.CanonicalURL,
			NeedsLogin:  true,
			AccessState: extractor.FileAccessLoginRequired,
		}
		return &extractor.MediaInfo{
			SiteID:      SiteID,
			ID:          parsed.ShareID,
			Title:       work.Title,
			SourceURL:   parsed.CanonicalURL,
			Type:        extractor.MediaTypeFile,
			IsAnonymous: true,
			FileShare:   work,
		}, nil
	}

	resp, sess, err := e.fetchShareRoot(ctx, client, accountID, parsed, passcode, "")
	if err != nil {
		if errors.Is(err, auth.ErrNoActiveAccount) {
			if opts.RequireAuth {
				return nil, fmt.Errorf("%w：迅雷云盘登录已失效，请重新扫码登录", extractor.ErrCredentialExpired)
			}
			work := &extractor.FileShareWork{
				SiteID:      SiteID,
				ShareID:     parsed.ShareID,
				Title:       "迅雷云盘分享",
				RootID:      rootDirID,
				SourceURL:   parsed.CanonicalURL,
				NeedsLogin:  true,
				AccessState: extractor.FileAccessLoginRequired,
			}
			return &extractor.MediaInfo{
				SiteID:      SiteID,
				ID:          parsed.ShareID,
				Title:       work.Title,
				SourceURL:   parsed.CanonicalURL,
				Type:        extractor.MediaTypeFile,
				IsAnonymous: true,
				FileShare:   work,
			}, nil
		}
		if errors.Is(err, extractor.ErrPasscodeRequired) || errors.Is(err, extractor.ErrPasscodeInvalid) {
			state := extractor.FileAccessPasscodeRequired
			passErr := ""
			if errors.Is(err, extractor.ErrPasscodeInvalid) {
				state = extractor.FileAccessPasscodeInvalid
				passErr = "提取码错误，请重新输入"
			}
			work := &extractor.FileShareWork{
				SiteID:        SiteID,
				ShareID:       parsed.ShareID,
				Title:         "迅雷云盘加密分享",
				RootID:        rootDirID,
				SourceURL:     parsed.CanonicalURL,
				NeedsPasscode: true,
				PasscodeError: passErr,
				AccessState:   state,
			}
			return &extractor.MediaInfo{
				SiteID:        SiteID,
				ID:            parsed.ShareID,
				Title:         work.Title,
				SourceURL:     parsed.CanonicalURL,
				Type:          extractor.MediaTypeFile,
				IsAnonymous:   false,
				UsedAccountID: accountID,
				FileShare:     work,
			}, nil
		}
		return nil, err
	}

	items := make([]extractor.FileItem, 0, len(resp.Files))
	for _, f := range resp.Files {
		items = append(items, dtoToFileItem(f, rootDirID))
	}
	hasMore := strings.TrimSpace(resp.NextPageToken) != ""
	nextPage := 0
	if hasMore {
		nextPage = 2
		e.setPageToken(accountID, parsed.ShareID, passcode, rootDirID, 2, strings.TrimSpace(resp.NextPageToken))
	}

	work := &extractor.FileShareWork{
		SiteID:      SiteID,
		ShareID:     parsed.ShareID,
		Title:       sess.title,
		RootID:      rootDirID,
		SourceURL:   parsed.CanonicalURL,
		AccessState: extractor.FileAccessReady,
		Items:       items,
		Total:       len(items),
		HasMore:     hasMore,
		NextPage:    nextPage,
	}
	return &extractor.MediaInfo{
		SiteID:        SiteID,
		ID:            parsed.ShareID,
		Title:         work.Title,
		SourceURL:     parsed.CanonicalURL,
		Type:          extractor.MediaTypeFile,
		IsAnonymous:   false,
		UsedAccountID: accountID,
		FileShare:     work,
	}, nil
}

// ListShareDirectory 按目录 ID 与 1-based 页码列出迅雷分享目录内容。
func (e *Extractor) ListShareDirectory(ctx context.Context, rawURL, passcode, accountID, parentID string, page int) (*extractor.FileDirectoryPage, error) {
	parsed, ok := ParseShareURL(rawURL)
	if !ok {
		return nil, errors.New("xunlei: 无效的迅雷云盘分享链接")
	}
	passcode = strings.TrimSpace(passcode)
	if passcode == "" {
		passcode = parsed.Passcode
	}
	if page <= 0 {
		page = 1
	}
	if page > maxPagesPerDir {
		return nil, fmt.Errorf("xunlei: 目录分页超过安全上限 (%d)", maxPagesPerDir)
	}
	accID, client, err := e.resolveAccountClient(accountID)
	if err != nil {
		return nil, err
	}

	dirID := strings.TrimSpace(parentID)
	if dirID == "" || dirID == "/" || dirID == "0" {
		dirID = rootDirID
	}

	// 根目录使用 /drive/v1/share
	if dirID == rootDirID {
		tok := e.getPageToken(accID, parsed.ShareID, passcode, rootDirID, page)
		if page > 1 && tok == "" {
			// 按页顺序补齐 cursor
			curTok := ""
			for p := 1; p < page; p++ {
				r, _, err := e.fetchShareRoot(ctx, client, accID, parsed, passcode, curTok)
				if err != nil {
					return nil, err
				}
				curTok = strings.TrimSpace(r.NextPageToken)
				if curTok == "" {
					return &extractor.FileDirectoryPage{ParentID: rootDirID, Items: nil, Page: page, HasMore: false}, nil
				}
				e.setPageToken(accID, parsed.ShareID, passcode, rootDirID, p+1, curTok)
			}
			tok = curTok
		}
		resp, _, err := e.fetchShareRoot(ctx, client, accID, parsed, passcode, tok)
		if err != nil {
			return nil, err
		}
		items := make([]extractor.FileItem, 0, len(resp.Files))
		for _, f := range resp.Files {
			items = append(items, dtoToFileItem(f, rootDirID))
		}
		nextTok := strings.TrimSpace(resp.NextPageToken)
		if nextTok != "" {
			e.setPageToken(accID, parsed.ShareID, passcode, rootDirID, page+1, nextTok)
		}
		return &extractor.FileDirectoryPage{
			ParentID: rootDirID,
			Items:    items,
			Total:    len(items),
			Page:     page,
			HasMore:  nextTok != "",
		}, nil
	}

	// 子目录需要先确保拿到有效的 pass_code_token
	sess := e.getSession(accID, parsed.ShareID, passcode)
	if sess == nil {
		var err error
		_, sess, err = e.fetchShareRoot(ctx, client, accID, parsed, passcode, "")
		if err != nil {
			return nil, err
		}
	}

	fetchSubPage := func(pageToken string) (*xunleiShareResp, error) {
		q := url.Values{
			"share_id":        {parsed.ShareID},
			"parent_id":       {dirID},
			"pass_code_token": {sess.passCodeToken},
			"limit":           {strconv.Itoa(defaultPageSize)},
			"thumbnail_size":  {"SIZE_LARGE"},
		}
		if pageToken != "" {
			q.Set("page_token", pageToken)
		}
		var r xunleiShareResp
		if err := e.doPanJSON(ctx, client, http.MethodGet, "/drive/v1/share/detail", q, nil, &r); err != nil {
			return nil, err
		}
		return &r, nil
	}

	tok := e.getPageToken(accID, parsed.ShareID, passcode, dirID, page)
	if page > 1 && tok == "" {
		curTok := ""
		for p := 1; p < page; p++ {
			r, err := fetchSubPage(curTok)
			if err != nil {
				return nil, err
			}
			curTok = strings.TrimSpace(r.NextPageToken)
			if curTok == "" {
				return &extractor.FileDirectoryPage{ParentID: dirID, Items: nil, Page: page, HasMore: false}, nil
			}
			e.setPageToken(accID, parsed.ShareID, passcode, dirID, p+1, curTok)
		}
		tok = curTok
	}

	resp, err := fetchSubPage(tok)
	if err != nil {
		return nil, err
	}
	items := make([]extractor.FileItem, 0, len(resp.Files))
	for _, f := range resp.Files {
		items = append(items, dtoToFileItem(f, dirID))
	}
	nextTok := strings.TrimSpace(resp.NextPageToken)
	if nextTok != "" {
		e.setPageToken(accID, parsed.ShareID, passcode, dirID, page+1, nextTok)
	}
	return &extractor.FileDirectoryPage{
		ParentID: dirID,
		Items:    items,
		Total:    len(items),
		Page:     page,
		HasMore:  nextTok != "",
	}, nil
}

// ExpandFileSelections 将选中的文件与文件夹递归展开为去重、路径安全的待下载文件清单。
func (e *Extractor) ExpandFileSelections(ctx context.Context, rawURL, passcode, accountID string, selections []extractor.FileSelection) ([]extractor.FileItem, error) {
	if len(selections) == 0 {
		return nil, errors.New("xunlei: 请至少选择一个文件或文件夹")
	}
	parsed, ok := ParseShareURL(rawURL)
	if !ok {
		return nil, errors.New("xunlei: 无效的迅雷云盘分享链接")
	}
	passcode = strings.TrimSpace(passcode)
	if passcode == "" {
		passcode = parsed.Passcode
	}

	// 预先拉取并缓存每个涉及父目录的真实节点映射，防止前端伪造 ID 或路径
	dirCache := make(map[string]map[string]extractor.FileItem)
	loadDir := func(dirID string) (map[string]extractor.FileItem, error) {
		if m, exists := dirCache[dirID]; exists {
			return m, nil
		}
		m := make(map[string]extractor.FileItem)
		for p := 1; p <= maxPagesPerDir; p++ {
			dp, err := e.ListShareDirectory(ctx, parsed.CanonicalURL, passcode, accountID, dirID, p)
			if err != nil {
				return nil, err
			}
			for _, it := range dp.Items {
				m[it.ID] = it
			}
			if !dp.HasMore {
				break
			}
		}
		dirCache[dirID] = m
		return m, nil
	}

	var out []extractor.FileItem
	seenFiles := make(map[string]struct{})
	visitedDirs := make(map[string]struct{})

	var walkDir func(dirID, relPrefix string, depth int) error
	walkDir = func(dirID, relPrefix string, depth int) error {
		if depth > maxExpandDepth {
			return fmt.Errorf("xunlei: 目录嵌套层级超过安全上限 (%d)", maxExpandDepth)
		}
		if _, done := visitedDirs[dirID]; done {
			return nil
		}
		visitedDirs[dirID] = struct{}{}

		for p := 1; p <= maxPagesPerDir; p++ {
			dp, err := e.ListShareDirectory(ctx, parsed.CanonicalURL, passcode, accountID, dirID, p)
			if err != nil {
				return err
			}
			for _, it := range dp.Items {
				seg := sanitizeSafeSegment(it.Name, it.ID)
				rel := seg
				if relPrefix != "" {
					rel = relPrefix + "/" + seg
				}
				if it.Kind == extractor.FileKindDirectory {
					if err := walkDir(it.ID, rel, depth+1); err != nil {
						return err
					}
					continue
				}
				if _, dup := seenFiles[it.ID]; dup {
					continue
				}
				if len(out) >= maxExpandFiles {
					return fmt.Errorf("xunlei: 展开文件数量超过单次上限 (%d)", maxExpandFiles)
				}
				seenFiles[it.ID] = struct{}{}
				it.RelativePath = rel
				it.Downloadable = true
				out = append(out, it)
			}
			if !dp.HasMore {
				break
			}
		}
		return nil
	}

	for _, sel := range selections {
		parentID := strings.TrimSpace(sel.ParentID)
		if parentID == "" || parentID == "/" || parentID == "0" {
			parentID = rootDirID
		}
		nodes, err := loadDir(parentID)
		if err != nil {
			return nil, err
		}
		realNode, found := nodes[strings.TrimSpace(sel.ID)]
		if !found {
			return nil, fmt.Errorf("xunlei: 所选条目 %s 不在当前分享目录中", sel.ID)
		}
		seg := sanitizeSafeSegment(realNode.Name, realNode.ID)
		if realNode.Kind == extractor.FileKindDirectory {
			if err := walkDir(realNode.ID, seg, 1); err != nil {
				return nil, err
			}
			continue
		}
		if _, dup := seenFiles[realNode.ID]; dup {
			continue
		}
		if len(out) >= maxExpandFiles {
			return nil, fmt.Errorf("xunlei: 展开文件数量超过单次上限 (%d)", maxExpandFiles)
		}
		seenFiles[realNode.ID] = struct{}{}
		realNode.RelativePath = seg
		realNode.Downloadable = true
		out = append(out, realNode)
	}

	return out, nil
}

func sanitizeSafeSegment(name, fallbackID string) string {
	return fsutil.SanitizeSegment(name, "file_"+strings.TrimSpace(fallbackID))
}

func (e *Extractor) fetchQuota(ctx context.Context, client *http.Client) (used, limit int64, err error) {
	var about struct {
		Quota struct {
			Usage flexInt64 `json:"usage"`
			Limit flexInt64 `json:"limit"`
		} `json:"quota"`
	}
	if err := e.doPanJSON(ctx, client, http.MethodGet, "/drive/v1/about", nil, nil, &about); err != nil {
		return 0, 0, err
	}
	return int64(about.Quota.Usage), int64(about.Quota.Limit), nil
}

func (e *Extractor) createTempFolder(ctx context.Context, client *http.Client, dirName string) (string, error) {
	var resp struct {
		File struct {
			ID string `json:"id"`
		} `json:"file"`
		ID string `json:"id"`
	}
	err := e.doPanJSON(ctx, client, http.MethodPost, "/drive/v1/files", nil, map[string]any{
		"kind":      "drive#folder",
		"name":      dirName,
		"parent_id": "",
		"space":     "",
	}, &resp)
	if err != nil {
		return "", fmt.Errorf("xunlei: 创建临时转存目录失败: %w", err)
	}
	id := strings.TrimSpace(resp.File.ID)
	if id == "" {
		id = strings.TrimSpace(resp.ID)
	}
	if id == "" {
		return "", errors.New("xunlei: 创建临时转存目录未返回目录 ID")
	}
	return id, nil
}

func (e *Extractor) restoreFileToTempDir(ctx context.Context, client *http.Client, shareID, passCodeToken, tempDirID, fileID string) (string, error) {
	var resp struct {
		FileID string `json:"file_id"`
		Params struct {
			TraceFileIDs string `json:"trace_file_ids"`
		} `json:"params"`
	}
	err := e.doPanJSON(ctx, client, http.MethodPost, "/drive/v1/share/restore", nil, map[string]any{
		"share_id":          shareID,
		"pass_code_token":   passCodeToken,
		"parent_id":         tempDirID,
		"ancestor_ids":      []string{},
		"file_ids":          []string{fileID},
		"specify_parent_id": true,
	}, &resp)
	if err != nil {
		msg := strings.ToLower(err.Error())
		if strings.Contains(msg, "space") || strings.Contains(msg, "quota") || strings.Contains(msg, "capacity") || strings.Contains(msg, "空间不足") {
			return "", fmt.Errorf("%w: %v", extractor.ErrCloudCapacityExceeded, err)
		}
		return "", fmt.Errorf("xunlei: 转存文件到临时目录失败: %w", err)
	}

	if strings.TrimSpace(resp.Params.TraceFileIDs) != "" {
		var mapping map[string]string
		if json.Unmarshal([]byte(resp.Params.TraceFileIDs), &mapping) == nil {
			if id := strings.TrimSpace(mapping[fileID]); id != "" {
				return id, nil
			}
			for _, v := range mapping {
				if id := strings.TrimSpace(v); id != "" {
					return id, nil
				}
			}
		}
	}
	if id := strings.TrimSpace(resp.FileID); id != "" {
		return id, nil
	}

	// 回退：列举本任务专属临时目录内刚转存出的唯一文件
	var listResp struct {
		Files []xunleiFileDTO `json:"files"`
	}
	q := url.Values{
		"parent_id": {tempDirID},
		"limit":     {"20"},
		"space":     {""},
	}
	if listErr := e.doPanJSON(ctx, client, http.MethodGet, "/drive/v1/files", q, nil, &listResp); listErr == nil {
		for _, f := range listResp.Files {
			if !strings.EqualFold(f.Kind, "drive#folder") && strings.TrimSpace(f.ID) != "" {
				return strings.TrimSpace(f.ID), nil
			}
		}
	}
	return "", errors.New("xunlei: 转存后未能定位个人网盘中的目标文件 ID")
}

func (e *Extractor) fetchRestoredDownloadURL(ctx context.Context, client *http.Client, restoredFileID string) (dlURL string, size int64, err error) {
	q := url.Values{
		"_magic":         {"2021"},
		"usage":          {"PLAY"},
		"thumbnail_size": {"SIZE_LARGE"},
	}
	var resp struct {
		Size           flexInt64 `json:"size"`
		WebContentLink string    `json:"web_content_link"`
		Links          map[string]struct {
			URL string `json:"url"`
		} `json:"links"`
	}
	apiPath := "/drive/v1/files/" + url.PathEscape(restoredFileID)
	if err := e.doPanJSON(ctx, client, http.MethodGet, apiPath, q, nil, &resp); err != nil {
		return "", 0, fmt.Errorf("xunlei: 获取文件下载链接失败: %w", err)
	}
	if octet, ok := resp.Links["application/octet-stream"]; ok && strings.TrimSpace(octet.URL) != "" {
		dlURL = strings.TrimSpace(octet.URL)
	}
	if dlURL == "" {
		dlURL = strings.TrimSpace(resp.WebContentLink)
	}
	if dlURL == "" {
		for _, l := range resp.Links {
			if strings.TrimSpace(l.URL) != "" {
				dlURL = strings.TrimSpace(l.URL)
				break
			}
		}
	}
	if dlURL == "" {
		return "", 0, errors.New("xunlei: 迅雷接口未返回可用下载直链")
	}
	parsed, pErr := url.Parse(dlURL)
	if pErr != nil || (parsed.Scheme != "https" && parsed.Scheme != "http") {
		return "", 0, errors.New("xunlei: 返回的下载链接格式无效")
	}
	return dlURL, int64(resp.Size), nil
}

func newRandomSuffix() string {
	var b [4]byte
	_, _ = rand.Read(b[:])
	return hex.EncodeToString(b[:])
}

// ResolveFileDownload 解析单个迅雷分享文件的运行时下载计划。
// 遵循显式确认转存策略：未确认前返回 TransferRequirement（含目标目录与个人网盘剩余空间）。
func (e *Extractor) ResolveFileDownload(ctx context.Context, rawURL, accountID string, file extractor.FileItem, opts extractor.FileDownloadOptions) (*extractor.FileDownloadPlan, *http.Client, error) {
	parsed, ok := ParseShareURL(rawURL)
	if !ok {
		return nil, nil, errors.New("xunlei: 无效的迅雷云盘分享链接")
	}
	passcode := strings.TrimSpace(opts.Passcode)
	if passcode == "" {
		passcode = parsed.Passcode
	}
	accID, client, err := e.resolveAccountClient(accountID)
	if err != nil {
		return nil, nil, err
	}

	// 本人分享的文件已在当前账号个人网盘内（迅雷拒绝 file_restore_own），
	// 优先尝试直接通过 /drive/v1/files/<id> 获取直链，无需创建临时目录或转存。
	if directURL, directSize, dErr := e.fetchRestoredDownloadURL(ctx, client, file.ID); dErr == nil && directURL != "" {
		if directSize <= 0 {
			directSize = file.Size
		}
		dlClient := e.credService.GetAnonymousClient(SiteID)
		if e.allowAnyHost {
			dlClient = &http.Client{Timeout: 60 * time.Second}
		}
		return &extractor.FileDownloadPlan{
			File: file,
			URL:  directURL,
			Headers: map[string]string{
				"User-Agent": defaultWebUA,
				"Referer":    auth.XunleiPanOrigin + "/",
			},
			Size:          directSize,
			SupportsRange: true,
		}, dlClient, nil
	}

	dirPrefix := strings.TrimSpace(opts.TransferDirName)
	if dirPrefix == "" {
		dirPrefix = defaultTempTransferDir
	}

	// 检查空间并在用户未确认前返回 TransferRequirement
	used, limit, quotaErr := e.fetchQuota(ctx, client)
	free := int64(-1)
	if quotaErr == nil && limit > 0 {
		free = limit - used
		if free < 0 {
			free = 0
		}
		if file.Size > 0 && free < file.Size {
			return nil, nil, fmt.Errorf("%w: 当前剩余 %d 字节，需要 %d 字节", extractor.ErrCloudCapacityExceeded, free, file.Size)
		}
	}

	if !opts.ConfirmTransfer {
		return nil, nil, &extractor.TransferRequirement{
			TargetDirName: dirPrefix,
			RequiredBytes: file.Size,
			FreeBytes:     free,
			TotalBytes:    limit,
		}
	}

	sess := e.getSession(accID, parsed.ShareID, passcode)
	if sess == nil {
		_, sess, err = e.fetchShareRoot(ctx, client, accID, parsed, passcode, "")
		if err != nil {
			return nil, nil, err
		}
	}

	transferKey := strings.Join([]string{
		accID,
		strings.TrimSpace(opts.TaskID),
		strconv.FormatBool(opts.CleanupTempTransfer),
		parsed.ShareID,
		file.ID,
	}, "\x00")

	e.mu.Lock()
	existing, hasExisting := e.transferred[transferKey]
	e.mu.Unlock()

	var (
		restoredID, tempDirID string
		createdNow            bool
	)
	if hasExisting && existing.restoredFileID != "" {
		restoredID = existing.restoredFileID
		tempDirID = existing.tempDirID
	} else {
		isolatedName := fmt.Sprintf("%s_%d_%s", dirPrefix, time.Now().UnixMilli(), newRandomSuffix())
		tempDirID, err = e.createTempFolder(ctx, client, isolatedName)
		if err != nil {
			return nil, nil, err
		}
		createdNow = true
		e.mu.Lock()
		e.createdTempDirs[tempDirID] = tempDirOwnership{
			accountID: accID,
			taskID:    strings.TrimSpace(opts.TaskID),
			shareID:   parsed.ShareID,
			fileID:    file.ID,
			state:     tempDirActive,
		}
		e.mu.Unlock()

		restoredID, err = e.restoreFileToTempDir(ctx, client, parsed.ShareID, sess.passCodeToken, tempDirID, file.ID)
		if err != nil {
			// 转存失败时立即清理空临时目录，不留孤儿目录；清理失败时保留原始错误与清理告警。
			if cleanErr := e.CleanupTransfer(context.WithoutCancel(ctx), accID, tempDirID); cleanErr != nil {
				return nil, nil, fmt.Errorf("%w（且清理临时转存目录 %s 失败: %v）", err, tempDirID, cleanErr)
			}
			return nil, nil, err
		}

		e.mu.Lock()
		e.transferred[transferKey] = transferredEntry{
			restoredFileID: restoredID,
			tempDirID:      tempDirID,
		}
		e.mu.Unlock()
	}

	dlURL, resolvedSize, err := e.fetchRestoredDownloadURL(ctx, client, restoredID)
	if err != nil {
		// 本次调用刚创建的隔离临时目录尚未通过 FileDownloadPlan 交付给外层任务清理机制，
		// 获取下载地址失败时必须在此处清理临时副本，避免云端残留孤儿目录。
		if createdNow && tempDirID != "" {
			if cleanErr := e.CleanupTransfer(context.WithoutCancel(ctx), accID, tempDirID); cleanErr != nil {
				e.mu.Lock()
				delete(e.transferred, transferKey)
				e.mu.Unlock()
				return nil, nil, fmt.Errorf("%w（且清理临时转存目录 %s 失败: %v）", err, tempDirID, cleanErr)
			}
		}
		return nil, nil, err
	}
	if resolvedSize <= 0 {
		resolvedSize = file.Size
	}

	// 下载客户端不携带用户 OAuth Bearer 凭据，且仅使用常规下载请求头，杜绝向 CDN 泄露令牌
	dlClient := e.credService.GetAnonymousClient(SiteID)
	if e.allowAnyHost {
		dlClient = &http.Client{Timeout: 60 * time.Second}
	}

	plan := &extractor.FileDownloadPlan{
		File: file,
		URL:  dlURL,
		Headers: map[string]string{
			"User-Agent": defaultWebUA,
			"Referer":    auth.XunleiPanOrigin + "/",
		},
		Size:               resolvedSize,
		SupportsRange:      true,
		TransferredFID:     restoredID,
		TempTransferDirFID: tempDirID,
	}
	return plan, dlClient, nil
}

// CleanupTransfer 严格仅删除本实例为当前账号新建的隔离临时目录，绝不误删用户自有文件。
func (e *Extractor) CleanupTransfer(ctx context.Context, accountID, tempDirFID string) error {
	tempDirFID = strings.TrimSpace(tempDirFID)
	if tempDirFID == "" {
		return nil
	}
	accID, client, err := e.resolveAccountClient(accountID)
	if err != nil {
		return err
	}

	e.mu.Lock()
	owner, ok := e.createdTempDirs[tempDirFID]
	if !ok || owner.accountID != accID {
		e.mu.Unlock()
		return errors.New("xunlei: 拒绝清理非本任务创建的网盘目录")
	}
	if owner.state == tempDirCleaning {
		e.mu.Unlock()
		return nil
	}
	owner.state = tempDirCleaning
	e.createdTempDirs[tempDirFID] = owner
	e.mu.Unlock()

	cleanCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), e.cleanupTimeout)
	defer cancel()

	var lastErr error
	for attempt := 0; attempt < 3; attempt++ {
		if attempt > 0 {
			select {
			case <-cleanCtx.Done():
				lastErr = cleanCtx.Err()
			case <-time.After(e.cleanupRetryDelay):
			}
		}
		err := e.doPanJSON(cleanCtx, client, http.MethodPost, "/drive/v1/files:batchDelete", nil, map[string]any{
			"ids":   []string{tempDirFID},
			"space": "",
		}, nil)
		if err == nil {
			e.mu.Lock()
			delete(e.createdTempDirs, tempDirFID)
			for k, tr := range e.transferred {
				if tr.tempDirID == tempDirFID {
					delete(e.transferred, k)
				}
			}
			e.mu.Unlock()
			return nil
		}
		lastErr = err
	}

	e.mu.Lock()
	if cur, exists := e.createdTempDirs[tempDirFID]; exists {
		cur.state = tempDirFailed
		e.createdTempDirs[tempDirFID] = cur
	}
	e.mu.Unlock()
	return fmt.Errorf("xunlei: 清理临时转存目录失败: %w", lastErr)
}
