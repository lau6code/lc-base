package settings

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"reflect"
	"sort"
	"sync"
	"sync/atomic"

	"github.com/lau6code/lc-base/apps/api/internal/config"
	"github.com/lau6code/lc-base/apps/api/internal/secret"
	"github.com/lau6code/lc-base/apps/api/internal/service/faults"
	"github.com/lau6code/lc-base/apps/api/internal/store"
)

// system_settings 表的键名：初始化引导令牌与初始化状态，不在设置项注册表里。
const (
	// 库里只存 sha256 摘要，不存明文。
	SettingKeyBootstrapToken = "setup.bootstrap_token"

	SettingKeyInitialized = "system.initialized"
)

type Tier string

const (
	// TierHot 立即生效（内存快照切换）。
	TierHot Tier = "T0"
	// TierRestart 需要重启才生效：只有启动期读一次的值才标它，标错了页面会谎称已生效。
	TierRestart Tier = "T1"
)

type SettingDef struct {
	// Key 与 YAML 路径点分后一致（如 "logging.file.max_size_mb"）。
	Key string
	// Type 取值：bool | int | string | strings。
	Type    string
	Default any
	// EnvVar 由 config.EnvVarFor 填充；环境变量名唯一真源是 config 包的 envOverrides。
	EnvVar   string
	YAMLPath []string
	Tier     Tier
	// Editable=false 为只读；Min/Max 为 nil、Enum 为 nil、MaxItems 为 0 表示不限。
	Editable    bool
	Min         *int64
	Max         *int64
	Enum        []string
	MaxItems    int
	Description string
	// Hint 说明只读项为什么不可编辑。
	Hint string
	// Secret=true 表示值密文落盘，API 响应只给 Configured 不给值。
	Secret bool
}

type SettingView struct {
	Key           string         `json:"key"`
	Value         any            `json:"value"`
	Default       any            `json:"default"`
	Source        string         `json:"source"` // env | db | yaml | default
	Tier          Tier           `json:"tier"`
	Editable      bool           `json:"editable"`
	EnvVar        string         `json:"env_var,omitempty"`
	Type          string         `json:"type,omitempty"`
	Enum          []string       `json:"enum,omitempty"`
	Constraints   map[string]any `json:"constraints,omitempty"`
	Description   string         `json:"description,omitempty"`
	Hint          string         `json:"hint,omitempty"`
	UpdatedAt     int64          `json:"updated_at,omitempty"`
	UpdatedBy     *int64         `json:"updated_by,omitempty"`
	UpdatedByName string         `json:"updated_by_name,omitempty"`
	// Secret 表示密文项，Value 恒为空串。
	Secret bool `json:"secret,omitempty"`
	// Configured 表示密文项当前有值。
	Configured bool `json:"configured,omitempty"`
}

type SettingsView struct {
	Settings []SettingView `json:"settings"`
}

type SettingsOptions struct {
	DB *store.DB
	// Base 是配置基线（文件 + 内置默认值），可能已含 env。
	Base     *config.Config
	YAMLPath string
	// Logger 为空时用 slog.Default()；重建时跳过设置项必须留痕，静默跳过等于没生效却无迹可查。
	Logger *slog.Logger
	// PrepareCacheSwitch 是缓存热切换的准备段：构造新后端失败必须发生在落库前，为 nil 且要切后端时直接报错。
	PrepareCacheSwitch func(cfg *config.Config) (CacheSwitchPlan, error)
	// OnSnapshotChange 在新快照生效后回调（构造 / Apply / Reset / SetBase / Refresh / Rollback）。
	// 给运行期可调、不用重建的组件用（如数据库连接池）；回调里不得反向调用 SettingsManager（调用方持锁）。
	OnSnapshotChange func(cfg *config.Config)
	// Secrets 是配置凭据密钥，可为 nil（尚未初始化）；需要加解密时为 nil 直接报错，不静默写明文。
	Secrets *secret.Key
}

type storedSetting struct {
	value         any
	updatedAt     int64
	updatedBy     *int64
	updatedByName string
}

