// Package server 组装 HTTP 层：把共享运行时与各业务域的端点装成一个可服务的应用。
// 业务规则不在这一层（admin CLI 调同一套 service），错误一律用 errors.Is 判定。
package server

import (
	"net/http"
	"time"

	"github.com/lau6code/lc-base/apps/api/internal/server/webapp"
)

type Options = webapp.Options

type App struct {
	*webapp.App
}

func New(o Options) (*App, error) {
	app, err := webapp.New(o)
	if err != nil {
		return nil, err
	}
	return &App{App: app}, nil
}

// ReadHeaderTimeout / IdleTimeout 取启动时的设置快照（重启才生效）；
// 不设 WriteTimeout：大文件传输可能很久，请求总时长由 WithRequestTimeout 的 deadline 管。
func (a *App) Server() *http.Server {
	snap := a.Settings.Snapshot()
	return &http.Server{
		Addr:              a.ListenAddr,
		Handler:           a.Routes(),
		ReadHeaderTimeout: time.Duration(snap.Server.ReadHeaderTimeoutSeconds) * time.Second,
		IdleTimeout:       time.Duration(snap.Server.IdleTimeoutSeconds) * time.Second,
	}
}

func (a *App) ListenAndServe(addr string) error {
	srv := a.Server()
	srv.Addr = addr
	return srv.ListenAndServe()
}
