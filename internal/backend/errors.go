package backend

import (
	"context"
	"errors"
	"strings"

	"github.com/tyro668/avora/internal/i18n"
	"github.com/tyro668/avora/internal/lmbp"
)

// Failure is a classified backend error; its prefix (POLICY_DENIED, QUOTA_EXHAUSTED, ...) picks the LMBP code.
type Failure string

func (e Failure) Error() string { return string(e) }

// Classify tool response failures without including model text or arguments.
const (
	invalidToolJSON     Failure = "PROTOCOL_MISMATCH: INVALID_TOOL_JSON"
	InvalidToolResponse Failure = "PROTOCOL_MISMATCH: INVALID_TOOL_RESPONSE"
)

var toolFormatHints = map[Failure]i18n.Message{
	invalidToolJSON: {
		ZH: "模型的工具回复不是完整有效的 JSON，未下发工具调用。",
		EN: "The model did not return a complete, valid JSON response. No tool calls were forwarded.",
	},
	InvalidToolResponse: {
		ZH: "模型回复不符合客户端要求的工具格式或调用条件，未下发工具调用。",
		EN: "The model response did not match the client’s tool schema or tool choice. No tool calls were forwarded.",
	},
}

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

// LocalHTTPStatus extracts only a typed status, never untrusted text.
func LocalHTTPStatus(err error) HTTPFailure {
	var status HTTPFailure
	errors.As(err, &status)
	return status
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
	if hint, ok := toolFormatHints[known]; ok {
		msg = "PROTOCOL_MISMATCH: " + hint.Text()
	} else if strings.HasPrefix(string(known), "PROTOCOL_MISMATCH:") && strings.Contains(string(known), "structured tool response") {
		msg = "PROTOCOL_MISMATCH: missing or invalid structured tool response"
	}
	return &lmbp.ErrorBody{Code: lmbp.ErrUpstream, Message: msg, Retryable: retry}
}
