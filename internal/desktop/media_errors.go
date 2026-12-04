package desktop

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"regexp"

	"media-fetcher/core/auth"
	"media-fetcher/core/downloader"
	"media-fetcher/core/extractor"
	"media-fetcher/core/media"
)

var mediaErrorURL = regexp.MustCompile(`https?://[^\s"'<>]+`)

type mediaError struct {
	code, message string
	cause         error
}

func (e mediaError) Error() string { return "[" + e.code + "] " + e.message }
func (e mediaError) Unwrap() error { return e.cause }

func classifyMediaError(err error) mediaError {
	problem := mediaError{code: "failed", message: "操作失败，请重试。", cause: err}
	var output *outputFailure
	var status *downloader.HTTPStatusError
	var path *os.PathError
	var network net.Error
	switch {
	case errors.Is(err, context.Canceled):
		problem.code, problem.message = "cancelled", "操作已取消。"
	case errors.Is(err, extractor.ErrCredentialExpired), errors.Is(err, auth.ErrAccountNotFound):
		problem.code, problem.message = "credential_expired", "登录已失效，请重新登录。"
	case errors.Is(err, extractor.ErrResourceExpired), errors.As(err, &status) && status.Code == http.StatusGone:
		problem.code, problem.message = "resource_expired", "媒体下载链接已失效，请重新解析。"
	case errors.Is(err, extractor.ErrUnsupportedMedia):
		problem.code, problem.message = "unsupported_media", mediaErrorURL.ReplaceAllString(err.Error(), "<URL>")
	case errors.As(err, &status) && (status.Code >= 500 && status.Code <= 599 || status.Code == http.StatusTooManyRequests):
		problem.code, problem.message = "network", mediaErrorURL.ReplaceAllString(err.Error(), "<URL>")
	case errors.Is(err, extractor.ErrAPIDenied), errors.Is(err, downloader.ErrInvalidHTTPStatus):
		problem.code, problem.message = "access_denied", mediaErrorURL.ReplaceAllString(err.Error(), "<URL>")
	case errors.Is(err, extractor.ErrNetworkFailed), errors.Is(err, context.DeadlineExceeded), errors.Is(err, downloader.ErrIncompleteDownload), errors.As(err, &network):
		problem.code, problem.message = "network", mediaErrorURL.ReplaceAllString(err.Error(), "<URL>")
	case errors.Is(err, downloader.ErrOutputFailed), errors.As(err, &output), errors.As(err, &path):
		problem.code, problem.message = "output_failed", mediaErrorURL.ReplaceAllString(err.Error(), "<URL>")
	case errors.Is(err, extractor.ErrInvalidURL):
		problem.code, problem.message = "invalid_url", "无法识别该链接。"
	case err != nil:
		problem.message = mediaErrorURL.ReplaceAllString(err.Error(), "<URL>")
	}
	return problem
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
	problem := classifyMediaError(err)
	event.ErrorCode = problem.code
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
	event.Stage, event.Message = "error", problem.message
	return event
}

func (s *DesktopService) emitItemError(taskID, itemID string, err error) {
	problem := classifyMediaError(err)
	s.emitDownload(taskID, itemID, ProgressInfo{Stage: "item-error", ErrorCode: problem.code, Message: problem.message})
}