// SettingsManager 管理可热改配置，运行期只读内存快照；优先级为环境变量 > system_settings 表 > application.yaml > 内置默认值。
type SettingsManager struct {
	db               *store.DB
	base             *config.Config
	yamlPath         string
	logger           *slog.Logger
	cacheSwitcher    func(cfg *config.Config) (CacheSwitchPlan, error)
	onSnapshotChange func(cfg *config.Config)
	// snapshot 是运行期真源，读侧无锁。
	snapshot atomic.Pointer[config.Config]
	// mu 串行化写操作（Apply / Reset / SetBase），不保护 snapshot 本身。
	mu sync.Mutex
	// secrets 用 atomic.Pointer：初始化向导中途才装上，而读路径不加 mu。
	secrets atomic.Pointer[secret.Key]
}

func (m *SettingsManager) SecretsKey() *secret.Key { return m.secrets.Load() }

func (m *SettingsManager) Base() *config.Config { return m.base }

func (m *SettingsManager) ConfigPath() string { return m.yamlPath }

func (m *SettingsManager) SetSecretsKey(k *secret.Key) {
	if k == nil {
		return
	}
	m.secrets.Store(k)
}

var defIndex = func() map[string]SettingDef {
	m := make(map[string]SettingDef, 39)
	for _, d := range AllSettingDefs() {
		m[d.Key] = d
	}
	return m
}()

func DefByKey(key string) (SettingDef, bool) {
	d, ok := defIndex[key]
	return d, ok
}

func NewSettingsManager(o SettingsOptions) (*SettingsManager, error) {
	if o.DB == nil {
		return nil, fmt.Errorf("设置管理器必须有数据库句柄")
	}
	if o.Base == nil {
		return nil, fmt.Errorf("设置管理器必须有配置基线")
	}
	m := &SettingsManager{
		db:               o.DB,
		base:             o.Base,
		yamlPath:         o.YAMLPath,
		logger:           o.Logger,
		cacheSwitcher:    o.PrepareCacheSwitch,
		onSnapshotChange: o.OnSnapshotChange,
	}
	if o.Secrets != nil {
		m.secrets.Store(o.Secrets)
	}
	if m.logger == nil {
		m.logger = slog.Default()
	}
	cfg, err := m.rebuild(context.Background())
	if err != nil {
		return nil, err
	}
	m.publishSnapshot(cfg)
	return m, nil
}

// Snapshot 返回当前生效的配置快照（只读）。
func (m *SettingsManager) Snapshot() *config.Config {
	return m.snapshot.Load()
}

// publishSnapshot 换上新的生效快照，并通知需要跟随新配置调整的运行期组件。
func (m *SettingsManager) publishSnapshot(cfg *config.Config) {
	m.snapshot.Store(cfg)
	if m.onSnapshotChange != nil {
		m.onSnapshotChange(cfg)
	}
}

