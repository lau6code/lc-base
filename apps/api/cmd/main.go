// Command lc-base 是 lc 系列的通用基座服务。
package main

import (
	"fmt"
	"io"
	"os"

	"github.com/lau6code/lc-base/apps/api/internal/bootstrap"
)

var (
	version   = "dev"
	buildTime string
)

func run(args []string, stdout io.Writer, serve func() error) error {
	if len(args) == 0 {
		if err := serve(); err != nil {
			return fmt.Errorf("服务启动失败: %w", err)
		}
		return nil
	}

	if len(args) != 1 || args[0] != "-version" {
		return fmt.Errorf("未知参数: %v", args)
	}
	if buildTime == "" {
		return fmt.Errorf("构建时未注入构建时间")
	}
	if _, err := fmt.Fprintf(stdout, "VERSION: %s\nBUILD TIME: %s\n", version, buildTime); err != nil {
		return fmt.Errorf("写入版本信息失败: %w", err)
	}
	return nil
}

func main() {
	if err := run(os.Args[1:], os.Stdout, func() error {
		return bootstrap.Serve(version)
	}); err != nil {
		fmt.Fprintf(os.Stderr, "lc-base: %v\n", err)
		os.Exit(1)
	}
}
