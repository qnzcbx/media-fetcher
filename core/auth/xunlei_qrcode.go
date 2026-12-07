package auth

import (
	"bytes"
	"context"
	"crypto/md5"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	persistentjar "media-fetcher/pkg/cookiejar"
)

const (
	XunleiAuthBase      = "https://xluser-ssl.xunlei.com"
	XunleiPanOrigin     = "https://pan.xunlei.com"
	XunleiQRClientID    = "XW5SkOhLDjnOZP7J" // 官方账号中心扫码登录客户端 ID（跳转至有效的 i.xunlei.com/center/account/personal/qrcode-login/）
	XunleiClientID      = "Xqp0kJBXWhwaTpB6" // 官方 pan.xunlei.com 云盘客户端 ID
	XunleiClientVersion = "1.93.43"
	XunleiPackageName   = "pan.xunlei.com"
	xunleiPanRedirect   = "https://pan.xunlei.com/login/?sso_sign_in_in_iframe="
	xunleiQRWebUA       = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36"
	xunleiQRLifetime    = 3 * time.Minute
)

// ErrXunleiCaptchaChallenge 表示迅雷安全验证返回了人工校验链接，无法自动静默续签。
var ErrXunleiCaptchaChallenge = errors.New("xunlei auth: 触发迅雷安全验证，请在官方迅雷云盘网页或客户端完成校验后重试")

// xunleiTokenStoreURL 仅作为本地加密 CookieJar 的内部存储键，绝不对应任何真实外部主机，
// 因此 http.Client 永远不会把 OAuth Token 当作 HTTP Cookie 发送给任何远端站点。
var xunleiTokenStoreURL = &url.URL{
	Scheme: "https",
	Host:   "xunlei.mfetch.internal",
	Path:   "/",
}

// XunleiTokenBundle 表示已加密存储在 CredentialService 中的迅雷官方 OAuth2 令牌组。
type XunleiTokenBundle struct {
	AccessToken      string
	RefreshToken     string
	CaptchaToken     string
	DeviceID         string
	ClientID         string
	ClientVersion    string
	ExpiresAt        int64 // Unix 秒
	CaptchaExpiresAt int64 // Unix 秒
}

type xunleiQRAttempt struct {
	deviceCode string
	deviceID   string
	expiresAt  time.Time
	createdAt  time.Time
}

// XunleiQRLoginCoordinator 协调迅雷云盘官方 OAuth2 设备授权码（RFC 8628）扫码登录。
// 纯 HTTP 实现，无 CGO、无浏览器依赖，兼容桌面端、CLI 与 Android ARM64。
type XunleiQRLoginCoordinator struct {
	authBase    string
	credService *CredentialService
	transport   http.RoundTripper

	mu       sync.Mutex
	attempts map[string]*xunleiQRAttempt
}

func NewXunleiQRLoginCoordinator(credService *CredentialService) *XunleiQRLoginCoordinator {
	var tr http.RoundTripper = http.DefaultTransport
	if credService != nil {
		tr = credService.transport()
	}
	return &XunleiQRLoginCoordinator{
		authBase:    XunleiAuthBase,
		credService: credService,
		transport:   tr,
		attempts:    make(map[string]*xunleiQRAttempt),
	}
}

// SetBaseURL 仅供单元测试重定向到本地可控 Mock 服务。
func (c *XunleiQRLoginCoordinator) SetBaseURL(authBase string) {
	c.authBase = strings.TrimRight(authBase, "/")
}

// Close 清理内存中的临时登录会话。
func (c *XunleiQRLoginCoordinator) Close() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.attempts = make(map[string]*xunleiQRAttempt)
}

func newXunleiDeviceID() string {
	var b [16]byte
	_, _ = rand.Read(b[:])
	return hex.EncodeToString(b[:])
}

func (c *XunleiQRLoginCoordinator) pruneExpiredLocked() {
	now := time.Now()
	for k, a := range c.attempts {
		if now.After(a.expiresAt.Add(time.Minute)) {
			delete(c.attempts, k)
		}
	}
}

