package baidu

import (
	"context"
	"crypto/md5"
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
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"media-fetcher/core/auth"
	"media-fetcher/core/extractor"
	"media-fetcher/pkg/fsutil"
)

const (
	defaultPanBase         = "https://pan.baidu.com"
	defaultPCSBase         = "https://d.pcs.baidu.com"
	defaultWebUA           = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36"
	defaultDownloadUA      = "pan.baidu.com"
	defaultAppID           = "250528"
	defaultPageSize        = 100
	maxPagesPerDir         = 100
	maxExpandDepth         = 16
	maxExpandFiles         = 5000
	defaultTempTransferDir = "MFetch 临时转存"
	rootDirID              = "/"
)

var bdstokenHTMLRe = regexp.MustCompile(`bdstoken["':\s=]+([0-9a-fA-F]{32})`)

// flexInt64 兼容百度接口在根目录（JSON 字符串）与子目录（JSON 数字）之间混用的整数字段。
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

type cachedBDSToken struct {
	token     string
	fetchedAt time.Time
}

type transferredEntry struct {
	savedFSID   string
	savedPath   string
	tempDirPath string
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
	shortID          string
	passcode         string
	shareID          string
	uk               int64
	title            string
	rootHiddenPrefix string // 分享者在个人网盘中的隐藏上级目录前缀（如 "/凤巢小说/8-9-2-小说"），下载相对路径时剥离
	sekey            string
	rawRandsk        string
	source           string
	fetchedAt        time.Time
}

// Extractor 实现纯 Go 原生百度网盘分享解析、目录浏览与文件下载计划生成。
type Extractor struct {
	credService  *auth.CredentialService
	panBase      string
	pcsBase      string
	allowAnyHost bool // 仅用于本地可控 HTTP 单元测试

	mu                sync.Mutex
	invalidPasscodes  map[string]struct{}         // key: shortID + "\x00" + passcode
	shareSessions     map[string]*shareSession    // key: accountID + "\x00" + shortID + "\x00" + passcode
	transferred       map[string]transferredEntry // key: 严格区分账号、任务、清理模式、分享与文件 ID
	createdTempDirs   map[string]tempDirOwnership // 仅记录本实例新建的临时子目录归属及清理状态
	bdstokenCache     map[string]cachedBDSToken   // key: accountID
	cleanupRetryDelay time.Duration
	cleanupTimeout    time.Duration
}

func New(credService *auth.CredentialService) *Extractor {
	return &Extractor{
		credService:       credService,
		panBase:           defaultPanBase,
		pcsBase:           defaultPCSBase,
		invalidPasscodes:  make(map[string]struct{}),
		shareSessions:     make(map[string]*shareSession),
		transferred:       make(map[string]transferredEntry),
		createdTempDirs:   make(map[string]tempDirOwnership),
		bdstokenCache:     make(map[string]cachedBDSToken),
		cleanupRetryDelay: 350 * time.Millisecond,
		cleanupTimeout:    12 * time.Second,
	}
}

// SetTestEndpoints 仅供单元测试重定向到本地可控 HTTP 服务。
func (e *Extractor) SetTestEndpoints(panBase, pcsBase string) {
	e.panBase = strings.TrimRight(panBase, "/")
	e.pcsBase = strings.TrimRight(pcsBase, "/")
	e.allowAnyHost = true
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
				return nil, false, "", fmt.Errorf("%w：百度网盘账号会话不可用，请重新扫码登录", extractor.ErrCredentialExpired)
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

func (e *Extractor) readBDUSS(client *http.Client) string {
	if client == nil || client.Jar == nil {
		return ""
	}
	u, err := url.Parse(e.panBase + "/")
	if err != nil {
		return ""
	}
	for _, ck := range client.Jar.Cookies(u) {
		if ck.Name == "BDUSS" && strings.TrimSpace(ck.Value) != "" {
			return ck.Value
		}
	}
	return ""
}

func (e *Extractor) computeBDSToken(client *http.Client) string {
	bduss := e.readBDUSS(client)
	if bduss == "" {
		return ""
	}
	sum := md5.Sum([]byte(bduss))
	return hex.EncodeToString(sum[:])
}

// resolveWebBDSToken 优先从百度网盘网页官方接口获取当前账号真实 bdstoken 并缓存，
// 在受控离线/单元测试未提供网页接口时回退至 md5(BDUSS)。
func (e *Extractor) resolveWebBDSToken(ctx context.Context, client *http.Client, accountID string) string {
	if accountID != "" {
		e.mu.Lock()
		cached, ok := e.bdstokenCache[accountID]
		e.mu.Unlock()
		if ok && cached.token != "" && time.Since(cached.fetchedAt) < 30*time.Minute {
			return cached.token
		}
	}

	token := ""
	q := url.Values{
		"fields":     {`["bdstoken"]`},
		"channel":    {"chunlei"},
		"web":        {"1"},
		"app_id":     {defaultAppID},
		"clienttype": {"0"},
	}
	if raw, status, err := e.doRequest(ctx, client, http.MethodGet, e.panBase+"/api/gettemplatevariable?"+q.Encode(), nil, e.panBase+"/disk/main", ""); err == nil && status == http.StatusOK {
		var reply struct {
			Errno  flexInt64 `json:"errno"`
			Result struct {
				BDSToken string `json:"bdstoken"`
			} `json:"result"`
		}
		if json.Unmarshal(raw, &reply) == nil && reply.Errno == 0 && strings.TrimSpace(reply.Result.BDSToken) != "" {
			token = strings.TrimSpace(reply.Result.BDSToken)
		}
	}

	if token == "" {
		if raw, status, err := e.doRequest(ctx, client, http.MethodGet, e.panBase+"/disk/main", nil, e.panBase+"/", ""); err == nil && status == http.StatusOK {
			if m := bdstokenHTMLRe.FindSubmatch(raw); len(m) == 2 {
				token = string(m[1])
			}
		}
	}

	if token != "" && accountID != "" {
		e.mu.Lock()
		e.bdstokenCache[accountID] = cachedBDSToken{token: token, fetchedAt: time.Now()}
		e.mu.Unlock()
		return token
	}
	return e.computeBDSToken(client)
}

func (e *Extractor) accountUK(accountID string) int64 {
	if e.credService == nil || accountID == "" {
		return 0
	}
	acc, err := e.credService.GetAccount(SiteID, accountID)
	if err != nil || acc == nil {
		return 0
	}
	if raw := strings.TrimSpace(acc.Metadata["uk"]); raw != "" {
		if n, err := strconv.ParseInt(raw, 10, 64); err == nil && n > 0 {
			return n
		}
	}
	if n, err := strconv.ParseInt(strings.TrimSpace(acc.AccountID), 10, 64); err == nil && n > 0 {
		return n
	}
	return 0
}

func (e *Extractor) doRequest(
	ctx context.Context,
	client *http.Client,
	method, targetURL string,
	form url.Values,
	referer, rawRandsk string,
) ([]byte, int, error) {
	var bodyReader io.Reader
	if form != nil {
		bodyReader = strings.NewReader(form.Encode())
	}
	req, err := http.NewRequestWithContext(ctx, method, targetURL, bodyReader)
	if err != nil {
		return nil, 0, err
	}
	req.Header.Set("User-Agent", defaultWebUA)
	req.Header.Set("Accept", "application/json, text/plain, */*")
	if referer != "" {
		req.Header.Set("Referer", referer)
	} else {
		req.Header.Set("Referer", e.panBase+"/")
	}
	if form != nil {
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded; charset=UTF-8")
		req.Header.Set("Origin", e.panBase)
	}
	if rawRandsk != "" {
		req.AddCookie(&http.Cookie{Name: "BDCLND", Value: rawRandsk})
	}

	resp, err := client.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return nil, 0, ctx.Err()
		}
		return nil, 0, fmt.Errorf("%w：连接百度网盘服务失败", extractor.ErrNetworkFailed)
	}
	defer resp.Body.Close()

	const maxBody = 8 << 20
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxBody+1))
	if err != nil {
		return nil, resp.StatusCode, fmt.Errorf("%w：读取百度网盘响应失败", extractor.ErrNetworkFailed)
	}
	if len(raw) > maxBody {
		return nil, resp.StatusCode, fmt.Errorf("%w：百度网盘响应超出大小限制", extractor.ErrAPIDenied)
	}
	return raw, resp.StatusCode, nil
}

