package quark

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
	"net/http/cookiejar"
	"net/url"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"media-fetcher/core/auth"
	"media-fetcher/core/extractor"
	"media-fetcher/pkg/fsutil"
)

const (
	defaultAPIBase         = "https://drive-pc.quark.cn"
	defaultPanOrigin       = "https://pan.quark.cn"
	defaultProduct         = "ucpro"
	defaultShareUA         = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/130.0.0.0 Safari/537.36 QuarkPC/6.9.7.761 QuarkCloudDrivePC/6.9.7.761 quark-cloud-drive/2.5.40"
	defaultPersonalUA      = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) quark-cloud-drive/2.5.20 Chrome/100.0.4896.160 Electron/18.3.5.12-a038f7b798 Safari/537.36 Channel/pckk_other_ch"
	defaultPageSize        = 100
	maxPagesPerDir         = 100
	maxExpandDepth         = 16
	maxExpandFiles         = 5000
	defaultTransferDir     = "MFetch 转存"
	defaultTempTransferDir = "MFetch 临时转存"
)

type transferredEntry struct {
	savedFID   string
	tempDirFID string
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

type shareSession struct {
	shareID   string
	passcode  string
	title     string
	rootID    string
	stoken    string
	source    string
	fetchedAt time.Time
}

// Extractor 实现纯 Go 原生夸克网盘分享解析、目录浏览与文件下载计划生成。
type Extractor struct {
	credService  *auth.CredentialService
	apiBase      string
	panOrigin    string
	allowAnyHost bool // 仅用于本地可控 HTTP 单元测试

	mu                sync.Mutex
	invalidPasscodes  map[string]struct{}         // key: shareID + "\x00" + passcode
	shareSessions     map[string]*shareSession    // key: accountID + "\x00" + shareID + "\x00" + passcode
	transferredFIDs   map[string]transferredEntry // key: 严格区分账号、任务、临时/永久模式、分享与文件 ID
	createdTempDirs   map[string]tempDirOwnership // 仅记录本实例新建的临时子目录归属及清理状态，防止误删或跨账号删除
	taskDelay         time.Duration
	cleanupRetryDelay time.Duration
	cleanupTimeout    time.Duration
}

func New(credService *auth.CredentialService) *Extractor {
	return &Extractor{
		credService:       credService,
		apiBase:           defaultAPIBase,
		panOrigin:         defaultPanOrigin,
		invalidPasscodes:  make(map[string]struct{}),
		shareSessions:     make(map[string]*shareSession),
		transferredFIDs:   make(map[string]transferredEntry),
		createdTempDirs:   make(map[string]tempDirOwnership),
		taskDelay:         750 * time.Millisecond,
		cleanupRetryDelay: 350 * time.Millisecond,
		cleanupTimeout:    12 * time.Second,
	}
}

// SetTestEndpoints 仅供单元测试重定向到本地可控 HTTP 服务。
func (e *Extractor) SetTestEndpoints(apiBase, panOrigin string) {
	e.apiBase = strings.TrimRight(apiBase, "/")
	e.panOrigin = strings.TrimRight(panOrigin, "/")
	e.allowAnyHost = true
	e.taskDelay = 10 * time.Millisecond
	e.cleanupRetryDelay = 10 * time.Millisecond
	e.cleanupTimeout = 3 * time.Second
}

func (*Extractor) SiteID() string { return SiteID }
func (*Extractor) Match(raw string) bool {
	_, err := parseShareTarget(raw)
	return err == nil
}

func (e *Extractor) httpClient(accountID string) (*http.Client, bool, string, error) {
	if e.credService != nil {
		if accountID != "" {
			c, err := e.credService.GetClient(SiteID, accountID)
			if err != nil {
				return nil, false, "", fmt.Errorf("%w：夸克账号会话不可用，请重新扫码登录", extractor.ErrCredentialExpired)
			}
			return c, true, accountID, nil
		}
		if active, err := e.credService.GetActiveAccount(SiteID); err == nil && active != nil && active.Status == auth.StatusActive {
			if c, err := e.credService.GetClient(SiteID, active.AccountID); err == nil {
				return c, true, active.AccountID, nil
			}
		}
		return e.credService.GetAnonymousClient(SiteID), false, "", nil
	}
	jar, _ := cookiejar.New(nil)
	return &http.Client{Jar: jar, Timeout: 25 * time.Second}, false, "", nil
}

func (e *Extractor) guestClient() *http.Client {
	jar, _ := cookiejar.New(nil)
	var base http.RoundTripper = http.DefaultTransport
	if e.credService != nil {
		if anon := e.credService.GetAnonymousClient(SiteID); anon != nil && anon.Transport != nil {
			base = anon.Transport
		}
	}
	return &http.Client{Transport: base, Jar: jar, Timeout: 25 * time.Second}
}

func (e *Extractor) apiURL(endpoint string, params map[string]string) string {
	q := url.Values{}
	q.Set("pr", defaultProduct)
	q.Set("fr", "pc")
	for k, v := range params {
		q.Set(k, v)
	}
	return e.apiBase + "/1/clouddrive/" + strings.TrimLeft(endpoint, "/") + "?" + q.Encode()
}

type apiEnvelope struct {
	Status   int             `json:"status"`
	Code     int             `json:"code"`
	Message  string          `json:"message"`
	Data     json.RawMessage `json:"data"`
	Metadata struct {
		Total int `json:"_total"`
		Count int `json:"_count"`
		Page  int `json:"_page"`
		Size  int `json:"_size"`
	} `json:"metadata"`
}

func (e *Extractor) doJSON(ctx context.Context, client *http.Client, method, targetURL string, payload any, ua string) (*apiEnvelope, int, error) {
	var bodyReader io.Reader
	if payload != nil {
		raw, err := json.Marshal(payload)
		if err != nil {
			return nil, 0, err
		}
		bodyReader = bytes.NewReader(raw)
	}
	req, err := http.NewRequestWithContext(ctx, method, targetURL, bodyReader)
	if err != nil {
		return nil, 0, err
	}
	if ua == "" {
		ua = defaultShareUA
	}
	req.Header.Set("User-Agent", ua)
	req.Header.Set("Origin", e.panOrigin)
	req.Header.Set("Referer", e.panOrigin+"/")
	req.Header.Set("Accept", "application/json, text/plain, */*")
	if payload != nil {
		req.Header.Set("Content-Type", "application/json;charset=UTF-8")
	}

	resp, err := client.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return nil, 0, ctx.Err()
		}
		return nil, 0, fmt.Errorf("%w：连接夸克网盘服务失败", extractor.ErrNetworkFailed)
	}
	defer resp.Body.Close()

	const maxBody = 8 << 20
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxBody+1))
	if err != nil {
		return nil, resp.StatusCode, fmt.Errorf("%w：读取夸克网盘响应失败", extractor.ErrNetworkFailed)
	}
	if len(raw) > maxBody {
		return nil, resp.StatusCode, fmt.Errorf("%w：夸克网盘响应超出大小限制", extractor.ErrAPIDenied)
	}

	var env apiEnvelope
	if json.Unmarshal(raw, &env) != nil {
		if resp.StatusCode == http.StatusTooManyRequests {
			return nil, resp.StatusCode, fmt.Errorf("%w：夸克请求过于频繁，请稍后再试", extractor.ErrAPIDenied)
		}
		if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
			return nil, resp.StatusCode, fmt.Errorf("%w：夸克登录已失效或无权限访问", extractor.ErrCredentialExpired)
		}
		return nil, resp.StatusCode, fmt.Errorf("%w：夸克返回了非预期响应（HTTP %d）", extractor.ErrAPIDenied, resp.StatusCode)
	}
	return &env, resp.StatusCode, nil
}

