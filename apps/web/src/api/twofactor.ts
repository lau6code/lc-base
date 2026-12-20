/** 登录二次认证端点（凭预认证令牌，不需要已有会话）。 */
import { get, post } from './client'
import type { AuthUserResponse, MfaSetupInfo, TwoFactorImpact } from '@/types'

/** 用验证码完成二次认证；通过后签发会话 Cookie。 */
export const verifyMfaCode = (challengeToken: string, code: string) =>
  post<AuthUserResponse>('/api/v1/auth/mfa/verify', {
    challenge_token: challengeToken,
    code,
  })

/** 取绑定认证器的密钥与 otpauth URI。 */
export const getMfaSetup = (token: string) =>
  get<MfaSetupInfo>(`/api/v1/auth/mfa/setup?token=${encodeURIComponent(token)}`)

export const confirmMfaSetup = (token: string, code: string) =>
  post<AuthUserResponse>('/api/v1/auth/mfa/setup/confirm', { token, code })

export const sendMailTest = (to: string) => post<void>('/api/v1/admin/mail/test', { to })

export const getTwoFactorImpact = () => get<TwoFactorImpact>('/api/v1/admin/twofactor/impact')
