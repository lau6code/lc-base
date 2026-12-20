# 发布说明

本文件记录面向**已经部署过该项目的使用者**的变化：改了行为的地方、升级时需要做的事、
以及为了确认改动落地而做的核对。日常开发约定与验证命令见 [AGENTS.md](./AGENTS.md) 与
[README](./README.md)「本地开发」一节。

---

## 未发布

### 邮件重置口令

本地账号忘记口令时，可以凭绑定邮箱收到的 6 位验证码自助重置，不需要管理员出手。
LDAP 账号与没有邮箱的账号不可用（口令由目录管或压根没留邮箱）。

**变化**

- 新增 `POST /api/v1/auth/password-reset/request`（申请验证码）与
  `POST /api/v1/auth/password-reset/confirm`（校验验证码并设置新口令）。
- `GET /api/v1/auth/pubkey` 的响应增加 `password_reset_available` 布尔字段：
  `mail.*` 配置完整时为 `true`，登录页据此显示「忘记口令？」入口。
- 新增错误码 `password_reset_invalid` / `password_reset_expired` /
  `password_reset_mail_failed`，以及 `password_changed_revoke_failed`
  （口令已改但部分会话或令牌没能失效）。
- **不新增设置项**：能不能用重置由 `mail.*` 配置是否完整决定，配好后入口自动出现。

**安全口径**

- 申请端点对外恒回 `200 {"sent": true}`：账号不存在、已禁用、是 LDAP、没有邮箱、
  处于 60 秒重发冷却期，都回同一个响应——分开就成了账号枚举接口。
  发不出邮件时回 `502`，且这个错误与账号无关：SMTP 没配好或服务器故障时，
  所有用户名都拿到同一个 `502`。
- 确认端点把「验证码不对」与「该账号不能重置」合成同一个错误码。
  残留差异：可重置但还没申请过码的账号拿到 `password_reset_expired`，不存在的账号拿到
  `password_reset_invalid`；按正常客户端「先申请再确认」的顺序，两者都是 `password_reset_invalid`。
- 重置成功后**不签发会话**：用户回登录页用新口令登录，实例开了二次认证的话照常过第二道门。
- 重置成功会吊销该账号的全部会话与令牌，并把会话签名密钥从缓存里删干净。

### 会话签名密钥改按用户存放，吊销时真正删除

**变化**

- 会话密钥不再按 `jwt-secret:<sid>` 平铺存放，改为按用户归拢成一个键
  `jwt-user-secrets:<userID>`（值是该用户全部会话的密钥，每条自带到期时间）。
- `SessionService.RevokeAll` 现在**真的删掉**这个用户的会话密钥，而不只是删纪元键。
  以前旧 token 虽然校验不过，签名密钥本身还留在缓存里——能读到缓存的人
  （共享 Redis、备份、其他实例）可以拿它伪造那个会话的 JWT。
- 改密（自助改密与管理员重置）也会删掉会话密钥包。

**升级须知**

Redis 里旧键 `jwt-secret:<sid>` 下的会话密钥**不会被继承**，也不做迁移：

| 缓存内容 | 升级后表现 |
|---|---|
| Web 会话（`jwt-secret:` 等） | 全部失效，已登录用户需要重新登录 |
| 登录失败计数与锁定 | 清零，正在锁定的账号可立即重试 |
| 二次认证挑战、邮件验证码 | 失效，重新登录后重新签发 |
| 口令加密私钥（Redis 权威源模式） | **仅影响 Redis 缓存后端**：权威源里的 `password-key` 读不到，密钥库会生成一把新钥匙（`kid` 变化），持有旧 `kid` 的客户端在刷新公钥前会收到「口令信封无效」。`local` 缓存后端不受影响——密钥来自磁盘上的 `password-key.pem`，重启后 `kid` 不变 |

### 缓存键与会话 Cookie 去掉 `lb` 前缀

> 本节行为已在 `v0.0.0-smoke` 构建上对着独立实例实测，逐条结论见文末「实测核对」。

**变化**

- 会话 Cookie `lb_session` → `lc_session`
- 缓存逻辑键去掉 `lb:` 前缀：`lb:password-key`、`lb:password-nonce:`、`lb:jwt-secret:`、
  `lb:jwt-session-epoch:`、`lb:jwt-active-session:`、`lb:mfa:`、`lb:email-code:`、
  `lb:email-code-attempts:`、`lb:login-fail:`、`lb:readyz` → 去掉前缀

命名空间不再写进键名，统一由 Redis 后端的 `cache.redis.prefix`（默认 `lc:`）在客户端拼上
（`internal/cache` 的 `Redis.key`），进程内缓存直接用逻辑键。

