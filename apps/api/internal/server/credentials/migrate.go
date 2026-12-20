package credentials

import (
	"errors"
	"fmt"
	"net/http"

	"github.com/lau6code/lc-base/apps/api/internal/server/webapp"
	servicecredentials "github.com/lau6code/lc-base/apps/api/internal/service/credentials"
	"github.com/lau6code/lc-base/apps/api/internal/service/faults"
)

// 把运行中实例的数据整库复制到备份配置指向的数据库；目标库已有数据时先回「目标库不空」，
// 管理员确认后带 force 再来一次。
func (h *Handlers) handleMigrateDatabaseData(w http.ResponseWriter, r *http.Request) {
	req, ok := h.readCredentialSectionRequest(w, r)
	if !ok {
		return
	}
	if req.Database == nil {
		webapp.WriteError(w, http.StatusBadRequest, webapp.ErrCodeInvalidRequest, "缺少数据库配置")
		return
	}
	if rejectPlaintextSecret(w, req.Database.Password != nil, "数据库口令") {
		return
	}
	in := req.Database.DatabaseInput()
	if req.Database.PasswordEnvelope != nil {
		password, err := h.DecryptCredentialEnvelope(r, req.Database.PasswordEnvelope, servicecredentials.DatabaseTarget().BindLabel)
		if err != nil {
			h.WriteErrorFor(w, r, err)
			return
		}
		in.Password = &password
	}
	result, err := h.Credentials.MigrateDatabaseData(r.Context(), req.BackupPath, in, req.Force)
	if err != nil {
		h.WriteMigrationError(w, r, err)
		return
	}
	webapp.WriteJSON(w, http.StatusOK, result)
}

func (h *Handlers) handleMigrateStorageData(w http.ResponseWriter, r *http.Request) {
	req, ok := h.readCredentialSectionRequest(w, r)
	if !ok {
		return
	}
	if req.Storage == nil {
		webapp.WriteError(w, http.StatusBadRequest, webapp.ErrCodeInvalidRequest, "缺少存储配置")
		return
	}
	if rejectPlaintextSecret(w, req.Storage.S3.AccessKey != nil || req.Storage.S3.SecretKey != nil, "S3 凭据") {
		return
	}
	in, err := h.storageSectionInput(r, *req.Storage)
	if err != nil {
		h.WriteErrorFor(w, r, err)
		return
	}
	result, err := h.Credentials.MigrateStorageData(r.Context(), req.BackupPath, in)
	if err != nil {
		h.WriteMigrationError(w, r, err)
		return
	}
	webapp.WriteJSON(w, http.StatusOK, result)
}

// 把迁移错误映射成对外响应：目标库不空 409，源与目标一致 400，探测失败与参数错误各有自己的码；
// 其余是迁移过程中的真实失败（建表、删表、复制数据），必须单独成码并带原因，不能塞成 invalid_request。
func (h *Handlers) WriteMigrationError(w http.ResponseWriter, r *http.Request, err error) {
	var notEmpty *servicecredentials.TargetNotEmptyError
	if errors.As(err, &notEmpty) {
		webapp.WriteErrorDetails(w, http.StatusConflict, webapp.ErrCodeTargetNotEmpty,
			"目标库里已经有数据，同步会删掉目标库的所有表", notEmpty.Tables)
		return
	}
	var sameTarget *servicecredentials.SameTargetError
	if errors.As(err, &sameTarget) {
		webapp.WriteErrorDetails(w, http.StatusBadRequest, webapp.ErrCodeMigrationTargetIsSource,
			"源与目标是同一个地方，不能迁移",
			fmt.Sprintf("源：%s；目标：%s", sameTarget.Source, sameTarget.Target))
		return
	}
	if errors.Is(err, faults.ErrInvalidConnParams) || errors.Is(err, faults.ErrDriverNotSupported) ||
		errors.Is(err, faults.ErrCredentialKeyUnavailable) ||
		errors.Is(err, faults.ErrCredentialBackupUnreadable) {
		h.WriteConnWriteError(w, r, err)
		return
	}
	h.Logger.Error("迁移数据失败",
		"path", r.URL.Path, "request_id", webapp.RequestIDFrom(r.Context()), "err", err)
	webapp.WriteErrorDetails(w, http.StatusInternalServerError, webapp.ErrCodeMigrationFailed,
		"迁移数据失败", err.Error())
}
