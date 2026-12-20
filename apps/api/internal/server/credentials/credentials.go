package credentials

import (
	"net/http"
	"strings"

	"github.com/lau6code/lc-base/apps/api/internal/server/webapp"
	servicecredentials "github.com/lau6code/lc-base/apps/api/internal/service/credentials"
	servicesegment "github.com/lau6code/lc-base/apps/api/internal/service/segment"
)

func (h *Handlers) handleListCredentialTargets(w http.ResponseWriter, r *http.Request) {
	webapp.WriteJSON(w, http.StatusOK, map[string]any{"targets": servicecredentials.CredentialTargets()})
}

// handleCredentialSections 读出备份配置里五段的当前值，供表单预填。
func (h *Handlers) handleCredentialSections(w http.ResponseWriter, r *http.Request) {
	backupPath := strings.TrimSpace(r.URL.Query().Get("backup_path"))
	if backupPath == "" {
		webapp.WriteError(w, http.StatusBadRequest, webapp.ErrCodeInvalidRequest, "缺少备份配置路径")
		return
	}
	sections, err := h.Credentials.BackupSectionsOf(backupPath)
	if err != nil {
		h.WriteConnWriteError(w, r, err)
		return
	}
	webapp.WriteJSON(w, http.StatusOK, map[string]any{"sections": sections})
}

type CredentialSectionRequest struct {
	BackupPath string                       `json:"backup_path"`
	Database   *webapp.SetupDatabaseRequest `json:"database"`
	Cache      *webapp.SetupCacheRequest    `json:"cache"`
	Storage    *webapp.SetupStorageRequest  `json:"storage"`
	LDAP       *webapp.SetupLDAPRequest     `json:"ldap"`
	Mail       *webapp.SetupMailRequest     `json:"mail"`
	// Recipient 只用于邮件探测，不写进配置。
	Recipient string `json:"recipient"`
	// Force 是「目标库不空、确认过要覆盖」的信号：迁移数据时用来删掉目标库的所有表。
	Force bool `json:"force"`
}

// rejectPlaintextSecret 拒绝明文凭据：备份配置调整的口令必须走加密信封。
func rejectPlaintextSecret(w http.ResponseWriter, present bool, label string) bool {
	if !present {
		return false
	}
	webapp.WriteError(w, http.StatusBadRequest, webapp.ErrCodeInvalidRequest,
		label+" 必须通过加密信封提交（password_envelope / envelope）")
	return true
}

// ── 数据库 ────────────────────────────────────────────────────────────────

func (h *Handlers) handleWriteDatabaseSectionIntoBackup(w http.ResponseWriter, r *http.Request) {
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
	section, warnings, err := h.Credentials.WriteDatabaseSectionIntoBackup(r.Context(), req.BackupPath, in)
	if err != nil {
		h.WriteConnWriteError(w, r, err)
		return
	}
	webapp.WriteJSON(w, http.StatusOK, map[string]any{
		"backup":   req.BackupPath,
		"section":  section,
		"warnings": warnings,
	})
}

// handleTestDatabaseSection 按「备份现值 + 这次填的」实测数据库连通性，不写回备份。
func (h *Handlers) handleTestDatabaseSection(w http.ResponseWriter, r *http.Request) {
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
	if err := h.Credentials.TestDatabaseSection(r.Context(), req.BackupPath, in); err != nil {
		h.WriteConnWriteError(w, r, err)
		return
	}
	webapp.WriteJSON(w, http.StatusOK, map[string]any{"ok": true})
}

// ── 缓存 ──────────────────────────────────────────────────────────────────

func (h *Handlers) handleWriteCacheSectionIntoBackup(w http.ResponseWriter, r *http.Request) {
	req, ok := h.readCredentialSectionRequest(w, r)
	if !ok {
		return
	}
	if req.Cache == nil {
		webapp.WriteError(w, http.StatusBadRequest, webapp.ErrCodeInvalidRequest, "缺少缓存配置")
		return
	}
	if rejectPlaintextSecret(w, req.Cache.Redis.Password != nil, "Redis 口令") {
		return
	}
	in := req.Cache.CacheInput()
	if req.Cache.Redis.PasswordEnvelope != nil {
		password, err := h.DecryptCredentialEnvelope(r, req.Cache.Redis.PasswordEnvelope, servicecredentials.CacheTarget().BindLabel)
		if err != nil {
			h.WriteErrorFor(w, r, err)
			return
		}
		in.Redis.Password = &password
	}
	section, warnings, err := h.Credentials.WriteCacheSectionIntoBackup(r.Context(), req.BackupPath, in)
	if err != nil {
		h.WriteConnWriteError(w, r, err)
		return
	}
	webapp.WriteJSON(w, http.StatusOK, map[string]any{
		"backup":   req.BackupPath,
		"section":  section,
		"warnings": warnings,
	})
}

