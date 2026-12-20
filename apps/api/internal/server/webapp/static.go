package webapp

import (
	"bytes"
	"context"
	"errors"
	"html"
	"io"
	"io/fs"
	"net/http"
	"path"
	"regexp"
	"strings"
	"time"

	"github.com/lau6code/lc-base/apps/api/internal/service/faults"
)

// SystemTitle 返回当前生效的系统标题（生成 otpauth URI 的 issuer 用）。
func (a *App) SystemTitle() string {
	cfg := a.Settings.Snapshot()
	if cfg == nil {
		return "lc-base"
	}
	return cfg.Core.SystemTitle
}

// 判断路径是否属于 API 命名空间（SPA fallback 必须排除它们，否则前端拿到 HTML 却按 JSON 解析）；
// `/setup`（不带斜杠）是引导页不是 API，所以前缀是 "/setup/" 而不是 "/setup"。
func IsAPIPath(p string) bool {
	for _, prefix := range []string{"/api/", "/setup/", "/healthz", "/readyz"} {
		if strings.HasPrefix(p, prefix) {
			return true
		}
	}
	return false
}

// 提供前端静态资源（SPA fallback）：命中真实文件原样返回，否则回 index.html；
// API 命名空间回 JSON 404（前端按 JSON 解析，不能给 HTML）。
func (a *App) HandleStatic(w http.ResponseWriter, r *http.Request) {
	if IsAPIPath(r.URL.Path) {
		WriteError(w, http.StatusNotFound, ErrCodeNotFound, "接口不存在")
		return
	}
	if a.StaticFS == nil {
		WriteError(w, http.StatusNotFound, ErrCodeNotFound, "资源不存在")
		return
	}
	name := strings.TrimPrefix(path.Clean(r.URL.Path), "/")
	if name == "" || name == "." {
		name = "index.html"
	}
	if name == indexHTMLName {
		a.serveIndexHTML(w, r)
		return
	}
	f, err := a.StaticFS.Open(name)
	if err != nil {
		if !errors.Is(err, fs.ErrNotExist) {
			a.Logger.Error("打开静态资源失败", "name", name, "err", err)
			WriteError(w, http.StatusInternalServerError, ErrCodeInternal, "服务端内部错误")
			return
		}
		if isStaticAssetPath(name) {
			WriteError(w, http.StatusNotFound, ErrCodeNotFound, "资源不存在")
			return
		}
		a.serveIndexHTML(w, r)
		return
	}
	defer func() {
		if cerr := f.Close(); cerr != nil {
			a.Logger.Error("关静态资源失败", "name", name, "err", cerr)
		}
	}()
	stat, err := f.Stat()
	if err != nil {
		a.Logger.Error("读静态资源信息失败", "name", name, "err", err)
		WriteError(w, http.StatusInternalServerError, ErrCodeInternal, "服务端内部错误")
		return
	}
	if stat.IsDir() {
		if isStaticAssetPath(name) {
			WriteError(w, http.StatusNotFound, ErrCodeNotFound, "资源不存在")
			return
		}
		a.serveIndexHTML(w, r)
		return
	}
	rs, ok := f.(io.ReadSeeker)
	if !ok {
		a.Logger.Error("静态资源不支持按范围读取", "name", name)
		WriteError(w, http.StatusInternalServerError, ErrCodeInternal, "服务端内部错误")
		return
	}
	SetStaticCacheControl(w, name)
	http.ServeContent(w, r, name, stat.ModTime(), rs)
}

// 资源目录与带扩展名的路径不是前端路由：找不到时必须回 404，
// 不能回 index.html——旧页面请求已下线的 chunk 时，200 的 HTML 会被浏览器当成脚本解析失败，把 404 藏起来。
func isStaticAssetPath(name string) bool {
	return name == "assets" || strings.HasPrefix(name, "assets/") || path.Ext(name) != ""
}

const indexHTMLName = "index.html"

var systemTitleTagPattern = regexp.MustCompile(`(?s)<title>.*?</title>`)

var systemTitleMetaPattern = regexp.MustCompile(
	`<meta name="system-title" content="[^"]*"\s*/?>`)

var headClosePattern = regexp.MustCompile(`(?i)</head>`)

var siteIconLinkPattern = regexp.MustCompile(`(?i)<link[^>]*rel="icon"[^>]*>`)

// 返回 index.html，并写入当前系统标题与站点图标链接；标题必须写进 HTML，未登录时标签页标题来自这段 HTML。
func (a *App) serveIndexHTML(w http.ResponseWriter, r *http.Request) {
	raw, err := fs.ReadFile(a.StaticFS, indexHTMLName)
	if err != nil {
		WriteError(w, http.StatusNotFound, ErrCodeNotFound, "资源不存在")
		return
	}
	page := a.injectSystemTitle(raw)
	page = a.injectSiteIconLink(r.Context(), page)

	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	SetStaticCacheControl(w, indexHTMLName)
	http.ServeContent(w, r, indexHTMLName, time.Time{}, bytes.NewReader(page))
}

