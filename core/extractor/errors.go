package extractor

import (
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"
)

var (
	// ErrNetworkFailed 表示网络连接失败、超时或 DNS 解析异常。
	ErrNetworkFailed = errors.New("extractor: 网络请求失败")
	// ErrAPIDenied 表示上游接口拒绝访问或返回业务错误码。
	ErrAPIDenied = errors.New("extractor: 接口拒绝访问或返回错误")
	// ErrContentProtected 表示内容受平台加密、字体混淆或反爬保护，当前无法直接归档。
	ErrContentProtected = errors.New("extractor: 内容受加密或平台保护限制")
	// ErrCredentialExpired 表示当前凭证无效、已过期或已被注销。
	ErrCredentialExpired = errors.New("extractor: 凭证无效或已过期")
	// ErrResourceExpired 表示 CDN 流地址已过期或媒体资源已失效。
	ErrResourceExpired = errors.New("extractor: 媒体资源或流地址已过期")
	// ErrUnsupportedMedia 表示遇到不支持的媒体格式、编码或结构。
	ErrUnsupportedMedia = errors.New("extractor: 不支持的媒体类型或格式")
	// ErrInvalidURL 表示 URL 格式非法或无法识别。
	ErrInvalidURL = errors.New("extractor: 无效或不受支持的 URL")
)

// RateLimitError 携带上游 429/503 与合法 Retry-After 信息，供调用方区分限频与普通断连。
type RateLimitError struct {
	StatusCode int
	RetryAfter time.Duration
	Message    string
}

func (e *RateLimitError) Error() string {
	if e.Message != "" {
		return e.Message
	}
	return fmt.Sprintf("来源暂缓响应（HTTP %d）", e.StatusCode)
}

func (e *RateLimitError) Unwrap() error { return ErrNetworkFailed }

// ParseRetryAfter 解析 HTTP Retry-After 响应头（支持非负整数秒与 RFC HTTP-date），
// 头缺失或非法时回退至 fallback。
func ParseRetryAfter(raw string, fallback time.Duration) time.Duration {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return fallback
	}
	if sec, err := strconv.Atoi(raw); err == nil && sec >= 0 {
		return time.Duration(sec) * time.Second
	}
	if at, err := http.ParseTime(raw); err == nil {
		if d := time.Until(at); d > 0 {
			return d
		}
		return 0
	}
	return fallback
}
