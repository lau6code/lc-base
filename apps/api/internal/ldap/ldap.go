// Package ldap 实现 LDAP simple bind 认证、用户条目属性读取与 RFC 4514 DN 转义。
package ldap

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"net"
	"net/url"
	"strings"
	"time"

	"github.com/go-ldap/ldap/v3"
)

// 凭据无效与目录不可达必须分开：网络抖动被当成口令错会计入登录失败并锁死账号。
// ErrInvalidConfig 算服务故障（不计数），但需单独可辨。
var (
	// ErrInvalidCredentials 表示凭据无效（口令错 / 该 DN 不存在）。
	ErrInvalidCredentials = errors.New("ldap: 凭据无效")
	// 目录不可达（连不上 / 超时 / 服务器忙 / 协议层错误），不是用户的错。
	ErrUnavailable = errors.New("ldap: 目录不可达")
	// 与 ErrUnavailable 分开：bind 已成功却读不到自身条目是 ACL/条目问题，
	// 说成"目录不可达"会让人去查网络。
	ErrAttributesUnavailable = errors.New("ldap: 读不到用户属性")
	// 配置不合法（user_segment 占位符缺失或重复）。
	ErrInvalidConfig = errors.New("ldap: 配置无效")
)

type Authenticator interface {
	// 失败必须能用 errors.Is 区分 ErrInvalidCredentials（用户输错，计入退避）
	// 与 ErrUnavailable（目录侧故障，不是用户的错）。
	Profile(ctx context.Context, username, password string) (Profile, error)
}

// Profile 是目录条目里的用户属性；取不到属性即空串（目录里确实没有，不是失败）。
type Profile struct {
	Email       string
	DisplayName string
}

var (
	_ Authenticator = (*Client)(nil)
	_ Authenticator = (*Fake)(nil)
)

type Config struct {
	URL         string
	DC          string
	UserSegment string
	StartTLS    bool
	Timeout     time.Duration
}

type Client struct {
	cfg Config
}

func New(cfg Config) *Client {
	if cfg.Timeout <= 0 {
		cfg.Timeout = 5 * time.Second
	}
	return &Client{cfg: cfg}
}

// 校验口令并读回目录属性：以用户自身 DN 做一次 bind + 一次 search，不需要服务账号；
// ctx 只在连接前查一次（go-ldap 连接过程不吃 ctx）。
func (c *Client) Profile(ctx context.Context, username, password string) (Profile, error) {
	if err := ctx.Err(); err != nil {
		return Profile{}, err
	}
	// 先拦空口令：不少 LDAP 服务器会将其当匿名 bind 并返回成功，等于认证绕过
	// （go-ldap 自身也会拒，但双保险不依赖库的默认行为）。
	if password == "" {
		return Profile{}, fmt.Errorf("%w: 空口令", ErrInvalidCredentials)
	}
	dn, err := BuildBindDN(c.cfg.UserSegment, c.cfg.DC, username)
	if err != nil {
		return Profile{}, err
	}
	conn, err := c.dial()
	if err != nil {
		// 配置不合法（模板不对）不是目录故障：报成不可达会让人去查网络。
		if errors.Is(err, ErrInvalidConfig) {
			return Profile{}, err
		}
		return Profile{}, fmt.Errorf("%w: %w", ErrUnavailable, err)
	}
	defer conn.Close()

	if _, err := conn.SimpleBind(ldap.NewSimpleBindRequest(dn, password, nil)); err != nil {
		return Profile{}, classifyBindError(err)
	}
	entry, err := c.lookup(conn, dn, username)
	if err != nil {
		return Profile{}, err
	}
	return profileFromEntry(entry), nil
}