// handleTestCacheSection 实测缓存连通性，不写回备份。
func (h *Handlers) handleTestCacheSection(w http.ResponseWriter, r *http.Request) {
	req, ok := h.readCredentialSectionRequest(w, r)
	if !ok {
		return
	}
	if req.Cache == nil {
		webapp.WriteError(w, http.StatusBadRequest, webapp.ErrCodeInvalidRequest, "缺少缓存配置")
		return
	}
	if rejectPlaintextSecret(w, req.Cache.Redis.Password != nil, "Redis 口令") {
		return
	}
	in := req.Cache.CacheInput()
	if req.Cache.Redis.PasswordEnvelope != nil {
		password, err := h.DecryptCredentialEnvelope(r, req.Cache.Redis.PasswordEnvelope, servicecredentials.CacheTarget().BindLabel)
		if err != nil {
			h.WriteErrorFor(w, r, err)
			return
		}
		in.Redis.Password = &password
	}
	if err := h.Credentials.TestCacheSection(r.Context(), req.BackupPath, in); err != nil {
		h.WriteConnWriteError(w, r, err)
		return
	}
	webapp.WriteJSON(w, http.StatusOK, map[string]any{"ok": true})
}

// ── 存储 ──────────────────────────────────────────────────────────────────

func (h *Handlers) handleWriteStorageSectionIntoBackup(w http.ResponseWriter, r *http.Request) {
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
	section, warnings, err := h.Credentials.WriteStorageSectionIntoBackup(r.Context(), req.BackupPath, in)
	if err != nil {
		h.WriteConnWriteError(w, r, err)
		return
	}
	webapp.WriteJSON(w, http.StatusOK, map[string]any{
		"backup":   req.BackupPath,
		"section":  section,
		"warnings": warnings,
	})
}