// 把当前生效的站点图标写进 index.html 的 <link rel="icon">；URL 必须带版本参数（?v=摘要），
// 浏览器对图标缓存顽固，换图标不换 URL 会看到旧图标；没有自定义图标时不动标签（它指向产物里的内置默认图标）。
func (a *App) injectSiteIconLink(ctx context.Context, page []byte) []byte {
	if a.Icons == nil {
		return page
	}
	icon, err := a.Icons.Current(ctx)
	if err != nil {
		if !errors.Is(err, faults.ErrSiteIconNotFound) {
			a.Logger.Error("读站点图标失败", "err", err)
		}
		return page
	}
	if !siteIconLinkPattern.Match(page) {
		a.Logger.Error("index.html 里没有 <link rel=\"icon\">，站点图标未注入")
		return page
	}
	// 用不带扩展名的路径：扩展名会骗浏览器（.svg 里装 PNG 时按扩展名解析），格式由 Content-Type 说。
	link := `<link rel="icon" href="/site-icon?v=` + icon.ChecksumSHA256 +
		`" type="` + icon.ContentType + `">`
	return siteIconLinkPattern.ReplaceAll(page, []byte(link))
}

// 把当前生效的系统标题写进 index.html 的 <title>（未登录时标签页用）与 <meta name="system-title">（前端启动时读）；
// 标题是管理员自由文本，必须 HTML 转义，否则是存储型 XSS。
func (a *App) injectSystemTitle(page []byte) []byte {
	title := ""
	if a.Settings != nil {
		title = a.Settings.Snapshot().Core.SystemTitle
	}
	if strings.TrimSpace(title) == "" {
		// 空标题会让标签页变成空白；配置层已挡住，这里记日志以便看得见。
		a.Logger.Error("系统标题为空，index.html 的标题未替换")
		return page
	}
	out, ok := InjectTitleIntoPage(page, title)
	if !ok {
		a.Logger.Error("index.html 的形状与预期不符，系统标题未注入")
	}
	return out
}

// InjectTitleIntoPage 把标题写进 <title> 与 meta；第二个返回值表示标签是否写入（形状不符时调用方要记日志）。
func InjectTitleIntoPage(page []byte, title string) ([]byte, bool) {
	escaped := html.EscapeString(title)

	if !systemTitleTagPattern.Match(page) {
		// 没有 <title> 的 HTML 不是前端入口壳。
		return page, false
	}
	out := systemTitleTagPattern.ReplaceAll(page, []byte(`<title>`+escaped+`</title>`))

	if systemTitleMetaPattern.Match(out) {
		out = systemTitleMetaPattern.ReplaceAll(out,
			[]byte(`<meta name="system-title" content="`+escaped+`" />`))
		return out, true
	}
	if headClosePattern.Match(out) {
		return headClosePattern.ReplaceAll(out,
			[]byte(`<meta name="system-title" content="`+escaped+`" />`+"\n  </head>")), true
	}
	return out, false
}

// 设置静态资源缓存策略：index.html（入口壳）不缓存，壳被缓存会让用户拿到旧壳 + 新资源而白屏；
// 带 hash 的资源长缓存，判据必须是文件名里真的有 hash 段，否则没带 hash 的文件也会被长缓存。
func SetStaticCacheControl(w http.ResponseWriter, name string) {
	if IsHashedAssetName(name) {
		w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
		return
	}
	w.Header().Set("Cache-Control", "no-cache")
}

// hashedAssetPattern 匹配「名字-hash.扩展名」的 hash 段；hash 至少 8 位（Vite 默认），
// 下限 8 是为了不把「my-long-name.js」这类普通文件名误判成带 hash。
var hashedAssetPattern = regexp.MustCompile(`-[A-Za-z0-9_-]{8,}\.[A-Za-z0-9]+$`)

func IsHashedAssetName(name string) bool {
	base := path.Base(name)
	return hashedAssetPattern.MatchString(base)
}

// 回 405；必须用统一错误形状，因为 chi 默认 405 是空 body、无 Content-Type，前端按 JSON 解析会炸。
func (a *App) HandleMethodNotAllowed(w http.ResponseWriter, r *http.Request) {
	WriteError(w, http.StatusMethodNotAllowed, ErrCodeMethodNotAllowed, "请求方法不被支持")
}

func (a *App) HandleHealthz(w http.ResponseWriter, r *http.Request) {
	WriteJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

func (a *App) HandleSystemInfo(w http.ResponseWriter, r *http.Request) {
	WriteJSON(w, http.StatusOK, map[string]string{
		"version":  a.Version,
		"docs_url": a.DocsURL,
	})
}

// 报告依赖是否可用：数据库与缓存都可连才回 200，否则 503。
func (a *App) HandleReadyz(w http.ResponseWriter, r *http.Request) {
	if a.DB == nil {
		WriteError(w, http.StatusServiceUnavailable, ErrCodeServiceUnavailable, "数据库句柄未接线")
		return
	}
	if err := a.DB.Ping(r.Context()); err != nil {
		a.Logger.Error("数据库探活失败", "err", err)
		WriteError(w, http.StatusServiceUnavailable, ErrCodeServiceUnavailable, "数据库不可用")
		return
	}
	if a.Cache == nil {
		WriteError(w, http.StatusServiceUnavailable, ErrCodeServiceUnavailable, "缓存后端未接线")
		return
	}
	if _, _, err := a.Cache.Get(r.Context(), "readyz"); err != nil {
		a.Logger.Error("缓存探活失败", "err", err)
		WriteError(w, http.StatusServiceUnavailable, ErrCodeServiceUnavailable, "缓存不可用")
		return
	}
	WriteJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}
