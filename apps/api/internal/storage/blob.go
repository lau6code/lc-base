package storage

import (
	"fmt"
	"strings"
)

const checksumLength = 64

// Blob 是写进后端的一份字节。键由内容摘要决定，同一份内容永远落在同一个键上，
// 多个文件行可以共享同一份字节。
type Blob struct {
	Key string
	// ChecksumSHA256 是内容摘要（sha256，小写十六进制）。
	ChecksumSHA256 string
	// Size 是实际写入的字节数。
	Size int64
	// Created 为假表示这份字节此前已经在后端里，本次没有重复写。
	Created bool
}

// IsChecksum 判断是不是 sha256 的小写十六进制串。
func IsChecksum(checksum string) bool {
	if len(checksum) != checksumLength {
		return false
	}
	for i := 0; i < len(checksum); i++ {
		c := checksum[i]
		if !(c >= '0' && c <= '9') && !(c >= 'a' && c <= 'f') {
			return false
		}
	}
	return true
}

// BlobKey 把内容摘要变成对象键：<摘要前两位>/<摘要>。
// 前两位分桶是为了不让单个目录堆进几十万对象。
// 摘要不是 sha256 的十六进制串说明调用方算错了，直接崩，不让它变成一个坏键。
func BlobKey(checksum string) string {
	if !IsChecksum(checksum) {
		panic(fmt.Sprintf("内容摘要 %q 不是 sha256 的小写十六进制串", checksum))
	}
	return checksum[:2] + "/" + checksum
}

// BlobChecksumFromKey 从对象键取回内容摘要；键的形状不对就报错。
func BlobChecksumFromKey(key string) (string, error) {
	parts := strings.Split(key, "/")
	if len(parts) != 2 {
		return "", fmt.Errorf("对象键 %q 不是内容寻址的形状（期望 <两位>/<64 位摘要>）", key)
	}
	checksum := parts[1]
	if !IsChecksum(checksum) {
		return "", fmt.Errorf("对象键 %q 的摘要不是 sha256 的小写十六进制串", key)
	}
	if parts[0] != checksum[:2] {
		return "", fmt.Errorf("对象键 %q 的分桶与摘要对不上", key)
	}
	return checksum, nil
}
