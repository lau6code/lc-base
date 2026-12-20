// Package mail 通过 SMTP 发信，目前只用于登录时的邮件二次认证验证码。
package mail

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"net"
	"net/smtp"
	"strings"
	"time"
)

const (
	SecurityNone     = "none"
	SecurityStartTLS = "starttls"
	SecurityTLS      = "tls"
	// SMTP 端点不可达时，登录接口不能挂在那儿等 TCP 超时。
	DefaultTimeout = 10 * time.Second
)

var (
	// 与 ErrAuthFailed 分开：「地址不通」与「账号被拒」要修的地方不同。
	ErrUnreachable = errors.New("连不上 SMTP 服务器")
	ErrAuthFailed  = errors.New("SMTP 认证失败")
	// 服务器与配置对不上：问候失败、没有 STARTTLS 或 AUTH 扩展。
	// 这类故障与收件人无关，调用方要能把它与「这个地址发不出去」分开。
	ErrServerIncompatible = errors.New("SMTP 服务器与配置不匹配")
)

type Config struct {
	Host        string
	Port        int
	Username    string
	Password    string
	Security    string
	FromAddress string
	Timeout     time.Duration
}

func (c Config) Validate() error {
	if strings.TrimSpace(c.Host) == "" {
		return errors.New("SMTP 主机为空")
	}
	if c.Port < 1 || c.Port > 65535 {
		return fmt.Errorf("SMTP 端口非法: %d", c.Port)
	}
	switch c.Security {
	case SecurityNone, SecurityStartTLS, SecurityTLS:
	default:
		return fmt.Errorf("SMTP 安全模式非法: %q（支持 none|starttls|tls）", c.Security)
	}
	if strings.TrimSpace(c.FromAddress) == "" {
		return errors.New("发件人地址为空")
	}
	return nil
}

func Send(ctx context.Context, cfg Config, to, subject, body string) error {
	if err := cfg.Validate(); err != nil {
		return err
	}
	if strings.TrimSpace(to) == "" {
		return errors.New("收件人地址为空")
	}
	client, err := openClient(ctx, cfg)
	if err != nil {
		return err
	}
	defer client.Close()

	if err := client.Mail(cfg.FromAddress); err != nil {
		return fmt.Errorf("SMTP 发件人被拒: %w", err)
	}
	if err := client.Rcpt(to); err != nil {
		return fmt.Errorf("SMTP 收件人被拒: %w", err)
	}
	wc, err := client.Data()
	if err != nil {
		return fmt.Errorf("SMTP 数据通道打开失败: %w", err)
	}
	msg := fmt.Sprintf("From: %s\r\nTo: %s\r\nSubject: %s\r\n"+
		"MIME-Version: 1.0\r\nContent-Type: text/plain; charset=UTF-8\r\n\r\n%s\r\n",
		cfg.FromAddress, to, subject, body)
	if _, err := wc.Write([]byte(msg)); err != nil {
		wc.Close()
		return fmt.Errorf("写邮件内容失败: %w", err)
	}
	if err := wc.Close(); err != nil {
		return fmt.Errorf("发送邮件失败: %w", err)
	}
	return client.Quit()
}

// 检查连接、TLS、认证与收发件人都可用，但不投递内容。
func Verify(ctx context.Context, cfg Config, to string) error {
	if err := cfg.Validate(); err != nil {
		return err
	}
	if strings.TrimSpace(to) == "" {
		return errors.New("收件人地址为空")
	}
	client, err := openClient(ctx, cfg)
	if err != nil {
		return err
	}
	defer client.Close()

	if err := client.Mail(cfg.FromAddress); err != nil {
		return fmt.Errorf("SMTP 发件人被拒: %w", err)
	}
	if err := client.Rcpt(to); err != nil {
		return fmt.Errorf("SMTP 收件人被拒: %w", err)
	}
	return client.Quit()
}

func openClient(ctx context.Context, cfg Config) (client *smtp.Client, err error) {
	timeout := cfg.Timeout
	if timeout <= 0 {
		timeout = DefaultTimeout
	}
	addr := net.JoinHostPort(cfg.Host, fmt.Sprint(cfg.Port))
	client, err = dial(ctx, cfg, addr, timeout)
	if err != nil {
		return nil, err
	}
	defer func() {
		if err != nil {
			client.Close()
			client = nil
		}
	}()
	if herr := client.Hello(cfg.Host); herr != nil {
		return nil, fmt.Errorf("%w: SMTP 问候失败: %w", ErrServerIncompatible, herr)
	}
	if cfg.Security == SecurityStartTLS {
		if ok, _ := client.Extension("STARTTLS"); !ok {
			return nil, fmt.Errorf("%w: SMTP 服务器不支持 STARTTLS", ErrServerIncompatible)
		}
		if serr := client.StartTLS(&tls.Config{
			ServerName: cfg.Host,
			MinVersion: tls.VersionTLS12,
		}); serr != nil {
			return nil, fmt.Errorf("SMTP STARTTLS 升级失败: %w", serr)
		}
	}
	if cfg.Username != "" {
		if ok, _ := client.Extension("AUTH"); !ok {
			return nil, fmt.Errorf("%w: SMTP 服务器不支持认证", ErrServerIncompatible)
		}
		if aerr := client.Auth(smtp.PlainAuth("", cfg.Username, cfg.Password, cfg.Host)); aerr != nil {
			return nil, fmt.Errorf("%w: %w", ErrAuthFailed, aerr)
		}
	}
	return client, nil
}

// 隐式 TLS（465）走 tls.Dial；STARTTLS 在明文连接上升级。
func dial(ctx context.Context, cfg Config, addr string, timeout time.Duration) (*smtp.Client, error) {
	if cfg.Security == SecurityTLS {
		conn, err := tls.DialWithDialer(&net.Dialer{Timeout: timeout}, "tcp", addr, &tls.Config{
			ServerName: cfg.Host,
			MinVersion: tls.VersionTLS12,
		})
		if err != nil {
			return nil, fmt.Errorf("%w: 连接 SMTP（TLS）失败: %w", ErrUnreachable, err)
		}
		client, err := smtp.NewClient(conn, cfg.Host)
		if err != nil {
			conn.Close()
			return nil, fmt.Errorf("%w: SMTP 握手失败: %w", ErrUnreachable, err)
		}
		return client, nil
	}

	conn, err := (&net.Dialer{Timeout: timeout}).DialContext(ctx, "tcp", addr)
	if err != nil {
		return nil, fmt.Errorf("%w: 连接 SMTP 失败: %w", ErrUnreachable, err)
	}
	client, err := smtp.NewClient(conn, cfg.Host)
	if err != nil {
		conn.Close()
		return nil, fmt.Errorf("%w: SMTP 握手失败: %w", ErrUnreachable, err)
	}
	return client, nil
}