func (c *XunleiQRLoginCoordinator) httpClient(timeout time.Duration) *http.Client {
	return &http.Client{
		Transport: c.transport,
		Timeout:   timeout,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
}

func setXunleiAuthHeaders(req *http.Request, deviceID, clientID, clientVersion string) {
	if clientID == "" {
		clientID = XunleiClientID
	}
	if clientVersion == "" {
		clientVersion = XunleiClientVersion
	}
	req.Header.Set("User-Agent", xunleiQRWebUA)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Origin", XunleiPanOrigin)
	req.Header.Set("Referer", XunleiPanOrigin+"/")
	req.Header.Set("X-Client-Id", clientID)
	req.Header.Set("X-Client-Version", clientVersion)
	if deviceID != "" {
		req.Header.Set("X-Device-Id", deviceID)
	}
}

// GenerateQRCode 向迅雷官方 OAuth2 设备授权端点申请扫码会话。
func (c *XunleiQRLoginCoordinator) GenerateQRCode(ctx context.Context) (*QRCodeSession, error) {
	deviceID := newXunleiDeviceID()
	payload, err := json.Marshal(map[string]string{
		"client_id": XunleiQRClientID,
		"scope":     "",
	})
	if err != nil {
		return nil, err
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.authBase+"/v1/auth/device/code", bytes.NewReader(payload))
	if err != nil {
		return nil, err
	}
	setXunleiAuthHeaders(req, deviceID, XunleiQRClientID, XunleiClientVersion)

	resp, err := c.httpClient(15 * time.Second).Do(req)
	if err != nil {
		return nil, fmt.Errorf("xunlei qrcode: 请求官方设备授权接口失败: %w", err)
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("xunlei qrcode: 申请二维码失败 (HTTP %d): %s", resp.StatusCode, parseXunleiErrSummary(body))
	}

	var reply struct {
		DeviceCode              string `json:"device_code"`
		UserCode                string `json:"user_code"`
		ExpiresIn               int    `json:"expires_in"`
		Interval                int    `json:"interval"`
		VerificationURL         string `json:"verification_url"`
		VerificationURIComplete string `json:"verification_uri_complete"`
		ShortURIComplete        string `json:"short_uri_complete"`
	}
	if err := json.Unmarshal(body, &reply); err != nil {
		return nil, fmt.Errorf("xunlei qrcode: 响应解析失败: %w", err)
	}
	deviceCode := strings.TrimSpace(reply.DeviceCode)
	qrURL := strings.TrimSpace(reply.ShortURIComplete)
	if qrURL == "" {
		qrURL = strings.TrimSpace(reply.VerificationURIComplete)
	}
	if deviceCode == "" || qrURL == "" {
		return nil, fmt.Errorf("xunlei qrcode: 官方接口未返回有效的 device_code 或扫码链接")
	}

	lifetime := time.Duration(reply.ExpiresIn) * time.Second
	if lifetime <= 0 || lifetime > xunleiQRLifetime {
		lifetime = 2 * time.Minute
	}
	now := time.Now()
	attempt := &xunleiQRAttempt{
		deviceCode: deviceCode,
		deviceID:   deviceID,
		expiresAt:  now.Add(lifetime),
		createdAt:  now,
	}

	c.mu.Lock()
	c.pruneExpiredLocked()
	c.attempts[deviceCode] = attempt
	c.mu.Unlock()

	return &QRCodeSession{
		QRCodeKey: deviceCode,
		URL:       qrURL,
		State:     QRStateWaiting,
		Message:   "请使用迅雷 App 扫码确认登录",
		CreatedAt: now,
	}, nil
}

// PollQRCode 轮询迅雷官方 OAuth2 设备码授权状态；授权完成后拉取账号资料并加密落盘。
func (c *XunleiQRLoginCoordinator) PollQRCode(ctx context.Context, qrcodeKey string) (*PollResult, error) {
	key := strings.TrimSpace(qrcodeKey)
	if key == "" {
		return nil, errors.New("xunlei qrcode: 缺少二维码会话标识")
	}

	c.mu.Lock()
	c.pruneExpiredLocked()
	attempt, ok := c.attempts[key]
	c.mu.Unlock()
	if !ok {
		return &PollResult{
			State:   QRStateExpired,
			Message: "二维码会话不存在或已过期，请刷新二维码",
		}, nil
	}
	if time.Now().After(attempt.expiresAt) {
		c.mu.Lock()
		delete(c.attempts, key)
		c.mu.Unlock()
		return &PollResult{
			State:   QRStateExpired,
			Message: "二维码已过期，请刷新二维码",
		}, nil
	}

	payload, err := json.Marshal(map[string]string{
		"client_id":   XunleiQRClientID,
		"grant_type":  "urn:ietf:params:oauth:grant-type:device_code",
		"device_code": attempt.deviceCode,
	})
	if err != nil {
		return nil, err
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.authBase+"/v1/auth/token", bytes.NewReader(payload))
	if err != nil {
		return nil, err
	}
	setXunleiAuthHeaders(req, attempt.deviceID, XunleiQRClientID, XunleiClientVersion)

	resp, err := c.httpClient(15 * time.Second).Do(req)
	if err != nil {
		return nil, fmt.Errorf("xunlei qrcode: 轮询授权状态失败: %w", err)
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return nil, err
	}

	if resp.StatusCode != http.StatusOK {
		var errReply struct {
			Error            string `json:"error"`
			ErrorCode        int    `json:"error_code"`
			ErrorDescription string `json:"error_description"`
		}
		_ = json.Unmarshal(body, &errReply)
		code := strings.ToLower(strings.TrimSpace(errReply.Error))
		switch code {
		case "authorization_pending", "slow_down":
			return &PollResult{
				State:   QRStateWaiting,
				Message: "等待迅雷 App 扫码并确认授权",
				RawCode: errReply.ErrorCode,
			}, nil
		case "waiting_consent":
			return &PollResult{
				State:   QRStateScanned,
				Message: "已扫码，请在迅雷 App 中点击确认登录",
				RawCode: errReply.ErrorCode,
			}, nil
		case "expired_token":
			c.mu.Lock()
			delete(c.attempts, key)
			c.mu.Unlock()
			return &PollResult{
				State:   QRStateExpired,
				Message: "二维码已过期，请重新获取",
				RawCode: errReply.ErrorCode,
			}, nil
		case "access_denied":
			c.mu.Lock()
			delete(c.attempts, key)
			c.mu.Unlock()
			return &PollResult{
				State:   QRStateExpired,
				Message: "已取消授权，请重新扫码",
				RawCode: errReply.ErrorCode,
			}, nil
		default:
			return &PollResult{
				State:   QRStateFailed,
				Message: fmt.Sprintf("迅雷扫码登录异常: %s", parseXunleiErrSummary(body)),
				RawCode: errReply.ErrorCode,
			}, nil
		}
	}

	var tokResp struct {
		AccessToken  string `json:"access_token"`
		RefreshToken string `json:"refresh_token"`
		TokenType    string `json:"token_type"`
		ExpiresIn    int64  `json:"expires_in"`
		Sub          string `json:"sub"`
	}
	if err := json.Unmarshal(body, &tokResp); err != nil {
		return nil, fmt.Errorf("xunlei qrcode: 令牌响应解析失败: %w", err)
	}
	if strings.TrimSpace(tokResp.AccessToken) == "" {
		return nil, errors.New("xunlei qrcode: 官方接口未返回有效 access_token")
	}

	exp := parseJWTExp(tokResp.AccessToken)
	if exp == 0 && tokResp.ExpiresIn > 0 {
		exp = time.Now().Add(time.Duration(tokResp.ExpiresIn) * time.Second).Unix()
	}
	bundle := &XunleiTokenBundle{
		AccessToken:   strings.TrimSpace(tokResp.AccessToken),
		RefreshToken:  strings.TrimSpace(tokResp.RefreshToken),
		DeviceID:      attempt.deviceID,
		ClientID:      XunleiQRClientID,
		ClientVersion: XunleiClientVersion,
		ExpiresAt:     exp,
	}

	// 尝试通过官方 OAuth2 PKCE 将账号中心登录态无缝换取为 pan.xunlei.com (Xqp0kJBXWhwaTpB6) 令牌；
	// 若远端未开启或当前令牌已具备 pan 权限则平滑保留原令牌。
	if panBundle, exErr := c.exchangeForPanToken(ctx, c.httpClient(15*time.Second), bundle); exErr == nil && panBundle != nil {
		bundle = panBundle
	}

	// 顺带初始化一次 captcha_token，后续请求也可按需自动刷新
	if capTok, capExp, capErr := fetchXunleiCaptcha(ctx, c.httpClient(15*time.Second), c.authBase, "GET:/drive/v1/share", bundle); capErr == nil && capTok != "" {
		bundle.CaptchaToken = capTok
		bundle.CaptchaExpiresAt = capExp
	}

	// 获取官方账号资料（优先 /v1/user/me，缺失时从 JWT 声明回退）
	accountID, displayName, avatarURL := fetchXunleiUserProfile(ctx, c.httpClient(15*time.Second), c.authBase, bundle, tokResp.Sub)
	if accountID == "" {
		return nil, errors.New("xunlei qrcode: 无法识别迅雷账号标识")
	}
	if displayName == "" {
		displayName = "迅雷用户 " + accountID
	}

	// 持久化：仅把非敏感展示字段放入 Account.Metadata，所有令牌加密存放在 PersistentCookieJar
	jar := persistentjar.New("xunlei", accountID)
	storeXunleiTokensInJar(jar, bundle)

	acc := &Account{
		SiteID:          "xunlei",
		AccountID:       accountID,
		Name:            displayName,
		AvatarURL:       avatarURL,
		Status:          StatusActive,
		CreatedAt:       time.Now(),
		LastValidatedAt: time.Now(),
		Metadata: map[string]string{
			"login_method": "qr_device",
			"client_id":    bundle.ClientID,
			"device_id":    bundle.DeviceID,
		},
	}

	if c.credService != nil {
		if err := c.credService.RegisterOrUpdateAccount(acc, jar); err != nil {
			return nil, fmt.Errorf("xunlei qrcode: 加密保存迅雷登录凭证失败: %w", err)
		}
	}

	c.mu.Lock()
	delete(c.attempts, key)
	c.mu.Unlock()

	safe := acc.ToSafe()
	return &PollResult{
		State:       QRStateConfirmed,
		Message:     "登录成功",
		AccountInfo: &safe,
	}, nil
}

func newPKCEVerifier() (verifier, challenge string) {
	var b [32]byte
	_, _ = rand.Read(b[:])
	verifier = base64.RawURLEncoding.EncodeToString(b[:])
	sum := sha256.Sum256([]byte(verifier))
	challenge = base64.RawURLEncoding.EncodeToString(sum[:])
	return verifier, challenge
}

// exchangeForPanToken 使用账号中心扫码得到的 Bearer 令牌，按迅雷官方 PKCE 授权码流程
// 换取 pan.xunlei.com (Xqp0kJBXWhwaTpB6) 专属 OAuth2 令牌组。
func (c *XunleiQRLoginCoordinator) exchangeForPanToken(ctx context.Context, client *http.Client, sso *XunleiTokenBundle) (*XunleiTokenBundle, error) {
	if sso == nil || strings.TrimSpace(sso.AccessToken) == "" {
		return nil, errors.New("xunlei oauth: 缺少账号中心令牌")
	}
	verifier, challenge := newPKCEVerifier()
	authPayload, err := json.Marshal(map[string]string{
		"client_id":             XunleiClientID,
		"redirect_uri":          xunleiPanRedirect,
		"response_type":         "code",
		"scope":                 "profile offline pan sso user",
		"code_challenge":        challenge,
		"code_challenge_method": "S256",
		"state":                 "mfetch-" + newXunleiDeviceID()[:10],
	})
	if err != nil {
		return nil, err
	}
	authReq, err := http.NewRequestWithContext(ctx, http.MethodPost, c.authBase+"/v1/user/authorize", bytes.NewReader(authPayload))
	if err != nil {
		return nil, err
	}
	setXunleiAuthHeaders(authReq, sso.DeviceID, sso.ClientID, sso.ClientVersion)
	authReq.Header.Set("Authorization", "Bearer "+sso.AccessToken)

	authResp, err := client.Do(authReq)
	if err != nil {
		return nil, err
	}
	authBody, _ := io.ReadAll(io.LimitReader(authResp.Body, 1<<20))
	_ = authResp.Body.Close()
	if authResp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("xunlei oauth: user/authorize 返回 HTTP %d", authResp.StatusCode)
	}

	var authReply struct {
		Code        string `json:"code"`
		RedirectURI string `json:"redirect_uri"`
	}
	if err := json.Unmarshal(authBody, &authReply); err != nil {
		return nil, err
	}
	code := strings.TrimSpace(authReply.Code)
	if code == "" && strings.TrimSpace(authReply.RedirectURI) != "" {
		if u, uErr := url.Parse(strings.TrimSpace(authReply.RedirectURI)); uErr == nil {
			code = strings.TrimSpace(u.Query().Get("code"))
		}
	}
	if code == "" {
		return nil, errors.New("xunlei oauth: user/authorize 未返回 code")
	}

	tokPayload, err := json.Marshal(map[string]string{
		"client_id":     XunleiClientID,
		"grant_type":    "authorization_code",
		"code":          code,
		"code_verifier": verifier,
		"redirect_uri":  xunleiPanRedirect,
	})
	if err != nil {
		return nil, err
	}
	tokReq, err := http.NewRequestWithContext(ctx, http.MethodPost, c.authBase+"/v1/auth/token", bytes.NewReader(tokPayload))
	if err != nil {
		return nil, err
	}
	setXunleiAuthHeaders(tokReq, sso.DeviceID, XunleiClientID, sso.ClientVersion)

	tokResp, err := client.Do(tokReq)
	if err != nil {
		return nil, err
	}
	tokBody, _ := io.ReadAll(io.LimitReader(tokResp.Body, 1<<20))
	_ = tokResp.Body.Close()
	if tokResp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("xunlei oauth: authorization_code 换取失败 HTTP %d", tokResp.StatusCode)
	}

	var tokReply struct {
		AccessToken  string `json:"access_token"`
		RefreshToken string `json:"refresh_token"`
		ExpiresIn    int64  `json:"expires_in"`
	}
	if err := json.Unmarshal(tokBody, &tokReply); err != nil {
		return nil, err
	}
	if strings.TrimSpace(tokReply.AccessToken) == "" {
		return nil, errors.New("xunlei oauth: 换取未返回 access_token")
	}
	exp := parseJWTExp(tokReply.AccessToken)
	if exp == 0 && tokReply.ExpiresIn > 0 {
		exp = time.Now().Add(time.Duration(tokReply.ExpiresIn) * time.Second).Unix()
	}
	return &XunleiTokenBundle{
		AccessToken:   strings.TrimSpace(tokReply.AccessToken),
		RefreshToken:  strings.TrimSpace(tokReply.RefreshToken),
		DeviceID:      sso.DeviceID,
		ClientID:      XunleiClientID,
		ClientVersion: sso.ClientVersion,
		ExpiresAt:     exp,
	}, nil
}

