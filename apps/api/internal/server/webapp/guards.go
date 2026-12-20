// 路由守卫：业务域注册路由时从这里取鉴权中间件。
package webapp

import "net/http"

type Middleware = func(http.Handler) http.Handler

// Guards 是各业务域注册路由时用到的守卫集合；漏挂的守卫不会自动补上，顺序按鉴权在前、实例状态在后。
type Guards struct {
	Login          Middleware
	RoleAdmin      Middleware
	ReadOnlyToken  Middleware
	ReadWriteToken Middleware
	SetupDone      Middleware
}

func (a *App) Guards() Guards {
	return Guards{
		Login:          a.requireLogin,
		RoleAdmin:      a.requireRole("admin"),
		ReadOnlyToken:  a.allowReadOnlyToken,
		ReadWriteToken: a.requireReadWriteToken,
		SetupDone:      a.requireSetupDone,
	}
}
