package app

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"regexp"
	"strings"

	"media-fetcher/core/archive"
	"media-fetcher/core/auth"
	"media-fetcher/core/downloader"
	"media-fetcher/core/extractor"
	"media-fetcher/core/extractor/youtube"
	"media-fetcher/core/media"
	coreruntime "media-fetcher/core/runtime"
)

var (
	mediaErrorURL    = regexp.MustCompile(`https?://[^\s"'<>]+`)
	mediaErrorSecret = regexp.MustCompile(`(?i)\b(cookie|authorization|token|stoken|bduss|bdstoken|randsk|sekey|bdclnd|passcode|pwd|__puus|__pus|sessdata|bili_jct|dedeuserid|passport|secret|password)\s*[:=]\s*[^\s;,&"']+`)
)

type mediaError struct {
	code, message string
	cause         error
}

func (e mediaError) Error() string { return "[" + e.code + "] " + e.message }
func (e mediaError) Unwrap() error { return e.cause }

func sanitizeErrorDetail(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	s = mediaErrorURL.ReplaceAllString(s, "<URL>")
	s = mediaErrorSecret.ReplaceAllString(s, "$1=<已隐藏>")
	if r := []rune(s); len(r) > 600 {
		s = string(r[:600]) + "…"
	}
	return s
}