func classifyBaiduErrno(errno int, hasPasscode bool, showMsg ...string) error {
	msg := ""
	if len(showMsg) > 0 {
		msg = strings.TrimSpace(showMsg[0])
	}
	switch errno {
	case 0:
		return nil
	case -12:
		if !hasPasscode {
			return extractor.ErrPasscodeRequired
		}
		return extractor.ErrPasscodeInvalid
	case -9:
		// 百度实网：xpan/share?method=list 在缺失/错误提取码时返回 errno=-9（show_msg 含“提取码”），
		// /share/verify 在提取码错误时同样返回 errno=-9。
		if strings.Contains(msg, "提取码") || strings.Contains(msg, "密码") || !hasPasscode {
			if !hasPasscode {
				return extractor.ErrPasscodeRequired
			}
			return extractor.ErrPasscodeInvalid
		}
		return fmt.Errorf("%w：百度网盘分享不存在、已取消或提取码验证失败", extractor.ErrResourceExpired)
	case 2:
		if !hasPasscode {
			return extractor.ErrPasscodeRequired
		}
		return fmt.Errorf("%w：百度网盘拒绝了当前请求（errno=2）", extractor.ErrAPIDenied)
	case -7, 105, 140, 31066:
		return fmt.Errorf("%w：百度网盘分享不存在、已取消或已过期", extractor.ErrResourceExpired)
	case -6:
		return fmt.Errorf("%w：百度网盘登录已失效，请重新扫码登录", extractor.ErrCredentialExpired)
	case -62, 8001, 9019:
		return fmt.Errorf("%w：百度网盘触发频率限制或人机校验（errno=%d），请稍后再试", extractor.ErrAPIDenied, errno)
	case 111, -32:
		return extractor.ErrCloudCapacityExceeded
	default:
		if msg != "" {
			return fmt.Errorf("%w：百度网盘返回错误（errno=%d：%s）", extractor.ErrAPIDenied, errno, msg)
		}
		return fmt.Errorf("%w：百度网盘返回错误（errno=%d）", extractor.ErrAPIDenied, errno)
	}
}

func (e *Extractor) verifyPasscode(ctx context.Context, client *http.Client, target shareTarget, passcode string) (rawRandsk, sekey string, err error) {
	if passcode == "" {
		return "", "", nil
	}
	invKey := target.shortID + "\x00" + passcode
	e.mu.Lock()
	_, bad := e.invalidPasscodes[invKey]
	e.mu.Unlock()
	if bad {
		return "", "", extractor.ErrPasscodeInvalid
	}

	q := url.Values{
		"surl":       {target.shortID},
		"t":          {strconv.FormatInt(time.Now().UnixMilli(), 10)},
		"channel":    {"chunlei"},
		"web":        {"1"},
		"app_id":     {defaultAppID},
		"clienttype": {"0"},
	}
	form := url.Values{
		"pwd":       {passcode},
		"vcode":     {""},
		"vcode_str": {""},
	}
	referer := e.panBase + "/share/init?surl=" + url.QueryEscape(target.shortID)
	raw, status, err := e.doRequest(ctx, client, http.MethodPost, e.panBase+"/share/verify?"+q.Encode(), form, referer, "")
	if err != nil {
		return "", "", err
	}
	var reply struct {
		Errno  flexInt64 `json:"errno"`
		Randsk string    `json:"randsk"`
		ErrMsg string    `json:"err_msg"`
	}
	if json.Unmarshal(raw, &reply) != nil {
		return "", "", fmt.Errorf("%w：百度提取码校验返回非预期响应（HTTP %d）", extractor.ErrAPIDenied, status)
	}
	if reply.Errno != 0 {
		code := int(reply.Errno)
		if code == -12 || code == -9 {
			e.mu.Lock()
			e.invalidPasscodes[invKey] = struct{}{}
			e.mu.Unlock()
			return "", "", extractor.ErrPasscodeInvalid
		}
		return "", "", classifyBaiduErrno(code, true, reply.ErrMsg)
	}
	rawRandsk = strings.TrimSpace(reply.Randsk)
	if rawRandsk == "" {
		return "", "", fmt.Errorf("%w：百度提取码校验未返回访问令牌", extractor.ErrAPIDenied)
	}
	decoded, decErr := url.QueryUnescape(rawRandsk)
	if decErr != nil || decoded == "" {
		decoded = rawRandsk
	}
	return rawRandsk, decoded, nil
}

