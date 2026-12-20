package admin

import (
	"net/http"
	"strings"

	"github.com/lau6code/lc-base/apps/api/internal/crypto"
	"github.com/lau6code/lc-base/apps/api/internal/server/webapp"
	servicecredentials "github.com/lau6code/lc-base/apps/api/internal/service/credentials"
	servicesegment "github.com/lau6code/lc-base/apps/api/internal/service/segment"
	"github.com/lau6code/lc-base/apps/api/internal/storage"
)

// 存储迁移 S3 凭据的绑定标识（信封的 username，参与 HKDF 派生）；与前端 storage.ts 的常量逐字一致。
const (
	StorageMigrateBindLabelS3AccessKey = "storage-migrate:storage.s3.access_key"
	StorageMigrateBindLabelS3SecretKey = "storage-migrate:storage.s3.secret_key"
)

type MigrateS3Request struct {
	Endpoint string `json:"endpoint"`
	Region   string `json:"region"`
	Bucket   string `json:"bucket"`
	// 明文两字段只为显式拒绝：S3 凭据不允许明文过网。
	AccessKey         *string                  `json:"access_key"`
	SecretKey         *string                  `json:"secret_key"`
	AccessKeyEnvelope *crypto.PasswordEnvelope `json:"access_key_envelope"`
	SecretKeyEnvelope *crypto.PasswordEnvelope `json:"secret_key_envelope"`
	PathStyle         bool                     `json:"path_style"`
}

type MigrateRequest struct {
	// TargetDriver 取值 local | db | s3。
	TargetDriver string `json:"target_driver"`
	Local        struct {
		Root string `json:"root"`
	} `json:"local"`
	S3 MigrateS3Request `json:"s3"`
}

// resolveStorageMigrateS3Keys 解出迁移目标的两把 S3 钥匙；两个信封都不给 = 走环境变量 / 实例角色。
func (h *Handlers) resolveStorageMigrateS3Keys(
	w http.ResponseWriter, r *http.Request, s3 MigrateS3Request,
) (accessKey, secretKey string, ok bool) {
	if s3.AccessKey != nil || s3.SecretKey != nil {
		webapp.WriteError(w, http.StatusBadRequest, webapp.ErrCodeInvalidRequest,
			"S3 凭据必须通过加密信封提交（access_key_envelope / secret_key_envelope）")
		return "", "", false
	}
	hasAccess := s3.AccessKeyEnvelope != nil
	hasSecret := s3.SecretKeyEnvelope != nil
	if hasAccess != hasSecret {
		webapp.WriteError(w, http.StatusBadRequest, webapp.ErrCodeInvalidRequest,
			"access_key 与 secret_key 必须成对给")
		return "", "", false
	}
	if !hasAccess {
		return "", "", true
	}
	accessKey, err := h.DecryptCredentialEnvelope(r, s3.AccessKeyEnvelope, StorageMigrateBindLabelS3AccessKey)
	if err != nil {
		h.WriteErrorFor(w, r, err)
		return "", "", false
	}
	secretKey, err = h.DecryptCredentialEnvelope(r, s3.SecretKeyEnvelope, StorageMigrateBindLabelS3SecretKey)
	if err != nil {
		h.WriteErrorFor(w, r, err)
		return "", "", false
	}
	return accessKey, secretKey, true
}

type StorageTestTargetRequest struct {
	// TargetDriver 目前只有 s3 需要连接测试。
	TargetDriver string           `json:"target_driver"`
	S3           MigrateS3Request `json:"s3"`
}

// 测试迁移目标后端连通性（写测试对象→读回→删掉）；只测 s3，local 与 db 迁不上去会在第一个文件上直接失败，不必再探。
func (h *Handlers) handleStorageTestTarget(w http.ResponseWriter, r *http.Request) {
	if _, ok := h.RequestUser(w, r); !ok {
		return
	}
	var req StorageTestTargetRequest
	if err := h.DecodeJSON(w, r, &req); err != nil {
		h.WriteDecodeError(w, r, err)
		return
	}
	if driver := strings.TrimSpace(req.TargetDriver); driver != "s3" {
		webapp.WriteError(w, http.StatusBadRequest, webapp.ErrCodeInvalidRequest, "只有 s3 后端需要连接测试")
		return
	}
	accessKey, secretKey, ok := h.resolveStorageMigrateS3Keys(w, r, req.S3)
	if !ok {
		return
	}
	err := servicecredentials.TestStorageTargetS3(r.Context(), servicesegment.StorageS3Input{
		Endpoint:  req.S3.Endpoint,
		Region:    req.S3.Region,
		Bucket:    req.S3.Bucket,
		PathStyle: req.S3.PathStyle,
		AccessKey: &accessKey,
		SecretKey: &secretKey,
	})
	if err != nil {
		h.WriteConnWriteError(w, r, err)
		return
	}
	webapp.WriteJSON(w, http.StatusOK, map[string]any{"ok": true})
}

// MigrateResponse 是存储迁移的响应；Switched=false 表示未切换，旧后端仍生效。
type MigrateResponse struct {
	TargetDriver string `json:"target_driver"`
	Migrated     int    `json:"migrated"`
	Failed       int    `json:"failed"`
	Bytes        int64  `json:"bytes"`
	Switched     bool   `json:"switched"`
}