func storeXunleiTokensInJar(jar http.CookieJar, b *XunleiTokenBundle) {
	if jar == nil || b == nil {
		return
	}
	exp := time.Now().Add(365 * 24 * time.Hour)
	mk := func(name, value string) *http.Cookie {
		return &http.Cookie{
			Name:     name,
			Value:    value,
			Path:     "/",
			Domain:   xunleiTokenStoreURL.Host,
			Expires:  exp,
			Secure:   true,
			HttpOnly: true,
		}
	}
	jar.SetCookies(xunleiTokenStoreURL, []*http.Cookie{
		mk("xl_access_token", b.AccessToken),
		mk("xl_refresh_token", b.RefreshToken),
		mk("xl_captcha_token", b.CaptchaToken),
		mk("xl_device_id", b.DeviceID),
		mk("xl_client_id", b.ClientID),
		mk("xl_client_version", b.ClientVersion),
		mk("xl_token_exp", strconv.FormatInt(b.ExpiresAt, 10)),
		mk("xl_captcha_exp", strconv.FormatInt(b.CaptchaExpiresAt, 10)),
	})
}

// ReadXunleiTokens 从受控账号客户端的加密 CookieJar 中读取迅雷 OAuth 令牌组。
func ReadXunleiTokens(client *http.Client) (*XunleiTokenBundle, error) {
	if client == nil || client.Jar == nil {
		return nil, ErrNoActiveAccount
	}
	cookies := client.Jar.Cookies(xunleiTokenStoreURL)
	if len(cookies) == 0 {
		return nil, ErrNoActiveAccount
	}
	m := make(map[string]string, len(cookies))
	for _, ck := range cookies {
		m[ck.Name] = ck.Value
	}
	b := &XunleiTokenBundle{
		AccessToken:   strings.TrimSpace(m["xl_access_token"]),
		RefreshToken:  strings.TrimSpace(m["xl_refresh_token"]),
		CaptchaToken:  strings.TrimSpace(m["xl_captcha_token"]),
		DeviceID:      strings.TrimSpace(m["xl_device_id"]),
		ClientID:      strings.TrimSpace(m["xl_client_id"]),
		ClientVersion: strings.TrimSpace(m["xl_client_version"]),
	}
	if b.ClientID == "" {
		b.ClientID = XunleiClientID
	}
	if b.ClientVersion == "" {
		b.ClientVersion = XunleiClientVersion
	}
	if b.DeviceID == "" {
		b.DeviceID = newXunleiDeviceID()
	}
	if v, err := strconv.ParseInt(strings.TrimSpace(m["xl_token_exp"]), 10, 64); err == nil {
		b.ExpiresAt = v
	}
	if v, err := strconv.ParseInt(strings.TrimSpace(m["xl_captcha_exp"]), 10, 64); err == nil {
		b.CaptchaExpiresAt = v
	}
	if b.AccessToken == "" && b.RefreshToken == "" {
		return nil, ErrNoActiveAccount
	}
	return b, nil
}

