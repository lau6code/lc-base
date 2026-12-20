package settings

import (
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/lau6code/lc-base/apps/api/internal/server/webapp"
	"github.com/lau6code/lc-base/apps/api/internal/service/faults"
	servicesettings "github.com/lau6code/lc-base/apps/api/internal/service/settings"
)

func (h *Handlers) handleGetSettings(w http.ResponseWriter, r *http.Request) {
	view, err := h.Settings.View(r.Context())
	if err != nil {
		h.WriteErrorFor(w, r, err)
		return
	}
	webapp.WriteJSON(w, http.StatusOK, view)
}

func (h *Handlers) handleGetSetting(w http.ResponseWriter, r *http.Request) {
	key := chi.URLParam(r, "key")
	if key == "" {
		webapp.WriteError(w, http.StatusBadRequest, webapp.ErrCodeInvalidRequest, "缺少设置项键")
		return
	}
	view, err := h.Settings.View(r.Context())
	if err != nil {
		h.WriteErrorFor(w, r, err)
		return
	}
	for _, item := range view.Settings {
		if item.Key == key {
			webapp.WriteJSON(w, http.StatusOK, item)
			return
		}
	}
	webapp.WriteError(w, http.StatusNotFound, webapp.ErrCodeUnknownSetting, "未知的设置项")
}

func (h *Handlers) handlePatchSettings(w http.ResponseWriter, r *http.Request) {
	actor, ok := h.RequestUser(w, r)
	if !ok {
		return
	}
	var patch map[string]any
	if err := h.DecodeJSON(w, r, &patch); err != nil {
		h.WriteDecodeError(w, r, err)
		return
	}
	if len(patch) == 0 {
		webapp.WriteError(w, http.StatusBadRequest, webapp.ErrCodeInvalidRequest, "没有要更新的设置项")
		return
	}
	// 三项不可改先判：各有对外形态，service 层只返回普通错误，handler 里判不出来。
	for key := range patch {
		def, known := settingDefByKey(key)
		if !known {
			webapp.WriteError(w, http.StatusBadRequest, webapp.ErrCodeUnknownSetting, "未知的设置项："+key)
			return
		}
		if !def.Editable {
			webapp.WriteError(w, http.StatusConflict, webapp.ErrCodeSettingReadOnly, "设置项只读，不可修改："+key)
			return
		}
		if envVar, pinned := h.Settings.EnvPinned(key); pinned {
			webapp.WriteError(w, http.StatusConflict, webapp.ErrCodeEnvPinned,
				"设置项由环境变量 "+envVar+" 固定，无法在此修改")
			return
		}
	}
	view, err := h.Settings.Apply(r.Context(), patch, &actor.ID)
	if err != nil {
		// webapp.WriteErrorFor 按哨兵区分值不合法(400)与写库失败(500)，且不回显原始 DB 错误文本。
		h.WriteErrorFor(w, r, err)
		return
	}
	webapp.WriteJSON(w, http.StatusOK, view)
}

func (h *Handlers) handleResetSetting(w http.ResponseWriter, r *http.Request) {
	if _, ok := h.RequestUser(w, r); !ok {
		return
	}
	key := chi.URLParam(r, "key")
	if key == "" {
		webapp.WriteError(w, http.StatusBadRequest, webapp.ErrCodeInvalidRequest, "缺少设置项键")
		return
	}
	def, known := settingDefByKey(key)
	if !known {
		webapp.WriteError(w, http.StatusNotFound, webapp.ErrCodeUnknownSetting, "未知的设置项")
		return
	}
	if !def.Editable {
		webapp.WriteError(w, http.StatusConflict, webapp.ErrCodeSettingReadOnly, "设置项只读，不可恢复默认："+key)
		return
	}
	if envVar, pinned := h.Settings.EnvPinned(key); pinned {
		webapp.WriteError(w, http.StatusConflict, webapp.ErrCodeEnvPinned,
			"设置项由环境变量 "+envVar+" 固定，无法在此修改")
		return
	}
	view, err := h.Settings.Reset(r.Context(), key)
	if err != nil {
		if errorsIsUnknownSetting(err) {
			webapp.WriteError(w, http.StatusNotFound, webapp.ErrCodeUnknownSetting, err.Error())
			return
		}
		h.WriteErrorFor(w, r, err)
		return
	}
	webapp.WriteJSON(w, http.StatusOK, view)
}

func (h *Handlers) handleConfigExport(w http.ResponseWriter, r *http.Request) {
	if err := h.Settings.Export(); err != nil {
		h.WriteErrorFor(w, r, err)
		return
	}
	webapp.WriteJSON(w, http.StatusOK, map[string]any{"exported": true})
}

type ConfigBackupsResponse struct {
	Backups []string `json:"backups"`
}

func (h *Handlers) handleConfigBackups(w http.ResponseWriter, r *http.Request) {
	backups, err := h.Settings.ListBackups()
	if err != nil {
		h.WriteErrorFor(w, r, err)
		return
	}
	webapp.WriteJSON(w, http.StatusOK, ConfigBackupsResponse{Backups: backups})
}

type ConfigRollbackRequest struct {
	Path string `json:"path"`
}

// rollbackRestartDelay 是回滚响应与退出信号之间的间隔：
// 退出信号一发出，在途连接的响应可能还没来得及送给客户端，前端就会把成功的回滚看成失败。
const rollbackRestartDelay = 500 * time.Millisecond

func (h *Handlers) handleConfigRollback(w http.ResponseWriter, r *http.Request) {
	var req ConfigRollbackRequest
	if err := h.DecodeJSON(w, r, &req); err != nil {
		h.WriteDecodeError(w, r, err)
		return
	}
	if strings.TrimSpace(req.Path) == "" {
		webapp.WriteError(w, http.StatusBadRequest, webapp.ErrCodeInvalidRequest, "缺少备份文件路径")
		return
	}
	// 回滚只改文件与设置表，数据库连接等启动期依赖要重启才会换；没有重启能力就不能报成功。
	if h.Restart == nil {
		webapp.WriteError(w, http.StatusInternalServerError, webapp.ErrCodeInternal,
			"服务未接线重启能力，回滚后的配置不会生效")
		return
	}
	if err := h.Settings.Rollback(r.Context(), req.Path); err != nil {
		// 回滚目标不合法是客户端错误（400），写盘与切缓存失败是服务端故障（500）。
		h.WriteErrorFor(w, r, err)
		return
	}
	webapp.WriteJSON(w, http.StatusOK, map[string]any{"rolled_back": true, "restarting": true})
	// 先把响应推给客户端再发退出信号：反过来的话客户端只会看到连接被断开。
	if err := http.NewResponseController(w).Flush(); err != nil {
		h.Logger.Error("回滚响应未能立即写出，实例仍会重启", "err", err)
	}
	h.Logger.Info("配置回滚成功，实例将重启以加载回滚后的配置", "path", req.Path)
	time.AfterFunc(rollbackRestartDelay, h.Restart)
}

func settingDefByKey(key string) (servicesettings.SettingDef, bool) {
	for _, def := range servicesettings.AllSettingDefs() {
		if def.Key == key {
			return def, true
		}
	}
	return servicesettings.SettingDef{}, false
}

func errorsIsUnknownSetting(err error) bool {
	return errors.Is(err, faults.ErrUnknownSetting)
}
