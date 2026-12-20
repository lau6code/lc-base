package faults

import (
	"errors"
	"fmt"

	"github.com/lau6code/lc-base/apps/api/internal/mail"
)

// probeError 是探测失败的载体：kind 是服务自己的哨兵，reason 是驱动原文。
type probeError struct {
	kind error
	// reason 是驱动原文，运维靠它判断主机不通还是账号被拒。
	reason string
}

func NewProbeError(kind error, reason string) error {
	return &probeError{kind: kind, reason: reason}
}

func (e *probeError) Error() string {
	return fmt.Sprintf("%s: %s", e.kind, e.reason)
}

func (e *probeError) Unwrap() error { return e.kind }

// ServiceProbeFailure 拆出探测失败的分类与原因；「连不上」与「认证失败」必须分开，
// 否则运维分不清该查网络还是找账号。kind 是服务自己的哨兵，ok=false 表示不是探测失败。
func ServiceProbeFailure(err error) (reason string, ok bool, kind error) {
	var pe *probeError
	if !errors.As(err, &pe) {
		return "", false, nil
	}
	return pe.reason, true, pe.kind
}

func ClassifyMailProbeError(err error) error {
	if err == nil {
		return nil
	}
	switch {
	case errors.Is(err, mail.ErrAuthFailed):
		return NewProbeError(ErrMailAuthFailed, err.Error())
	case errors.Is(err, mail.ErrUnreachable):
		return NewProbeError(ErrMailUnreachable, err.Error())
	default:
		return NewProbeError(ErrMailSendFailed, err.Error())
	}
}