// WriteXunleiTokens 将更新后的迅雷令牌组写回受控账号客户端的加密 CookieJar（自动触发加密落盘）。
func WriteXunleiTokens(client *http.Client, b *XunleiTokenBundle) error {
	if client == nil || client.Jar == nil || b == nil {
		return ErrNoActiveAccount
	}
	if pj, ok := client.Jar.(*persistentjar.PersistentCookieJar); ok && pj.IsRevoked() {
		return ErrSessionRevoked
	}
	storeXunleiTokensInJar(client.Jar, b)
	return nil
}

// RefreshXunleiToken 使用 refresh_token 向迅雷官方接口执行单次令牌续期并写回加密存储。
func RefreshXunleiToken(ctx context.Context, client *http.Client, authBase string, b *XunleiTokenBundle) (*XunleiTokenBundle, error) {
	if b == nil || strings.TrimSpace(b.RefreshToken) == "" {
		return nil, errors.New("xunlei auth: 缺少 refresh_token，请重新扫码登录")
	}
	if strings.TrimSpace(authBase) == "" {
		authBase = XunleiAuthBase
	}
	authBase = strings.TrimRight(authBase, "/")
	clientID := b.ClientID
	if clientID == "" {
		clientID = XunleiClientID
	}
	payload, err := json.Marshal(map[string]string{
		"client_id":     clientID,
		"grant_type":    "refresh_token",
		"refresh_token": b.RefreshToken,
	})
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, authBase+"/v1/auth/token", bytes.NewReader(payload))
	if err != nil {
		return nil, err
	}
	setXunleiAuthHeaders(req, b.DeviceID, clientID, b.ClientVersion)

	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("xunlei auth: 刷新访问令牌失败: %w", err)
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("xunlei auth: 刷新访问令牌被拒绝 (HTTP %d): %s", resp.StatusCode, parseXunleiErrSummary(body))
	}

	var reply struct {
		AccessToken  string `json:"access_token"`
		RefreshToken string `json:"refresh_token"`
		ExpiresIn    int64  `json:"expires_in"`
	}
	if err := json.Unmarshal(body, &reply); err != nil {
		return nil, fmt.Errorf("xunlei auth: 刷新响应解析失败: %w", err)
	}
	if strings.TrimSpace(reply.AccessToken) == "" {
		return nil, errors.New("xunlei auth: 刷新未返回有效 access_token")
	}

	updated := *b
	updated.AccessToken = strings.TrimSpace(reply.AccessToken)
	if strings.TrimSpace(reply.RefreshToken) != "" {
		updated.RefreshToken = strings.TrimSpace(reply.RefreshToken)
	}
	exp := parseJWTExp(updated.AccessToken)
	if exp == 0 && reply.ExpiresIn > 0 {
		exp = time.Now().Add(time.Duration(reply.ExpiresIn) * time.Second).Unix()
	}
	updated.ExpiresAt = exp

	if err := WriteXunleiTokens(client, &updated); err != nil {
		return nil, err
	}
	return &updated, nil
}

