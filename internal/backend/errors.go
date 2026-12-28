package backend

import (
	"context"
	"errors"
	"strings"

	"github.com/tyro668/avora/internal/lmbp"
)

// Failure is a classified backend error; its prefix (POLICY_DENIED, QUOTA_EXHAUSTED, ...) picks the LMBP code.
type Failure string

func (e Failure) Error() string { return string(e) }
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
		if strings.HasPrefix(string(known), k+":") {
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
