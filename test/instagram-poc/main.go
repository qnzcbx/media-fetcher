package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"regexp"
	"strings"
	"time"
)

const maxPageBytes = 8 << 20

var postPath = regexp.MustCompile(`^/(p|reel|tv)/([A-Za-z0-9_-]{1,32})/?$`)

func parsePostURL(raw string) (*url.URL, string, error) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || !cleanHTTPS(u) || (u.Host != "www.instagram.com" && u.Host != "instagram.com") {
		return nil, "", errors.New("invalid_url: 请输入 Instagram HTTPS 帖子链接")
	}
	match := postPath.FindStringSubmatch(u.Path)
	if len(match) == 0 || u.EscapedPath() != u.Path {
		return nil, "", errors.New("invalid_url: 仅支持 /p/、/reel/、/tv/ 完整帖子链接")
	}
	return &url.URL{Scheme: "https", Host: "www.instagram.com", Path: "/" + match[1] + "/" + match[2] + "/"}, match[2], nil
}

func cleanHTTPS(u *url.URL) bool {
	return u.Scheme == "https" && u.User == nil && u.Opaque == "" &&
		u.Hostname() != "" && strings.EqualFold(u.Host, u.Hostname())
}

func allowedCDN(u *url.URL) bool {
	host := strings.ToLower(u.Hostname())
	return cleanHTTPS(u) && (strings.HasSuffix(host, ".cdninstagram.com") || strings.HasSuffix(host, ".fbcdn.net"))
}

func fetchPost(ctx context.Context, target *url.URL, shortcode string) ([]byte, error) {
	client := &http.Client{Timeout: 20 * time.Second, CheckRedirect: func(req *http.Request, via []*http.Request) error {
		_, redirectedCode, err := parsePostURL(req.URL.String())
		if err != nil || redirectedCode != shortcode || len(via) >= 4 {
			return http.ErrUseLastResponse
		}
		return nil
	}}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target.String(), nil)
	if err != nil {
		return nil, errors.New("invalid_url: 无法建立帖子请求")
	}
	req.Header.Set("Accept", "text/html")
	resp, err := client.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		var netErr interface{ Timeout() bool }
		if errors.As(err, &netErr) && netErr.Timeout() {
			return nil, errors.New("network_timeout: 帖子请求超时")
		}
		return nil, errors.New("network_error: 连接 Instagram 失败")
	}
	defer resp.Body.Close()
	if err := checkPageStatus(resp.StatusCode, resp.Header.Get("Location")); err != nil {
		return nil, err
	}
	mediaType, _, err := mime.ParseMediaType(resp.Header.Get("Content-Type"))
	if err != nil || mediaType != "text/html" {
		return nil, errors.New("unexpected_content: 帖子响应不是 HTML")
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxPageBytes+1))
	if err != nil {
		return nil, errors.New("network_error: 读取 HTML 失败")
	}
	if len(body) > maxPageBytes {
		return nil, errors.New("page_too_large: HTML 超过 8 MiB")
	}
	return body, nil
}

func checkPageStatus(status int, location string) error {
	switch status {
	case http.StatusOK:
		return nil
	case http.StatusUnauthorized:
		return errors.New("login_required: HTTP 401")
	case http.StatusForbidden:
		return errors.New("access_denied: HTTP 403")
	case http.StatusNotFound, http.StatusGone:
		return fmt.Errorf("not_found: HTTP %d", status)
	case http.StatusTooManyRequests:
		return errors.New("rate_limited: HTTP 429")
	}
	if status >= 300 && status < 400 {
		next, _ := url.Parse(location)
		if next != nil {
			switch {
			case strings.HasPrefix(next.Path, "/accounts/login"):
				return fmt.Errorf("login_required: HTTP %d 跳转至登录页", status)
			case strings.HasPrefix(next.Path, "/challenge/"), strings.HasPrefix(next.Path, "/checkpoint/"):
				return fmt.Errorf("access_challenge: HTTP %d 跳转至验证页", status)
			}
		}
		return fmt.Errorf("redirect_blocked: HTTP %d", status)
	}
	return fmt.Errorf("upstream_error: HTTP %d", status)
}

func run(ctx context.Context, args []string, out io.Writer) error {
	flags := flag.NewFlagSet("instagram-poc", flag.ContinueOnError)
	verify := flags.Int("verify", 0, "下载并校验指定媒体序号的直连候选（从 1 开始，文件仅暂存）")
	if err := flags.Parse(args); err != nil {
		return err
	}
	if flags.NArg() != 1 || *verify < 0 {
		return errors.New("用法：instagram-poc [-verify 序号] <Instagram 帖子 URL>")
	}
	target, code, err := parsePostURL(flags.Arg(0))
	if err != nil {
		return err
	}
	start := time.Now()
	body, err := fetchPost(ctx, target, code)
	if err != nil {
		return err
	}
	report, err := parsePublicPage(body, code)
	if err != nil {
		return err
	}
	report.SourceURL = target.String()
	report.ExtractMS = time.Since(start).Milliseconds()
	if *verify > len(report.Items) {
		return errors.New("invalid_item: 媒体序号超出范围")
	}
	var verifyErr error
	if *verify > 0 {
		verifyErr = verifyItem(ctx, target, &report.Items[*verify-1])
	}
	encoder := json.NewEncoder(out)
	encoder.SetIndent("", "  ")
	if err := encoder.Encode(report); err != nil {
		return err
	}
	return verifyErr
}

func main() {
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt)
	defer cancel()
	if err := run(ctx, os.Args[1:], os.Stdout); err != nil && !errors.Is(err, flag.ErrHelp) {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
