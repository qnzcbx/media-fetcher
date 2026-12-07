package auth

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	persistentjar "media-fetcher/pkg/cookiejar"
)

const (
	baiduPassportBase   = "https://passport.baidu.com"
	baiduPanBase        = "https://pan.baidu.com"
	baiduQRWebUA        = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36"
	baiduQRLifetime     = 5 * time.Minute
	baiduUnicastTimeout = 35 * time.Second
	maxBaiduQRImageSize = 512 << 10
)

var pngMagicHeader = []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n'}

type baiduQRAttempt struct {
	mu          sync.Mutex
	sign        string
	jar         *cookiejar.Jar
	createdAt   time.Time
	cancel      context.CancelFunc
	state       QRLoginState
	message     string
	rawCode     int
	accountInfo *SafeAccount
	errText     string
}

func (a *baiduQRAttempt) snapshot() PollResult {
	a.mu.Lock()
	defer a.mu.Unlock()
	res := PollResult{
		State:   a.state,
		Message: a.message,
		RawCode: a.rawCode,
	}
	if a.accountInfo != nil {
		cp := *a.accountInfo
		res.AccountInfo = &cp
	}
	return res
}

func (a *baiduQRAttempt) setState(state QRLoginState, message string, rawCode int, acc *SafeAccount) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.state = state
	a.message = message
	a.rawCode = rawCode
	a.accountInfo = acc
}

// BaiduQRLoginCoordinator 协调百度网盘官方 Passport 二维码扫码登录（纯 HTTP，无需浏览器运行时）。
type BaiduQRLoginCoordinator struct {
	passportBase string
	panBase      string
	credService  *CredentialService
	transport    http.RoundTripper
	pollDelay    time.Duration

	mu       sync.Mutex
	attempts map[string]*baiduQRAttempt
}

func NewBaiduQRLoginCoordinator(credService *CredentialService) *BaiduQRLoginCoordinator {
	var tr http.RoundTripper = http.DefaultTransport
	if credService != nil {
		tr = credService.transport()
	}
	return &BaiduQRLoginCoordinator{
		passportBase: baiduPassportBase,
		panBase:      baiduPanBase,
		credService:  credService,
		transport:    tr,
		pollDelay:    250 * time.Millisecond,
		attempts:     make(map[string]*baiduQRAttempt),
	}
}

// SetBaseURLs 仅供单元测试重定向到本地可控 Mock 服务。
func (c *BaiduQRLoginCoordinator) SetBaseURLs(passportBase, panBase string) {
	c.passportBase = strings.TrimRight(passportBase, "/")
	c.panBase = strings.TrimRight(panBase, "/")
	c.pollDelay = 10 * time.Millisecond
}

// Close 取消所有进行中的长轮询协程。
func (c *BaiduQRLoginCoordinator) Close() {
	c.mu.Lock()
	defer c.mu.Unlock()
	for k, a := range c.attempts {
		if a.cancel != nil {
			a.cancel()
		}
		delete(c.attempts, k)
	}
}

func newBaiduGID() string {
	var b [16]byte
	_, _ = rand.Read(b[:])
	b[6] = (b[6] & 0x0f) | 0x40
	b[8] = (b[8] & 0x3f) | 0x80
	return strings.ToUpper(fmt.Sprintf(
		"%08x-%04x-%04x-%04x-%012x",
		b[0:4], b[4:6], b[6:8], b[8:10], b[10:16],
	))
}

func (c *BaiduQRLoginCoordinator) pruneExpiredLocked() {
	now := time.Now()
	for k, a := range c.attempts {
		if now.Sub(a.createdAt) > baiduQRLifetime+time.Minute {
			if a.cancel != nil {
				a.cancel()
			}
			delete(c.attempts, k)
		}
	}
}

func (c *BaiduQRLoginCoordinator) httpClient(jar *cookiejar.Jar, timeout time.Duration, followTrusted bool) *http.Client {
	return &http.Client{
		Transport: c.transport,
		Jar:       jar,
		Timeout:   timeout,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if !followTrusted {
				return http.ErrUseLastResponse
			}
			if len(via) >= 6 {
				return fmt.Errorf("baidu auth: 重定向次数过多")
			}
			if !isHostTrustedForSite("baidu", req.URL.Hostname()) {
				req.Header.Del("Cookie")
				req.Header.Del("Authorization")
				return http.ErrUseLastResponse
			}
			return nil
		},
	}
}