// 先按自身 DN + base scope 读（最小权限）；被拒或没命中再退到子树搜索，
// 读不到属性要显式暴露，不能让邮箱永远为空。网络错误归 ErrUnavailable，权限/条目类归 ErrAttributesUnavailable。
func (c *Client) lookup(conn *ldap.Conn, dn, username string) (*ldap.Entry, error) {
	req := ldap.NewSearchRequest(dn, ldap.ScopeBaseObject, ldap.NeverDerefAliases, 2, 0, false,
		"(objectClass=*)", nil, nil)
	res, err := conn.Search(req)
	if err == nil {
		if len(res.Entries) > 0 {
			return res.Entries[0], nil
		}
		err = fmt.Errorf("%w: base scope 读 %s 没有命中条目", errNoEntry, dn)
	} else if !isAccessDenied(err) {
		return nil, fmt.Errorf("%w: %w", ErrUnavailable, err)
	}
	base := c.cfg.DC
	if base == "" {
		return nil, fmt.Errorf("%w: %w", ErrAttributesUnavailable, err)
	}
	attr := userAttrFromSegment(c.cfg.UserSegment)
	filter := fmt.Sprintf("(%s=%s)", attr, ldap.EscapeFilter(username))
	sub := ldap.NewSearchRequest(base, ldap.ScopeWholeSubtree, ldap.NeverDerefAliases, 2, 0, false,
		filter, nil, nil)
	sres, serr := conn.Search(sub)
	if serr != nil {
		if isAccessDenied(serr) {
			return nil, fmt.Errorf("%w（子树搜索 %s 也被拒）: %w", ErrAttributesUnavailable, filter, serr)
		}
		return nil, fmt.Errorf("%w（子树搜索 %s 失败）: %w", ErrUnavailable, filter, serr)
	}
	return pickUniqueEntry(sres.Entries, filter)
}

// 从子树搜索结果里挑唯一一条；命中多条不能随便取第一条，
// 否则邮箱与显示名可能从别的同名条目同步进这个账号。
func pickUniqueEntry(entries []*ldap.Entry, filter string) (*ldap.Entry, error) {
	if len(entries) == 0 {
		return nil, fmt.Errorf("%w（子树搜索 %s 没有命中条目）", ErrAttributesUnavailable, filter)
	}
	if len(entries) > 1 {
		return nil, fmt.Errorf("%w（子树搜索 %s 命中多个条目，无法确定是哪一个）", ErrAttributesUnavailable, filter)
	}
	return entries[0], nil
}

var errNoEntry = errors.New("ldap: 没有命中条目")

func isAccessDenied(err error) bool {
	return ldap.IsErrorWithCode(err, ldap.LDAPResultInsufficientAccessRights)
}

// 从 user_segment 取用户名属性名（"uid={0},ou=people" → "uid"）；
// 取不到回退 "uid"，猜错只会让本次搜索也失败并照常报错。
func userAttrFromSegment(segment string) string {
	seg := strings.TrimSpace(segment)
	if i := strings.Index(seg, "{0}"); i > 0 {
		name := strings.TrimSpace(seg[:i])
		if j := strings.LastIndex(name, ","); j >= 0 {
			name = name[j+1:]
		}
		name = strings.TrimSuffix(strings.TrimSpace(name), "=")
		if name != "" {
			return name
		}
	}
	return "uid"
}

// 按 mail→email、displayName→cn 取属性（大小写不敏感），取不到即空串；
// 优先级必须显式排，Attributes 是 map，遍历顺序随机。
func profileFromEntry(e *ldap.Entry) Profile {
	mail := firstAttr(e, "mail")
	email := firstAttr(e, "email")
	display := firstAttr(e, "displayname")
	cn := firstAttr(e, "cn")
	p := Profile{Email: mail}
	if p.Email == "" {
		p.Email = email
	}
	p.DisplayName = display
	if p.DisplayName == "" {
		p.DisplayName = cn
	}
	return p
}

func firstAttr(e *ldap.Entry, lowerName string) string {
	for _, v := range e.GetEqualFoldAttributeValues(lowerName) {
		if v = strings.TrimSpace(v); v != "" {
			return v
		}
	}
	return ""
}

// 按 result code 区分凭据无效与目录不可达；拿不准宁可算故障，算成凭据无效会误伤登录退避计数。
func classifyBindError(err error) error {
	switch {
	case ldap.IsErrorAnyOf(err,
		ldap.LDAPResultInvalidCredentials,
		ldap.LDAPResultNoSuchObject,
		ldap.LDAPResultInappropriateAuthentication,
	):
		return fmt.Errorf("%w: %w", ErrInvalidCredentials, err)
	default:
		return fmt.Errorf("%w: %w", ErrUnavailable, err)
	}
}