// handleStorageMigrate 把文件迁到新后端。
// Migrate 失败仍会返回非 nil result，必须同时处理 result 与 error，否则看不到失败数。
func (h *Handlers) handleStorageMigrate(w http.ResponseWriter, r *http.Request) {
	if h.Migrator == nil {
		webapp.WriteError(w, http.StatusServiceUnavailable, webapp.ErrCodeServiceUnavailable, "存储迁移器未接线")
		return
	}
	actor, ok := h.RequestUser(w, r)
	if !ok {
		return
	}
	var req MigrateRequest
	if err := h.DecodeJSON(w, r, &req); err != nil {
		h.WriteDecodeError(w, r, err)
		return
	}
	target := strings.TrimSpace(req.TargetDriver)
	if target == "" {
		webapp.WriteError(w, http.StatusBadRequest, webapp.ErrCodeInvalidRequest, "缺少目标后端")
		return
	}
	current := strings.TrimSpace(h.Settings.Snapshot().Storage.Driver)
	if target == current {
		// 目标等于当前后端：自迁移无意义且危险（local→local 会把文件复制到它们自己身上）。
		webapp.WriteError(w, http.StatusBadRequest, webapp.ErrCodeSameStorageDriver,
			"目标后端与当前后端相同，没有东西可迁")
		return
	}
	accessKey, secretKey, ok := h.resolveStorageMigrateS3Keys(w, r, req.S3)
	if !ok {
		return
	}
	opts := storage.Options{
		Driver: target,
		Local:  storage.LocalOptions{Root: req.Local.Root},
		S3: storage.S3Options{
			Endpoint:  req.S3.Endpoint,
			Region:    req.S3.Region,
			Bucket:    req.S3.Bucket,
			AccessKey: accessKey,
			SecretKey: secretKey,
			PathStyle: req.S3.PathStyle,
		},
	}
	result, err := h.Migrator.Migrate(r.Context(), target, opts, &actor.ID)
	if err != nil {
		h.Logger.Error("存储迁移失败", "target", target, "err", err)
		details := map[string]any{}
		if result != nil {
			details = map[string]any{
				"target_driver": result.TargetDriver,
				"migrated":      result.Migrated,
				"failed":        result.Failed,
				"bytes":         result.Bytes,
				"switched":      result.Switched,
			}
		}
		webapp.WriteErrorDetails(w, http.StatusInternalServerError, webapp.ErrCodeStorageMigrateFailed,
			err.Error(), details)
		return
	}
	webapp.WriteJSON(w, http.StatusOK, MigrateResponse{
		TargetDriver: result.TargetDriver,
		Migrated:     result.Migrated,
		Failed:       result.Failed,
		Bytes:        result.Bytes,
		Switched:     result.Switched,
	})
}

type PurgeResponse struct {
	Drivers []string `json:"drivers"`
	Scanned int      `json:"scanned"`
	Deleted int      `json:"deleted"`
	Skipped int      `json:"skipped"`
	Bytes   int64    `json:"bytes"`
	Keys    []string `json:"keys"`
}

// handleStoragePurgeOrphans 清理后端里不再被引用的对象。
// 危险操作：删的是后端有但 files 表没有的对象，可能丢掉元数据写失败的文件。
func (h *Handlers) handleStoragePurgeOrphans(w http.ResponseWriter, r *http.Request) {
	if h.Migrator == nil {
		webapp.WriteError(w, http.StatusServiceUnavailable, webapp.ErrCodeServiceUnavailable, "存储迁移器未接线")
		return
	}
	res, err := h.Migrator.PurgeOrphans(r.Context())
	if err != nil {
		h.Logger.Error("清理孤儿对象失败", "err", err)
		webapp.WriteError(w, http.StatusInternalServerError, webapp.ErrCodeStoragePurgeFailed, err.Error())
		return
	}
	webapp.WriteJSON(w, http.StatusOK, PurgeResponse{
		Drivers: res.Drivers,
		Scanned: res.Scanned,
		Deleted: res.Deleted,
		Skipped: res.Skipped,
		Bytes:   res.Bytes,
		Keys:    res.Keys,
	})
}

// 存储状态响应；LocalRoot 给迁移表单预填用，默认根目录跟着数据目录走，前端算不出来。
type StorageStatusResponse struct {
	Driver    string `json:"driver"`
	LocalRoot string `json:"local_root"`
	FileCount int    `json:"file_count"`
}

func (h *Handlers) handleStorageStatus(w http.ResponseWriter, r *http.Request) {
	if h.DB == nil {
		webapp.WriteError(w, http.StatusServiceUnavailable, webapp.ErrCodeServiceUnavailable, "数据库句柄未接线")
		return
	}
	count, err := h.DB.CountFiles(r.Context())
	if err != nil {
		h.WriteErrorFor(w, r, err)
		return
	}
	cfg := h.Settings.Snapshot()
	webapp.WriteJSON(w, http.StatusOK, StorageStatusResponse{
		Driver:    strings.TrimSpace(cfg.Storage.Driver),
		LocalRoot: cfg.Storage.Local.Root,
		FileCount: count,
	})
}