// RefreshXunleiCaptcha 调用迅雷官方 shield/captcha/init 获取并写回新的 captcha_token。
func RefreshXunleiCaptcha(ctx context.Context, client *http.Client, authBase, action string, b *XunleiTokenBundle) (string, error) {
	if b == nil {
		return "", ErrNoActiveAccount
	}
	if strings.TrimSpace(authBase) == "" {
		authBase = XunleiAuthBase
	}
	authBase = strings.TrimRight(authBase, "/")
	tok, exp, err := fetchXunleiCaptcha(ctx, client, authBase, action, b)
	if err != nil {
		return "", err
	}
	updated := *b
	updated.CaptchaToken = tok
	updated.CaptchaExpiresAt = exp
	if err := WriteXunleiTokens(client, &updated); err != nil {
		return "", err
	}
	b.CaptchaToken = tok
	b.CaptchaExpiresAt = exp
	return tok, nil
}

// xunleiWebCaptchaSalts 对应 pan.xunlei.com (Xqp0kJBXWhwaTpB6 / 1.93.43) 官方公开前端的 captcha_sign 链式摘要盐值。
var xunleiWebCaptchaSalts = []string{
	"AFTaDL8yFedDQBY3tkQ36DKbXd33+6NgNFw5WmYbaj1tZe+92",
	"KbrPWrwACIRVwFZZ0d52giskNnr7Hi9ds1+/c4oBM",
	"W62Kor8f1TDkwVbRzOQib1fKkSrtJwsy1LfNcJnsBnIVkxzVQ+jGSeC",
	"LD80hmk3qO47F1IwHLS5ko0CrDIVISRJK6fF",
	"GIYfa+lKM",
	"/b5ex1hgwz+ydHiENlYN/",
	"uD3vkSTjw",
	"yL15BVHAWDIM41kdMCwMx9UN2cYpIKj",
	"9",
}