func (c *Client) dial() (*ldap.Conn, error) {
	dialer := &net.Dialer{Timeout: c.cfg.Timeout}
	opts := []ldap.DialOpt{ldap.DialWithDialer(dialer)}
	if strings.HasPrefix(c.cfg.URL, "ldaps://") {
		opts = append(opts, ldap.DialWithTLSConfig(
			&tls.Config{MinVersion: tls.VersionTLS12, ServerName: hostOf(c.cfg.URL)}))
	}
	conn, err := ldap.DialURL(c.cfg.URL, opts...)
	if err != nil {
		return nil, fmt.Errorf("ldap 连接 %s: %w", c.cfg.URL, err)
	}
	conn.SetTimeout(c.cfg.Timeout)
	if !strings.HasPrefix(c.cfg.URL, "ldaps://") && c.cfg.StartTLS {
		if err := conn.StartTLS(&tls.Config{
			MinVersion: tls.VersionTLS12,
			ServerName: hostOf(c.cfg.URL),
		}); err != nil {
			conn.Close()
			return nil, fmt.Errorf("ldap starttls: %w", err)
		}
	}
	return conn, nil
}

// 取主机名用于 TLS SNI。
func hostOf(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return ""
	}
	return u.Hostname()
}

// 按 RFC 4514 拼用户 DN；模板必须恰好一个 {0}，否则返回 ErrInvalidConfig。
func BuildBindDN(userSegment, dc, username string) (string, error) {
	if n := strings.Count(userSegment, "{0}"); n != 1 {
		return "", fmt.Errorf("%w: user_segment 必须且只能包含一个 {0} 占位符（实际 %d 个）", ErrInvalidConfig, n)
	}
	escaped := EscapeDNValue(username)
	dn := strings.Replace(userSegment, "{0}", escaped, 1)
	if dc = strings.TrimSpace(dc); dc != "" {
		dn += "," + dc
	}
	return dn, nil
}

// 按 RFC 4514 §2.4 转义属性值：特殊字符、开头 #、首尾空格（服务器会剥掉空格）、控制/非 ASCII。
func EscapeDNValue(v string) string {
	if v == "" {
		return ""
	}
	var b strings.Builder
	for i, r := range v {
		switch r {
		case ',', '+', '"', '\\', '<', '>', ';', '=':
			b.WriteByte('\\')
			b.WriteRune(r)
		case '#':
			if i == 0 {
				b.WriteString("\\#")
			} else {
				b.WriteRune(r)
			}
		case ' ':
			if i == 0 || i == len(v)-1 {
				b.WriteString("\\ ")
			} else {
				b.WriteByte(' ')
			}
		default:
			if r < 0x20 || r > 0x7e {
				for _, c := range []byte(string(r)) {
					fmt.Fprintf(&b, "\\%02X", c)
				}
				continue
			}
			b.WriteRune(r)
		}
	}
	return b.String()
}

// 测试用假实现，行为必须与 Client 一致，否则测试不会暴露偏差。
type Fake struct {
	Users map[string]string
	// 未登记用户取空 Profile——空属性与读属性失败（Err）是两件事。
	Profiles map[string]Profile
	// 非 nil 时（空口令除外）所有 bind 返回该错误；模拟目录不可达请传 ErrUnavailable。
	Err error
}

// 模拟口令校验；空口令检查排在 f.Err 之前（真实现先拦空口令再拨号），否则测试不会因空口令失败。
func (f *Fake) bind(_ context.Context, username, password string) error {
	if password == "" {
		return fmt.Errorf("%w: 空口令", ErrInvalidCredentials)
	}
	if f.Err != nil {
		return f.Err
	}
	want, ok := f.Users[username]
	if !ok || want != password {
		return fmt.Errorf("%w: 用户不存在或口令错误", ErrInvalidCredentials)
	}
	return nil
}

// 模拟"校验口令 + 读目录属性"，失败口径与 Client.Profile 一致。
func (f *Fake) Profile(ctx context.Context, username, password string) (Profile, error) {
	if err := f.bind(ctx, username, password); err != nil {
		return Profile{}, err
	}
	return f.Profiles[username], nil
}