func classifyMediaError(err error) mediaError {
	problem := mediaError{code: "failed", message: "操作失败，请重试。", cause: err}
	var output *outputFailure
	var status *downloader.HTTPStatusError
	var rl *extractor.RateLimitError
	var transfer *extractor.TransferRequirement
	var path *os.PathError
	var network net.Error
	switch {
	case errors.Is(err, context.Canceled):
		problem.code, problem.message = "cancelled", "操作已取消。"
	case errors.Is(err, archive.ErrPasswordRequired):
		problem.code, problem.message = "archive_password_required", "该压缩包已加密，请输入解压密码。"
	case errors.Is(err, archive.ErrPasswordInvalid):
		problem.code, problem.message = "archive_password_invalid", "解压密码不正确，请核对后重试。"
	case errors.Is(err, archive.ErrMissingVolume):
		problem.code, problem.message = "archive_missing_volume", sanitizeErrorDetail(err.Error())
	case errors.Is(err, archive.ErrCorruptArchive):
		problem.code, problem.message = "archive_corrupt", "压缩包文件损坏或不完整，无法打开或解压。"
	case errors.Is(err, archive.ErrUnsupportedFormat):
		problem.code, problem.message = "archive_unsupported_format", sanitizeErrorDetail(err.Error())
	case errors.Is(err, archive.ErrUnsupportedCrypto):
		problem.code, problem.message = "archive_unsupported_crypto", "压缩包使用了当前暂不支持的加密或压缩算法。"
	case errors.Is(err, archive.ErrUnsafeArchivePath):
		problem.code, problem.message = "archive_unsafe_path", "压缩包包含不安全路径或链接条目，已拒绝解压。"
	case errors.Is(err, archive.ErrDiskSpaceInsufficient):
		problem.code, problem.message = "archive_disk_full", "目标磁盘剩余空间不足，请清理空间或更换解压目录。"
	case errors.Is(err, archive.ErrResourceLimitExceeded):
		problem.code, problem.message = "archive_limit_exceeded", "压缩包条目数或解压体积超出安全上限。"
	case errors.Is(err, archive.ErrEmptySelection):
		problem.code, problem.message = "archive_empty_selection", "未选择任何可解压的文件。"
	case errors.Is(err, extractor.ErrPasscodeRequired):
		problem.code, problem.message = "passcode_required", "该分享需要提取码，请输入提取码后重试。"
	case errors.Is(err, extractor.ErrPasscodeInvalid):
		problem.code, problem.message = "passcode_invalid", "提取码不正确，请核对后重新输入。"
	case errors.As(err, &transfer):
		problem.code, problem.message = "transfer_required", formatTransferRequirement(transfer)
	case errors.Is(err, extractor.ErrTransferRequired):
		problem.code, problem.message = "transfer_required", "该文件暂不支持直接分享下载，需要先转存到个人网盘后再下载。"
	case errors.Is(err, extractor.ErrCloudCapacityExceeded):
		problem.code, problem.message = "cloud_capacity_exceeded", "个人网盘剩余空间不足，请清理网盘空间后重试。"
	case errors.Is(err, auth.ErrXunleiCaptchaChallenge):
		problem.code, problem.message = "access_denied", "触发迅雷安全验证，请在官方迅雷云盘网页或客户端完成校验后重试。"
	case errors.Is(err, extractor.ErrCredentialExpired), errors.Is(err, auth.ErrAccountNotFound), errors.Is(err, auth.ErrNoActiveAccount):
		problem.code, problem.message = "credential_expired", "登录已失效，请重新登录。"
	case errors.Is(err, extractor.ErrResourceExpired), errors.As(err, &status) && status.Code == http.StatusGone:
		problem.code, problem.message = "resource_expired", "媒体下载链接已失效，请重新解析。"
	case errors.Is(err, coreruntime.ErrUnsupportedRuntime):
		problem.code, problem.message = "runtime_unsupported", "此操作所需的外部运行组件尚未适配 Android。"
	case errors.Is(err, coreruntime.ErrFFmpegNotFound), errors.Is(err, downloader.ErrFFmpegNotFound),
		errors.Is(err, youtube.ErrYTDLPNotFound), errors.Is(err, youtube.ErrJSRuntimeNotFound),
		errors.Is(err, coreruntime.ErrInvalidExplicitPath), errors.Is(err, coreruntime.ErrJSRuntimeUnusable):
		problem.code, problem.message = "runtime_unavailable", sanitizeErrorDetail(err.Error())
	case errors.Is(err, extractor.ErrUnsupportedMedia):
		problem.code, problem.message = "unsupported_media", sanitizeErrorDetail(err.Error())
	case errors.As(err, &rl), errors.As(err, &status) && status.Code == http.StatusTooManyRequests:
		problem.code, problem.message = "rate_limit", "来源请求过于频繁，请稍后重试。"
	case errors.As(err, &status) && status.Code >= 500 && status.Code <= 599:
		problem.code, problem.message = "network", sanitizeErrorDetail(err.Error())
	case errors.Is(err, extractor.ErrContentProtected):
		problem.code, problem.message = "content_protected", "该内容受平台保护，暂不支持直接归档。"
	case errors.Is(err, extractor.ErrAPIDenied), errors.Is(err, downloader.ErrInvalidHTTPStatus):
		problem.code, problem.message = "access_denied", sanitizeErrorDetail(err.Error())
	case errors.Is(err, extractor.ErrNetworkFailed), errors.Is(err, context.DeadlineExceeded), errors.Is(err, downloader.ErrIncompleteDownload), errors.As(err, &network):
		problem.code, problem.message = "network", sanitizeErrorDetail(err.Error())
	case errors.Is(err, downloader.ErrOutputFailed), errors.As(err, &output), errors.As(err, &path):
		problem.code, problem.message = "output_failed", sanitizeErrorDetail(err.Error())
	case errors.Is(err, extractor.ErrInvalidURL):
		problem.code, problem.message = "invalid_url", "无法识别该链接。"
	case err != nil:
		problem.message = sanitizeErrorDetail(err.Error())
	}
	return problem
}

