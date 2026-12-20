/** 用户管理口令提交公共处理；口令只走加密信封，不降级成明文。 */
import { errorMessageFrom, passwordTransportMessage } from '@/api/errorMessages'
import {
  buildEnvelope,
  fetchPasswordTransport,
  PasswordCryptoError,
  PasswordTransportError,
} from '@/api/passwordTransport'

/** 把异常翻成界面文案（口令加密层单独翻）。 */
export function messageFor(err: unknown): string {
  if (err instanceof PasswordTransportError || err instanceof PasswordCryptoError) {
    return passwordTransportMessage(err.code, err.params)
  }
  return errorMessageFrom(err)
}

/** 用信封包裹口令；服务端只收明文时抛 PasswordTransportError，不发明文。 */
export async function envelopeFor(username: string, password: string) {
  const transport = await fetchPasswordTransport()
  if (transport.mode === 'plaintext') {
    throw new PasswordTransportError('plaintextRejected')
  }
  return buildEnvelope(transport.key, username, password)
}