func classifyAPIError(status int, env *apiEnvelope) error {
	if env == nil {
		return fmt.Errorf("%w：夸克请求失败（HTTP %d）", extractor.ErrAPIDenied, status)
	}
	switch env.Code {
	case 41008:
		return extractor.ErrPasscodeRequired
	case 41007:
		return extractor.ErrPasscodeInvalid
	case 41006, 41010, 41011:
		return fmt.Errorf("%w：夸克分享不存在、已取消或已过期", extractor.ErrResourceExpired)
	case 31001:
		return fmt.Errorf("%w：需要登录夸克网盘账号", extractor.ErrCredentialExpired)
	case 32003:
		return extractor.ErrCloudCapacityExceeded
	}
	if status == http.StatusNotFound {
		return fmt.Errorf("%w：夸克分享不存在或已失效", extractor.ErrResourceExpired)
	}
	if status == http.StatusUnauthorized {
		return fmt.Errorf("%w：夸克登录已失效，请重新登录", extractor.ErrCredentialExpired)
	}
	if status == http.StatusTooManyRequests {
		return fmt.Errorf("%w：夸克请求过于频繁，请稍后再试", extractor.ErrAPIDenied)
	}
	msg := strings.TrimSpace(env.Message)
	if strings.HasPrefix(strings.ToLower(msg), "capacity limit") {
		return extractor.ErrCloudCapacityExceeded
	}
	if msg != "" {
		return fmt.Errorf("%w：夸克接口返回错误（code=%d，%s）", extractor.ErrAPIDenied, env.Code, msg)
	}
	return fmt.Errorf("%w：夸克接口请求失败（HTTP %d，code=%d）", extractor.ErrAPIDenied, status, env.Code)
}

