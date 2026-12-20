package file

import (
	"fmt"
	"io"
	"net/http"
	"strconv"

	"github.com/lau6code/lc-base/apps/api/internal/domain"
	"github.com/lau6code/lc-base/apps/api/internal/server/webapp"
)

type ListFilesResponse struct {
	Items    []domain.File `json:"items"`
	Total    int           `json:"total"`
	Page     int           `json:"page"`
	PageSize int           `json:"page_size"`
}

func (h *Handlers) handleUploadFile(w http.ResponseWriter, r *http.Request) {
	if h.Files == nil {
		webapp.WriteError(w, http.StatusServiceUnavailable, webapp.ErrCodeServiceUnavailable, "文件服务未接线")
		return
	}
	u, ok := h.RequestUser(w, r)
	if !ok {
		return
	}
	limit, err := h.UploadLimitBytes()
	if err != nil {
		h.Logger.Error("读上传大小上限失败", "err", err)
		webapp.WriteError(w, http.StatusInternalServerError, webapp.ErrCodeInternal, "服务端内部错误")
		return
	}
	// multipart 体也要有上限：MaxBytesReader 不挡 multipart，不限的话登录用户能写满磁盘。
	// 上限按请求体总量算，留 multipart 框架余量；文件大小由 header.Size 另判。
	r.Body = http.MaxBytesReader(w, r.Body, limit+webapp.MultipartFramingAllowance)
	content, header, err := r.FormFile("file")
	if err != nil {
		if webapp.IsPayloadTooLarge(err) {
			webapp.WriteError(w, http.StatusRequestEntityTooLarge, webapp.ErrCodePayloadTooLarge, "文件过大")
			return
		}
		webapp.WriteError(w, http.StatusBadRequest, webapp.ErrCodeInvalidRequest,
			"请求里没有名为 file 的上传字段")
		return
	}
	defer func() {
		if cerr := content.Close(); cerr != nil {
			h.Logger.Error("关上传的内容流失败", "err", cerr)
		}
	}()
	// 文件大小单独判：上面的上限是请求体总量，拦不住刚好超一点的文件。
	if header.Size > limit {
		webapp.WriteError(w, http.StatusRequestEntityTooLarge, webapp.ErrCodePayloadTooLarge, "文件过大")
		return
	}
	// 先自己判文件名：service 层的文件名错误没有哨兵，handler 里无法与写库失败区分。
	if !webapp.ValidUploadFilename(header.Filename) {
		webapp.WriteError(w, http.StatusBadRequest, webapp.ErrCodeInvalidFilename,
			"文件名不能为空，也不能含路径分隔符")
		return
	}
	f, err := h.Files.Upload(r.Context(), header.Filename, header.Header.Get("Content-Type"),
		content, header.Size, u.ID)
	if err != nil {
		h.WriteErrorFor(w, r, err)
		return
	}
	webapp.WriteJSON(w, http.StatusCreated, f)
}

func (h *Handlers) UploadLimitBytes() (int64, error) {
	n := h.Settings.Snapshot().Core.MaxUploadBytes
	if n <= 0 {
		// 0 既可能表示禁止上传也可能表示不限，都不安全，所以报错不猜。
		return 0, fmt.Errorf("core.max_upload_bytes 的值非法: %d", n)
	}
	return int64(n), nil
}

func (h *Handlers) handleListFiles(w http.ResponseWriter, r *http.Request) {
	if h.Files == nil {
		webapp.WriteError(w, http.StatusServiceUnavailable, webapp.ErrCodeServiceUnavailable, "文件服务未接线")
		return
	}
	page, pageSize, err := webapp.PaginationFromQuery(r)
	if err != nil {
		webapp.WriteError(w, http.StatusBadRequest, webapp.ErrCodeInvalidRequest, err.Error())
		return
	}
	files, total, err := h.Files.List(r.Context(), page, pageSize, nil)
	if err != nil {
		h.WriteErrorFor(w, r, err)
		return
	}
	webapp.WriteJSON(w, http.StatusOK, ListFilesResponse{
		Items:    files,
		Total:    total,
		Page:     page,
		PageSize: pageSize,
	})
}

func (h *Handlers) handleGetFile(w http.ResponseWriter, r *http.Request) {
	if h.Files == nil {
		webapp.WriteError(w, http.StatusServiceUnavailable, webapp.ErrCodeServiceUnavailable, "文件服务未接线")
		return
	}
	id, ok := webapp.PathID(w, r)
	if !ok {
		return
	}
	f, err := h.Files.Get(r.Context(), id)
	if err != nil {
		h.WriteErrorFor(w, r, err)
		return
	}
	webapp.WriteJSON(w, http.StatusOK, f)
}

func (h *Handlers) handleDownloadFile(w http.ResponseWriter, r *http.Request) {
	if h.Files == nil {
		webapp.WriteError(w, http.StatusServiceUnavailable, webapp.ErrCodeServiceUnavailable, "文件服务未接线")
		return
	}
	id, ok := webapp.PathID(w, r)
	if !ok {
		return
	}
	rc, f, err := h.Files.Open(r.Context(), id)
	if err != nil {
		h.WriteErrorFor(w, r, err)
		return
	}
	defer func() {
		if cerr := rc.Close(); cerr != nil {
			h.Logger.Error("关文件内容流失败", "file_id", f.ID, "err", cerr)
		}
	}()
	contentType := f.ContentType
	if contentType == "" {
		contentType = "application/octet-stream"
	}
	w.Header().Set("Content-Type", contentType)
	w.Header().Set("Content-Disposition", webapp.ContentDisposition(f.Filename))
	w.Header().Set("Content-Length", strconv.FormatInt(f.SizeBytes, 10))
	w.WriteHeader(http.StatusOK)
	if _, err := io.Copy(w, rc); err != nil {
		// 响应头已发出改不了状态码，记 error 日志让截断可见。
		h.Logger.Error("写文件内容失败", "file_id", f.ID, "err", err)
	}
}

// handleDeleteFile 删文件（本人或管理员）；权限判定在 service 层，必须传入当前用户。
func (h *Handlers) handleDeleteFile(w http.ResponseWriter, r *http.Request) {
	if h.Files == nil {
		webapp.WriteError(w, http.StatusServiceUnavailable, webapp.ErrCodeServiceUnavailable, "文件服务未接线")
		return
	}
	actor, ok := h.RequestUser(w, r)
	if !ok {
		return
	}
	id, ok := webapp.PathID(w, r)
	if !ok {
		return
	}
	if err := h.Files.Delete(r.Context(), id, actor); err != nil {
		h.WriteErrorFor(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