// GenerateQRCode 向百度官方 Passport 服务申请二维码，并启动受控长轮询会话。
func (c *BaiduQRLoginCoordinator) GenerateQRCode(ctx context.Context) (*QRCodeSession, error) {
	jar, _ := cookiejar.New(nil)
	client := c.httpClient(jar, 15*time.Second, false)

	nowMS := strconv.FormatInt(time.Now().UnixMilli(), 10)
	q := url.Values{
		"lp":          {"pc"},
		"qrloginfrom": {"pc"},
		"gid":         {newBaiduGID()},
		"apiver":      {"v3"},
		"tt":          {nowMS},
		"tpl":         {"netdisk"},
	}
	reqURL := c.passportBase + "/v2/api/getqrcode?" + q.Encode()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, reqURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", baiduQRWebUA)
	req.Header.Set("Referer", c.panBase+"/")
	req.Header.Set("Accept", "application/json, text/plain, */*")

	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("baidu qrcode: 请求官方二维码接口失败: %w", err)
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return nil, err
	}
	var reply struct {
		Errno  int    `json:"errno"`
		Sign   string `json:"sign"`
		ImgURL string `json:"imgurl"`
	}
	if err := json.Unmarshal(body, &reply); err != nil {
		return nil, fmt.Errorf("baidu qrcode: 响应解析失败: %w", err)
	}
	sign := strings.TrimSpace(reply.Sign)
	if reply.Errno != 0 || sign == "" {
		return nil, fmt.Errorf("baidu qrcode: 申请二维码失败 (errno=%d)", reply.Errno)
	}

	imageDataURL := c.fetchQRImageDataURL(ctx, client, reply.ImgURL, sign)

	pollCtx, cancel := context.WithTimeout(context.Background(), baiduQRLifetime)
	attempt := &baiduQRAttempt{
		sign:      sign,
		jar:       jar,
		createdAt: time.Now(),
		cancel:    cancel,
		state:     QRStateWaiting,
		message:   "等待百度网盘 / 百度 App 扫码",
	}

	c.mu.Lock()
	c.pruneExpiredLocked()
	c.attempts[sign] = attempt
	c.mu.Unlock()

	go c.runUnicastLoop(pollCtx, attempt)

	// 官方手机端扫码确认目标链接（用于 CLI 终端二维码渲染与回退展示）
	qrTargetURL := "https://wappass.baidu.com/wp/?qrlogin&" + url.Values{
		"sign":        {sign},
		"lp":          {"pc"},
		"qrloginfrom": {"pc"},
	}.Encode()

	return &QRCodeSession{
		QRCodeKey:    sign,
		URL:          qrTargetURL,
		ImageDataURL: imageDataURL,
		State:        QRStateWaiting,
		Message:      "等待百度网盘 / 百度 App 扫码",
		CreatedAt:    attempt.createdAt,
	}, nil
}

func (c *BaiduQRLoginCoordinator) fetchQRImageDataURL(ctx context.Context, client *http.Client, rawImgURL, sign string) string {
	passportParsed, err := url.Parse(c.passportBase)
	if err != nil {
		return ""
	}
	target := strings.TrimSpace(rawImgURL)
	if target == "" {
		target = c.passportBase + "/v2/api/qrcode?" + url.Values{
			"sign":        {sign},
			"lp":          {"pc"},
			"qrloginfrom": {"pc"},
		}.Encode()
	} else {
		if !strings.HasPrefix(target, "http://") && !strings.HasPrefix(target, "https://") {
			target = "https://" + strings.TrimLeft(target, "/")
		}
		parsed, err := url.Parse(target)
		if err != nil {
			return ""
		}
		host := strings.ToLower(parsed.Hostname())
		if !strings.EqualFold(host, passportParsed.Hostname()) {
			// 在本地单元测试覆盖 passportBase 时，重写至同一本地测试服务；生产环境仅允许官方 passport.baidu.com
			if isLoopback(passportParsed.Hostname()) && host == "passport.baidu.com" {
				parsed.Scheme = passportParsed.Scheme
				parsed.Host = passportParsed.Host
				target = parsed.String()
			} else {
				return ""
			}
		}
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
	if err != nil {
		return ""
	}
	req.Header.Set("User-Agent", baiduQRWebUA)
	req.Header.Set("Referer", c.panBase+"/")

	resp, err := client.Do(req)
	if err != nil {
		return ""
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return ""
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxBaiduQRImageSize+1))
	if err != nil || len(raw) == 0 || len(raw) > maxBaiduQRImageSize {
		return ""
	}
	if !bytes.HasPrefix(raw, pngMagicHeader) {
		return ""
	}
	return "data:image/png;base64," + base64.StdEncoding.EncodeToString(raw)
}