type rawShareEntry struct {
	FSID           flexInt64 `json:"fs_id"`
	ServerFilename string    `json:"server_filename"`
	Size           flexInt64 `json:"size"`
	IsDir          flexInt64 `json:"isdir"`
	Path           string    `json:"path"`
	ServerMtime    flexInt64 `json:"server_mtime"`
	MD5            string    `json:"md5"`
}

type shareListReply struct {
	Errno   flexInt64       `json:"errno"`
	ShareID json.RawMessage `json:"share_id"`
	UK      flexInt64       `json:"uk"`
	Title   string          `json:"title"`
	ShowMsg string          `json:"show_msg"`
	ErrMsg  string          `json:"errmsg"`
	List    []rawShareEntry `json:"list"`
}

func parseFlexibleID(raw json.RawMessage) string {
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" || trimmed == "null" {
		return ""
	}
	if strings.HasPrefix(trimmed, `"`) {
		var s string
		if json.Unmarshal(raw, &s) == nil {
			return strings.TrimSpace(s)
		}
	}
	return trimmed
}

func (e *Extractor) fetchSharePage(
	ctx context.Context,
	client *http.Client,
	sess *shareSession,
	parentDir string,
	page int,
) (*shareListReply, *extractor.FileDirectoryPage, error) {
	if page <= 0 {
		page = 1
	}
	dir := strings.TrimSpace(parentDir)
	isRoot := dir == "" || dir == "0" || dir == rootDirID
	if isRoot {
		dir = rootDirID
	}

	q := url.Values{
		"method":   {"list"},
		"shorturl": {sess.shortID},
		"page":     {strconv.Itoa(page)},
		"num":      {strconv.Itoa(defaultPageSize)},
	}
	if isRoot {
		q.Set("root", "1")
	} else {
		q.Set("root", "0")
		q.Set("dir", dir)
	}
	if sess.sekey != "" {
		q.Set("sekey", sess.sekey)
	}

	referer := e.panBase + "/s/1" + sess.shortID
	raw, status, err := e.doRequest(ctx, client, http.MethodGet, e.panBase+"/rest/2.0/xpan/share?"+q.Encode(), nil, referer, sess.rawRandsk)
	if err != nil {
		return nil, nil, err
	}
	var reply shareListReply
	if json.Unmarshal(raw, &reply) != nil {
		if status == http.StatusTooManyRequests {
			return nil, nil, fmt.Errorf("%w：百度网盘请求过于频繁，请稍后再试", extractor.ErrAPIDenied)
		}
		return nil, nil, fmt.Errorf("%w：百度网盘目录列表返回非预期响应（HTTP %d）", extractor.ErrAPIDenied, status)
	}
	if reply.Errno != 0 {
		msg := strings.TrimSpace(reply.ShowMsg)
		if msg == "" {
			msg = strings.TrimSpace(reply.ErrMsg)
		}
		return nil, nil, classifyBaiduErrno(int(reply.Errno), sess.passcode != "" || sess.sekey != "", msg)
	}

	items := make([]extractor.FileItem, 0, len(reply.List))
	for _, entry := range reply.List {
		name := strings.TrimSpace(entry.ServerFilename)
		if name == "" {
			name = path.Base(strings.TrimSpace(entry.Path))
		}
		if name == "" || name == "." || name == "/" {
			continue
		}
		if entry.IsDir == 1 {
			dirPath := strings.TrimSpace(entry.Path)
			if dirPath == "" {
				if isRoot {
					dirPath = "/" + name
				} else {
					dirPath = strings.TrimRight(dir, "/") + "/" + name
				}
			}
			items = append(items, extractor.FileItem{
				ID:           dirPath,
				ParentID:     dir,
				Name:         name,
				Kind:         extractor.FileKindDirectory,
				Size:         0,
				ModifiedAt:   int64(entry.ServerMtime),
				Downloadable: true,
				AccessState:  extractor.FileAccessReady,
			})
		} else {
			fsIDVal := int64(entry.FSID)
			if fsIDVal <= 0 {
				continue
			}
			fsID := strconv.FormatInt(fsIDVal, 10)
			ext := strings.TrimPrefix(strings.ToLower(filepath.Ext(name)), ".")
			items = append(items, extractor.FileItem{
				ID:           fsID,
				ParentID:     dir,
				Name:         name,
				Kind:         extractor.FileKindFile,
				Size:         int64(entry.Size),
				Extension:    ext,
				ModifiedAt:   int64(entry.ServerMtime),
				Hash:         strings.TrimSpace(entry.MD5),
				Downloadable: true,
				AccessState:  extractor.FileAccessReady,
				ShareToken:   strings.TrimSpace(entry.Path),
			})
		}
	}

	hasMore := len(reply.List) >= defaultPageSize
	total := (page-1)*defaultPageSize + len(items)
	return &reply, &extractor.FileDirectoryPage{
		ParentID: dir,
		Items:    items,
		Total:    total,
		Page:     page,
		HasMore:  hasMore,
	}, nil
}

