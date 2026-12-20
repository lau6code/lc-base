package webapp

import (
	"bytes"
	"io"
	"io/fs"
	"net/http"
	"strconv"
)

// defaultSiteIconName 是前端产物内置默认图标名（构建时从 apps/web/public/favicon.svg 拷到产物根目录）。
const defaultSiteIconName = "favicon.svg"

// 回内置默认图标；前端产物没构建（只有 placeholder）时回 404，编一份内容才是骗人。
func (a *App) ServeDefaultSiteIcon(w http.ResponseWriter) {
	if a.StaticFS == nil {
		WriteError(w, http.StatusNotFound, ErrCodeNotFound, "资源不存在")
		return
	}
	data, err := fs.ReadFile(a.StaticFS, defaultSiteIconName)
	if err != nil {
		a.Logger.Error("读默认图标失败", "err", err)
		WriteError(w, http.StatusNotFound, ErrCodeNotFound, "资源不存在")
		return
	}
	a.WriteSiteIconBytes(w, "image/svg+xml", int64(len(data)), "", bytes.NewReader(data))
}

// 写图标字节；SVG 直接访问会被当文档渲染并执行脚本，所以回 CSP sandbox（标签页图标渲染不受影响，直接打开时脚本跑不起来）。
func (a *App) WriteSiteIconBytes(w http.ResponseWriter, contentType string, size int64, etag string, body io.Reader) {
	w.Header().Set("Content-Type", contentType)
	if size > 0 {
		w.Header().Set("Content-Length", strconv.FormatInt(size, 10))
	}
	// 图标会被换：长缓存会看到旧图标，靠 ETag 做条件请求（变了才回新字节，没变回 304）。
	w.Header().Set("Cache-Control", "no-cache")
	if contentType == "image/svg+xml" {
		w.Header().Set("Content-Security-Policy", "sandbox; default-src 'none'")
	}
	if etag != "" {
		w.Header().Set("ETag", `"`+etag+`"`)
	}
	w.WriteHeader(http.StatusOK)
	if _, err := io.Copy(w, body); err != nil {
		// 响应头已经发出去了，改不了状态码；截断必须有人看得见。
		a.Logger.Error("写图标内容失败", "err", err)
	}
}

type SiteIconResponse struct {
	Custom         bool   `json:"custom"`
	ContentType    string `json:"content_type,omitempty"`
	SizeBytes      int64  `json:"size_bytes,omitempty"`
	ChecksumSHA256 string `json:"checksum_sha256,omitempty"`
	UpdatedAt      int64  `json:"updated_at,omitempty"`
}
