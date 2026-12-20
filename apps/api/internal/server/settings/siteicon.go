package settings

import (
	"errors"
	"net/http"

	"github.com/lau6code/lc-base/apps/api/internal/server/webapp"
	"github.com/lau6code/lc-base/apps/api/internal/service/faults"
	servicefile "github.com/lau6code/lc-base/apps/api/internal/service/file"
)

// 回当前生效的站点图标（公开端点：未登录页也要显示，不能挂鉴权链）；
// 没有自定义图标时回内置默认图标而不是 404：图标 404 会让浏览器去猜别的路径。
func (h *Handlers) handleSiteIcon(w http.ResponseWriter, r *http.Request) {
	if h.Icons == nil {
		webapp.WriteError(w, http.StatusServiceUnavailable, webapp.ErrCodeServiceUnavailable, "图标服务未接线")
		return
	}
	rc, icon, err := h.Icons.Open(r.Context())
	if err != nil {
		if !errors.Is(err, faults.ErrSiteIconNotFound) {
			h.Logger.Error("打开站点图标失败", "err", err)
			webapp.WriteError(w, http.StatusInternalServerError, webapp.ErrCodeInternal, "服务端内部错误")
			return
		}
		h.ServeDefaultSiteIcon(w)
		return
	}
	defer func() {
		if cerr := rc.Close(); cerr != nil {
			h.Logger.Error("关站点图标内容流失败", "file_id", icon.FileID, "err", cerr)
		}
	}()
	h.WriteSiteIconBytes(w, icon.ContentType, icon.SizeBytes, icon.ChecksumSHA256, rc)
}

func (h *Handlers) handleUploadSiteIcon(w http.ResponseWriter, r *http.Request) {
	if h.Icons == nil {
		webapp.WriteError(w, http.StatusServiceUnavailable, webapp.ErrCodeServiceUnavailable, "图标服务未接线")
		return
	}
	u, ok := h.RequestUser(w, r)
	if !ok {
		return
	}
	// multipart 体也要有上限，否则管理员能用图标接口写满磁盘。
	r.Body = http.MaxBytesReader(w, r.Body, servicefile.MaxSiteIconBytes+webapp.MultipartFramingAllowance)
	content, header, err := r.FormFile("file")
	if err != nil {
		if webapp.IsPayloadTooLarge(err) {
			webapp.WriteError(w, http.StatusRequestEntityTooLarge, webapp.ErrCodeSiteIconTooLarge, "图标文件过大")
			return
		}
		webapp.WriteError(w, http.StatusBadRequest, webapp.ErrCodeInvalidRequest, "请求里没有名为 file 的上传字段")
		return
	}
	defer func() {
		if cerr := content.Close(); cerr != nil {
			h.Logger.Error("关图标上传的内容流失败", "err", cerr)
		}
	}()
	// 上面的上限是请求体总量、留了 multipart 头余量，文件本身大小要单独判一次。
	if header.Size > servicefile.MaxSiteIconBytes {
		webapp.WriteError(w, http.StatusRequestEntityTooLarge, webapp.ErrCodeSiteIconTooLarge, "图标文件过大")
		return
	}
	icon, err := h.Icons.Upload(r.Context(), content, header.Size, u.ID)
	if err != nil {
		h.WriteErrorFor(w, r, err)
		return
	}
	webapp.WriteJSON(w, http.StatusOK, webapp.SiteIconResponse{
		Custom:         true,
		ContentType:    icon.ContentType,
		SizeBytes:      icon.SizeBytes,
		ChecksumSHA256: icon.ChecksumSHA256,
		UpdatedAt:      icon.UpdatedAt,
	})
}

func (h *Handlers) handleDeleteSiteIcon(w http.ResponseWriter, r *http.Request) {
	if h.Icons == nil {
		webapp.WriteError(w, http.StatusServiceUnavailable, webapp.ErrCodeServiceUnavailable, "图标服务未接线")
		return
	}
	u, ok := h.RequestUser(w, r)
	if !ok {
		return
	}
	if err := h.Icons.Delete(r.Context(), u.ID); err != nil {
		if errors.Is(err, faults.ErrSiteIconNotFound) {
			// 本来就没有自定义图标：目标是"回到默认图标"，已经达到了 → 204。
			w.WriteHeader(http.StatusNoContent)
			return
		}
		h.WriteErrorFor(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// 回当前自定义图标状态；没有自定义图标时回 200 + `{"custom": false}` 而不是 404，「还没上传过」是正常状态。
func (h *Handlers) handleGetSiteIcon(w http.ResponseWriter, r *http.Request) {
	if h.Icons == nil {
		webapp.WriteError(w, http.StatusServiceUnavailable, webapp.ErrCodeServiceUnavailable, "图标服务未接线")
		return
	}
	icon, err := h.Icons.Current(r.Context())
	if err != nil {
		if !errors.Is(err, faults.ErrSiteIconNotFound) {
			h.Logger.Error("读站点图标失败", "err", err)
			webapp.WriteError(w, http.StatusInternalServerError, webapp.ErrCodeInternal, "服务端内部错误")
			return
		}
		webapp.WriteJSON(w, http.StatusOK, webapp.SiteIconResponse{Custom: false})
		return
	}
	webapp.WriteJSON(w, http.StatusOK, webapp.SiteIconResponse{
		Custom:         true,
		ContentType:    icon.ContentType,
		SizeBytes:      icon.SizeBytes,
		ChecksumSHA256: icon.ChecksumSHA256,
		UpdatedAt:      icon.UpdatedAt,
	})
}
