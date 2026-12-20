package bootstrap

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"
)

// 优雅关闭上限：在途请求可能迟迟不结束，无限等等于永远不关。
const serveShutdownTimeout = 15 * time.Second

// 启动 HTTP 服务；未初始化的实例照样起服务，否则没人能打开 /setup 向导。
func Serve(version string) error {
	a, err := build(dataDirFromEnv(), version)
	if err != nil {
		return err
	}
	defer func() {
		if cerr := a.close(); cerr != nil {
			fmt.Fprintf(os.Stderr, "lc-base: 关闭运行期资源失败: %v\n", cerr)
		}
	}()

	srv := a.server.Server()
	srv.Addr = a.cfg.Server.ListenAddr

	// 收到 SIGINT/SIGTERM 就停止收新请求并等在途请求做完。
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	errCh := make(chan error, 1)
	go func() {
		a.logger.Logger.Info("HTTP 服务已启动", "addr", srv.Addr)
		err := srv.ListenAndServe()
		if errors.Is(err, http.ErrServerClosed) {
			err = nil
		}
		errCh <- err
	}()

	select {
	case err := <-errCh:
		if err != nil {
			return fmt.Errorf("HTTP 服务退出: %w", err)
		}
		return nil
	case <-ctx.Done():
		a.logger.Logger.Info("收到退出信号，开始优雅关闭")
		shutdownCtx, cancel := context.WithTimeout(context.Background(), serveShutdownTimeout)
		defer cancel()
		if err := srv.Shutdown(shutdownCtx); err != nil {
			// 关不掉就说关不掉，不能假装干净退出。
			return fmt.Errorf("优雅关闭 HTTP 服务: %w", err)
		}
		if err := <-errCh; err != nil {
			return fmt.Errorf("HTTP 服务退出: %w", err)
		}
		return nil
	}
}

// 返回 LC_DATA_DIR；空串表示用默认目录，与 config.Load 口径一致。
func dataDirFromEnv() string {
	return os.Getenv("LC_DATA_DIR")
}
