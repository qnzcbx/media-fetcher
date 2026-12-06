package auth

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"strings"
	"sync"
	"time"

	persistentjar "media-fetcher/pkg/cookiejar"
)

const (
	quarkClientID   = "532"
	quarkUOPBase    = "https://uop.quark.cn"
	quarkPanBase    = "https://pan.quark.cn"
	quarkDriveBase  = "https://drive-pc.quark.cn"
	quarkQRWebUA    = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/130.0.0.0 Safari/537.36 QuarkPC/6.0.8.649"
	quarkQRDriveUA  = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) quark-cloud-drive/2.5.20 Chrome/100.0.4896.160 Electron/18.3.5.12-a038f7b798 Safari/537.36 Channel/pckk_other_ch"
	quarkQRLifetime = 3 * time.Minute
)

type quarkQRAttempt struct {
	jar       *cookiejar.Jar
	createdAt time.Time
}

// QuarkQRLoginCoordinator 协调夸克网盘官方二维码扫码登录（纯 HTTP，无需浏览器运行时）。
type QuarkQRLoginCoordinator struct {
	uopBase     string
	panBase     string
	driveBase   string
	credService *CredentialService
	transport   http.RoundTripper

	mu       sync.Mutex
	attempts map[string]*quarkQRAttempt
}

func NewQuarkQRLoginCoordinator(credService *CredentialService) *QuarkQRLoginCoordinator {
	var tr http.RoundTripper = http.DefaultTransport
	if credService != nil {
		tr = credService.transport()
	}
	return &QuarkQRLoginCoordinator{
		uopBase:     quarkUOPBase,
		panBase:     quarkPanBase,
		driveBase:   quarkDriveBase,
		credService: credService,
		transport:   tr,
		attempts:    make(map[string]*quarkQRAttempt),
	}
}

// SetBaseURLs 供单元测试重定向到本地 Mock 服务。
func (c *QuarkQRLoginCoordinator) SetBaseURLs(uopBase, panBase, driveBase string) {
	c.uopBase = strings.TrimRight(uopBase, "/")
	c.panBase = strings.TrimRight(panBase, "/")
	c.driveBase = strings.TrimRight(driveBase, "/")
}

func randomRequestID() string {
	var b [16]byte
	_, _ = rand.Read(b[:])
	return hex.EncodeToString(b[:])
}

func (c *QuarkQRLoginCoordinator) pruneExpiredLocked() {
	now := time.Now()
	for k, a := range c.attempts {
		if now.Sub(a.createdAt) > quarkQRLifetime+time.Minute {
			delete(c.attempts, k)
		}
	}
}

func (c *QuarkQRLoginCoordinator) attemptClient(jar *cookiejar.Jar) *http.Client {
	return &http.Client{
		Transport: c.transport,
		Jar:       jar,
		Timeout:   15 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
}

// GenerateQRCode 向夸克官方认证服务申请二维码令牌与扫码链接。
func (c *QuarkQRLoginCoordinator) GenerateQRCode(ctx context.Context) (*QRCodeSession, error) {
	jar, _ := cookiejar.New(nil)
	client := c.attemptClient(jar)

	q := url.Values{
		"client_id":  {quarkClientID},
		"v":          {"1.2"},
		"request_id": {randomRequestID()},
	}
	reqURL := c.uopBase + "/cas/ajax/getTokenForQrcodeLogin?" + q.Encode()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, reqURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", quarkQRWebUA)
	req.Header.Set("Origin", c.panBase)
	req.Header.Set("Referer", c.panBase+"/")
	req.Header.Set("Accept", "application/json, text/plain, */*")

	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("quark qrcode: 请求失败: %w", err)
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return nil, err
	}
	var reply struct {
		Status  int    `json:"status"`
		Message string `json:"message"`
		Data    struct {
			Members struct {
				Token string `json:"token"`
			} `json:"members"`
		} `json:"data"`
	}
	if err := json.Unmarshal(body, &reply); err != nil {
		return nil, fmt.Errorf("quark qrcode: 响应解析失败: %w", err)
	}
	token := strings.TrimSpace(reply.Data.Members.Token)
	if reply.Status != 2000000 || token == "" {
		return nil, fmt.Errorf("quark qrcode: 申请二维码失败 (status=%d %s)", reply.Status, reply.Message)
	}

	c.mu.Lock()
	c.pruneExpiredLocked()
	c.attempts[token] = &quarkQRAttempt{jar: jar, createdAt: time.Now()}
	c.mu.Unlock()

	qrURL := "https://su.quark.cn/4_eMHBJ?" + url.Values{
		"token":        {token},
		"client_id":    {quarkClientID},
		"ssb":          {"weblogin"},
		"uc_param_str": {""},
		"uc_biz_str":   {"S:custom|OPT:SAREA@0|OPT:IMMERSIVE@1|OPT:BACK_BTN_STYLE@0"},
	}.Encode()

	return &QRCodeSession{
		QRCodeKey: token,
		URL:       qrURL,
		State:     QRStateWaiting,
		Message:   "等待夸克 App 扫码",
		CreatedAt: time.Now(),
	}, nil
}

