package auth

import (
	"errors"
	"net/http"
	"time"

	"github.com/lau6code/lc-base/apps/api/internal/domain"
	"github.com/lau6code/lc-base/apps/api/internal/server/webapp"
	"github.com/lau6code/lc-base/apps/api/internal/service/faults"
	servicetwofactor "github.com/lau6code/lc-base/apps/api/internal/service/twofactor"
	"github.com/lau6code/lc-base/apps/api/internal/totp"
)

// 二次认证状态值（登录响应的 status 字段）。
const (
	TwoFactorStatusRequired      = "mfa_required"
	TwoFactorStatusSetupRequired = "mfa_setup_required"
)

type MfaVerifyRequest struct {
	ChallengeToken string `json:"challenge_token"`
	Code           string `json:"code"`
}

type MfaSetupResponse struct {
	Secret     string `json:"secret"`
	OTPAuthURI string `json:"otpauth_uri"`
	Token      string `json:"token,omitempty"`
}

type MfaSetupConfirmRequest struct {
	Token string `json:"token"`
	Code  string `json:"code"`
}

// 令牌先消费再校验（不可重放）；令牌无效与验证码错回同一错误，避免探测令牌是否存在。
func (h *Handlers) handleMFAVerify(w http.ResponseWriter, r *http.Request) {
	var req MfaVerifyRequest
	if err := h.DecodeJSON(w, r, &req); err != nil {
		h.WriteDecodeError(w, r, err)
		return
	}
	challenge, err := h.TwoFactor.ConsumeChallenge(r.Context(), req.ChallengeToken)
	if err != nil {
		if errors.Is(err, faults.ErrChallengeInvalid) {
			webapp.WriteError(w, http.StatusBadRequest, webapp.ErrCodeTwoFAInvalidCode, "验证码不正确或会话已过期")
			return
		}
		h.Logger.Error("消费二次认证令牌失败", "err", err)
		webapp.WriteError(w, http.StatusServiceUnavailable, webapp.ErrCodeServiceUnavailable, "二次认证服务不可用")
		return
	}
	if challenge.Channel == servicetwofactor.TwoFactorChannelSetup {
		webapp.WriteError(w, http.StatusBadRequest, webapp.ErrCodeTwoFAInvalidCode, "请先完成认证器绑定")
		return
	}
	if challenge.Channel == servicetwofactor.TwoFactorChannelEmail {
		err = h.TwoFactor.VerifyEmailCode(r.Context(), challenge.UserID, req.Code)
	} else {
		err = h.verifyTOTPForUser(r, challenge.UserID, req.Code)
	}
	if err != nil {
		if name, nameErr := h.TwoFactor.Username(r.Context(), challenge.UserID); nameErr == nil {
			webapp.SetAuditUsername(r.Context(), name)
		} else {
			h.Logger.Warn("审计记录失败登录时读用户名失败", "user_id", challenge.UserID, "err", nameErr)
		}
		h.WriteTwoFAError(w, r, err)
		return
	}
	u, err := h.TwoFactor.User(r.Context(), challenge.UserID)
	if err != nil {
		h.Logger.Error("读用户失败", "user_id", challenge.UserID, "err", err)
		webapp.WriteError(w, http.StatusInternalServerError, webapp.ErrCodeInternal, "服务端内部错误")
		return
	}
	h.CompleteLogin(w, r, u)
}

// 返回绑定认证器要用的临时密钥，不落库，确认验证码后才写入。
func (h *Handlers) handleMFASetup(w http.ResponseWriter, r *http.Request) {
	token := r.URL.Query().Get("token")
	challenge, ok, err := h.TwoFactor.PeekChallenge(r.Context(), token)
	if err != nil {
		h.Logger.Error("读二次认证令牌失败", "err", err)
		webapp.WriteError(w, http.StatusServiceUnavailable, webapp.ErrCodeServiceUnavailable, "二次认证服务不可用")
		return
	}
	if !ok || challenge.Channel != servicetwofactor.TwoFactorChannelSetup {
		webapp.WriteError(w, http.StatusBadRequest, webapp.ErrCodeTwoFAInvalidCode, "绑定会话无效或已过期")
		return
	}
	secret, err := totp.GenerateSecret()
	if err != nil {
		h.Logger.Error("生成 TOTP 密钥失败", "err", err)
		webapp.WriteError(w, http.StatusInternalServerError, webapp.ErrCodeInternal, "服务端内部错误")
		return
	}
	if err := h.TwoFactor.AttachSetupSecret(r.Context(), token, secret); err != nil {
		h.Logger.Error("保存待绑定的 TOTP 密钥失败", "err", err)
		webapp.WriteError(w, http.StatusServiceUnavailable, webapp.ErrCodeServiceUnavailable, "二次认证服务不可用")
		return
	}
	username, err := h.TwoFactor.Username(r.Context(), challenge.UserID)
	if err != nil {
		h.Logger.Error("读用户名失败", "user_id", challenge.UserID, "err", err)
		webapp.WriteError(w, http.StatusInternalServerError, webapp.ErrCodeInternal, "服务端内部错误")
		return
	}
	webapp.WriteJSON(w, http.StatusOK, MfaSetupResponse{
		Secret:     secret,
		OTPAuthURI: totp.OTPAuthURI(h.SystemTitle(), username, secret),
	})
}