// SetBase 替换配置基线并重算快照（DB 覆盖层仍要重新叠加上去）。
func (m *SettingsManager) SetBase(cfg *config.Config) error {
	if cfg == nil {
		return fmt.Errorf("配置基线不能为空")
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.base = cfg
	newCfg, err := m.rebuild(context.Background())
	if err != nil {
		return err
	}
	m.publishSnapshot(newCfg)
	return nil
}

// Refresh 按「表 + 基线 + env」重算快照；不能用 SetBase(当前快照) 代替，否则基线被污染，恢复默认会失效。
func (m *SettingsManager) Refresh() error {
	m.mu.Lock()
	defer m.mu.Unlock()
	cfg, err := m.rebuild(context.Background())
	if err != nil {
		return err
	}
	m.publishSnapshot(cfg)
	return nil
}

// EnvPinned 返回钉死设置项的环境变量名及是否被钉死；只有变量存在且非空才算钉死（与 config.applyEnv 一致），否则空串环境变量会让设置页永远拒绝该项。
func (m *SettingsManager) EnvPinned(key string) (string, bool) {
	def, ok := DefByKey(key)
	if !ok || def.EnvVar == "" {
		return "", false
	}
	raw, ok := os.LookupEnv(def.EnvVar)
	if !ok || raw == "" {
		return "", false
	}
	return def.EnvVar, true
}

func (m *SettingsManager) View(ctx context.Context) (*SettingsView, error) {
	rows, err := m.readSettings(ctx)
	if err != nil {
		return nil, err
	}
	cfg := m.Snapshot()
	defs := AllSettingDefs()
	view := &SettingsView{Settings: make([]SettingView, 0, len(defs))}
	for _, def := range defs {
		v := SettingView{
			Key:         def.Key,
			Default:     def.Default,
			Tier:        def.Tier,
			Editable:    def.Editable,
			EnvVar:      def.EnvVar,
			Type:        def.Type,
			Enum:        def.Enum,
			Description: def.Description,
			Hint:        def.Hint,
		}
		if def.Min != nil || def.Max != nil {
			v.Constraints = map[string]any{}
			if def.Min != nil {
				v.Constraints["min"] = *def.Min
			}
			if def.Max != nil {
				v.Constraints["max"] = *def.Max
			}
		}
		value, source := m.effectiveValue(cfg, def, rows)
		if def.Secret {
			// 密文项：值一律不给，只报告是否已配置。
			v.Secret = true
			if s, ok := value.(string); ok && s != "" {
				v.Configured = true
			}
			value = ""
		}
		v.Value = value
		v.Source = source
		if s, ok := rows[def.Key]; ok {
			v.UpdatedAt = s.updatedAt
			v.UpdatedBy = s.updatedBy
			v.UpdatedByName = s.updatedByName
		}
		view.Settings = append(view.Settings, v)
	}
	return view, nil
}

// Apply 应用一批设置修改：校验 → 归一化 → 单事务落库 → 重建快照；任一步失败时表与运行期配置都不变。
func (m *SettingsManager) Apply(ctx context.Context, patch map[string]any, actorID *int64) (*SettingsView, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	if len(patch) == 0 {
		return nil, fmt.Errorf("没有要更新的设置项")
	}
	// 按键排序：写库顺序固定，报错与日志的顺序也固定。
	keys := sortedSettingKeys(patch)

	values, err := m.validatePatch(patch, keys)
	if err != nil {
		return nil, err
	}
	if len(values) == 0 {
		// 整批都是「不改」（密文项的空串）：没有要写的东西，配置原样不动。
		return m.View(ctx)
	}

	newCfg, plan, err := m.prepareApply(ctx, values)
	if err != nil {
		return nil, err
	}
	switched := false
	defer func() {
		if !switched {
			m.discardCacheSwitch(plan)
		}
	}()

	if err := m.writeSettings(ctx, keys, values, actorID); err != nil {
		return nil, err
	}
	m.publishSnapshot(newCfg)
	// 落库成功但运行期切换失败是分裂状态，必须报出来。
	if err := m.commitCacheSwitch(plan); err != nil {
		return nil, err
	}
	switched = true
	if err := m.exportYAMLDoc(m.Snapshot()); err != nil {
		return nil, fmt.Errorf("%w: %w", faults.ErrConfigExportFailed, err)
	}
	return m.View(ctx)
}

func sortedSettingKeys(patch map[string]any) []string {
	keys := make([]string, 0, len(patch))
	for k := range patch {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

// validatePatch 逐项校验 patch 并返回规范化后的值。
func (m *SettingsManager) validatePatch(patch map[string]any, keys []string) (map[string]any, error) {
	values := make(map[string]any, len(patch))
	for _, key := range keys {
		def, ok := DefByKey(key)
		if !ok {
			return nil, fmt.Errorf("%w: %s", faults.ErrUnknownSetting, key)
		}
		if !def.Editable {
			return nil, fmt.Errorf("%w: %s", faults.ErrSettingReadOnly, key)
		}
		if varName, pinned := m.EnvPinned(key); pinned {
			return nil, fmt.Errorf("%w: %s（%s）", faults.ErrSettingEnvPinned, key, varName)
		}
		raw := patch[key]
		if def.Secret && isEmptyString(raw) {
			// 密文项空串表示不改；当输入写回去等于清空凭据。
			continue
		}
		if err := ValidateSettingValue(def, raw); err != nil {
			return nil, fmt.Errorf("%w: %w", faults.ErrInvalidSettingValue, err)
		}
		norm, err := NormalizeValue(def, raw)
		if err != nil {
			return nil, fmt.Errorf("%w: 设置项 %s %w", faults.ErrInvalidSettingValue, key, err)
		}
		values[key] = norm
	}
	return values, nil
}

func (m *SettingsManager) prepareApply(ctx context.Context, values map[string]any) (*config.Config, *CacheSwitchPlan, error) {
	// 合成配置必须自洽（config.Validate）：单字段合规不够；失败属于客户端值不合法，带 faults.ErrInvalidSettingValue 以便映射 400。
	if err := m.validateMerged(values); err != nil {
		return nil, nil, fmt.Errorf("%w: %w", faults.ErrInvalidSettingValue, err)
	}

	rows, err := m.readSettings(ctx)
	if err != nil {
		return nil, nil, err
	}
	merged := make(map[string]storedSetting, len(rows)+len(values))
	for k, v := range rows {
		merged[k] = v
	}
	for k, v := range values {
		merged[k] = storedSetting{value: v}
	}
	newCfg, err := m.rebuildWith(merged)
	if err != nil {
		return nil, nil, err
	}

	// 缓存连接参数变了要热切换后端；准备段必须在落库前，redis 连不上就不能写表。
	plan, err := m.prepareCacheSwitch(m.Snapshot(), newCfg)
	if err != nil {
		return nil, nil, err
	}
	return newCfg, plan, nil
}

// StoredSettingValue 把设置项的值转成落库形态：归一化、按类型存储，密文项加密。
func StoredSettingValue(def SettingDef, v any, key *secret.Key) (any, error) {
	norm, err := NormalizeValue(def, v)
	if err != nil {
		return nil, err
	}
	stored, err := StorageValue(def, norm)
	if err != nil {
		return nil, err
	}
	return sealSettingValue(def, stored, key)
}

// writeSettings 在一个事务里落库，要么全成功要么全不生效，避免中途失败留下半新半旧。
func (m *SettingsManager) writeSettings(
	ctx context.Context, keys []string, values map[string]any, actorID *int64,
) error {
	tx, err := m.db.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() {
		if rbErr := tx.Rollback(); rbErr != nil && !errors.Is(rbErr, sql.ErrTxDone) {
			m.logger.Error("回滚设置事务失败", "err", rbErr)
		}
	}()
	for _, key := range keys {
		v, ok := values[key]
		if !ok {
			continue
		}
		def, _ := DefByKey(key)
		sealed, err := StoredSettingValue(def, v, m.SecretsKey())
		if err != nil {
			return err
		}
		if err := tx.UpsertSetting(ctx, key, sealed, actorID); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// Reset 把某设置项恢复默认（删掉表里那一行），删除与重算在同一事务里，避免库里行没了而快照还是旧值。
func (m *SettingsManager) Reset(ctx context.Context, key string) (*SettingsView, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	def, ok := DefByKey(key)
	if !ok {
		return nil, fmt.Errorf("%w: %s", faults.ErrUnknownSetting, key)
	}
	if !def.Editable {
		if def.Hint != "" {
			return nil, fmt.Errorf("%w: %s（%s）", faults.ErrSettingReadOnly, key, def.Hint)
		}
		return nil, fmt.Errorf("%w: %s", faults.ErrSettingReadOnly, key)
	}
	if varName, pinned := m.EnvPinned(key); pinned {
		return nil, fmt.Errorf("%w: %s（%s）", faults.ErrSettingEnvPinned, key, varName)
	}

	rows, err := m.readSettings(ctx)
	if err != nil {
		return nil, err
	}
	remaining := make(map[string]storedSetting, len(rows))
	for k, v := range rows {
		if k == key {
			continue
		}
		remaining[k] = v
	}
	newCfg, err := m.rebuildWith(remaining)
	if err != nil {
		return nil, err
	}

	// 复位也可能切换缓存后端：与 Apply 一样，准备段在落库前、提交段在落库后。
	plan, err := m.prepareCacheSwitch(m.Snapshot(), newCfg)
	if err != nil {
		return nil, err
	}
	switched := false
	defer func() {
		if !switched {
			m.discardCacheSwitch(plan)
		}
	}()

	tx, err := m.db.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer func() {
		if rbErr := tx.Rollback(); rbErr != nil && !errors.Is(rbErr, sql.ErrTxDone) {
			m.logger.Error("回滚设置事务失败", "err", rbErr)
		}
	}()
	if err := tx.DeleteSetting(ctx, key); err != nil {
		// 表里本来就没有这一行时视为已恢复默认；其余错误必须报出，不能假装成功。
		if !errors.Is(err, store.ErrNotFound) {
			return nil, fmt.Errorf("删设置 %q: %w", key, err)
		}
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	m.publishSnapshot(newCfg)
	if err := m.commitCacheSwitch(plan); err != nil {
		return nil, err
	}
	switched = true
	if err := m.exportYAMLDoc(m.Snapshot()); err != nil {
		return nil, fmt.Errorf("%w: %w", faults.ErrConfigExportFailed, err)
	}
	return m.View(ctx)
}

// readSettings 读表里的全部设置；密文项就地解密，快照与设置页只见明文。
func (m *SettingsManager) readSettings(ctx context.Context) (map[string]storedSetting, error) {
	list, err := m.db.ListSettings(ctx)
	if err != nil {
		return nil, fmt.Errorf("读设置表: %w", err)
	}
	out := make(map[string]storedSetting, len(list))
	for _, s := range list {
		value := s.Value
		if def, ok := DefByKey(s.Key); ok && def.Secret {
			plain, err := m.unsealSettingValue(def, value)
			if err != nil {
				return nil, err
			}
			value = plain
		}
		out[s.Key] = storedSetting{value: value, updatedAt: s.UpdatedAt,
			updatedBy: s.UpdatedBy, updatedByName: s.UpdatedByName}
	}
	return out, nil
}

// sealSettingValue 加密密文项；密钥未就绪时报错，不静默写明文。
func sealSettingValue(def SettingDef, v any, key *secret.Key) (any, error) {
	if !def.Secret {
		return v, nil
	}
	s, ok := v.(string)
	if !ok {
		return nil, fmt.Errorf("密文项 %s 的值不是字符串（实际 %T）", def.Key, v)
	}
	sealed, err := key.Encrypt(SettingAAD(def.Key), s)
	if err != nil {
		return nil, fmt.Errorf("加密设置项 %s: %w", def.Key, err)
	}
	return sealed, nil
}

func (m *SettingsManager) unsealSettingValue(def SettingDef, v any) (any, error) {
	s, ok := v.(string)
	if !ok {
		return nil, fmt.Errorf("密文项 %s 在表里的值不是字符串（实际 %T）", def.Key, v)
	}
	plain, err := m.SecretsKey().Decrypt(SettingAAD(def.Key), s)
	if err != nil {
		return nil, fmt.Errorf("设置项 %s: %w", def.Key, err)
	}
	return plain, nil
}

// SettingAAD 把密文与设置项键绑定。
func SettingAAD(key string) string { return "db:" + key }

func (m *SettingsManager) rebuild(ctx context.Context) (*config.Config, error) {
	rows, err := m.readSettings(ctx)
	if err != nil {
		return nil, err
	}
	return m.rebuildWith(rows)
}

// nonConfigSettingKeys 是存在表里但不是配置项的键（初始化状态），重建快照与设置页都不处理也不告警；真正未知的键仍告警。
var nonConfigSettingKeys = map[string]bool{
	SettingKeyInitialized:    true,
	SettingKeyBootstrapToken: true,
}

// rebuildWith 按给定表内容重算配置（env > 表 > base > 默认值）；未注册键与非法值跳过并记日志，不让服务起不来，但必须留痕。
func (m *SettingsManager) rebuildWith(rows map[string]storedSetting) (*config.Config, error) {
	return m.rebuildWithBase(m.base, rows)
}

// rebuildWithBase 用给定基线重算且不改 m.base：回滚要在写盘前算出回滚后的生效配置去探活。
func (m *SettingsManager) rebuildWithBase(base *config.Config, rows map[string]storedSetting) (*config.Config, error) {
	// 浅拷贝共享切片底层数组，但覆盖层整体替换字段（见 SetFieldValue），不会污染 base。
	cp := *base

	keys := make([]string, 0, len(rows))
	for k := range rows {
		keys = append(keys, k)
	}
	sort.Strings(keys)

	for _, key := range keys {
		def, ok := DefByKey(key)
		if !ok {
			if nonConfigSettingKeys[key] {
				continue
			}
			m.logger.Warn("设置项已不存在，已跳过（老实例残留）", "key", key)
			continue
		}
		if varName, pinned := m.EnvPinned(key); pinned {
			// env 优先级最高：表里的行不参与覆盖；记日志让运维知道该改哪个环境变量。
			m.logger.Info("设置项由环境变量固定，已忽略数据库中的值",
				"key", key, "env", varName)
			continue
		}
		f, ok := config.FieldByYAMLPath(&cp, def.YAMLPath)
		if !ok {
			m.logger.Error("设置项对应的配置路径不存在，已跳过",
				"key", key, "path", def.YAMLPath)
			continue
		}
		if err := SetFieldValue(f, def, rows[key].value); err != nil {
			// 密文项此刻已是明文，不进日志。
			if def.Secret {
				m.logger.Error("设置项无法应用，已跳过", "key", key, "err", err)
			} else {
				m.logger.Error("设置项无法应用，已跳过",
					"key", key, "value", rows[key].value, "err", err)
			}
			continue
		}
	}
	if err := m.applyEnvOverrides(&cp); err != nil {
		return nil, err
	}
	return &cp, nil
}

// applyEnvOverrides 把环境变量覆盖到配置，空串等于未设置，只处理注册过的设置项。
func (m *SettingsManager) applyEnvOverrides(cfg *config.Config) error {
	var errs []error
	for _, def := range AllSettingDefs() {
		if def.EnvVar == "" {
			continue
		}
		raw, ok := os.LookupEnv(def.EnvVar)
		if !ok || raw == "" {
			continue
		}
		f, ok := config.FieldByYAMLPath(cfg, def.YAMLPath)
		if !ok {
			errs = append(errs, fmt.Errorf("环境变量 %s 对应的配置路径 %v 不存在", def.EnvVar, def.YAMLPath))
			continue
		}
		if err := setFieldFromEnvString(f, def, raw); err != nil {
			errs = append(errs, fmt.Errorf("环境变量 %s=%s %w", def.EnvVar, raw, err))
		}
	}
	return errors.Join(errs...)
}

// effectiveValue 计算生效值与来源，判定顺序即优先级：env > 表 > 配置文件 > 内置默认值。
func (m *SettingsManager) effectiveValue(
	cfg *config.Config, def SettingDef, rows map[string]storedSetting,
) (any, string) {
	value := ReadSetting(cfg, def)
	if _, pinned := m.EnvPinned(def.Key); pinned {
		return value, "env"
	}
	if _, ok := rows[def.Key]; ok {
		return value, "db"
	}
	// 表里没有时来自 base；两者已合并，用与默认值是否相同来区分 default 与 yaml。
	if SameValue(def, def.Default, value) {
		return value, "default"
	}
	return value, "yaml"
}

// validateMerged 校验叠加改动后的整体配置自洽；规则只有 config.Validate 那一份。
func (m *SettingsManager) validateMerged(values map[string]any) error {
	cp := *m.Snapshot()
	for key, v := range values {
		def, ok := DefByKey(key)
		if !ok {
			return fmt.Errorf("%w: %s", faults.ErrUnknownSetting, key)
		}
		f, ok := config.FieldByYAMLPath(&cp, def.YAMLPath)
		if !ok {
			return fmt.Errorf("设置项 %s 的配置路径不存在", key)
		}
		if err := SetFieldValue(f, def, v); err != nil {
			return fmt.Errorf("设置项 %s %w", key, err)
		}
	}
	if err := config.Validate(&cp); err != nil {
		return fmt.Errorf("改完之后的配置不自洽: %w", err)
	}
	return nil
}

// ReadSetting 读一个设置项在配置里的当前值。
func ReadSetting(cfg *config.Config, def SettingDef) any {
	f, ok := config.FieldByYAMLPath(cfg, def.YAMLPath)
	if !ok {
		return nil
	}
	return ReadFieldValue(f)
}

func ReadFieldValue(f reflect.Value) any {
	switch f.Kind() {
	case reflect.Bool:
		return f.Bool()
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		return f.Int()
	case reflect.String:
		return f.String()
	}
	return f.Interface()
}
