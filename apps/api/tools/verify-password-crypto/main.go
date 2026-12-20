// Command verify-password-crypto 校验前后端口令传输协议共享向量的 Go 侧；
// 用法：go run ./tools/verify-password-crypto（加 -update 重算并写回向量文件）。
package main

import (
	"flag"
	"fmt"
	"os"
	"path/filepath"

	"github.com/lau6code/lc-base/apps/api/internal/crypto"
)

const vectorRelPath = "scripts/password-crypto-vectors.json"

// 找不齐就报错退出：静默跳过会让"前后端协议一致"守门消失而流水线仍全绿。
func findVectorFile() (string, error) {
	dir, err := os.Getwd()
	if err != nil {
		return "", err
	}
	start := dir
	for i := 0; i < 8; i++ {
		candidate := filepath.Join(dir, vectorRelPath)
		if _, err := os.Stat(candidate); err == nil {
			return candidate, nil
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			break
		}
		dir = parent
	}
	return "", fmt.Errorf("找不到 %s（从 %s 往上找了 8 层），共享向量校验无法进行", vectorRelPath, start)
}

func main() {
	update := flag.Bool("update", false, "重算并写回共享向量文件的期望值")
	flag.Parse()

	path, err := findVectorFile()
	if err != nil {
		fmt.Fprintf(os.Stderr, "共享向量校验失败: %v\n", err)
		os.Exit(1)
	}
	if *update {
		if err := crypto.RewriteSharedVector(path); err != nil {
			fmt.Fprintf(os.Stderr, "重写共享向量失败: %v\n", err)
			os.Exit(1)
		}
	}
	if err := crypto.VerifySharedVector(path); err != nil {
		fmt.Fprintf(os.Stderr, "Go 侧共享向量校验失败: %v\n", err)
		os.Exit(1)
	}
	fmt.Printf("✓ Go 侧共享向量校验通过：%s\n", path)
}