func (c *BaiduQRLoginCoordinator) runUnicastLoop(ctx context.Context, attempt *baiduQRAttempt) {
	defer func() {
		if attempt.cancel != nil {
			attempt.cancel()
		}
	}()
	client := c.httpClient(attempt.jar, baiduUnicastTimeout, false)

	for {
		if ctx.Err() != nil {
			attempt.mu.Lock()
			if attempt.state == QRStateWaiting || attempt.state == QRStateScanned {
				attempt.state = QRStateExpired
				attempt.message = "二维码已过期，请重新获取"
			}
			attempt.mu.Unlock()
			return
		}

		nowMS := strconv.FormatInt(time.Now().UnixMilli(), 10)
		q := url.Values{
			"channel_id": {attempt.sign},
			"tpl":        {"netdisk"},
			"apiver":     {"v3"},
			"tt":         {nowMS},
			"_":          {nowMS},
		}
		reqURL := c.passportBase + "/channel/unicast?" + q.Encode()
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, reqURL, nil)
		if err != nil {
			attempt.setState(QRStateFailed, "构造百度扫码轮询请求失败", -1, nil)
			return
		}
		req.Header.Set("User-Agent", baiduQRWebUA)
		req.Header.Set("Referer", c.panBase+"/")
		req.Header.Set("Accept", "application/json, text/plain, */*")

		resp, err := client.Do(req)
		if err != nil {
			if ctx.Err() != nil {
				continue
			}
			select {
			case <-ctx.Done():
				continue
			case <-time.After(c.pollDelay):
				continue
			}
		}

		body, readErr := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
		resp.Body.Close()
		if readErr != nil {
			continue
		}

		var env struct {
			Errno    int             `json:"errno"`
			ChannelV json.RawMessage `json:"channel_v"`
		}
		if json.Unmarshal(body, &env) != nil {
			select {
			case <-ctx.Done():
				continue
			case <-time.After(c.pollDelay):
				continue
			}
		}

		switch env.Errno {
		case 1:
			// 长轮询超时，二维码依然有效，继续等待
			continue
		case 2:
			attempt.setState(QRStateExpired, "二维码已过期，请重新获取", env.Errno, nil)
			return
		case 0:
			status, tokenV, ok := parseBaiduChannelV(env.ChannelV)
			if !ok {
				continue
			}
			switch status {
			case 1:
				attempt.setState(QRStateScanned, "已扫码，请在手机端确认登录", status, nil)
			case 2:
				attempt.setState(QRStateExpired, "已取消扫码登录，请重新获取二维码", status, nil)
				return
			case 0:
				tokenV = strings.TrimSpace(tokenV)
				if tokenV == "" {
					attempt.setState(QRStateFailed, "百度未返回有效登录票据，请重新扫码", status, nil)
					return
				}
				acc, err := c.exchangeBDUSS(ctx, attempt.jar, tokenV)
				if err != nil {
					attempt.setState(QRStateFailed, err.Error(), status, nil)
					return
				}
				attempt.setState(QRStateConfirmed, "百度网盘账号登录成功", 0, acc)
				return
			}
		default:
			attempt.setState(QRStateFailed, fmt.Sprintf("百度扫码状态异常 (errno=%d)", env.Errno), env.Errno, nil)
			return
		}
	}
}