// PollStatus 轮询夸克扫码状态；确认后完成票据换取、账号信息核验并将加密 Cookie 落盘。
func (c *QuarkQRLoginCoordinator) PollStatus(ctx context.Context, token string) (*PollResult, error) {
	token = strings.TrimSpace(token)
	if token == "" {
		return &PollResult{State: QRStateFailed, Message: "缺少二维码会话令牌"}, nil
	}

	c.mu.Lock()
	attempt := c.attempts[token]
	c.mu.Unlock()
	if attempt == nil {
		jar, _ := cookiejar.New(nil)
		attempt = &quarkQRAttempt{jar: jar, createdAt: time.Now()}
	}
	if time.Since(attempt.createdAt) >= quarkQRLifetime {
		c.mu.Lock()
		delete(c.attempts, token)
		c.mu.Unlock()
		return &PollResult{State: QRStateExpired, Message: "二维码已过期，请重新获取"}, nil
	}

	client := c.attemptClient(attempt.jar)
	q := url.Values{
		"client_id":  {quarkClientID},
		"v":          {"1.2"},
		"request_id": {randomRequestID()},
		"token":      {token},
	}
	reqURL := c.uopBase + "/cas/ajax/getServiceTicketByQrcodeToken?" + q.Encode()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, reqURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", quarkQRWebUA)
	req.Header.Set("Origin", c.panBase)
	req.Header.Set("Referer", c.panBase+"/")
	req.Header.Set("Accept", "application/json, text/plain, */*")

	resp, err := client.Do(req)
	if err != nil {
		return &PollResult{State: QRStateFailed, Message: "网络请求失败"}, err
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return nil, err
	}
	var reply struct {
		Status  int    `json:"status"`
		Message string `json:"message"`
		Data    struct {
			Members struct {
				ServiceTicket string `json:"service_ticket"`
			} `json:"members"`
		} `json:"data"`
	}
	if err := json.Unmarshal(body, &reply); err != nil {
		return nil, fmt.Errorf("quark poll: 响应解析失败: %w", err)
	}

	switch reply.Status {
	case 50004001:
		return &PollResult{State: QRStateWaiting, Message: "等待夸克 App 扫码确认", RawCode: reply.Status}, nil
	case 50004002:
		c.mu.Lock()
		delete(c.attempts, token)
		c.mu.Unlock()
		return &PollResult{State: QRStateExpired, Message: "二维码已过期，请重新获取", RawCode: reply.Status}, nil
	case 2000000:
		ticket := strings.TrimSpace(reply.Data.Members.ServiceTicket)
		if ticket == "" {
			return &PollResult{State: QRStateFailed, Message: "夸克未返回有效登录票据", RawCode: reply.Status}, nil
		}
		acc, err := c.exchangeTicket(ctx, client, attempt.jar, ticket)
		c.mu.Lock()
		delete(c.attempts, token)
		c.mu.Unlock()
		if err != nil {
			return &PollResult{State: QRStateFailed, Message: err.Error(), RawCode: reply.Status}, err
		}
		return &PollResult{
			State:       QRStateConfirmed,
			Message:     "夸克账号登录成功",
			AccountInfo: acc,
			RawCode:     reply.Status,
		}, nil
	default:
		return &PollResult{State: QRStateFailed, Message: fmt.Sprintf("夸克扫码状态异常 (code=%d)", reply.Status), RawCode: reply.Status}, nil
	}
}