func computeXunleiWebCaptchaSign(clientID, clientVer, pkgName, deviceID, timestamp string) string {
	digest := clientID + clientVer + pkgName + deviceID + timestamp
	for _, salt := range xunleiWebCaptchaSalts {
		sum := md5.Sum([]byte(digest + salt))
		digest = hex.EncodeToString(sum[:])
	}
	return "1." + digest
}

func fetchXunleiCaptcha(ctx context.Context, client *http.Client, authBase, action string, b *XunleiTokenBundle) (string, int64, error) {
	if strings.TrimSpace(action) == "" {
		action = "get:/drive/v1/share"
	}
	clientID := b.ClientID
	if clientID == "" {
		clientID = XunleiClientID
	}
	clientVer := b.ClientVersion
	if clientVer == "" {
		clientVer = XunleiClientVersion
	}
	ts := strconv.FormatInt(time.Now().UnixMilli(), 10)
	userID := parseJWTClaims(b.AccessToken)["sub"]
	if userID == "" {
		userID = "0"
	}
	meta := map[string]string{
		"username":       "",
		"phone_number":   "",
		"email":          "",
		"package_name":   XunleiPackageName,
		"client_version": clientVer,
		"timestamp":      ts,
		"user_id":        userID,
		"captcha_sign":   computeXunleiWebCaptchaSign(clientID, clientVer, XunleiPackageName, b.DeviceID, ts),
	}
	bodyObj := map[string]any{
		"client_id": clientID,
		"action":    action,
		"device_id": b.DeviceID,
		"meta":      meta,
	}
	if strings.TrimSpace(b.CaptchaToken) != "" {
		bodyObj["captcha_token"] = b.CaptchaToken
	}
	payload, err := json.Marshal(bodyObj)
	if err != nil {
		return "", 0, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, authBase+"/v1/shield/captcha/init", bytes.NewReader(payload))
	if err != nil {
		return "", 0, err
	}
	setXunleiAuthHeaders(req, b.DeviceID, clientID, clientVer)
	if strings.TrimSpace(b.AccessToken) != "" {
		req.Header.Set("Authorization", "Bearer "+b.AccessToken)
	}

	resp, err := client.Do(req)
	if err != nil {
		return "", 0, fmt.Errorf("xunlei captcha: 请求验证码令牌失败: %w", err)
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return "", 0, err
	}
	if resp.StatusCode != http.StatusOK {
		return "", 0, fmt.Errorf("xunlei captcha: 获取验证码令牌失败 (HTTP %d): %s", resp.StatusCode, parseXunleiErrSummary(body))
	}

	var reply struct {
		CaptchaToken string `json:"captcha_token"`
		ExpiresIn    int64  `json:"expires_in"`
		URL          string `json:"url"`
	}
	if err := json.Unmarshal(body, &reply); err != nil {
		return "", 0, fmt.Errorf("xunlei captcha: 响应解析失败: %w", err)
	}
	if strings.TrimSpace(reply.CaptchaToken) != "" {
		exp := time.Now().Add(4 * time.Minute).Unix()
		if reply.ExpiresIn > 0 {
			exp = time.Now().Add(time.Duration(reply.ExpiresIn) * time.Second).Unix()
		}
		return strings.TrimSpace(reply.CaptchaToken), exp, nil
	}
	if strings.TrimSpace(reply.URL) != "" {
		return "", 0, ErrXunleiCaptchaChallenge
	}
	return "", 0, errors.New("xunlei captcha: 官方接口未返回 captcha_token")
}

