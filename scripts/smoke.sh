#!/usr/bin/env bash
# 端到端冒烟测试（对着**已运行的实例**跑）。
#
# 注意：本地不提供服务——它测的是真实交付形态（含 go:embed 的前端）。
#
# 用法：
#   ADMIN_PASS='<管理员口令>' BASE_URL=http://127.0.0.1:8082 ./scripts/smoke.sh
#
# 环境变量：
#   BASE_URL   目标地址，默认 http://127.0.0.1:8082
#   ADMIN_USER 管理员用户名，默认 admin
#   ADMIN_PASS 管理员口令（**必填**）
#
# 注意：口令走**应用层加密信封**提交，与前端同一份实现
#    （apps/web/src/api/passwordCrypto.ts，本脚本用 node 直接 import 它）。
#    实例的 password_transport.mode 默认是 `required`，明文会被拒。
#    依赖：node 与 apps/web/node_modules（`pnpm install` 后即有）。
set -euo pipefail

BASE_URL="${BASE_URL:-http://127.0.0.1:8082}"
ADMIN_USER="${ADMIN_USER:-admin}"
: "${ADMIN_PASS:?必须提供 ADMIN_PASS}"

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
# 前端加密模块：脚本与浏览器共用同一份实现，不另写协议。
WEB_CRYPTO_MODULE="$SCRIPT_DIR/../apps/web/src/api/passwordCrypto.ts"

COOKIE_JAR="$(mktemp)"
trap 'rm -f "$COOKIE_JAR"' EXIT

fail() { echo "✗ $*" >&2; exit 1; }
ok()   { echo "✓ $*"; }

# encrypt_password 读 stdin 的 {pubkey, username, password}，输出 login 接口的请求体。
# 复用前端真实实现而不是在 shell 里再写一份协议：协议错位只表现为"解密失败"，
# 第三份实现会让 smoke 与浏览器各自走不同的代码路径。
encrypt_password() {
  node --input-type=module -e '
    const modulePath = process.argv[1]

    const chunks = []
    for await (const chunk of process.stdin) chunks.push(chunk)
    const input = JSON.parse(Buffer.concat(chunks).toString())

    const { encryptPassword } = await import(modulePath)
    const envelope = await encryptPassword(input.pubkey, input.username, input.password)
    process.stdout.write(JSON.stringify({ username: input.username, envelope }))
  ' "$WEB_CRYPTO_MODULE" || fail "生成口令加密信封失败（检查 node 与 apps/web/node_modules）"
}

# build_login_body <pubkey-json> <password>
# 把公钥与口令拼成 encrypt_password 的输入，返回 login 接口的请求体。
build_login_body() {
  local pubkey_json="$1"
  local password="$2"

  printf '%s' "$pubkey_json" | SMOKE_USERNAME="$ADMIN_USER" SMOKE_PASSWORD="$password" python3 -c '
import json, os, sys
json.dump(
    {
        "pubkey": json.load(sys.stdin),
        "username": os.environ["SMOKE_USERNAME"],
        "password": os.environ["SMOKE_PASSWORD"],
    },
    sys.stdout,
)
'
}


curl -fsS "$BASE_URL/healthz" >/dev/null || fail "healthz 不通"
ok "healthz"

curl -fsS "$BASE_URL/readyz" >/dev/null || fail "readyz 不通"
ok "readyz"


body="$(curl -fsS "$BASE_URL/")"
echo "$body" | grep -q 'id="app"' || fail "根路径没有返回前端 index.html"
ok "前端 index.html"

# SPA fallback：浏览器直接开 /users 要拿到 HTML，不是 404 JSON。
code="$(curl -s -o /dev/null -w '%{http_code}' "$BASE_URL/users")"
[ "$code" = "200" ] || fail "SPA fallback 状态码 = $code，期望 200"
ok "SPA fallback"


code="$(curl -s -o /dev/null -w '%{http_code}' "$BASE_URL/api/v1/settings")"
[ "$code" = "401" ] || fail "未登录访问 settings 状态码 = $code，期望 401"
ok "未登录拦截"


pub="$(curl -fsS "$BASE_URL/api/v1/auth/pubkey")"
echo "$pub" | grep -q '"alg":"X25519-HKDF-SHA256-AESGCM"' \
  || fail "口令公钥接口返回不对: $pub"
ok "口令公钥端点"


# 登录请求体用真实公钥现算，不缓存：kid 会随密钥轮换变化，算错了只会得到"解密失败"。
login_body="$(build_login_body "$pub" "$ADMIN_PASS" | encrypt_password)" || exit 1


login="$(curl -fsS -c "$COOKIE_JAR" -X POST "$BASE_URL/api/v1/auth/login" \
  -H 'Content-Type: application/json' \
  --data-binary "$login_body")"
echo "$login" | grep -q '"username"' || fail "登录返回不对: $login"
ok "登录"


curl -fsS -b "$COOKIE_JAR" "$BASE_URL/api/v1/settings" >/dev/null \
  || fail "带会话访问 settings 失败"
ok "会话鉴权"


tok="$(curl -fsS -b "$COOKIE_JAR" -X POST "$BASE_URL/api/v1/auth/tokens" \
  -H 'Content-Type: application/json' \
  -d '{"name":"smoke","scope":"readwrite","never_expires":true}')"
raw="$(echo "$tok" | sed -n 's/.*"token":"\([^"]*\)".*/\1/p')"
[ -n "$raw" ] || fail "令牌创建返回里没有原始令牌: $tok"
ok "令牌创建"

curl -fsS -H "Authorization: Bearer $raw" "$BASE_URL/api/v1/auth/me" >/dev/null \
  || fail "Bearer 令牌鉴权失败"
ok "Bearer 令牌鉴权"

# 令牌不能当 UI 会话口令用：用把令牌当口令加密成的合法信封去登录，必须被拒。
# 令牌不是合法口令，验签通过后口径错误 -> 401；不加密直接发明文会先被 400 挡掉，
# 那样测的就不是"令牌与登录口令隔离"了。
token_login_body="$(build_login_body "$pub" "$raw" | encrypt_password)" || exit 1
code="$(curl -s -o /dev/null -w '%{http_code}' -X POST "$BASE_URL/api/v1/auth/login" \
  -H 'Content-Type: application/json' \
  --data-binary "$token_login_body")"
[ "$code" = "401" ] || fail "令牌应当不能当登录口令用，状态码 = $code"
ok "令牌与登录口令隔离"

echo
echo "全部冒烟用例通过。"
