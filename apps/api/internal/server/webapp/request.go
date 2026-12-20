package webapp

import (
	"net/http"
	"strconv"
	"strings"

	"github.com/go-chi/chi/v5"

	"github.com/lau6code/lc-base/apps/api/internal/domain"
)

type MeResponse struct {
	User *domain.User `json:"user"`
}

// 分页参数边界；超出上限报错而非静默截断，否则调用方按 total 翻页会算错页码。
const (
	DefaultPageSize = 20
	MaxPageSize     = 200
)

func PaginationFromQuery(r *http.Request) (int, int, error) {
	page := 1
	pageSize := DefaultPageSize
	query := r.URL.Query()
	if raw := strings.TrimSpace(query.Get("page")); raw != "" {
		v, err := strconv.Atoi(raw)
		if err != nil {
			return 0, 0, &HTTPError{Status: http.StatusBadRequest, Code: ErrCodeInvalidRequest,
				Message: "page 必须是整数", Cause: err}
		}
		page = v
	}
	if raw := strings.TrimSpace(query.Get("page_size")); raw != "" {
		v, err := strconv.Atoi(raw)
		if err != nil {
			return 0, 0, &HTTPError{Status: http.StatusBadRequest, Code: ErrCodeInvalidRequest,
				Message: "page_size 必须是整数", Cause: err}
		}
		pageSize = v
	}
	if page < 1 {
		return 0, 0, &HTTPError{Status: http.StatusBadRequest, Code: ErrCodeInvalidRequest,
			Message: "page 必须 >= 1", Cause: nil}
	}
	if pageSize < 1 || pageSize > MaxPageSize {
		return 0, 0, &HTTPError{Status: http.StatusBadRequest, Code: ErrCodeInvalidRequest,
			Message: "page_size 必须在 1..200 之间", Cause: nil}
	}
	return page, pageSize, nil
}

func PathID(w http.ResponseWriter, r *http.Request) (int64, bool) {
	raw := chi.URLParam(r, "id")
	id, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || id <= 0 {
		WriteError(w, http.StatusBadRequest, ErrCodeInvalidRequest, "id 必须是正整数")
		return 0, false
	}
	return id, true
}

// MultipartFramingAllowance 是请求体总量与文件大小上限之间留给 multipart 框架开销的余量。
const MultipartFramingAllowance = 1 << 16

// ValidUploadFilename 校验上传文件名，规则须与 service 层 FileService.validateFileName 一致。
func ValidUploadFilename(name string) bool {
	if strings.TrimSpace(name) == "" {
		return false
	}
	return !strings.ContainsAny(name, `/\`)
}
