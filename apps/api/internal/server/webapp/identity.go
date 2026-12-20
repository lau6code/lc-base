package webapp

import (
	"fmt"
	"net/http"
	"time"
)

// CookieSecure 判定会话 Cookie 是否加 Secure：auto 模式只在请求本身走 TLS 时加。
func (a *App) CookieSecure(r *http.Request) (bool, error) {
	switch a.Settings.Snapshot().Core.SessionCookieSecure {
	case "true":
		return true, nil
	case "false":
		return false, nil
	case "auto":
		return r.TLS != nil, nil
	default:
		return false, fmt.Errorf("core.session_cookie_secure 的值非法: %q",
			a.Settings.Snapshot().Core.SessionCookieSecure)
	}
}

func (a *App) SetSessionCookie(w http.ResponseWriter, name, value string, ttl time.Duration, secure bool) {
	http.SetCookie(w, &http.Cookie{
		Name:     name,
		Value:    value,
		Path:     "/",
		HttpOnly: true,
		Secure:   secure,
		SameSite: http.SameSiteLaxMode,
		MaxAge:   int(ttl.Seconds()),
	})
}

// 清会话 Cookie；Secure 由调用方按与 SetSessionCookie 同源的逻辑传入。
func (a *App) ClearSessionCookie(w http.ResponseWriter, secure bool) {
	http.SetCookie(w, &http.Cookie{
		Name:     a.CookieName,
		Value:    "",
		Path:     "/",
		HttpOnly: true,
		Secure:   secure,
		SameSite: http.SameSiteLaxMode,
		MaxAge:   -1,
	})
}