func (e *Extractor) ensureShareSession(
	ctx context.Context,
	rawURL, passcode, accountID string,
) (*shareSession, *extractor.FileDirectoryPage, *http.Client, bool, string, error) {
	target, err := parseShareTarget(rawURL)
	if err != nil {
		return nil, nil, nil, false, "", err
	}
	effectivePasscode := strings.TrimSpace(passcode)
	if effectivePasscode == "" {
		effectivePasscode = target.passcode
	}

	client, loggedIn, resolvedAccID, err := e.httpClient(accountID)
	if err != nil {
		return nil, nil, nil, false, "", err
	}

	cacheKey := resolvedAccID + "\x00" + target.shortID + "\x00" + effectivePasscode
	e.mu.Lock()
	cached := e.shareSessions[cacheKey]
	e.mu.Unlock()
	if cached != nil && time.Since(cached.fetchedAt) < 10*time.Minute && cached.shareID != "" {
		return cached, nil, client, loggedIn, resolvedAccID, nil
	}

	rawRandsk := ""
	sekey := ""
	if effectivePasscode != "" {
		rawRandsk, sekey, err = e.verifyPasscode(ctx, client, target, effectivePasscode)
		if err != nil {
			return nil, nil, client, loggedIn, resolvedAccID, err
		}
	}

	sess := &shareSession{
		shortID:   target.shortID,
		passcode:  effectivePasscode,
		sekey:     sekey,
		rawRandsk: rawRandsk,
		source:    target.source,
		fetchedAt: time.Now(),
	}

	reply, firstPage, err := e.fetchSharePage(ctx, client, sess, rootDirID, 1)
	if err != nil {
		return nil, nil, client, loggedIn, resolvedAccID, err
	}
	sess.shareID = parseFlexibleID(reply.ShareID)
	sess.uk = int64(reply.UK)
	if len(reply.List) > 0 {
		firstPath := strings.TrimSpace(reply.List[0].Path)
		if strings.HasPrefix(firstPath, "/") {
			parent := path.Dir(strings.TrimRight(firstPath, "/"))
			if parent != "" && parent != "/" && parent != "." {
				sess.rootHiddenPrefix = parent
			}
		}
	}
	rawTitle := strings.TrimSpace(reply.Title)
	if strings.HasPrefix(rawTitle, "/") {
		base := path.Base(strings.TrimRight(rawTitle, "/"))
		if base != "" && base != "." && base != "/" {
			rawTitle = base
		}
	}
	sess.title = rawTitle
	if sess.title == "" && len(firstPage.Items) > 0 {
		sess.title = firstPage.Items[0].Name
	}
	if sess.title == "" {
		sess.title = "百度网盘分享"
	}

	e.mu.Lock()
	e.shareSessions[cacheKey] = sess
	e.mu.Unlock()

	return sess, firstPage, client, loggedIn, resolvedAccID, nil
}

// Extract 解析百度网盘分享链接并返回首屏目录快照（支持匿名浏览与提取码交互状态）。
func (e *Extractor) Extract(ctx context.Context, rawURL string, opt extractor.ExtractOptions) (*extractor.MediaInfo, error) {
	target, err := parseShareTarget(rawURL)
	if err != nil {
		return nil, err
	}

	sess, firstPage, client, loggedIn, resolvedAccID, err := e.ensureShareSession(ctx, rawURL, opt.Passcode, opt.AccountID)
	if err == nil && opt.RequireAuth && !loggedIn {
		return nil, fmt.Errorf("%w：需要登录百度网盘账号", extractor.ErrCredentialExpired)
	}
	if err != nil {
		if errors.Is(err, extractor.ErrPasscodeRequired) || errors.Is(err, extractor.ErrPasscodeInvalid) {
			passErr := ""
			accessState := extractor.FileAccessPasscodeRequired
			if errors.Is(err, extractor.ErrPasscodeInvalid) {
				passErr = "提取码错误，请核对后重新输入"
				accessState = extractor.FileAccessPasscodeInvalid
			}
			return &extractor.MediaInfo{
				ID:            target.shortID,
				SiteID:        SiteID,
				Title:         "百度网盘分享",
				SourceURL:     target.source,
				Type:          extractor.MediaTypeFile,
				IsAnonymous:   !loggedIn,
				UsedAccountID: resolvedAccID,
				FileShare: &extractor.FileShareWork{
					SiteID:        SiteID,
					ShareID:       target.shortID,
					Title:         "百度网盘分享",
					RootID:        rootDirID,
					SourceURL:     target.source,
					NeedsPasscode: true,
					PasscodeError: passErr,
					NeedsLogin:    !loggedIn,
					AccessState:   accessState,
				},
			}, nil
		}
		return nil, err
	}

	if firstPage == nil {
		_, firstPage, err = e.fetchSharePage(ctx, client, sess, rootDirID, 1)
		if err != nil {
			return nil, err
		}
	}

	accessState := extractor.FileAccessReady
	if !loggedIn {
		accessState = extractor.FileAccessLoginRequired
	}
	nextPage := 0
	if firstPage.HasMore {
		nextPage = 2
	}

	return &extractor.MediaInfo{
		ID:            target.shortID,
		SiteID:        SiteID,
		Title:         sess.title,
		SourceURL:     target.source,
		Type:          extractor.MediaTypeFile,
		UsedAccountID: resolvedAccID,
		IsAnonymous:   !loggedIn,
		FileShare: &extractor.FileShareWork{
			SiteID:      SiteID,
			ShareID:     target.shortID,
			Title:       sess.title,
			RootID:      rootDirID,
			SourceURL:   target.source,
			NeedsLogin:  !loggedIn,
			AccessState: accessState,
			Items:       firstPage.Items,
			Total:       firstPage.Total,
			HasMore:     firstPage.HasMore,
			NextPage:    nextPage,
		},
	}, nil
}

// ListShareDirectory 浏览指定目录的单个分页。
func (e *Extractor) ListShareDirectory(ctx context.Context, rawURL, passcode, accountID, parentID string, page int) (*extractor.FileDirectoryPage, error) {
	sess, firstPage, client, _, _, err := e.ensureShareSession(ctx, rawURL, passcode, accountID)
	if err != nil {
		return nil, err
	}
	dir := strings.TrimSpace(parentID)
	if (dir == "" || dir == "0" || dir == rootDirID) && page <= 1 && firstPage != nil {
		return firstPage, nil
	}
	_, dirPage, err := e.fetchSharePage(ctx, client, sess, dir, page)
	return dirPage, err
}