// RevokeXunleiToken 在账号退出时尽力通知迅雷官方吊销 refresh_token / access_token。
func RevokeXunleiToken(ctx context.Context, client *http.Client, authBase string) {
	if client == nil {
		return
	}
	b, err := ReadXunleiTokens(client)
	if err != nil || b == nil {
		return
	}
	if strings.TrimSpace(authBase) == "" {
		authBase = XunleiAuthBase
	}
	authBase = strings.TrimRight(authBase, "/")
	token := b.RefreshToken
	hint := "refresh_token"
	if token == "" {
		token = b.AccessToken
		hint = "access_token"
	}
	if token == "" {
		return
	}
	payload, err := json.Marshal(map[string]string{
		"client_id":       b.ClientID,
		"token":           token,
		"token_type_hint": hint,
	})
	if err != nil {
		return
	}
	revokeCtx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(revokeCtx, http.MethodPost, authBase+"/v1/auth/revoke", bytes.NewReader(payload))
	if err != nil {
		return
	}
	setXunleiAuthHeaders(req, b.DeviceID, b.ClientID, b.ClientVersion)
	if b.AccessToken != "" {
		req.Header.Set("Authorization", "Bearer "+b.AccessToken)
	}
	resp, err := client.Do(req)
	if err == nil && resp != nil {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
		_ = resp.Body.Close()
	}
}