func (e *Extractor) isKnownInvalidPasscode(shareID, passcode string) bool {
	if passcode == "" {
		return false
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	_, exists := e.invalidPasscodes[shareID+"\x00"+passcode]
	return exists
}

func (e *Extractor) markInvalidPasscode(shareID, passcode string) {
	if passcode == "" {
		return
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if len(e.invalidPasscodes) > 256 {
		clear(e.invalidPasscodes)
	}
	e.invalidPasscodes[shareID+"\x00"+passcode] = struct{}{}
}

func (e *Extractor) shareSessionKey(accountID, shareID, passcode string) string {
	return accountID + "\x00" + shareID + "\x00" + passcode
}

func (e *Extractor) cachedShareSession(accountID, shareID, passcode string) *shareSession {
	e.mu.Lock()
	defer e.mu.Unlock()
	sess := e.shareSessions[e.shareSessionKey(accountID, shareID, passcode)]
	if sess == nil || time.Since(sess.fetchedAt) > 10*time.Minute {
		return nil
	}
	cp := *sess
	return &cp
}

func (e *Extractor) storeShareSession(accountID string, sess *shareSession) {
	if sess == nil {
		return
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if len(e.shareSessions) > 64 {
		clear(e.shareSessions)
	}
	cp := *sess
	e.shareSessions[e.shareSessionKey(accountID, sess.shareID, sess.passcode)] = &cp
}

func (e *Extractor) invalidateShareSession(accountID, shareID, passcode string) {
	e.mu.Lock()
	defer e.mu.Unlock()
	delete(e.shareSessions, e.shareSessionKey(accountID, shareID, passcode))
}

func (e *Extractor) openShare(ctx context.Context, client *http.Client, target shareTarget, overridePasscode string) (*shareSession, error) {
	passcode := strings.TrimSpace(overridePasscode)
	if passcode == "" {
		passcode = target.passcode
	}
	if e.isKnownInvalidPasscode(target.shareID, passcode) {
		return nil, extractor.ErrPasscodeInvalid
	}

	env, status, err := e.doJSON(ctx, client, http.MethodPost, e.apiURL("share/sharepage/token", nil), map[string]any{
		"pwd_id":                            target.shareID,
		"passcode":                          passcode,
		"support_visit_limit_private_share": true,
	}, defaultShareUA)
	if err != nil {
		return nil, err
	}
	if status < 200 || status >= 300 || env.Code != 0 {
		apiErr := classifyAPIError(status, env)
		if errors.Is(apiErr, extractor.ErrPasscodeInvalid) {
			e.markInvalidPasscode(target.shareID, passcode)
		}
		return nil, apiErr
	}

	var data struct {
		Title    string `json:"title"`
		Stoken   string `json:"stoken"`
		FirstFID string `json:"first_fid"`
	}
	if err := json.Unmarshal(env.Data, &data); err != nil || strings.TrimSpace(data.Stoken) == "" {
		return nil, fmt.Errorf("%w：夸克未返回有效的分享访问凭证", extractor.ErrAPIDenied)
	}
	title := strings.TrimSpace(data.Title)
	if title == "" {
		title = "夸克分享 " + target.shareID
	}
	rootID := "0"
	return &shareSession{
		shareID:   target.shareID,
		passcode:  passcode,
		title:     title,
		rootID:    rootID,
		stoken:    data.Stoken,
		source:    target.source,
		fetchedAt: time.Now(),
	}, nil
}

func (e *Extractor) listPage(ctx context.Context, client *http.Client, sess *shareSession, parentID string, page int) (*extractor.FileDirectoryPage, error) {
	if parentID == "" {
		parentID = "0"
	}
	if page < 1 {
		page = 1
	}
	if page > maxPagesPerDir {
		return nil, fmt.Errorf("%w：目录分页超过上限，请缩小下载范围", extractor.ErrUnsupportedMedia)
	}
	params := map[string]string{
		"pwd_id":                    sess.shareID,
		"stoken":                    sess.stoken,
		"pdir_fid":                  parentID,
		"ver":                       "2",
		"force":                     "0",
		"_page":                     strconv.Itoa(page),
		"_size":                     strconv.Itoa(defaultPageSize),
		"_fetch_total":              "1",
		"_fetch_banner":             "0",
		"_fetch_share":              "0",
		"fetch_relate_conversation": "0",
		"_sort":                     "file_type:asc,file_name:asc",
	}
	env, status, err := e.doJSON(ctx, client, http.MethodGet, e.apiURL("share/sharepage/detail", params), nil, defaultShareUA)
	if err != nil {
		return nil, err
	}
	if status < 200 || status >= 300 || env.Code != 0 {
		return nil, classifyAPIError(status, env)
	}

	var data struct {
		List []struct {
			FID           string `json:"fid"`
			FileName      string `json:"file_name"`
			Size          int64  `json:"size"`
			Dir           bool   `json:"dir"`
			FormatType    string `json:"format_type"`
			UpdatedAt     int64  `json:"updated_at"`
			ShareFIDToken string `json:"share_fid_token"`
		} `json:"list"`
	}
	if err := json.Unmarshal(env.Data, &data); err != nil {
		return nil, fmt.Errorf("%w：夸克目录响应格式无效", extractor.ErrAPIDenied)
	}

	seen := make(map[string]bool, len(data.List))
	items := make([]extractor.FileItem, 0, len(data.List))
	for _, raw := range data.List {
		fid := strings.TrimSpace(raw.FID)
		if fid == "" || seen[fid] {
			continue
		}
		seen[fid] = true
		kind := extractor.FileKindFile
		if raw.Dir {
			kind = extractor.FileKindDirectory
		}
		name := strings.TrimSpace(raw.FileName)
		if name == "" {
			name = fid
		}
		ext := ""
		if kind == extractor.FileKindFile {
			ext = strings.TrimPrefix(strings.ToLower(filepath.Ext(name)), ".")
		}
		items = append(items, extractor.FileItem{
			ID:           fid,
			ParentID:     parentID, // 始终保留当前逻辑父目录 ID（根目录条目上游 pdir_fid 为分享者私有目录 ID）
			Name:         name,
			Kind:         kind,
			Size:         raw.Size,
			MIMEType:     strings.TrimSpace(raw.FormatType),
			Extension:    ext,
			ModifiedAt:   raw.UpdatedAt,
			Downloadable: true,
			AccessState:  extractor.FileAccessReady,
			ShareToken:   strings.TrimSpace(raw.ShareFIDToken),
		})
	}
	total := env.Metadata.Total
	if total < len(items) {
		total = len(items)
	}
	hasMore := page*defaultPageSize < total && len(data.List) >= defaultPageSize
	return &extractor.FileDirectoryPage{
		ParentID: parentID,
		Items:    items,
		Total:    total,
		Page:     page,
		HasMore:  hasMore,
	}, nil
}

// Extract 解析夸克分享根信息与根目录首屏文件列表（缺提取码或提取码错误时返回可交互的 FileShareWork 状态）。
func (e *Extractor) Extract(ctx context.Context, raw string, opt extractor.ExtractOptions) (*extractor.MediaInfo, error) {
	target, err := parseShareTarget(raw)
	if err != nil {
		return nil, err
	}
	client, loggedIn, usedAcc, err := e.httpClient(opt.AccountID)
	if err != nil {
		return nil, err
	}
	if opt.RequireAuth && !loggedIn {
		return nil, fmt.Errorf("%w：需要登录夸克网盘账号", extractor.ErrCredentialExpired)
	}

	sess, err := e.openShare(ctx, client, target, opt.Passcode)
	if errors.Is(err, extractor.ErrPasscodeRequired) || errors.Is(err, extractor.ErrPasscodeInvalid) {
		state := extractor.FileAccessPasscodeRequired
		msg := ""
		if errors.Is(err, extractor.ErrPasscodeInvalid) {
			state = extractor.FileAccessPasscodeInvalid
			msg = "提取码错误，请重新输入"
		}
		return &extractor.MediaInfo{
			SiteID:        SiteID,
			ID:            target.shareID,
			Title:         "夸克网盘分享 " + target.shareID,
			SourceURL:     target.source,
			Type:          extractor.MediaTypeFile,
			IsAnonymous:   !loggedIn,
			UsedAccountID: usedAcc,
			FileShare: &extractor.FileShareWork{
				SiteID:        SiteID,
				ShareID:       target.shareID,
				Title:         "夸克网盘分享 " + target.shareID,
				RootID:        "0",
				SourceURL:     target.source,
				NeedsPasscode: true,
				PasscodeError: msg,
				NeedsLogin:    !loggedIn,
				AccessState:   state,
			},
		}, nil
	}
	if err != nil {
		return nil, err
	}
	e.storeShareSession(usedAcc, sess)

	page, err := e.listPage(ctx, client, sess, sess.rootID, 1)
	if err != nil {
		return nil, err
	}
	nextPage := 0
	if page.HasMore {
		nextPage = 2
	}
	return &extractor.MediaInfo{
		SiteID:        SiteID,
		ID:            sess.shareID,
		Title:         sess.title,
		SourceURL:     sess.source,
		Type:          extractor.MediaTypeFile,
		IsAnonymous:   !loggedIn,
		UsedAccountID: usedAcc,
		FileShare: &extractor.FileShareWork{
			SiteID:      SiteID,
			ShareID:     sess.shareID,
			Title:       sess.title,
			RootID:      sess.rootID,
			SourceURL:   sess.source,
			NeedsLogin:  !loggedIn,
			AccessState: extractor.FileAccessReady,
			Items:       page.Items,
			Total:       page.Total,
			HasMore:     page.HasMore,
			NextPage:    nextPage,
		},
	}, nil
}

// ListShareDirectory 按需加载指定子目录分页，避免首次解析递归扫描整个网盘分享。
func (e *Extractor) ListShareDirectory(ctx context.Context, rawURL, passcode, accountID, parentID string, page int) (*extractor.FileDirectoryPage, error) {
	target, err := parseShareTarget(rawURL)
	if err != nil {
		return nil, err
	}
	client, _, usedAcc, err := e.httpClient(accountID)
	if err != nil {
		return nil, err
	}
	effPasscode := strings.TrimSpace(passcode)
	if effPasscode == "" {
		effPasscode = target.passcode
	}
	sess := e.cachedShareSession(usedAcc, target.shareID, effPasscode)
	if sess == nil {
		sess, err = e.openShare(ctx, client, target, passcode)
		if err != nil {
			return nil, err
		}
		e.storeShareSession(usedAcc, sess)
	}
	return e.listPage(ctx, client, sess, parentID, page)
}

func (e *Extractor) listAllInDir(ctx context.Context, client *http.Client, sess *shareSession, parentID string) ([]extractor.FileItem, error) {
	var all []extractor.FileItem
	seen := make(map[string]bool)
	for p := 1; p <= maxPagesPerDir; p++ {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		res, err := e.listPage(ctx, client, sess, parentID, p)
		if err != nil {
			return nil, err
		}
		added := 0
		for _, item := range res.Items {
			if seen[item.ID] {
				continue
			}
			seen[item.ID] = true
			all = append(all, item)
			added++
		}
		if !res.HasMore || added == 0 {
			break
		}
		if p == maxPagesPerDir {
			return nil, fmt.Errorf("%w：单个目录文件数超过上限，请分批选择下载", extractor.ErrUnsupportedMedia)
		}
	}
	return all, nil
}

// ExpandFileSelections 校验前端选择并有界展开文件夹，按稳定文件 ID 去重并生成跨平台逻辑相对路径。
func (e *Extractor) ExpandFileSelections(ctx context.Context, rawURL, passcode, accountID string, selections []extractor.FileSelection) ([]extractor.FileItem, error) {
	if len(selections) == 0 {
		return nil, errors.New("未选择任何文件或文件夹")
	}
	target, err := parseShareTarget(rawURL)
	if err != nil {
		return nil, err
	}
	client, _, usedAcc, err := e.httpClient(accountID)
	if err != nil {
		return nil, err
	}
	effPasscode := strings.TrimSpace(passcode)
	if effPasscode == "" {
		effPasscode = target.passcode
	}
	sess := e.cachedShareSession(usedAcc, target.shareID, effPasscode)
	if sess == nil {
		sess, err = e.openShare(ctx, client, target, passcode)
		if err != nil {
			return nil, err
		}
		e.storeShareSession(usedAcc, sess)
	}

	dirCache := make(map[string][]extractor.FileItem)
	fetchDir := func(parentID string) ([]extractor.FileItem, error) {
		if parentID == "" {
			parentID = "0"
		}
		if cached, ok := dirCache[parentID]; ok {
			return cached, nil
		}
		items, err := e.listAllInDir(ctx, client, sess, parentID)
		if err != nil {
			return nil, err
		}
		dirCache[parentID] = items
		return items, nil
	}

	var (
		out         []extractor.FileItem
		seenFiles   = make(map[string]bool)
		usedRelPath = make(map[string]bool) // 小写去重，防止 Windows 大小写冲突
	)

	uniqueRel := func(prefix, name string) (string, error) {
		safeName := fsutil.SanitizeSegment(name, "file")
		candidate := safeName
		if prefix != "" {
			candidate = path.Join(prefix, safeName)
		}
		clean, err := fsutil.ValidateLogicalRelativePath(candidate)
		if err != nil {
			return "", err
		}
		if !usedRelPath[strings.ToLower(clean)] {
			usedRelPath[strings.ToLower(clean)] = true
			return clean, nil
		}
		ext := path.Ext(safeName)
		stem := strings.TrimSuffix(safeName, ext)
		for n := 2; n < 10000; n++ {
			altName := fmt.Sprintf("%s (%d)%s", stem, n, ext)
			alt := altName
			if prefix != "" {
				alt = path.Join(prefix, altName)
			}
			altClean, err := fsutil.ValidateLogicalRelativePath(alt)
			if err != nil {
				return "", err
			}
			if !usedRelPath[strings.ToLower(altClean)] {
				usedRelPath[strings.ToLower(altClean)] = true
				return altClean, nil
			}
		}
		return "", fsutil.ErrUnsafePath
	}

	var walkDir func(dirID, relPrefix string, depth int, ancestors map[string]bool) error
	walkDir = func(dirID, relPrefix string, depth int, ancestors map[string]bool) error {
		if depth > maxExpandDepth {
			return fmt.Errorf("%w：目录嵌套深度超过 %d 层上限", extractor.ErrUnsupportedMedia, maxExpandDepth)
		}
		if ancestors[dirID] {
			return fmt.Errorf("%w：检测到循环目录引用", extractor.ErrUnsupportedMedia)
		}
		ancestors[dirID] = true
		defer delete(ancestors, dirID)

		children, err := fetchDir(dirID)
		if err != nil {
			return err
		}
		for _, child := range children {
			if child.Kind == extractor.FileKindDirectory {
				nextPrefix := fsutil.SanitizeSegment(child.Name, "folder")
				if relPrefix != "" {
					nextPrefix = path.Join(relPrefix, nextPrefix)
				}
				if err := walkDir(child.ID, nextPrefix, depth+1, ancestors); err != nil {
					return err
				}
				continue
			}
			if seenFiles[child.ID] {
				continue
			}
			if len(out) >= maxExpandFiles {
				return fmt.Errorf("%w：单次任务展开文件数超过 %d 上限，请分批选择", extractor.ErrUnsupportedMedia, maxExpandFiles)
			}
			rel, err := uniqueRel(relPrefix, child.Name)
			if err != nil {
				return err
			}
			child.RelativePath = rel
			seenFiles[child.ID] = true
			out = append(out, child)
		}
		return nil
	}

	for _, sel := range selections {
		parentID := strings.TrimSpace(sel.ParentID)
		if parentID == "" {
			parentID = "0"
		}
		siblings, err := fetchDir(parentID)
		if err != nil {
			return nil, err
		}
		var matched *extractor.FileItem
		for i := range siblings {
			if siblings[i].ID == sel.ID {
				matched = &siblings[i]
				break
			}
		}
		if matched == nil {
			return nil, fmt.Errorf("%w：所选文件或目录已不在分享中，请重新解析", extractor.ErrResourceExpired)
		}
		// 若前端提供了子目录逻辑前缀提示（跨目录勾选场景），安全净化其父目录段。
		parentPrefix := ""
		if sel.RelativePath != "" {
			dirHint := path.Dir(strings.ReplaceAll(strings.TrimSpace(sel.RelativePath), `\`, "/"))
			if dirHint != "." && dirHint != "/" && dirHint != "" {
				if cleanHint, err := fsutil.ValidateLogicalRelativePath(dirHint); err == nil {
					parentPrefix = cleanHint
				}
			}
		}
		if matched.Kind == extractor.FileKindDirectory {
			dirPrefix := fsutil.SanitizeSegment(matched.Name, "folder")
			if parentPrefix != "" {
				dirPrefix = path.Join(parentPrefix, dirPrefix)
			}
			if err := walkDir(matched.ID, dirPrefix, 1, map[string]bool{}); err != nil {
				return nil, err
			}
			continue
		}
		if seenFiles[matched.ID] {
			continue
		}
		if len(out) >= maxExpandFiles {
			return nil, fmt.Errorf("%w：单次任务展开文件数超过 %d 上限，请分批选择", extractor.ErrUnsupportedMedia, maxExpandFiles)
		}
		rel, err := uniqueRel(parentPrefix, matched.Name)
		if err != nil {
			return nil, err
		}
		cp := *matched
		cp.RelativePath = rel
		seenFiles[cp.ID] = true
		out = append(out, cp)
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("%w：所选目录为空，没有可下载的文件", extractor.ErrUnsupportedMedia)
	}
	return out, nil
}

func (e *Extractor) validDownloadURL(raw string) bool {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.User != nil || u.Opaque != "" {
		return false
	}
	if e.allowAnyHost {
		return u.Scheme == "http" || u.Scheme == "https"
	}
	return u.Scheme == "https" && isQuarkDownloadHost(u.Hostname())
}

// quarkDownloadJar 包装既有账号 Jar，确保历史保存的 host-only Cookie（drive-pc.quark.cn / pan.quark.cn）
// 在访问受信任的夸克下载节点（dl-pc*.quark.cn）时也能正常携带 __pus / __puus，且绝不外泄给第三方域名。
type quarkDownloadJar struct {
	base         http.CookieJar
	apiOrigin    *url.URL
	panOrigin    *url.URL
	allowAnyHost bool
}

func (j *quarkDownloadJar) SetCookies(u *url.URL, cookies []*http.Cookie) {
	if j.base != nil {
		j.base.SetCookies(u, cookies)
	}
}

func (j *quarkDownloadJar) Cookies(u *url.URL) []*http.Cookie {
	if j.base == nil || u == nil {
		return nil
	}
	existing := j.base.Cookies(u)
	if !j.allowAnyHost && !isQuarkDownloadHost(u.Hostname()) {
		return existing
	}
	byName := make(map[string]*http.Cookie, len(existing)+8)
	order := make([]string, 0, len(existing)+8)
	add := func(list []*http.Cookie) {
		for _, ck := range list {
			if ck == nil || ck.Name == "" {
				continue
			}
			if _, seen := byName[ck.Name]; !seen {
				order = append(order, ck.Name)
			}
			byName[ck.Name] = ck
		}
	}
	if j.panOrigin != nil {
		add(j.base.Cookies(j.panOrigin))
	}
	if j.apiOrigin != nil {
		add(j.base.Cookies(j.apiOrigin))
	}
	add(existing)
	out := make([]*http.Cookie, 0, len(order))
	for _, name := range order {
		out = append(out, byName[name])
	}
	return out
}

func (e *Extractor) wrapDownloadClient(base *http.Client) *http.Client {
	if base == nil {
		return &http.Client{Timeout: 0}
	}
	cp := *base
	// 文件流式传输客户端显式取消总超时，避免慢速稳定大文件下载被 API 客户端的 25-30s 总超时误杀；
	// 停滞检测与取消仍由 downloader.openResponse 及原始 Transport（含吊销/代理）负责。
	cp.Timeout = 0
	if base.Jar != nil {
		apiParsed, _ := url.Parse(e.apiBase + "/")
		panParsed, _ := url.Parse(e.panOrigin + "/")
		cp.Jar = &quarkDownloadJar{
			base:         base.Jar,
			apiOrigin:    apiParsed,
			panOrigin:    panParsed,
			allowAnyHost: e.allowAnyHost,
		}
	}
	return &cp
}

// ResolveFileDownload 在实际下载前惰性申请单文件下载地址：
//  1. 优先尝试分享直链接口（免转存）；
//  2. 若返回需登录且当前匿名，明确提示登录夸克账号；
//  3. 若已登录但直链受限，未获用户确认时返回 TransferRequirement（含目标目录与空间检查）；
//     获确认后执行转存：当开启 CleanupTempTransfer 时转存到本次独享临时子目录供下载完成后自动清理，
//     否则保留在指定目录且绝不自动删除云端文件。
func (e *Extractor) ResolveFileDownload(
	ctx context.Context,
	rawURL, accountID string,
	file extractor.FileItem,
	opts extractor.FileDownloadOptions,
) (*extractor.FileDownloadPlan, *http.Client, error) {
	if file.Kind == extractor.FileKindDirectory || strings.TrimSpace(file.ID) == "" {
		return nil, nil, fmt.Errorf("%w：无法直接下载文件夹", extractor.ErrUnsupportedMedia)
	}
	target, err := parseShareTarget(rawURL)
	if err != nil {
		return nil, nil, err
	}
	client, loggedIn, usedAcc, err := e.httpClient(accountID)
	if err != nil {
		return nil, nil, err
	}
	effPasscode := strings.TrimSpace(opts.Passcode)
	if effPasscode == "" {
		effPasscode = target.passcode
	}
	// 夸克的 share_fid_token 与生成它的 stoken 严格配对绑定：
	// 复用有效缓存会话时可直接使用已有 ShareToken；若本次新换了 stoken 或 ShareToken 为空，必须用同一 stoken 重新拉取匹配的 ShareToken。
	sess := e.cachedShareSession(usedAcc, target.shareID, effPasscode)
	mintedFreshSession := false
	if sess == nil {
		sess, err = e.openShare(ctx, client, target, opts.Passcode)
		if err != nil {
			return nil, nil, err
		}
		e.storeShareSession(usedAcc, sess)
		mintedFreshSession = true
	}

	refreshFileToken := func(curSess *shareSession) error {
		siblings, listErr := e.listAllInDir(ctx, client, curSess, file.ParentID)
		if listErr != nil {
			return listErr
		}
		for _, item := range siblings {
			if item.ID == file.ID && item.Kind == extractor.FileKindFile {
				if file.Size > 0 && item.Size > 0 && item.Size != file.Size {
					return fmt.Errorf("%w：分享文件大小已变化，请重新解析", extractor.ErrResourceExpired)
				}
				file.ShareToken = item.ShareToken
				if file.Size <= 0 {
					file.Size = item.Size
				}
				return nil
			}
		}
		return fmt.Errorf("%w：目标文件已不在分享中", extractor.ErrResourceExpired)
	}
	if file.ShareToken == "" || mintedFreshSession {
		if err := refreshFileToken(sess); err != nil {
			return nil, nil, err
		}
	}

	// 路线 1：优先尝试分享直链（免转存）。
	dlClient := client
	if !loggedIn {
		dlClient = e.guestClient()
	}
	plan, directStatus, directCode, directErr := e.tryDirectShareDownload(ctx, dlClient, sess, file)
	if directErr == nil && plan != nil {
		return plan, e.wrapDownloadClient(dlClient), nil
	}
	// 若分享凭证刚过期（14001/41020），换取新 stoken 并同步刷新匹配的 share_fid_token 后重试一次。
	if directCode == 14001 || directCode == 41020 {
		e.invalidateShareSession(usedAcc, target.shareID, effPasscode)
		if freshSess, rErr := e.openShare(ctx, client, target, opts.Passcode); rErr == nil {
			e.storeShareSession(usedAcc, freshSess)
			sess = freshSess
			if refreshFileToken(sess) == nil {
				if plan2, st2, code2, err2 := e.tryDirectShareDownload(ctx, dlClient, sess, file); err2 == nil && plan2 != nil {
					return plan2, e.wrapDownloadClient(dlClient), nil
				} else {
					directStatus, directCode, directErr = st2, code2, err2
				}
			}
		}
	}

	if !loggedIn {
		return nil, nil, fmt.Errorf("%w：当前夸克文件需要登录夸克网盘账号后下载", extractor.ErrCredentialExpired)
	}

	// 当直链返回鉴权/限制/不提供分享直链（HTTP 401/403/404 或 code 23018/31001）时，回落到转存路线。
	needTransfer := directStatus == http.StatusUnauthorized || directStatus == http.StatusForbidden || directStatus == http.StatusNotFound || directCode == 23018 || directCode == 31001
	if !needTransfer {
		return nil, nil, directErr
	}

	transferDir := strings.TrimSpace(opts.TransferDirName)
	if transferDir == "" {
		if opts.CleanupTempTransfer {
			transferDir = defaultTempTransferDir
		} else {
			transferDir = defaultTransferDir
		}
	}
	used, total, quotaErr := e.accountQuota(ctx, client)
	free := int64(-1)
	if quotaErr == nil && total > 0 && used >= 0 && total >= used {
		free = total - used
		if file.Size > 0 && free < file.Size {
			return nil, nil, extractor.ErrCloudCapacityExceeded
		}
	}
	if !opts.ConfirmTransfer {
		return nil, nil, &extractor.TransferRequirement{
			TargetDirName: transferDir,
			RequiredBytes: max(int64(0), file.Size),
			FreeBytes:     free,
			TotalBytes:    total,
		}
	}

	// 路线 2：用户已确认转存——检查是否已有本任务同模式已转存的 fid，避免刷新重试产生重复云端副本，同时隔离并发任务与永久模式。
	entry, err := e.ensureTransferredFile(ctx, client, usedAcc, opts.TaskID, sess, file, transferDir, opts.CleanupTempTransfer)
	if err != nil {
		return nil, nil, err
	}
	plan, err = e.resolvePersonalDownload(ctx, client, entry.savedFID, file)
	if err != nil {
		if entry.tempDirFID != "" {
			_ = e.CleanupTransfer(context.WithoutCancel(ctx), usedAcc, entry.tempDirFID)
		}
		return nil, nil, err
	}
	plan.TransferredFID = entry.savedFID
	plan.TempTransferDirFID = entry.tempDirFID
	return plan, e.wrapDownloadClient(client), nil
}

func (e *Extractor) tryDirectShareDownload(ctx context.Context, client *http.Client, sess *shareSession, file extractor.FileItem) (*extractor.FileDownloadPlan, int, int, error) {
	env, status, err := e.doJSON(ctx, client, http.MethodPost, e.apiURL("file/download", map[string]string{
		"sys": "win32",
		"ve":  "6.9.7.761",
	}), map[string]any{
		"fids":            []string{file.ID},
		"fids_token":      []string{file.ShareToken},
		"pwd_id":          sess.shareID,
		"stoken":          sess.stoken,
		"speedup_session": "",
		"token":           "",
	}, defaultShareUA)
	if err != nil {
		return nil, status, 0, err
	}
	if status < 200 || status >= 300 || env.Code != 0 {
		return nil, status, env.Code, classifyAPIError(status, env)
	}
	plan, parseErr := e.parseDownloadEntry(env.Data, file.ID, file, defaultShareUA)
	return plan, status, env.Code, parseErr
}

func (e *Extractor) resolvePersonalDownload(ctx context.Context, client *http.Client, fid string, file extractor.FileItem) (*extractor.FileDownloadPlan, error) {
	env, status, err := e.doJSON(ctx, client, http.MethodPost, e.apiURL("file/download", map[string]string{
		"sys": "win32",
		"ve":  "3.23.2",
	}), map[string]any{
		"fids": []string{fid},
	}, defaultPersonalUA)
	if err != nil {
		return nil, err
	}
	if status < 200 || status >= 300 || env.Code != 0 {
		return nil, classifyAPIError(status, env)
	}
	return e.parseDownloadEntry(env.Data, fid, file, defaultPersonalUA)
}

func (e *Extractor) parseDownloadEntry(raw json.RawMessage, expectedFID string, file extractor.FileItem, ua string) (*extractor.FileDownloadPlan, error) {
	type dlEntry struct {
		FID         string `json:"fid"`
		FileName    string `json:"file_name"`
		Size        int64  `json:"size"`
		DownloadURL string `json:"download_url"`
	}
	var list []dlEntry
	if err := json.Unmarshal(raw, &list); err != nil || len(list) == 0 {
		return nil, fmt.Errorf("%w：夸克未返回可用下载地址", extractor.ErrAPIDenied)
	}
	var chosen *dlEntry
	for i := range list {
		if list[i].FID == expectedFID {
			chosen = &list[i]
			break
		}
	}
	if chosen == nil && len(list) == 1 && list[0].FID == "" {
		chosen = &list[0]
	}
	if chosen == nil {
		return nil, fmt.Errorf("%w：夸克返回的下载文件与所选文件不一致", extractor.ErrResourceExpired)
	}
	if !e.validDownloadURL(chosen.DownloadURL) {
		return nil, fmt.Errorf("%w：夸克返回的下载地址不在受信任域名范围内", extractor.ErrAPIDenied)
	}
	if file.Size > 0 && chosen.Size > 0 && chosen.Size != file.Size {
		return nil, fmt.Errorf("%w：夸克返回的文件大小与所选文件不一致", extractor.ErrResourceExpired)
	}
	size := chosen.Size
	if size <= 0 {
		size = file.Size
	}
	return &extractor.FileDownloadPlan{
		File: file,
		URL:  chosen.DownloadURL,
		Size: size,
		Headers: map[string]string{
			"User-Agent": ua,
			"Referer":    e.panOrigin + "/",
		},
		SupportsRange: true,
	}, nil
}

func (e *Extractor) accountQuota(ctx context.Context, client *http.Client) (used, total int64, err error) {
	env, status, err := e.doJSON(ctx, client, http.MethodGet, e.apiURL("member", map[string]string{
		"fetch_subscribe": "true",
		"_ch":             "home",
	}), nil, defaultPersonalUA)
	if err != nil {
		return 0, 0, err
	}
	if status < 200 || status >= 300 || env.Code != 0 {
		return 0, 0, classifyAPIError(status, env)
	}
	var data struct {
		UseCapacity   int64 `json:"use_capacity"`
		TotalCapacity int64 `json:"total_capacity"`
	}
	if err := json.Unmarshal(env.Data, &data); err != nil {
		return 0, 0, err
	}
	return data.UseCapacity, data.TotalCapacity, nil
}

func randomTempSuffix() string {
	var b [4]byte
	_, _ = rand.Read(b[:])
	return hex.EncodeToString(b[:])
}

func (e *Extractor) ensureTransferredFile(ctx context.Context, client *http.Client, accountID, taskID string, sess *shareSession, file extractor.FileItem, dirName string, useTempSubdir bool) (transferredEntry, error) {
	taskScope := strings.TrimSpace(taskID)
	if useTempSubdir && taskScope == "" {
		taskScope = "adhoc-" + randomTempSuffix()
	}
	var cacheKey string
	if useTempSubdir {
		cacheKey = accountID + "\x00" + taskScope + "\x00temp\x00" + sess.shareID + "\x00" + file.ID
	} else {
		cacheKey = accountID + "\x00perm\x00" + dirName + "\x00" + sess.shareID + "\x00" + file.ID
	}
	e.mu.Lock()
	if existing, ok := e.transferredFIDs[cacheKey]; ok && existing.savedFID != "" {
		e.mu.Unlock()
		return existing, nil
	}
	e.mu.Unlock()

	baseDirFID, err := e.ensurePersonalFolder(ctx, client, dirName)
	if err != nil {
		return transferredEntry{}, err
	}
	targetDirFID := baseDirFID
	tempDirFID := ""
	if useTempSubdir {
		subName := fmt.Sprintf("tr_%d_%s", time.Now().UnixMilli(), randomTempSuffix())
		subFID, err := e.createPersonalFolder(ctx, client, baseDirFID, subName)
		if err != nil {
			return transferredEntry{}, err
		}
		targetDirFID = subFID
		tempDirFID = subFID
		e.mu.Lock()
		e.createdTempDirs[tempDirFID] = tempDirOwnership{
			accountID: accountID,
			taskID:    taskScope,
			shareID:   sess.shareID,
			fileID:    file.ID,
			state:     tempDirActive,
		}
		e.mu.Unlock()
	}

	env, status, err := e.doJSON(ctx, client, http.MethodPost, e.apiURL("share/sharepage/save", nil), map[string]any{
		"pwd_id":         sess.shareID,
		"stoken":         sess.stoken,
		"pdir_fid":       file.ParentID,
		"to_pdir_fid":    targetDirFID,
		"fid_list":       []string{file.ID},
		"fid_token_list": []string{file.ShareToken},
		"scene":          "link",
	}, defaultPersonalUA)
	if err != nil {
		if tempDirFID != "" {
			_ = e.CleanupTransfer(context.WithoutCancel(ctx), accountID, tempDirFID)
		}
		return transferredEntry{}, err
	}
	if status < 200 || status >= 300 || env.Code != 0 {
		if tempDirFID != "" {
			_ = e.CleanupTransfer(context.WithoutCancel(ctx), accountID, tempDirFID)
		}
		return transferredEntry{}, classifyAPIError(status, env)
	}
	var saveResp struct {
		TaskID string `json:"task_id"`
	}
	if err := json.Unmarshal(env.Data, &saveResp); err != nil || saveResp.TaskID == "" {
		if tempDirFID != "" {
			_ = e.CleanupTransfer(context.WithoutCancel(ctx), accountID, tempDirFID)
		}
		return transferredEntry{}, fmt.Errorf("%w：夸克转存未返回任务标识", extractor.ErrAPIDenied)
	}

	savedFID, err := e.pollSaveTask(ctx, client, saveResp.TaskID)
	if err != nil {
		if tempDirFID != "" {
			_ = e.CleanupTransfer(context.WithoutCancel(ctx), accountID, tempDirFID)
		}
		return transferredEntry{}, err
	}
	entry := transferredEntry{savedFID: savedFID, tempDirFID: tempDirFID}
	e.mu.Lock()
	e.transferredFIDs[cacheKey] = entry
	e.mu.Unlock()
	return entry, nil
}

// CleanupTransfer 仅清理本实例为单次下载创建的专属临时子目录（tr_*），绑定原始创建账号；
// 仅在云端删除真正成功后才移除本地归属记录，失败时保留记录以便重试，绝不删除非本实例目录、根目录或永久转存文件。
func (e *Extractor) CleanupTransfer(ctx context.Context, accountID, tempDirFID string) error {
	tempDirFID = strings.TrimSpace(tempDirFID)
	if tempDirFID == "" || tempDirFID == "0" {
		return nil
	}
	e.mu.Lock()
	own, owned := e.createdTempDirs[tempDirFID]
	if !owned {
		e.mu.Unlock()
		return nil
	}
	if own.accountID != "" && accountID != "" && own.accountID != accountID {
		e.mu.Unlock()
		return fmt.Errorf("%w：临时目录不属于指定夸克账号，已拒绝跨账号清理", extractor.ErrAPIDenied)
	}
	if own.state == tempDirCleaning {
		e.mu.Unlock()
		return nil
	}
	own.state = tempDirCleaning
	e.createdTempDirs[tempDirFID] = own
	effAccount := own.accountID
	if effAccount == "" {
		effAccount = accountID
	}
	e.mu.Unlock()

	markFailed := func() {
		e.mu.Lock()
		if cur, ok := e.createdTempDirs[tempDirFID]; ok {
			cur.state = tempDirFailed
			e.createdTempDirs[tempDirFID] = cur
		}
		e.mu.Unlock()
	}

	client, loggedIn, _, err := e.httpClient(effAccount)
	if err != nil {
		markFailed()
		return err
	}
	if !loggedIn {
		markFailed()
		return fmt.Errorf("%w：夸克账号未登录，无法清理网盘临时副本", extractor.ErrCredentialExpired)
	}

	timeout := e.cleanupTimeout
	if timeout <= 0 {
		timeout = 12 * time.Second
	}
	retryDelay := e.cleanupRetryDelay
	if retryDelay <= 0 {
		retryDelay = 350 * time.Millisecond
	}

	var lastErr error
	for attempt := 0; attempt < 3; attempt++ {
		if err := ctx.Err(); err != nil {
			markFailed()
			return err
		}
		cleanCtx, cancel := context.WithTimeout(ctx, timeout)
		env, status, reqErr := e.doJSON(cleanCtx, client, http.MethodPost, e.apiURL("file/delete", map[string]string{
			"uc_param_str": "",
		}), map[string]any{
			"action_type":  2,
			"filelist":     []string{tempDirFID},
			"exclude_fids": []string{},
		}, defaultPersonalUA)
		cancel()

		if reqErr == nil && status >= 200 && status < 300 && env != nil && env.Code == 0 {
			e.mu.Lock()
			delete(e.createdTempDirs, tempDirFID)
			for k, v := range e.transferredFIDs {
				if v.tempDirFID == tempDirFID {
					delete(e.transferredFIDs, k)
				}
			}
			e.mu.Unlock()
			return nil
		}
		if reqErr != nil {
			lastErr = reqErr
		} else {
			lastErr = classifyAPIError(status, env)
		}
		if errors.Is(lastErr, extractor.ErrCredentialExpired) {
			break
		}
		if attempt < 2 {
			select {
			case <-ctx.Done():
				markFailed()
				return ctx.Err()
			case <-time.After(retryDelay * time.Duration(attempt+1)):
			}
		}
	}
	markFailed()
	return lastErr
}

func (e *Extractor) createPersonalFolder(ctx context.Context, client *http.Client, parentFID, name string) (string, error) {
	cEnv, cStatus, err := e.doJSON(ctx, client, http.MethodPost, e.apiURL("file", nil), map[string]any{
		"pdir_fid":      parentFID,
		"file_name":     name,
		"dir_path":      "",
		"dir_init_lock": false,
	}, defaultPersonalUA)
	if err != nil {
		return "", err
	}
	if cStatus < 200 || cStatus >= 300 || cEnv.Code != 0 {
		return "", classifyAPIError(cStatus, cEnv)
	}
	var created struct {
		FID string `json:"fid"`
	}
	if err := json.Unmarshal(cEnv.Data, &created); err != nil || created.FID == "" {
		return "", fmt.Errorf("%w：创建夸克转存目录失败", extractor.ErrAPIDenied)
	}
	return created.FID, nil
}

func (e *Extractor) ensurePersonalFolder(ctx context.Context, client *http.Client, name string) (string, error) {
	env, status, err := e.doJSON(ctx, client, http.MethodGet, e.apiURL("file/sort", map[string]string{
		"pdir_fid":     "0",
		"_page":        "1",
		"_size":        "100",
		"_fetch_total": "1",
		"_sort":        "file_type:asc,updated_at:desc",
	}), nil, defaultPersonalUA)
	if err == nil && status >= 200 && status < 300 && env.Code == 0 {
		var listResp struct {
			List []struct {
				FID      string `json:"fid"`
				FileName string `json:"file_name"`
				Dir      bool   `json:"dir"`
			} `json:"list"`
		}
		if json.Unmarshal(env.Data, &listResp) == nil {
			for _, it := range listResp.List {
				if it.Dir && it.FileName == name && it.FID != "" {
					return it.FID, nil
				}
			}
		}
	}
	return e.createPersonalFolder(ctx, client, "0", name)
}

func (e *Extractor) pollSaveTask(ctx context.Context, client *http.Client, taskID string) (string, error) {
	for attempt := 0; attempt < 20; attempt++ {
		if err := ctx.Err(); err != nil {
			return "", err
		}
		env, status, err := e.doJSON(ctx, client, http.MethodGet, e.apiURL("task", map[string]string{
			"task_id":     taskID,
			"retry_index": "0",
		}), nil, defaultPersonalUA)
		if err != nil {
			return "", err
		}
		if status < 200 || status >= 300 || env.Code != 0 {
			return "", classifyAPIError(status, env)
		}
		var task struct {
			Status     int   `json:"status"`
			TaskStatus int   `json:"task_status"`
			FinishedAt int64 `json:"finished_at"`
			SaveAs     struct {
				TopFIDs []string `json:"save_as_top_fids"`
			} `json:"save_as"`
		}
		if err := json.Unmarshal(env.Data, &task); err != nil {
			return "", fmt.Errorf("%w：夸克转存任务响应无效", extractor.ErrAPIDenied)
		}
		if task.Status == 3 || task.Status == 4 || task.TaskStatus == 3 || task.TaskStatus == 4 {
			return "", fmt.Errorf("%w：夸克云端转存任务执行失败", extractor.ErrAPIDenied)
		}
		if task.FinishedAt > 0 || task.Status == 2 || task.TaskStatus == 2 {
			if len(task.SaveAs.TopFIDs) == 0 || task.SaveAs.TopFIDs[0] == "" {
				return "", fmt.Errorf("%w：夸克转存完成但未返回新文件标识", extractor.ErrAPIDenied)
			}
			return task.SaveAs.TopFIDs[0], nil
		}
		select {
		case <-ctx.Done():
			return "", ctx.Err()
		case <-time.After(e.taskDelay):
		}
	}
	return "", fmt.Errorf("%w：夸克云端转存任务超时", extractor.ErrNetworkFailed)
}

var _ extractor.FileShareExtractor = (*Extractor)(nil)
