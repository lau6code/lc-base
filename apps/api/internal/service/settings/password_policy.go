// Package settings 是系统设置项的定义、校验、缓存、导出与回滚；生效优先级为环境变量 > system_settings 表 > application.yaml > 内置默认值。

package settings

import (
	"github.com/lau6code/lc-base/apps/api/internal/service/faults"
)

// 长度按字节数判：UTF-8 中文一个字 3 字节。
// 72 是 bcrypt 的硬上限，超出部分会被静默截断，导致不同口令等价。
const (
	minPasswordBytes = 8
	maxPasswordBytes = 72
)

// ValidateNewPassword 是所有写入本地口令散列的入口共用的唯一实现。
func ValidateNewPassword(password string) error {
	if password == "" {
		return faults.ErrEmptyPassword
	}
	if len(password) < minPasswordBytes || len(password) > maxPasswordBytes {
		return faults.ErrPasswordNotCompliant
	}
	return nil
}