// classifyDownloadError 返回稳定的错误类别、面向用户的简短中文说明，以及脱敏后的技术详情。
func classifyDownloadError(err error) (code, userMessage, detail string) {
	if err == nil {
		return "", "", ""
	}
	detail = sanitizeErrorDetail(err.Error())
	var bf *media.BookArchiveFailure
	if errors.As(err, &bf) {
		switch {
		case bf.RateLimited:
			code = "rate_limit"
		case bf.CircuitBroken || bf.Retryable:
			code = "network"
		default:
			code = classifyMediaError(bf.Cause).code
		}
		return code, bf.UserMessage(), detail
	}
	problem := classifyMediaError(err)
	code = problem.code
	switch code {
	case "cancelled":
		userMessage = "操作已取消"
	case "passcode_required":
		userMessage = "该分享需要提取码，请重新解析并输入提取码"
	case "passcode_invalid":
		userMessage = "提取码不正确，请检查后重试"
	case "transfer_required":
		userMessage = problem.message
	case "cloud_capacity_exceeded":
		userMessage = "个人网盘剩余空间不足，无法转存下载"
	case "credential_expired":
		userMessage = "登录状态已失效，请重新登录"
	case "resource_expired":
		userMessage = "资源链接已失效，请重新解析"
	case "rate_limit":
		userMessage = "来源请求过于频繁，请稍后重试"
	case "network":
		userMessage = "网络连接异常，请检查网络后重试"
	case "content_protected":
		userMessage = "该内容受平台保护，暂不支持直接归档"
	case "access_denied":
		userMessage = "来源暂不允许访问该内容"
	case "unsupported_media":
		userMessage = "暂不支持下载当前媒体类型"
	case "runtime_unsupported", "runtime_unavailable":
		userMessage = problem.message
	case "output_failed":
		userMessage = "文件保存失败，请检查下载目录和磁盘空间"
	case "invalid_url":
		userMessage = "无法识别该链接"
	default:
		userMessage = "下载失败，请稍后重试"
	}
	return code, userMessage, detail
}

// taskProgress 以文件交付计数为准，历史写入故障单列为警告。
func taskProgress(ctx context.Context, result media.BatchResult, err error) ProgressInfo {
	event := ProgressInfo{Stage: "finished", Result: &result}
	const coverWarning = "合集封面不可用，已保存正文。"
	if result.CoverUnavailable {
		event.Message = coverWarning
	}
	if ctx.Err() != nil {
		event.Stage, event.ErrorCode = "cancelled", "cancelled"
		return event
	}
	if err == nil {
		if result.Pending == 0 {
			return event
		}
		err = errors.New("下载任务仍有未完成的资源")
	}
	code, userMsg, detail := classifyDownloadError(err)
	event.ErrorCode = code
	event.ErrorDetail = detail
	var bf *media.BookArchiveFailure
	if errors.As(err, &bf) {
		event.ArchiveReady = bf.Ready
		event.ArchiveTotal = bf.Total
		event.ArchiveFailed = bf.Failed
	}
	if result.Succeeded > 0 {
		event.Stage = "partial"
		event.Message = fmt.Sprintf("已下载 %d 项，%d 项失败。", result.Succeeded, result.Failed)
		if result.CoverUnavailable {
			event.Message += coverWarning
		}
		if result.HistoryWarnings > 0 {
			event.Message += fmt.Sprintf("其中 %d 项历史记录保存失败。", result.HistoryWarnings)
		}
		return event
	}
	result.Failed += result.Pending
	result.Pending = 0
	event.Stage, event.Message = "error", userMsg
	return event
}

func formatTransferRequirement(tr *extractor.TransferRequirement) string {
	if tr != nil && tr.FreeBytes > 0 {
		return fmt.Sprintf("该文件暂不支持直链下载，请在「设置」中开启「网盘临时中转」后重试（当前网盘剩余空间约 %s）。", formatHumanBytes(tr.FreeBytes))
	}
	return "该文件暂不支持直链下载，请在「设置」中开启「网盘临时中转」后重试。"
}

func (s *AppService) emitItemError(taskID, itemID string, err error) {
	code, userMsg, detail := classifyDownloadError(err)
	s.emitDownload(taskID, itemID, ProgressInfo{
		Stage:       "item-error",
		ErrorCode:   code,
		Message:     userMsg,
		ErrorDetail: detail,
	})
}