// ExpandFileSelections 将用户勾选的文件与目录展开为经服务端核验的有序文件列表。
func (e *Extractor) ExpandFileSelections(ctx context.Context, rawURL, passcode, accountID string, selections []extractor.FileSelection) ([]extractor.FileItem, error) {
	if len(selections) == 0 {
		return nil, fmt.Errorf("%w：未选择任何文件或文件夹", extractor.ErrInvalidURL)
	}
	sess, firstPage, client, _, _, err := e.ensureShareSession(ctx, rawURL, passcode, accountID)
	if err != nil {
		return nil, err
	}

	dirCache := make(map[string][]extractor.FileItem)
	listAllInDir := func(dirID string) ([]extractor.FileItem, error) {
		normDir := strings.TrimSpace(dirID)
		if normDir == "" || normDir == "0" {
			normDir = rootDirID
		}
		if cached, ok := dirCache[normDir]; ok {
			return cached, nil
		}
		var all []extractor.FileItem
		for p := 1; p <= maxPagesPerDir; p++ {
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			var pageRes *extractor.FileDirectoryPage
			if normDir == rootDirID && p == 1 && firstPage != nil {
				pageRes = firstPage
			} else {
				_, pageRes, err = e.fetchSharePage(ctx, client, sess, normDir, p)
				if err != nil {
					return nil, err
				}
			}
			all = append(all, pageRes.Items...)
			if !pageRes.HasMore {
				break
			}
		}
		dirCache[normDir] = all
		return all, nil
	}

	var result []extractor.FileItem
	seenFiles := make(map[string]struct{})
	visitedDirs := make(map[string]struct{})

	appendVerifiedFile := func(item extractor.FileItem, prefixSegs []string) error {
		if _, dup := seenFiles[item.ID]; dup {
			return nil
		}
		if len(result) >= maxExpandFiles {
			return fmt.Errorf("%w：单次下载文件数超过上限（%d）", extractor.ErrAPIDenied, maxExpandFiles)
		}
		safeName := fsutil.SanitizeSegment(item.Name, "file_"+item.ID)
		segs := append(append([]string(nil), prefixSegs...), safeName)
		relPath := strings.Join(segs, "/")
		cleanRel, err := fsutil.ValidateLogicalRelativePath(relPath)
		if err != nil {
			return fmt.Errorf("%w：非法逻辑相对路径", extractor.ErrAPIDenied)
		}
		item.RelativePath = cleanRel
		seenFiles[item.ID] = struct{}{}
		result = append(result, item)
		return nil
	}

	var walkDir func(dirID string, prefixSegs []string, depth int) error
	walkDir = func(dirID string, prefixSegs []string, depth int) error {
		if depth > maxExpandDepth {
			return fmt.Errorf("%w：文件夹嵌套层级超过限制（%d）", extractor.ErrAPIDenied, maxExpandDepth)
		}
		if _, seen := visitedDirs[dirID]; seen {
			return nil
		}
		visitedDirs[dirID] = struct{}{}

		entries, err := listAllInDir(dirID)
		if err != nil {
			return err
		}
		for _, entry := range entries {
			if entry.Kind == extractor.FileKindDirectory {
				seg := fsutil.SanitizeSegment(entry.Name, "folder")
				if err := walkDir(entry.ID, append(append([]string(nil), prefixSegs...), seg), depth+1); err != nil {
					return err
				}
			} else {
				if err := appendVerifiedFile(entry, prefixSegs); err != nil {
					return err
				}
			}
		}
		return nil
	}

	for _, sel := range selections {
		selID := strings.TrimSpace(sel.ID)
		if selID == "" {
			continue
		}
		parentDir := strings.TrimSpace(sel.ParentID)
		if parentDir == "" || parentDir == "0" {
			parentDir = rootDirID
		}
		entries, err := listAllInDir(parentDir)
		if err != nil {
			return nil, err
		}
		var matched *extractor.FileItem
		for i := range entries {
			if entries[i].ID == selID {
				matched = &entries[i]
				break
			}
		}
		if matched == nil {
			return nil, fmt.Errorf("%w：所选项目不在当前分享目录中", extractor.ErrResourceExpired)
		}

		// 若从子目录中直接选择，先剥离分享者私有的隐藏祖先前缀，仅保留分享内可见目录层级。
		var basePrefix []string
		if parentDir != rootDirID {
			visibleParent := parentDir
			if sess.rootHiddenPrefix != "" && strings.HasPrefix(visibleParent, sess.rootHiddenPrefix+"/") {
				visibleParent = strings.TrimPrefix(visibleParent, sess.rootHiddenPrefix)
			}
			for _, rawSeg := range strings.Split(strings.Trim(visibleParent, "/"), "/") {
				if clean := fsutil.SanitizeSegment(rawSeg, ""); clean != "" {
					basePrefix = append(basePrefix, clean)
				}
			}
		}
		if matched.Kind == extractor.FileKindDirectory {
			seg := fsutil.SanitizeSegment(matched.Name, "folder")
			if err := walkDir(matched.ID, append(basePrefix, seg), 1); err != nil {
				return nil, err
			}
		} else {
			if err := appendVerifiedFile(*matched, basePrefix); err != nil {
				return nil, err
			}
		}
	}

	if len(result) == 0 {
		return nil, fmt.Errorf("%w：所选目录中没有可下载的文件", extractor.ErrResourceExpired)
	}
	return result, nil
}

