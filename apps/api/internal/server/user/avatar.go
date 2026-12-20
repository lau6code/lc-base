package user

import (
	"io"
	"net/http"
	"strconv"

	"github.com/lau6code/lc-base/apps/api/internal/server/webapp"
	servicefile "github.com/lau6code/lc-base/apps/api/internal/service/file"
)

func (h *Handlers) handleUploadAvatar(w http.ResponseWriter, r *http.Request) {
	if h.Avatar == nil {
		webapp.WriteError(w, http.StatusServiceUnavailable, webapp.ErrCodeServiceUnavailable, "头像服务未接线")
		return
	}
	u, ok := h.RequestUser(w, r)
	if !ok {
		return
	}
	// multipart 体也要有上限：MaxBytesReader 不挡 multipart，否则登录用户能写满磁盘。
	r.Body = http.MaxBytesReader(w, r.Body, servicefile.MaxAvatarBytes+webapp.MultipartFramingAllowance)
	content, header, err := r.FormFile("file")
	if err != nil {
		if webapp.IsPayloadTooLarge(err) {
			webapp.WriteError(w, http.StatusRequestEntityTooLarge, webapp.ErrCodeAvatarTooLarge, "头像文件过大")
			return
		}
		webapp.WriteError(w, http.StatusBadRequest, webapp.ErrCodeInvalidRequest, "请求里没有名为 file 的上传字段")
		return
	}
	defer func() {
		if cerr := content.Close(); cerr != nil {
			h.Logger.Error("关头像上传的内容流失败", "err", cerr)
		}
	}()
	// 文件大小单独判：上面的上限是请求体总量，含 multipart 框架余量。
	if header.Size > servicefile.MaxAvatarBytes {
		webapp.WriteError(w, http.StatusRequestEntityTooLarge, webapp.ErrCodeAvatarTooLarge, "头像文件过大")
		return
	}
	if !webapp.ValidUploadFilename(header.Filename) {
		webapp.WriteError(w, http.StatusBadRequest, webapp.ErrCodeInvalidFilename, "文件名不能为空，也不能含路径分隔符")
		return
	}
	updated, err := h.Avatar.Set(r.Context(), u.ID, header.Filename, content, header.Size)
	if err != nil {
		h.WriteErrorFor(w, r, err)
		return
	}
	user, err := h.UserWithRoles(r.Context(), updated)
	if err != nil {
		h.WriteErrorFor(w, r, err)
		return
	}
	webapp.WriteJSON(w, http.StatusOK, webapp.MeResponse{User: user})
}

func (h *Handlers) handleDeleteAvatar(w http.ResponseWriter, r *http.Request) {
	if h.Avatar == nil {
		webapp.WriteError(w, http.StatusServiceUnavailable, webapp.ErrCodeServiceUnavailable, "头像服务未接线")
		return
	}
	u, ok := h.RequestUser(w, r)
	if !ok {
		return
	}
	if err := h.Avatar.Clear(r.Context(), u.ID); err != nil {
		h.WriteErrorFor(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// 内联返回头像内容；不能复用带 attachment 的 /files/{id}/content，否则 <img> 会破图。
func (h *Handlers) handleGetUserAvatar(w http.ResponseWriter, r *http.Request) {
	if h.Avatar == nil {
		webapp.WriteError(w, http.StatusServiceUnavailable, webapp.ErrCodeServiceUnavailable, "头像服务未接线")
		return
	}
	id, ok := webapp.PathID(w, r)
	if !ok {
		return
	}
	rc, f, err := h.Avatar.Open(r.Context(), id)
	if err != nil {
		h.WriteErrorFor(w, r, err)
		return
	}
	defer func() {
		if cerr := rc.Close(); cerr != nil {
			h.Logger.Error("关头像内容流失败", "file_id", f.ID, "err", cerr)
		}
	}()
	contentType := f.ContentType
	if contentType == "" {
		// 类型为空是「库里那列真的空着」的故障，报出来而不是猜一个假图片。
		webapp.WriteError(w, http.StatusInternalServerError, webapp.ErrCodeInternal, "头像内容类型缺失")
		return
	}
	w.Header().Set("Content-Type", contentType)
	w.Header().Set("Content-Length", strconv.FormatInt(f.SizeBytes, 10))
	// 头像会被替换，缓存会导致界面显示旧图。
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)
	if _, err := io.Copy(w, rc); err != nil {
		// 响应头已经发出去了，改不了状态码；截断必须有人看得见。
		h.Logger.Error("写头像内容失败", "file_id", f.ID, "err", err)
	}
}