func parseBaiduChannelV(raw json.RawMessage) (status int, tokenV string, ok bool) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return 0, "", false
	}
	if trimmed[0] == '"' {
		var inner string
		if err := json.Unmarshal(trimmed, &inner); err != nil {
			return 0, "", false
		}
		trimmed = []byte(strings.TrimSpace(inner))
	}
	var payload struct {
		Status int    `json:"status"`
		V      string `json:"v"`
	}
	if err := json.Unmarshal(trimmed, &payload); err != nil {
		return 0, "", false
	}
	return payload.Status, payload.V, true
}

// PollStatus 读取百度扫码会话的当前状态快照（非阻塞）。
func (c *BaiduQRLoginCoordinator) PollStatus(ctx context.Context, sign string) (*PollResult, error) {
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	sign = strings.TrimSpace(sign)
	if sign == "" {
		return &PollResult{State: QRStateFailed, Message: "缺少二维码会话令牌"}, nil
	}

	c.mu.Lock()
	attempt := c.attempts[sign]
	c.mu.Unlock()
	if attempt == nil {
		return &PollResult{State: QRStateExpired, Message: "二维码会话不存在或已过期，请重新获取"}, nil
	}

	snap := attempt.snapshot()
	if snap.State == QRStateConfirmed || snap.State == QRStateExpired || snap.State == QRStateFailed {
		c.mu.Lock()
		if cur, ok := c.attempts[sign]; ok && cur == attempt {
			if cur.cancel != nil {
				cur.cancel()
			}
			delete(c.attempts, sign)
		}
		c.mu.Unlock()
		return &snap, nil
	}

	if time.Since(attempt.createdAt) >= baiduQRLifetime {
		c.mu.Lock()
		if cur, ok := c.attempts[sign]; ok && cur == attempt {
			if cur.cancel != nil {
				cur.cancel()
			}
			delete(c.attempts, sign)
		}
		c.mu.Unlock()
		return &PollResult{State: QRStateExpired, Message: "二维码已过期，请重新获取"}, nil
	}

	return &snap, nil
}