// ResolveFileDownload 解析单文件的真实下载计划：本人分享直取，他人分享在授权后通过独立临时目录转存并获取官方下载链接。
func (e *Extractor) ResolveFileDownload(
	ctx context.Context,
	rawURL, accountID string,
	file extractor.FileItem,
	opts extractor.FileDownloadOptions,
) (*extractor.FileDownloadPlan, *http.Client, error) {
	sess, _, client, loggedIn, resolvedAccID, err := e.ensureShareSession(ctx, rawURL, opts.Passcode, accountID)
	if err != nil {
		return nil, nil, err
	}
	if !loggedIn {
		return nil, nil, fmt.Errorf("%w：下载百度网盘文件需要先登录百度账号", extractor.ErrCredentialExpired)
	}

	bdstoken := e.resolveWebBDSToken(ctx, client, resolvedAccID)
	selfUK := e.accountUK(resolvedAccID)
	savedPath := ""
	savedFSID := ""
	tempDirPath := ""

	if selfUK > 0 && sess.uk > 0 && selfUK == sess.uk && strings.HasPrefix(file.ShareToken, "/") {
		// 本人分享链接：文件已在个人网盘中，无需临时转存
		savedPath = file.ShareToken
		savedFSID = file.ID
	} else {
		// 他人分享：须检查空间与临时中转开关，创建任务级独立临时子目录后转存
		totalBytes, freeBytes, quotaErr := e.fetchQuota(ctx, client)
		if quotaErr != nil {
			return nil, nil, quotaErr
		}
		if file.Size > 0 && totalBytes > 0 && freeBytes < file.Size {
			return nil, nil, extractor.ErrCloudCapacityExceeded
		}
		if !opts.ConfirmTransfer {
			return nil, nil, &extractor.TransferRequirement{
				TargetDirName: "/" + defaultTempTransferDir,
				RequiredBytes: file.Size,
				FreeBytes:     freeBytes,
				TotalBytes:    totalBytes,
			}
		}

		transferKey := fmt.Sprintf("%s\x00%s\x00%t\x00%s\x00%s", resolvedAccID, opts.TaskID, opts.CleanupTempTransfer, sess.shortID, file.ID)
		e.mu.Lock()
		cached, ok := e.transferred[transferKey]
		e.mu.Unlock()
		if ok && cached.savedPath != "" {
			savedPath = cached.savedPath
			savedFSID = cached.savedFSID
			tempDirPath = cached.tempDirPath
		} else {
			if sess.shareID == "" || sess.uk <= 0 {
				return nil, nil, fmt.Errorf("%w：缺少百度网盘分享元数据，请重新解析链接", extractor.ErrAPIDenied)
			}
			var trErr error
			savedFSID, savedPath, tempDirPath, trErr = e.transferFileToTempDir(ctx, client, bdstoken, resolvedAccID, opts.TaskID, sess, file)
			if trErr != nil {
				return nil, nil, trErr
			}
			e.mu.Lock()
			e.transferred[transferKey] = transferredEntry{
				savedFSID:   savedFSID,
				savedPath:   savedPath,
				tempDirPath: tempDirPath,
			}
			e.mu.Unlock()
		}
	}

	dlURL, err := e.resolvePersonalDownloadURL(ctx, client, bdstoken, savedPath, savedFSID)
	if err != nil {
		return nil, nil, err
	}

	dlClient := e.buildDownloadClient(client)
	return &extractor.FileDownloadPlan{
		File: file,
		URL:  dlURL,
		Headers: map[string]string{
			"User-Agent": defaultDownloadUA,
			"Referer":    e.panBase + "/disk/main",
		},
		Size:               file.Size,
		SupportsRange:      true,
		TransferredFID:     savedFSID,
		TempTransferDirFID: tempDirPath,
	}, dlClient, nil
}

func (e *Extractor) fetchQuota(ctx context.Context, client *http.Client) (total, free int64, err error) {
	raw, status, err := e.doRequest(ctx, client, http.MethodGet, e.panBase+"/api/quota?checkrecycle=1", nil, e.panBase+"/disk/main", "")
	if err != nil {
		return 0, 0, err
	}
	var reply struct {
		Errno flexInt64 `json:"errno"`
		Total flexInt64 `json:"total"`
		Used  flexInt64 `json:"used"`
	}
	if json.Unmarshal(raw, &reply) != nil {
		return 0, 0, fmt.Errorf("%w：查询百度网盘容量返回非预期响应（HTTP %d）", extractor.ErrAPIDenied, status)
	}
	if reply.Errno != 0 {
		return 0, 0, classifyBaiduErrno(int(reply.Errno), true)
	}
	free = int64(reply.Total) - int64(reply.Used)
	if free < 0 {
		free = 0
	}
	return int64(reply.Total), free, nil
}

func (e *Extractor) createDir(ctx context.Context, client *http.Client, bdstoken, dirPath string, ignoreExists bool) error {
	q := url.Values{
		"a":          {"commit"},
		"channel":    {"chunlei"},
		"web":        {"1"},
		"app_id":     {defaultAppID},
		"clienttype": {"0"},
	}
	if bdstoken != "" {
		q.Set("bdstoken", bdstoken)
	}
	form := url.Values{
		"path":       {dirPath},
		"isdir":      {"1"},
		"size":       {"0"},
		"block_list": {"[]"},
		"rtype":      {"0"},
	}
	raw, status, err := e.doRequest(ctx, client, http.MethodPost, e.panBase+"/api/create?"+q.Encode(), form, e.panBase+"/disk/main", "")
	if err != nil {
		return err
	}
	var reply struct {
		Errno int `json:"errno"`
	}
	if json.Unmarshal(raw, &reply) != nil {
		return fmt.Errorf("%w：创建百度网盘临时目录返回非预期响应（HTTP %d）", extractor.ErrAPIDenied, status)
	}
	if reply.Errno == 0 || (ignoreExists && (reply.Errno == -8 || reply.Errno == 12)) {
		return nil
	}
	return classifyBaiduErrno(reply.Errno, true)
}

func randomSubdirSuffix() string {
	var b [4]byte
	_, _ = rand.Read(b[:])
	return fmt.Sprintf("tr_%d_%s", time.Now().UnixMilli(), hex.EncodeToString(b[:]))
}

