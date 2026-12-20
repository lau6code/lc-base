//go:build !unix

package metrics

import "fmt"

// readProcessCPUSeconds 在没有 getrusage 的平台上无法读进程 CPU 时间；调用方会记日志并跳过这一轮。
func readProcessCPUSeconds() (float64, error) {
	return 0, fmt.Errorf("当前平台不支持读取进程 CPU 时间")
}
