package settings

import (
	"fmt"

	"github.com/lau6code/lc-base/apps/api/internal/config"
	"github.com/lau6code/lc-base/apps/api/internal/service/faults"
)

// CacheSwitchPlan 是缓存热切换的准备结果：准备段在落库前，提交段在落库后（否则表里写 redis 而私钥没搬，重启后 kid 变更导致全体登录失败）。
type CacheSwitchPlan struct {
	// Commit 在落库之后执行：搬口令加密私钥 + 换上新的缓存后端；失败必须上报"设置已落库但运行期切换失败"。
	Commit func() error
	// Discard 在未走到 Commit 时放弃这次切换（关掉新后端）；Commit 成功后不许再调。
	Discard func() error
}

// prepareCacheSwitch 决定是否切缓存后端并准备切换动作；nil 表示不用切；比较用生效值而非提交的原始值（env 钉死的项改不动）。
func (m *SettingsManager) prepareCacheSwitch(oldCfg, newCfg *config.Config) (*CacheSwitchPlan, error) {
	if !cacheBackendChanged(oldCfg, newCfg) {
		return nil, nil
	}
	if m.cacheSwitcher == nil {
		if oldCfg.Cache.Driver != newCfg.Cache.Driver {
			return nil, fmt.Errorf("%w：缓存后端要从 %q 换成 %q",
				faults.ErrCacheSwitchHookMissing, oldCfg.Cache.Driver, newCfg.Cache.Driver)
		}
		return nil, fmt.Errorf("%w：redis 连接参数变了（%s:%d → %s:%d）",
			faults.ErrCacheSwitchHookMissing,
			oldCfg.Cache.Redis.Host, oldCfg.Cache.Redis.Port,
			newCfg.Cache.Redis.Host, newCfg.Cache.Redis.Port)
	}
	plan, err := m.cacheSwitcher(newCfg)
	if err != nil {
		return nil, fmt.Errorf("准备缓存后端切换: %w", err)
	}
	return &plan, nil
}

// cacheBackendChanged 判断缓存后端是否变化；redis 连接参数只在驱动为 redis 时才算数。
func cacheBackendChanged(oldCfg, newCfg *config.Config) bool {
	if oldCfg.Cache.Driver != newCfg.Cache.Driver {
		return true
	}
	if newCfg.Cache.Driver != "redis" {
		return false
	}
	return oldCfg.Cache.ConnChanged(newCfg.Cache)
}

// commitCacheSwitch 执行已准备的切换；失败时表里已是新值而运行期还是旧后端，必须报给调用方。
func (m *SettingsManager) commitCacheSwitch(plan *CacheSwitchPlan) error {
	if plan == nil {
		return nil
	}
	if plan.Commit == nil {
		return fmt.Errorf("%w: 缓存热切换钩子没有给出切换动作", faults.ErrCacheSwitchFailed)
	}
	if err := plan.Commit(); err != nil {
		return fmt.Errorf("%w: %w", faults.ErrCacheSwitchFailed, err)
	}
	return nil
}

// discardCacheSwitch 放弃未提交的切换；关后端失败只记日志，不覆盖主错误。
func (m *SettingsManager) discardCacheSwitch(plan *CacheSwitchPlan) {
	if plan == nil || plan.Discard == nil {
		return
	}
	if err := plan.Discard(); err != nil {
		m.logger.Error("关闭未启用的缓存后端失败", "err", err)
	}
}