func (e *Extractor) transferFileToTempDir(
	ctx context.Context,
	client *http.Client,
	bdstoken, accountID, taskID string,
	sess *shareSession,
	file extractor.FileItem,
) (savedFSID, savedPath, tempDirPath string, err error) {
	rootTemp := "/" + defaultTempTransferDir
	if err := e.createDir(ctx, client, bdstoken, rootTemp, true); err != nil {
		return "", "", "", fmt.Errorf("准备百度网盘临时中转目录失败: %w", err)
	}

	tempDirPath = rootTemp + "/" + randomSubdirSuffix()
	if err := e.createDir(ctx, client, bdstoken, tempDirPath, false); err != nil {
		return "", "", "", fmt.Errorf("创建百度网盘任务临时子目录失败: %w", err)
	}

	e.mu.Lock()
	e.createdTempDirs[tempDirPath] = tempDirOwnership{
		accountID: accountID,
		taskID:    taskID,
		shareID:   sess.shortID,
		fileID:    file.ID,
		state:     tempDirActive,
	}
	e.mu.Unlock()

	q := url.Values{
		"shareid":    {sess.shareID},
		"from":       {strconv.FormatInt(sess.uk, 10)},
		"ondup":      {"newcopy"},
		"async":      {"0"},
		"channel":    {"chunlei"},
		"web":        {"1"},
		"app_id":     {defaultAppID},
		"clienttype": {"0"},
	}
	if bdstoken != "" {
		q.Set("bdstoken", bdstoken)
	}
	if sess.sekey != "" {
		q.Set("sekey", sess.sekey)
	}
	form := url.Values{
		"fsidlist": {"[" + file.ID + "]"},
		"path":     {tempDirPath},
	}
	referer := e.panBase + "/s/1" + sess.shortID
	raw, status, reqErr := e.doRequest(ctx, client, http.MethodPost, e.panBase+"/share/transfer?"+q.Encode(), form, referer, sess.rawRandsk)
	if reqErr != nil {
		_ = e.CleanupTransfer(context.Background(), accountID, tempDirPath)
		return "", "", "", reqErr
	}

	var reply struct {
		Errno flexInt64 `json:"errno"`
		Extra struct {
			List []struct {
				From     string    `json:"from"`
				FromFSID flexInt64 `json:"from_fs_id"`
				To       string    `json:"to"`
				ToFSID   flexInt64 `json:"to_fs_id"`
			} `json:"list"`
		} `json:"extra"`
	}
	if json.Unmarshal(raw, &reply) != nil {
		_ = e.CleanupTransfer(context.Background(), accountID, tempDirPath)
		return "", "", "", fmt.Errorf("%w：百度网盘临时转存返回非预期响应（HTTP %d）", extractor.ErrAPIDenied, status)
	}
	if reply.Errno != 0 {
		_ = e.CleanupTransfer(context.Background(), accountID, tempDirPath)
		return "", "", "", classifyBaiduErrno(int(reply.Errno), true)
	}
	if len(reply.Extra.List) == 0 || strings.TrimSpace(reply.Extra.List[0].To) == "" {
		_ = e.CleanupTransfer(context.Background(), accountID, tempDirPath)
		return "", "", "", fmt.Errorf("%w：百度网盘临时转存未返回目标文件路径", extractor.ErrAPIDenied)
	}

	savedPath = strings.TrimSpace(reply.Extra.List[0].To)
	if !strings.HasPrefix(savedPath, tempDirPath+"/") {
		_ = e.CleanupTransfer(context.Background(), accountID, tempDirPath)
		return "", "", "", fmt.Errorf("%w：百度网盘返回的转存路径超出临时隔离目录", extractor.ErrAPIDenied)
	}
	if reply.Extra.List[0].ToFSID > 0 {
		savedFSID = strconv.FormatInt(int64(reply.Extra.List[0].ToFSID), 10)
	}
	return savedFSID, savedPath, tempDirPath, nil
}

func (e *Extractor) isTrustedDownloadURL(rawURL string) bool {
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil || u.Host == "" {
		return false
	}
	if e.allowAnyHost && (u.Scheme == "http" || u.Scheme == "https") {
		return true
	}
	return u.Scheme == "https" && isBaiduDownloadHost(u.Hostname())
}

func (e *Extractor) resolvePersonalDownloadURL(ctx context.Context, client *http.Client, bdstoken, savedPath, savedFSID string) (string, error) {
	// 1. 主路线：官方 PCS locatedownload 接口
	if savedPath != "" {
		q := url.Values{
			"method":     {"locatedownload"},
			"ver":        {"2.0"},
			"check_blue": {"1"},
			"esl":        {"1"},
			"dtype":      {"0"},
			"ehps":       {"1"},
			"path":       {savedPath},
			"app_id":     {defaultAppID},
			"clienttype": {"1"},
		}
		if bdstoken != "" {
			q.Set("bdstoken", bdstoken)
		}
		if raw, _, err := e.doRequest(ctx, client, http.MethodGet, e.pcsBase+"/rest/2.0/pcs/file?"+q.Encode(), nil, e.panBase+"/disk/main", ""); err == nil {
			var reply struct {
				ErrorCode int `json:"error_code"`
				URLs      []struct {
					URL string `json:"url"`
				} `json:"urls"`
				Server []string `json:"server"`
				Path   string   `json:"path"`
			}
			if json.Unmarshal(raw, &reply) == nil && reply.ErrorCode == 0 {
				for _, item := range reply.URLs {
					candidate := strings.TrimSpace(item.URL)
					if e.isTrustedDownloadURL(candidate) {
						return candidate, nil
					}
				}
				if len(reply.Server) > 0 && strings.TrimSpace(reply.Path) != "" {
					scheme := "https://"
					if e.allowAnyHost && strings.HasPrefix(e.pcsBase, "http://") {
						scheme = "http://"
					}
					candidate := scheme + strings.TrimSpace(reply.Server[0]) + reply.Path
					if e.isTrustedDownloadURL(candidate) {
						return candidate, nil
					}
				}
			}
		}
	}

	// 2. 备选路线 A：官方 xpan/multimedia?method=filemetas&dlink=1（2026 实测网页登录态可用）
	if savedFSID != "" {
		xq := url.Values{
			"method": {"filemetas"},
			"dlink":  {"1"},
			"fsids":  {"[" + savedFSID + "]"},
		}
		if raw, status, err := e.doRequest(ctx, client, http.MethodGet, e.panBase+"/rest/2.0/xpan/multimedia?"+xq.Encode(), nil, e.panBase+"/disk/main", ""); err == nil && status == http.StatusOK {
			var reply struct {
				Errno flexInt64 `json:"errno"`
				List  []struct {
					Dlink string `json:"dlink"`
				} `json:"list"`
			}
			if json.Unmarshal(raw, &reply) == nil && reply.Errno == 0 {
				for _, item := range reply.List {
					candidate := strings.TrimSpace(item.Dlink)
					if e.isTrustedDownloadURL(candidate) {
						return candidate, nil
					}
				}
			}
		}
	}

	// 3. 备选路线 B：官方 /api/filemetas?dlink=1 接口
	if savedFSID != "" {
		q := url.Values{
			"dlink":      {"1"},
			"fsids":      {"[" + savedFSID + "]"},
			"channel":    {"chunlei"},
			"web":        {"1"},
			"app_id":     {defaultAppID},
			"clienttype": {"0"},
		}
		if bdstoken != "" {
			q.Set("bdstoken", bdstoken)
		}
		raw, status, err := e.doRequest(ctx, client, http.MethodGet, e.panBase+"/api/filemetas?"+q.Encode(), nil, e.panBase+"/disk/main", "")
		if err != nil {
			return "", err
		}
		var reply struct {
			Errno flexInt64 `json:"errno"`
			Info  []struct {
				Dlink string `json:"dlink"`
			} `json:"info"`
		}
		if json.Unmarshal(raw, &reply) != nil {
			return "", fmt.Errorf("%w：获取百度网盘下载链接返回非预期响应（HTTP %d）", extractor.ErrAPIDenied, status)
		}
		if reply.Errno != 0 {
			return "", classifyBaiduErrno(int(reply.Errno), true)
		}
		for _, item := range reply.Info {
			candidate := strings.TrimSpace(item.Dlink)
			if e.isTrustedDownloadURL(candidate) {
				return candidate, nil
			}
		}
	}

	return "", fmt.Errorf("%w：未获取到受信任的百度网盘官方下载地址", extractor.ErrAPIDenied)
}

