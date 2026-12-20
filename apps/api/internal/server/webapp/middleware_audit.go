package webapp

import (
	"bytes"
	"context"
	"log/slog"
	"net/http"

	"github.com/lau6code/lc-base/apps/api/internal/domain"
)

type ctxKeyAuditActor struct{}

// auditActorSlot 让 handler 把本次请求的操作者（或登录尝试的用户名）交给审计中间件；
// 登录失败时还没有登录身份，只能由 handler 把尝试的用户名放进来。
type auditActorSlot struct {
	user     *domain.User
	username string
}

// SetAuditUsername 记录尝试登录的用户名；已设置身份时不再覆盖。
func SetAuditUsername(ctx context.Context, username string) {
	slot, ok := ctx.Value(ctxKeyAuditActor{}).(*auditActorSlot)
	if ok && slot.user == nil {
		slot.username = username
	}
}

func SetAuditActor(ctx context.Context, user *domain.User) {
	slot, ok := ctx.Value(ctxKeyAuditActor{}).(*auditActorSlot)
	if ok && user != nil {
		slot.user = user
		slot.username = user.Username
	}
}

func newAuditActorSlot(ctx context.Context) *auditActorSlot {
	slot := &auditActorSlot{}
	if u := CurrentUser(ctx); u != nil {
		slot.user = u
		slot.username = u.Username
	}
	return slot
}

// auditResponseBuffer 暂存响应，等审计写入成功后再发给客户端：
// 写审计失败时可以直接改回 500，不会出现操作已成功却静默丢审计的情况。
type auditResponseBuffer struct {
	header http.Header
	status int
	body   bytes.Buffer
}

func (b *auditResponseBuffer) Header() http.Header { return b.header }

func (b *auditResponseBuffer) WriteHeader(status int) {
	if b.status == 0 {
		b.status = status
	}
}

func (b *auditResponseBuffer) Write(p []byte) (int, error) {
	if b.status == 0 {
		b.status = http.StatusOK
	}
	return b.body.Write(p)
}

func (b *auditResponseBuffer) statusCode() int {
	if b.status == 0 {
		return http.StatusOK
	}
	return b.status
}

func (b *auditResponseBuffer) writeTo(w http.ResponseWriter, logger *slog.Logger, path string) {
	for key, values := range b.header {
		w.Header()[key] = append([]string(nil), values...)
	}
	if b.status != 0 {
		w.WriteHeader(b.status)
	}
	if b.body.Len() == 0 {
		return
	}
	if _, err := w.Write(b.body.Bytes()); err != nil {
		logger.Error("写响应失败", "path", path, "err", err)
	}
}

func isAuditMethod(method string) bool {
	switch method {
	case http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete:
		return true
	}
	return false
}

// WithAudit 把 /api/v1 下所有写请求记成操作审计事件（含登录成功/失败与登出；GET 不记）。
func (a *App) WithAudit(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !isAuditMethod(r.Method) {
			next.ServeHTTP(w, r)
			return
		}
		slot := newAuditActorSlot(r.Context())
		r = r.WithContext(context.WithValue(r.Context(), ctxKeyAuditActor{}, slot))

		response := &auditResponseBuffer{header: make(http.Header)}
		next.ServeHTTP(response, r)

		if err := a.recordAudit(r, slot, response.statusCode()); err != nil {
			a.Logger.Error("写操作审计失败", "path", r.URL.Path, "err", err)
			WriteError(w, http.StatusInternalServerError, ErrCodeInternal, "操作审计写入失败")
			return
		}
		response.writeTo(w, a.Logger, r.URL.Path)
	})
}

func (a *App) recordAudit(r *http.Request, slot *auditActorSlot, status int) error {
	var actorID *int64
	username := slot.username
	displayName := ""
	if slot.user != nil {
		id := slot.user.ID
		actorID = &id
		username = slot.user.Username
		displayName = slot.user.DisplayName
	}
	event := domain.OperationAudit{
		ActorUsername:    username,
		ActorDisplayName: displayName,
		Method:           r.Method,
		Path:             r.URL.Path,
		StatusCode:       status,
		ClientIP:         ClientIPFromContext(r.Context()),
		RequestID:        RequestIDFrom(r.Context()),
	}
	return a.Audit.Record(r.Context(), &event, actorID)
}
