// Package web 提供前端产物的嵌入文件系统。
package web

import (
	"embed"
	"io/fs"
)

//go:embed all:dist
var embedded embed.FS

// 返回前端产物的文件系统；占位文件不能删，否则干净 checkout 编译不过。
func FS() fs.FS {
	sub, err := fs.Sub(embedded, "dist")
	if err != nil {
		// 编译期保证 dist 存在；这里出错说明构建被破坏了。
		panic("web: 嵌入前端产物失败: " + err.Error())
	}
	return sub
}
