//go:build unix

package metrics

import (
	"fmt"
	"syscall"
)

// readProcessCPUSeconds 读进程累计占用的 CPU 时间（用户态 + 内核态，单位秒）。
//
// 用 getrusage 而不是 runtime/metrics 的 /cpu/classes/total:cpu-seconds：
// 后者取的是运行时在 STW 时拍的快照，值会成块跳变，算出来的占用率会离谱。
func readProcessCPUSeconds() (float64, error) {
	var usage syscall.Rusage
	if err := syscall.Getrusage(syscall.RUSAGE_SELF, &usage); err != nil {
		return 0, fmt.Errorf("读进程 CPU 时间失败: %w", err)
	}
	return timevalSeconds(usage.Utime) + timevalSeconds(usage.Stime), nil
}

func timevalSeconds(tv syscall.Timeval) float64 {
	return float64(tv.Sec) + float64(tv.Usec)/1e6
}
