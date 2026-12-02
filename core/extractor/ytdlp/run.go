// Package ytdlp 封装受控的 yt-dlp 元数据进程。
package ytdlp

import (
	"bytes"
	"context"
	"fmt"
	"os/exec"
	"regexp"
	"strings"

	"media-fetcher/core/extractor"
	coreruntime "media-fetcher/core/runtime"
)

const (
	maxStdoutBytes = 32 << 20
	maxStderrBytes = 256 << 10
)

var sensitiveURLRE = regexp.MustCompile(`https?://[^\s"'<>]+`)

type limitedBuffer struct {
	buf      bytes.Buffer
	limit    int64
	overflow bool
}

func (l *limitedBuffer) Write(p []byte) (int, error) {
	remain := l.limit - int64(l.buf.Len())
	if remain <= 0 {
		l.overflow = true
		return len(p), nil
	}
	if int64(len(p)) > remain {
		l.overflow = true
		_, _ = l.buf.Write(p[:remain])
		return len(p), nil
	}
	return l.buf.Write(p)
}

func Run(ctx context.Context, bin string, args []string) ([]byte, string, error) {
	cmd := exec.CommandContext(ctx, bin, args...)
	coreruntime.HideWindow(cmd)
	// 继承系统环境以沿用 TLS 与代理设置。站点通过参数隔离配置和凭证。
	stdout := &limitedBuffer{limit: maxStdoutBytes}
	stderr := &limitedBuffer{limit: maxStderrBytes}
	cmd.Stdout = stdout
	cmd.Stderr = stderr
	cmd.Stdin = nil

	err := cmd.Run()
	if stdout.overflow {
		return nil, sanitizeStderr(stderr.buf.String()), fmt.Errorf("%w: yt-dlp 输出超出安全大小限制", extractor.ErrAPIDenied)
	}
	return stdout.buf.Bytes(), sanitizeStderr(stderr.buf.String()), err
}

// sanitizeStderr 脱敏 stderr 中的完整签名 URL，仅保留诊断摘要。
func sanitizeStderr(raw string) string {
	cleaned := sensitiveURLRE.ReplaceAllString(raw, "<redacted-url>")
	cleaned = strings.TrimSpace(cleaned)
	if len(cleaned) > 1000 {
		cleaned = cleaned[:1000]
	}
	return cleaned
}