// 确认绑定认证器；通过后直接签发会话，绑定完就该进系统。
func (h *Handlers) handleMFASetupConfirm(w http.ResponseWriter, r *http.Request) {
	var req MfaSetupConfirmRequest
	if err := h.DecodeJSON(w, r, &req); err != nil {
		h.WriteDecodeError(w, r, err)
		return
	}
	challenge, err := h.TwoFactor.ConsumeChallenge(r.Context(), req.Token)
	if err != nil {
		if errors.Is(err, faults.ErrChallengeInvalid) {
			webapp.WriteError(w, http.StatusBadRequest, webapp.ErrCodeTwoFAInvalidCode, "验证码不正确或会话已过期")
			return
		}
		h.Logger.Error("消费二次认证令牌失败", "err", err)
		webapp.WriteError(w, http.StatusServiceUnavailable, webapp.ErrCodeServiceUnavailable, "二次认证服务不可用")
		return
	}
	if challenge.Channel != servicetwofactor.TwoFactorChannelSetup || challenge.SetupSecret == "" {
		webapp.WriteError(w, http.StatusBadRequest, webapp.ErrCodeTwoFAInvalidCode, "绑定会话无效或已过期")
		return
	}
	ok, err := totp.Validate(challenge.SetupSecret, req.Code, time.Now())
	if err != nil {
		h.Logger.Error("校验 TOTP 失败", "err", err)
		webapp.WriteError(w, http.StatusInternalServerError, webapp.ErrCodeInternal, "服务端内部错误")
		return
	}
	if !ok {
		webapp.WriteError(w, http.StatusBadRequest, webapp.ErrCodeTwoFAInvalidCode, "验证码不正确")
		return
	}
	if err := h.TwoFactor.BindTOTP(r.Context(), challenge.UserID, challenge.SetupSecret); err != nil {
		h.Logger.Error("绑定认证器失败", "err", err)
		webapp.WriteError(w, http.StatusInternalServerError, webapp.ErrCodeInternal, "服务端内部错误")
		return
	}
	u, err := h.TwoFactor.User(r.Context(), challenge.UserID)
	if err != nil {
		h.Logger.Error("读用户失败", "user_id", challenge.UserID, "err", err)
		webapp.WriteError(w, http.StatusInternalServerError, webapp.ErrCodeInternal, "服务端内部错误")
		return
	}
	h.CompleteLogin(w, r, u)
}

func (h *Handlers) verifyTOTPForUser(r *http.Request, userID int64, code string) error {
	secret, err := h.TwoFactor.LoadMFASecret(r.Context(), userID)
	if err != nil {
		if errors.Is(err, faults.ErrNotBound) {
			return faults.ErrInvalidCode
		}
		return err
	}
	ok, err := h.TwoFactor.VerifyTOTPCode(r.Context(), secret, code)
	if err != nil {
		return err
	}
	if !ok {
		return faults.ErrInvalidCode
	}
	return nil
}

func (h *Handlers) WriteTwoFAError(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, faults.ErrInvalidCode):
		webapp.WriteError(w, http.StatusBadRequest, webapp.ErrCodeTwoFAInvalidCode, "验证码不正确")
	case errors.Is(err, faults.ErrCodeExpired):
		webapp.WriteError(w, http.StatusBadRequest, webapp.ErrCodeTwoFAExpired, "验证码已作废，请重新登录")
	default:
		h.Logger.Error("二次认证失败", "err", err)
		webapp.WriteError(w, http.StatusServiceUnavailable, webapp.ErrCodeServiceUnavailable, "二次认证服务不可用")
	}
}

// 发起二次认证挑战；邮件发不出去就不签发令牌，否则用户会等一个永远不来的验证码。
func (h *Handlers) IssueChallenge(w http.ResponseWriter, r *http.Request, u *domain.User, channel string) {
	switch channel {
	case servicetwofactor.TwoFactorChannelEmail:
		if err := h.TwoFactor.IssueEmailCode(r.Context(), u.ID, u.Email); err != nil {
			// 邮件发不出去是服务端故障（SMTP 不可用），回 401 会让用户以为口令错了。
			h.Logger.Error("发送验证码邮件失败", "user_id", u.ID, "err", err)
			webapp.WriteError(w, http.StatusServiceUnavailable, webapp.ErrCodeServiceUnavailable, "验证码邮件发送失败")
			return
		}
	}
	token, err := h.TwoFactor.IssueSignInChallenge(r.Context(), u.ID, channel)
	if err != nil {
		h.Logger.Error("签发二次认证令牌失败", "user_id", u.ID, "err", err)
		webapp.WriteError(w, http.StatusServiceUnavailable, webapp.ErrCodeServiceUnavailable, "二次认证服务不可用")
		return
	}
	if channel == servicetwofactor.TwoFactorChannelSetup {
		webapp.WriteJSON(w, http.StatusOK, LoginResponse{
			Status:     TwoFactorStatusSetupRequired,
			SetupToken: token,
		})
		return
	}
	webapp.WriteJSON(w, http.StatusOK, LoginResponse{
		Status:         TwoFactorStatusRequired,
		ChallengeToken: token,
		Channel:        channel,
	})
}