func (c *BaiduQRLoginCoordinator) exchangeBDUSS(ctx context.Context, tempJar *cookiejar.Jar, tokenV string) (*SafeAccount, error) {
	client := c.httpClient(tempJar, 20*time.Second, true)

	// 1. 使用扫码确认返回的临时票据换取 BDUSS 会话 Cookie。
	nowMS := strconv.FormatInt(time.Now().UnixMilli(), 10)
	loginQ := url.Values{
		"v":            {nowMS},
		"bduss":        {tokenV},
		"u":            {c.panBase + "/disk/main"},
		"loginVersion": {"v4"},
		"qrcode":       {"1"},
		"tpl":          {"netdisk"},
		"apiver":       {"v3"},
		"tt":           {nowMS},
	}
	loginReq, err := http.NewRequestWithContext(ctx, http.MethodGet, c.passportBase+"/v3/login/main/qrbdusslogin?"+loginQ.Encode(), nil)
	if err != nil {
		return nil, err
	}
	loginReq.Header.Set("User-Agent", baiduQRWebUA)
	loginReq.Header.Set("Referer", c.panBase+"/")

	loginResp, err := client.Do(loginReq)
	if err != nil {
		return nil, fmt.Errorf("百度网盘换取登录票据失败: %w", err)
	}
	_, _ = io.Copy(io.Discard, io.LimitReader(loginResp.Body, 1<<20))
	loginResp.Body.Close()

	// 2. 访问 pan.baidu.com/disk/main 补齐网盘域下的 STOKEN 会话 Cookie。
	warmReq, err := http.NewRequestWithContext(ctx, http.MethodGet, c.panBase+"/disk/main", nil)
	if err != nil {
		return nil, err
	}
	warmReq.Header.Set("User-Agent", baiduQRWebUA)
	warmReq.Header.Set("Referer", c.panBase+"/")
	if warmResp, err := client.Do(warmReq); err == nil {
		_, _ = io.Copy(io.Discard, io.LimitReader(warmResp.Body, 1<<20))
		warmResp.Body.Close()
	}

	// 3. 核验网盘用户信息（uk / 昵称 / 头像）。
	uinfoReq, err := http.NewRequestWithContext(ctx, http.MethodGet, c.panBase+"/rest/2.0/xpan/nas?method=uinfo", nil)
	if err != nil {
		return nil, err
	}
	uinfoReq.Header.Set("User-Agent", baiduQRWebUA)
	uinfoReq.Header.Set("Referer", c.panBase+"/disk/main")
	uinfoReq.Header.Set("Accept", "application/json, text/plain, */*")

	uinfoResp, err := client.Do(uinfoReq)
	if err != nil {
		return nil, fmt.Errorf("核验百度网盘账号信息失败: %w", err)
	}
	uinfoBytes, _ := io.ReadAll(io.LimitReader(uinfoResp.Body, 1<<20))
	uinfoResp.Body.Close()

	var uinfo struct {
		Errno       int    `json:"errno"`
		UK          int64  `json:"uk"`
		BaiduName   string `json:"baidu_name"`
		NetdiskName string `json:"netdisk_name"`
		AvatarURL   string `json:"avatar_url"`
	}
	if err := json.Unmarshal(uinfoBytes, &uinfo); err != nil || uinfo.Errno != 0 {
		return nil, fmt.Errorf("百度网盘登录校验未通过，请重新扫码")
	}

	passportParsed, _ := url.Parse(c.passportBase + "/")
	panParsed, _ := url.Parse(c.panBase + "/")
	hasBDUSS := hasCookieNamed(tempJar, passportParsed, "BDUSS") || hasCookieNamed(tempJar, panParsed, "BDUSS")
	if !hasBDUSS {
		return nil, fmt.Errorf("百度网盘未下发有效登录会话，请重新扫码")
	}

	accountID := ""
	if uinfo.UK > 0 {
		accountID = strconv.FormatInt(uinfo.UK, 10)
	} else {
		accountID = "baidu-" + randomRequestID()[:12]
	}
	name := strings.TrimSpace(uinfo.NetdiskName)
	if name == "" {
		name = strings.TrimSpace(uinfo.BaiduName)
	}
	if name == "" {
		name = "百度网盘用户"
	}

	// 4. 将采集到的 Cookie 显式写入 .baidu.com 作用域，并存入受 DPAPI 加密保护的持久化 CookieJar。
	finalJar := persistentjar.New("baidu", accountID)
	cookieDomain := ""
	if panParsed != nil && isHostTrustedForSite("baidu", panParsed.Hostname()) && !isLoopback(panParsed.Hostname()) {
		cookieDomain = ".baidu.com"
	}
	copyScopedCookies := func(target *url.URL) {
		if target == nil {
			return
		}
		raw := tempJar.Cookies(target)
		if len(raw) == 0 {
			return
		}
		scoped := make([]*http.Cookie, 0, len(raw))
		for _, ck := range raw {
			cp := *ck
			if cp.Path == "" {
				cp.Path = "/"
			}
			if cookieDomain != "" && cp.Domain == "" {
				cp.Domain = cookieDomain
			}
			scoped = append(scoped, &cp)
		}
		finalJar.SetCookies(target, scoped)
	}
	copyScopedCookies(passportParsed)
	copyScopedCookies(panParsed)

	meta := map[string]string{"auth_type": "qr"}
	if uinfo.UK > 0 {
		meta["uk"] = strconv.FormatInt(uinfo.UK, 10)
	}
	acc := &Account{
		SiteID:          "baidu",
		AccountID:       accountID,
		Name:            name,
		AvatarURL:       strings.TrimSpace(uinfo.AvatarURL),
		Status:          StatusActive,
		CreatedAt:       time.Now(),
		LastValidatedAt: time.Now(),
		Metadata:        meta,
	}
	if err := c.credService.RegisterOrUpdateAccount(acc, finalJar); err != nil {
		return nil, fmt.Errorf("保存百度网盘账号凭证失败: %w", err)
	}
	safe := acc.ToSafe()
	return &safe, nil
}

func hasCookieNamed(jar http.CookieJar, target *url.URL, name string) bool {
	if jar == nil || target == nil {
		return false
	}
	for _, ck := range jar.Cookies(target) {
		if ck.Name == name && strings.TrimSpace(ck.Value) != "" {
			return true
		}
	}
	return false
}
