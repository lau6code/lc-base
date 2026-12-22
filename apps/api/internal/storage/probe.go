package storage

import (
	"strconv"
	"time"
)

// ProbeContent 生成一次存储连通性探测用的内容。
// 内容带唯一后缀：固定内容可能与用户上传的文件一模一样，
// 探测结束删对象时会把用户那份一起删掉。
func ProbeContent(prefix string) []byte {
	return []byte(prefix + " " + strconv.FormatInt(time.Now().UnixNano(), 10))
}