// handleTestStorageSection 实测存储连通性，不写回备份。
func (h *Handlers) handleTestStorageSection(w http.ResponseWriter, r *http.Request) {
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
	if err := h.Credentials.TestStorageSection(r.Context(), req.BackupPath, in); err != nil {
		h.WriteConnWriteError(w, r, err)
		return
	}
	webapp.WriteJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (h *Handlers) storageSectionInput(r *http.Request, req webapp.SetupStorageRequest) (servicesegment.StorageInput, error) {
	in := req.StorageInput()
	if req.S3.AccessKeyEnvelope != nil {
		accessKey, err := h.DecryptCredentialEnvelope(r, req.S3.AccessKeyEnvelope, servicecredentials.StorageTarget().BindLabel)
		if err != nil {
			return servicesegment.StorageInput{}, err
		}
		in.S3.AccessKey = &accessKey
	}
	if req.S3.SecretKeyEnvelope != nil {
		secretKey, err := h.DecryptCredentialEnvelope(r, req.S3.SecretKeyEnvelope, servicecredentials.StorageTarget().BindLabel)
		if err != nil {
			return servicesegment.StorageInput{}, err
		}
		in.S3.SecretKey = &secretKey
	}
	return in, nil
}

// ── LDAP ──────────────────────────────────────────────────────────────────

func (h *Handlers) handleWriteLDAPSectionIntoBackup(w http.ResponseWriter, r *http.Request) {
	req, ok := h.readCredentialSectionRequest(w, r)
	if !ok {
		return
	}
	if req.LDAP == nil {
		webapp.WriteError(w, http.StatusBadRequest, webapp.ErrCodeInvalidRequest, "缺少 LDAP 配置")
		return
	}
	if rejectPlaintextSecret(w, req.LDAP.Password != nil, "LDAP 测试口令") {
		return
	}
	in := req.LDAP.LDAPInput()
	section, warnings, err := h.Credentials.WriteLDAPSectionIntoBackup(r.Context(), req.BackupPath, in)
	if err != nil {
		h.WriteConnWriteError(w, r, err)
		return
	}
	webapp.WriteJSON(w, http.StatusOK, map[string]any{
		"backup":   req.BackupPath,
		"section":  section,
		"warnings": warnings,
	})
}

// handleTestLDAPSection 用测试账号跑一次真实认证，不写回备份。
func (h *Handlers) handleTestLDAPSection(w http.ResponseWriter, r *http.Request) {
	req, ok := h.readCredentialSectionRequest(w, r)
	if !ok {
		return
	}
	if req.LDAP == nil {
		webapp.WriteError(w, http.StatusBadRequest, webapp.ErrCodeInvalidRequest, "缺少 LDAP 配置")
		return
	}
	if rejectPlaintextSecret(w, req.LDAP.Password != nil, "LDAP 测试口令") {
		return
	}
	in := req.LDAP.LDAPInput()
	if req.LDAP.Envelope != nil {
		password, err := h.DecryptCredentialEnvelope(r, req.LDAP.Envelope, servicecredentials.LDAPTarget().BindLabel)
		if err != nil {
			h.WriteErrorFor(w, r, err)
			return
		}
		in.TestPassword = password
	}
	if err := h.Credentials.TestLDAPSection(r.Context(), req.BackupPath, in); err != nil {
		h.WriteLDAPConnProbeError(w, r, err)
		return
	}
	webapp.WriteJSON(w, http.StatusOK, map[string]any{"ok": true})
}

// ── 邮件 ──────────────────────────────────────────────────────────────────

// 写之前只校验不投递。
func (h *Handlers) handleWriteMailSectionIntoBackup(w http.ResponseWriter, r *http.Request) {
	req, ok := h.readCredentialSectionRequest(w, r)
	if !ok {
		return
	}
	if req.Mail == nil {
		webapp.WriteError(w, http.StatusBadRequest, webapp.ErrCodeInvalidRequest, "缺少邮件配置")
		return
	}
	if rejectPlaintextSecret(w, req.Mail.SMTPPassword != nil, "SMTP 口令") {
		return
	}
	if strings.TrimSpace(req.Recipient) == "" {
		webapp.WriteError(w, http.StatusBadRequest, webapp.ErrCodeInvalidRequest, "缺少测试收件地址")
		return
	}
	in, err := h.mailSectionInput(r, *req.Mail)
	if err != nil {
		h.WriteErrorFor(w, r, err)
		return
	}
	section, warnings, err := h.Credentials.WriteMailSectionIntoBackup(r.Context(), req.BackupPath, in, req.Recipient)
	if err != nil {
		h.WriteConnWriteError(w, r, err)
		return
	}
	webapp.WriteJSON(w, http.StatusOK, map[string]any{
		"backup":   req.BackupPath,
		"section":  section,
		"warnings": warnings,
	})
}

// handleTestMailSection 真发一封测试邮件，不写回备份。
func (h *Handlers) handleTestMailSection(w http.ResponseWriter, r *http.Request) {
	req, ok := h.readCredentialSectionRequest(w, r)
	if !ok {
		return
	}
	if req.Mail == nil {
		webapp.WriteError(w, http.StatusBadRequest, webapp.ErrCodeInvalidRequest, "缺少邮件配置")
		return
	}
	if rejectPlaintextSecret(w, req.Mail.SMTPPassword != nil, "SMTP 口令") {
		return
	}
	if strings.TrimSpace(req.Recipient) == "" {
		webapp.WriteError(w, http.StatusBadRequest, webapp.ErrCodeInvalidRequest, "缺少测试收件地址")
		return
	}
	in, err := h.mailSectionInput(r, *req.Mail)
	if err != nil {
		h.WriteErrorFor(w, r, err)
		return
	}
	if err := h.Credentials.TestMailSection(r.Context(), req.BackupPath, in, req.Recipient); err != nil {
		h.WriteConnWriteError(w, r, err)
		return
	}
	webapp.WriteJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (h *Handlers) mailSectionInput(r *http.Request, req webapp.SetupMailRequest) (servicesegment.MailInput, error) {
	in := req.MailInput()
	if req.SMTPPasswordEnvelope != nil {
		password, err := h.DecryptCredentialEnvelope(r, req.SMTPPasswordEnvelope, servicecredentials.MailTarget().BindLabel)
		if err != nil {
			return servicesegment.MailInput{}, err
		}
		in.SMTPPassword = &password
	}
	return in, nil
}

func (h *Handlers) readCredentialSectionRequest(
	w http.ResponseWriter, r *http.Request,
) (CredentialSectionRequest, bool) {
	var req CredentialSectionRequest
	if err := h.DecodeJSON(w, r, &req); err != nil {
		h.WriteDecodeError(w, r, err)
		return CredentialSectionRequest{}, false
	}
	if strings.TrimSpace(req.BackupPath) == "" {
		webapp.WriteError(w, http.StatusBadRequest, webapp.ErrCodeInvalidRequest, "缺少备份配置路径")
		return CredentialSectionRequest{}, false
	}
	return req, true
}