func (c *QuarkQRLoginCoordinator) exchangeTicket(ctx context.Context, client *http.Client, tempJar *cookiejar.Jar, ticket string) (*SafeAccount, error) {
	// 1. 通过 service_ticket 换取 pan.quark.cn 账号会话。
	infoURL := c.panBase + "/account/info?" + url.Values{"st": {ticket}}.Encode()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, infoURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", quarkQRWebUA)
	req.Header.Set("Origin", c.panBase)
	req.Header.Set("Referer", c.panBase+"/")
	req.Header.Set("Accept", "application/json, text/plain, */*")

	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("夸克换取登录票据失败: %w", err)
	}
	infoBytes, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	resp.Body.Close()

	var infoResp struct {
		Success bool `json:"success"`
		Data    struct {
			UID       string `json:"uid"`
			Nickname  string `json:"nickname"`
			AvatarURI string `json:"avatarUri"`
		} `json:"data"`
	}
	if err := json.Unmarshal(infoBytes, &infoResp); err != nil || !infoResp.Success {
		return nil, fmt.Errorf("夸克登录票据校验未通过，请重新扫码")
	}

	// 2. 初始化 drive-pc.quark.cn 网盘会话 Cookie（采集 __puus）。
	cfgURL := c.driveBase + "/1/clouddrive/config?pr=ucpro&fr=pc"
	cfgReq, err := http.NewRequestWithContext(ctx, http.MethodGet, cfgURL, nil)
	if err != nil {
		return nil, err
	}
	cfgReq.Header.Set("User-Agent", quarkQRDriveUA)
	cfgReq.Header.Set("Origin", c.panBase)
	cfgReq.Header.Set("Referer", c.panBase+"/")
	cfgResp, err := client.Do(cfgReq)
	if err != nil {
		return nil, fmt.Errorf("初始化夸克网盘会话失败: %w", err)
	}
	cfgBytes, _ := io.ReadAll(io.LimitReader(cfgResp.Body, 1<<20))
	cfgResp.Body.Close()

	var cfgEnv struct {
		Status int `json:"status"`
		Code   int `json:"code"`
	}
	if json.Unmarshal(cfgBytes, &cfgEnv) != nil || (cfgEnv.Status != 200 && cfgEnv.Code != 0) {
		return nil, fmt.Errorf("夸克网盘会话初始化失败，请重新扫码")
	}

	accountID := strings.TrimSpace(infoResp.Data.UID)
	if accountID == "" {
		accountID = "quark-" + randomRequestID()[:12]
	}
	name := strings.TrimSpace(infoResp.Data.Nickname)
	if name == "" {
		name = "夸克用户"
	}

	// 3. 收集 panBase 与 driveBase 作用域下的会话 Cookie 并存入持久化加密 Jar。
	// Go 标准库 cookiejar.Cookies() 返回的切片不带 Domain，需显式赋予 .quark.cn 作用域，
	// 以便 pan.quark.cn、drive-pc.quark.cn 与 dl-pc*.quark.cn 下载节点共享会话。
	finalJar := persistentjar.New("quark", accountID)
	panParsed, _ := url.Parse(c.panBase + "/")
	driveParsed, _ := url.Parse(c.driveBase + "/")
	cookieDomain := ""
	if driveParsed != nil && isHostTrustedForSite("quark", driveParsed.Hostname()) {
		cookieDomain = ".quark.cn"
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
	copyScopedCookies(panParsed)
	copyScopedCookies(driveParsed)

	acc := &Account{
		SiteID:          "quark",
		AccountID:       accountID,
		Name:            name,
		AvatarURL:       strings.TrimSpace(infoResp.Data.AvatarURI),
		Status:          StatusActive,
		CreatedAt:       time.Now(),
		LastValidatedAt: time.Now(),
		Metadata:        map[string]string{"auth_type": "qr"},
	}
	if err := c.credService.RegisterOrUpdateAccount(acc, finalJar); err != nil {
		return nil, fmt.Errorf("保存夸克账号凭证失败: %w", err)
	}
	safe := acc.ToSafe()
	return &safe, nil
}