// ValidateXunleiAccount 在线核验迅雷账号会话是否有效；若访问令牌临近过期会自动续期一次。
func ValidateXunleiAccount(ctx context.Context, client *http.Client, authBase string) (name, avatar string, valid bool, meta map[string]string, err error) {
	if strings.TrimSpace(authBase) == "" {
		authBase = XunleiAuthBase
	}
	authBase = strings.TrimRight(authBase, "/")
	b, err := ReadXunleiTokens(client)
	if err != nil {
		return "", "", false, nil, err
	}
	if b.AccessToken == "" || (b.ExpiresAt > 0 && time.Now().Unix() >= b.ExpiresAt-60) {
		if refreshed, rErr := RefreshXunleiToken(ctx, client, authBase, b); rErr == nil {
			b = refreshed
		}
	}
	id, nick, pic, ok := probeXunleiUserMe(ctx, client, authBase, b)
	if !ok && b.RefreshToken != "" {
		if refreshed, rErr := RefreshXunleiToken(ctx, client, authBase, b); rErr == nil {
			b = refreshed
			id, nick, pic, ok = probeXunleiUserMe(ctx, client, authBase, b)
		}
	}
	if !ok {
		return "", "", false, nil, errors.New("xunlei auth: 会话已失效，请重新扫码登录")
	}
	if nick == "" && id != "" {
		nick = "迅雷用户 " + id
	}
	return nick, pic, true, map[string]string{
		"login_method": "qr_device",
		"client_id":    b.ClientID,
		"device_id":    b.DeviceID,
	}, nil
}

func probeXunleiUserMe(ctx context.Context, client *http.Client, authBase string, b *XunleiTokenBundle) (id, name, avatar string, ok bool) {
	if b == nil || strings.TrimSpace(b.AccessToken) == "" {
		return "", "", "", false
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, authBase+"/v1/user/me", nil)
	if err != nil {
		return "", "", "", false
	}
	setXunleiAuthHeaders(req, b.DeviceID, b.ClientID, b.ClientVersion)
	req.Header.Set("Authorization", "Bearer "+b.AccessToken)

	resp, err := client.Do(req)
	if err != nil {
		return "", "", "", false
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil || resp.StatusCode != http.StatusOK {
		return "", "", "", false
	}
	var user struct {
		ID       string `json:"id"`
		Sub      string `json:"sub"`
		Name     string `json:"name"`
		Nickname string `json:"nickname"`
		Picture  string `json:"picture"`
		Avatar   string `json:"avatar"`
	}
	if err := json.Unmarshal(body, &user); err != nil {
		return "", "", "", false
	}
	id = firstNonEmpty(user.ID, user.Sub)
	name = firstNonEmpty(user.Name, user.Nickname)
	avatar = firstNonEmpty(user.Picture, user.Avatar)
	return id, name, avatar, true
}

func fetchXunleiUserProfile(ctx context.Context, client *http.Client, authBase string, b *XunleiTokenBundle, fallbackSub string) (accountID, name, avatar string) {
	if id, nick, pic, ok := probeXunleiUserMe(ctx, client, authBase, b); ok {
		accountID = id
		name = nick
		avatar = pic
	}
	claims := parseJWTClaims(b.AccessToken)
	if accountID == "" {
		accountID = firstNonEmpty(fallbackSub, claims["sub"])
	}
	if name == "" {
		name = firstNonEmpty(claims["name"], claims["nickname"])
	}
	if avatar == "" {
		avatar = firstNonEmpty(claims["picture"], claims["avatar"])
	}
	return accountID, name, avatar
}

func parseJWTClaims(token string) map[string]string {
	out := map[string]string{}
	parts := strings.Split(token, ".")
	if len(parts) < 2 {
		return out
	}
	raw, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return out
	}
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil {
		return out
	}
	for _, k := range []string{"sub", "name", "nickname", "picture", "avatar"} {
		if v, ok := m[k].(string); ok && strings.TrimSpace(v) != "" {
			out[k] = strings.TrimSpace(v)
		}
	}
	return out
}

func parseJWTExp(token string) int64 {
	parts := strings.Split(token, ".")
	if len(parts) < 2 {
		return 0
	}
	raw, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return 0
	}
	var m struct {
		Exp int64 `json:"exp"`
	}
	if err := json.Unmarshal(raw, &m); err != nil {
		return 0
	}
	return m.Exp
}

func parseXunleiErrSummary(body []byte) string {
	var e struct {
		Error            string `json:"error"`
		ErrorDescription string `json:"error_description"`
	}
	if err := json.Unmarshal(body, &e); err == nil {
		if msg := firstNonEmpty(e.ErrorDescription, e.Error); msg != "" {
			return msg
		}
	}
	s := strings.TrimSpace(string(body))
	if len(s) > 160 {
		s = s[:160]
	}
	if s == "" {
		return "未知错误"
	}
	return s
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if s := strings.TrimSpace(v); s != "" {
			return s
		}
	}
	return ""
}