**升级须知**

Redis 里旧前缀的键不会被继承，也不做迁移：

| 缓存内容 | 升级后表现 |
|---|---|
| Web 会话（`jwt-secret:` 等） | 全部失效，已登录用户需要重新登录 |
| 登录失败计数与锁定 | 清零，正在锁定的账号可立即重试 |
| 二次认证挑战、邮件验证码 | 失效，重新登录后重新签发 |
| 口令加密私钥（Redis 权威源模式） | **仅影响 Redis 缓存后端**：权威源里的 `lb:password-key` 读不到，密钥库会生成一把新钥匙（`kid` 变化），持有旧 `kid` 的客户端在刷新公钥前会收到「口令信封无效」。`local` 缓存后端不受影响——密钥来自磁盘上的 `password-key.pem`，重启后 `kid` 不变（实测三次启动 kid 一致） |

浏览器里的旧 `lb_session` Cookie 无人读取，会在自身有效期结束后自然消失，无需手工清理。
实测确认：服务端只按配置里的 Cookie 名写入与读取，请求里残留的旧名 Cookie 不会影响鉴权结论。

**旧键名清理说明**

本次除了上面这些以字符串常量定义在代码里的键，还清理了散落在其他位置的旧名字：

- **文档**：`docs/design/` 九篇设计文档、superpowers 的 spec / plan 记录里凡是描述缓存键或
  Cookie 名的地方，全部改为新名字；`04-auth.md` 统一声明「键名不带命名空间前缀」。
- **README**：`lb_session` 的说明改为 `lc_session`。
- **冒烟脚本**：`scripts/smoke.sh` 同步改为加密信封登录（旧写法直接发明文，在默认
  `password_transport.mode=required` 下会被 400 挡掉）。
- **常见误判**：`lb:` 这种以冒号结尾的子串在配置、日志与代码里都没有别的用途，检索时不需要
  再排除误报；`lb_session` 只在 Cookie 名场景出现。

**核对**

改动落地后对整个仓库做了一次残留检查，`lb_session` 与 `lb:` 均 0 处命中：

- 范围：`docs/` 全部文档、`apps/api` 与 `apps/web/src` 源码、`scripts/`，以及被 `.gitignore`
  排除的前端构建产物 `apps/api/internal/web/dist`、`apps/web/dist`
- 大小写不敏感检索同样 0 处
- 实现层当前取值：Cookie 名来自 `config.Default().Session.CookieName`（`lc_session`）；
  缓存逻辑键为 `password-key`、`password-nonce:`、`jwt-secret:`、`jwt-session-epoch:`、
  `jwt-active-session:`、`mfa:`、`email-code:`、`email-code-attempts:`、`login-fail:`、`readyz`，
  均不带前缀

复现方式（仓库根目录）：

```bash
grep -rn "lb_session\|lb:" . --exclude-dir=.git --exclude-dir=node_modules
```

**实测核对**

`v0.0.0-smoke` 构建 + 独立实例（sqlite + 进程内缓存）实测，结论与上文一致：

| 行为 | 实测结果 |
|---|---|
| 会话随登出失效 | 登出 `204` 后同一 Cookie 访问 `/auth/me` → `401` |
| 改密使旧会话失效 | 改密 `200` 后旧会话 `/auth/me` → `401`（`pwv` 失配）；新口令可登录 |
| 登录失败退避 | 连续 5 次错误后，正确口令返回 `401 login_locked` |
| 失败计数是缓存态 | 重启实例后正确口令立即 `200`（计数没有落库，重启即清空） |
| 二次认证挑战单次使用 | 错误验证码 `400` 后，同一 token 再用 → `400`（已作废） |
| TOTP 绑定 | 正确验证码确认后 `200` 并下发会话 Cookie |
| 邮件验证码 | 未配 SMTP 时登录直接 `503`（日志 `发送验证码邮件失败: SMTP 主机为空`），不建会话 |
| 私钥 `kid` 稳定性 | `local` 缓存后端下三次启动 `kid` 不变（权威源是 `password-key.pem`） |

未覆盖：Redis 后端下旧 `lb:*` 键的表现——本地没有可用 Redis，这一条按代码路径推断，
没有实测；需要 Redis 环境时按上文「升级须知」第二行预期（读不到 → 生成新密钥）验证。

---

## 说明

- 本文件只记「会影响到使用者」的变化，不逐条罗列内部重构；逐次提交的细节看 `git log`。
- 版本号以 `make build VERSION=…` 注入的二进制版本为准（`lc-base -version` 查看），
  本文件的分节标题在正式发版时改成对应版本号。