type baiduDownloadJar struct {
	base         http.CookieJar
	allowAnyHost bool
}

func (j *baiduDownloadJar) SetCookies(u *url.URL, cookies []*http.Cookie) {
	if j.base == nil || u == nil {
		return
	}
	if j.allowAnyHost || isBaiduDownloadHost(u.Hostname()) {
		j.base.SetCookies(u, cookies)
	}
}

func (j *baiduDownloadJar) Cookies(u *url.URL) []*http.Cookie {
	if j.base == nil || u == nil {
		return nil
	}
	if !j.allowAnyHost && !isBaiduDownloadHost(u.Hostname()) {
		return nil
	}
	return j.base.Cookies(u)
}

func (e *Extractor) buildDownloadClient(base *http.Client) *http.Client {
	cp := *base
	cp.Timeout = 0 // 大文件流式下载由上下文取消控制，避免命中 API 超时
	cp.Jar = &baiduDownloadJar{base: base.Jar, allowAnyHost: e.allowAnyHost}
	return &cp
}

// CleanupTransfer 严格校验归属与临时目录前缀后，仅删除本次任务创建的独立临时子目录。
func (e *Extractor) CleanupTransfer(ctx context.Context, accountID, tempDirPath string) error {
	tempDirPath = strings.TrimSpace(tempDirPath)
	expectedPrefix := "/" + defaultTempTransferDir + "/tr_"
	if tempDirPath == "" || !strings.HasPrefix(tempDirPath, expectedPrefix) {
		return fmt.Errorf("%w：拒绝清理非本次任务创建的百度网盘临时目录", extractor.ErrAPIDenied)
	}

	client, loggedIn, resolvedAccID, err := e.httpClient(accountID)
	if err != nil {
		return err
	}
	if !loggedIn {
		return fmt.Errorf("%w：清理百度网盘临时目录需要有效登录会话", extractor.ErrCredentialExpired)
	}

	e.mu.Lock()
	owner, exists := e.createdTempDirs[tempDirPath]
	if !exists || owner.accountID != resolvedAccID {
		e.mu.Unlock()
		return fmt.Errorf("%w：拒绝跨账号或清理未登记的百度网盘临时目录", extractor.ErrAPIDenied)
	}
	owner.state = tempDirCleaning
	e.createdTempDirs[tempDirPath] = owner
	e.mu.Unlock()

	if ctx == nil {
		ctx = context.Background()
	}
	cleanCtx, cancel := context.WithTimeout(ctx, e.cleanupTimeout)
	defer cancel()

	bdstoken := e.resolveWebBDSToken(cleanCtx, client, resolvedAccID)
	fileListJSON, err := json.Marshal([]string{tempDirPath})
	if err != nil {
		return err
	}

	q := url.Values{
		"opera":      {"delete"},
		"async":      {"0"},
		"onnest":     {"fail"},
		"channel":    {"chunlei"},
		"web":        {"1"},
		"app_id":     {defaultAppID},
		"clienttype": {"0"},
	}
	if bdstoken != "" {
		q.Set("bdstoken", bdstoken)
	}
	form := url.Values{
		"filelist": {string(fileListJSON)},
	}

	var lastErr error
	for attempt := 0; attempt < 3; attempt++ {
		if cleanCtx.Err() != nil {
			lastErr = cleanCtx.Err()
			break
		}
		raw, status, reqErr := e.doRequest(cleanCtx, client, http.MethodPost, e.panBase+"/api/filemanager?"+q.Encode(), form, e.panBase+"/disk/main", "")
		if reqErr == nil {
			var reply struct {
				Errno int `json:"errno"`
			}
			if json.Unmarshal(raw, &reply) == nil && (reply.Errno == 0 || reply.Errno == -9) {
				e.mu.Lock()
				delete(e.createdTempDirs, tempDirPath)
				for k, entry := range e.transferred {
					if entry.tempDirPath == tempDirPath {
						delete(e.transferred, k)
					}
				}
				e.mu.Unlock()
				return nil
			}
			if json.Unmarshal(raw, &reply) == nil {
				lastErr = classifyBaiduErrno(reply.Errno, true)
			} else {
				lastErr = fmt.Errorf("%w：删除百度临时目录返回非预期响应（HTTP %d）", extractor.ErrAPIDenied, status)
			}
		} else {
			lastErr = reqErr
		}
		if attempt < 2 {
			select {
			case <-cleanCtx.Done():
				lastErr = cleanCtx.Err()
			case <-time.After(e.cleanupRetryDelay):
			}
		}
	}

	e.mu.Lock()
	if cur, ok := e.createdTempDirs[tempDirPath]; ok {
		cur.state = tempDirFailed
		e.createdTempDirs[tempDirPath] = cur
	}
	e.mu.Unlock()
	return fmt.Errorf("清理百度网盘临时副本失败: %w", lastErr)
}
