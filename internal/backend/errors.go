package backend

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/tyro668/avora/internal/lmbp"
)

// Failure is a classified backend error; its prefix (POLICY_DENIED, QUOTA_EXHAUSTED, ...) picks the LMBP code.
type Failure string

func (e Failure) Error() string { return string(e) }

// HTTPFailure carries only the numeric HTTP status, never a URL, response
// body or header. Its public classification still goes through ErrorBody.
type HTTPFailure int

func (e HTTPFailure) Unwrap() error {
	switch e {
	case 401, 403:
		return Failure("AUTH_REQUIRED")
	case 429:
		return Failure("PROVIDER_RATE_LIMITED")
	}
	return Failure("UPSTREAM_ERROR")
}
func (e HTTPFailure) Error() string { return e.Unwrap().Error() }

// LocalHint is for the device's own live task display, not the wire or audit
// log. Never extract status or instructions from untrusted provider text.
func LocalHint(err error) string {
	var status HTTPFailure
	if !errors.As(err, &status) || status < 100 || status > 599 {
		return ""
	}
	advice := "请检查模型服务与请求配置。"
	switch status {
	case 401, 403:
		advice = "请检查模型服务的凭据和访问权限。"
	case 404:
		advice = "请检查服务地址、接口路径和模型名称。"
	case 413:
		advice = "请缩短输入或减小附件。"
	case 429:
		advice = "请求受限，请稍后重试或检查可用额度。"
	case 502, 503, 504:
		advice = "模型服务暂不可用，请检查服务状态后重试。"
	}
	return fmt.Sprintf("HTTP %d · %s", status, advice)
}

func ErrorBody(err error) *lmbp.ErrorBody {
	switch {
	case err == nil:
		return nil
	case errors.Is(err, context.Canceled):
		return &lmbp.ErrorBody{Code: lmbp.ErrCancelled, Message: "cancelled"}
	case errors.Is(err, context.DeadlineExceeded):
		return &lmbp.ErrorBody{Code: lmbp.ErrTimeout, Message: "runtime deadline elapsed"}
	}
	var known Failure
	if errors.As(err, &known) {
		switch {
		case strings.HasPrefix(err.Error(), "POLICY_DENIED"):
			return &lmbp.ErrorBody{Code: lmbp.ErrForbidden, Message: err.Error()}
		case strings.HasPrefix(err.Error(), "CAPABILITY_UNSUPPORTED"):
			return &lmbp.ErrorBody{Code: lmbp.ErrUnsupported, Message: err.Error()}
		case strings.HasPrefix(err.Error(), lmbp.ErrBadRequest):
			return &lmbp.ErrorBody{Code: lmbp.ErrBadRequest, Message: err.Error()}
		case strings.HasPrefix(err.Error(), lmbp.ErrPayloadTooLarge):
			return &lmbp.ErrorBody{Code: lmbp.ErrPayloadTooLarge, Message: err.Error()}
		}
	}
	retry := errors.As(err, &known) && (strings.HasPrefix(err.Error(), "PROVIDER_RATE_LIMITED") || strings.HasPrefix(err.Error(), "QUOTA_EXHAUSTED"))
	// Do not relay upstream diagnostics, local paths or prompts to the SaaS.
	class := "UPSTREAM_ERROR"
	for _, k := range []string{"PROVIDER_RATE_LIMITED", "QUOTA_EXHAUSTED", "AUTH_REQUIRED"} {
		if string(known) == k || strings.HasPrefix(string(known), k+":") {
			class = k
			break
		}
	}
	msg := class + ": local model request failed"
	if strings.HasPrefix(string(known), "PROTOCOL_MISMATCH:") && strings.Contains(string(known), "structured tool response") {
		msg = "PROTOCOL_MISMATCH: missing or invalid structured tool response"
	}
	return &lmbp.ErrorBody{Code: lmbp.ErrUpstream, Message: msg, Retryable: retry}
}
