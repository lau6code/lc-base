package domain

type User struct {
	ID           int64  `json:"id"`
	Username     string `json:"username"`
	DisplayName  string `json:"display_name"`
	Email        string `json:"email"`
	PasswordHash string `json:"-"`
	// source=local 的账号绝不回退到 LDAP。
	Source    string `json:"source"`
	Disabled  bool   `json:"disabled"`
	CreatedAt int64  `json:"created_at"`
	UpdatedAt int64  `json:"updated_at"`
	// 取头像走 GET /api/v1/users/{id}/avatar：/files/{id}/content 带 attachment，浏览器不渲染。
	AvatarFileID *int64 `json:"avatar_file_id"`
	// CreatedBy / UpdatedBy 是操作者 user_id；NULL = 无操作者（向导、种子、启动期迁移）。
	// 名字由仓储层 JOIN users 带出，操作者被删后为空串。
	CreatedBy     *int64 `json:"created_by"`
	CreatedByName string `json:"created_by_name"`
	UpdatedBy     *int64 `json:"updated_by"`
	UpdatedByName string `json:"updated_by_name"`
	// Roles 由 UserRoleKeys 单独取，避免 N+1。
	Roles []string `json:"roles"`
	// "" = 跟随全局模式；"mfa"/"email" 强制该通道；"disabled" 强制关闭。
	TwoFAPolicy string `json:"twofa_policy"`
	// 密钥绝不出现在任何 API 响应里。
	MFASecret  string `json:"-"`
	MFABoundAt *int64 `json:"mfa_bound_at,omitempty"`
}

type Role struct {
	ID            int64  `json:"id"`
	Key           string `json:"key"`
	Name          string `json:"name"`
	Description   string `json:"description"`
	Builtin       bool   `json:"builtin"`
	CreatedAt     int64  `json:"created_at"`
	UpdatedAt     int64  `json:"updated_at"`
	CreatedBy     *int64 `json:"created_by"`
	CreatedByName string `json:"created_by_name"`
	UpdatedBy     *int64 `json:"updated_by"`
	UpdatedByName string `json:"updated_by_name"`
	UserCount     int    `json:"user_count"`
}

const (
	TokenScopeReadOnly  = "readonly"
	TokenScopeReadWrite = "readwrite"
)

type UserToken struct {
	ID            int64  `json:"id"`
	UserID        int64  `json:"-"`
	Name          string `json:"name"`
	TokenHash     string `json:"-"`
	TokenPrefix   string `json:"token_prefix"`
	Scope         string `json:"scope"`
	CreatedAt     int64  `json:"created_at"`
	ExpiresAt     *int64 `json:"expires_at"`
	LastUsedAt    *int64 `json:"last_used_at"`
	UpdatedAt     int64  `json:"updated_at"`
	CreatedBy     *int64 `json:"created_by"`
	CreatedByName string `json:"created_by_name"`
	UpdatedBy     *int64 `json:"updated_by"`
	UpdatedByName string `json:"updated_by_name"`
}

type File struct {
	ID             int64  `json:"id"`
	StorageKey     string `json:"-"`
	Backend        string `json:"backend"`
	Filename       string `json:"filename"`
	ContentType    string `json:"content_type"`
	SizeBytes      int64  `json:"size_bytes"`
	ChecksumSHA256 string `json:"checksum_sha256"`
	CreatedAt      int64  `json:"created_at"`
	UpdatedAt      int64  `json:"updated_at"`
	CreatedBy      *int64 `json:"created_by"`
	CreatedByName  string `json:"created_by_name"`
	UpdatedBy      *int64 `json:"updated_by"`
	UpdatedByName  string `json:"updated_by_name"`
}

// Setting.Value 已反序列化成 Go 值，数字是 json.Number（避免大整数丢精度）。
type Setting struct {
	Key           string `json:"key"`
	Value         any    `json:"value"`
	CreatedAt     int64  `json:"created_at"`
	UpdatedAt     int64  `json:"updated_at"`
	CreatedBy     *int64 `json:"created_by"`
	CreatedByName string `json:"created_by_name"`
	UpdatedBy     *int64 `json:"updated_by"`
	UpdatedByName string `json:"updated_by_name"`
}

// 存储迁移运行状态：running | done | failed。
type StorageMigrationRun struct {
	ID            int64  `json:"id"`
	FromDriver    string `json:"from_driver"`
	ToDriver      string `json:"to_driver"`
	Status        string `json:"status"`
	TotalFiles    int    `json:"total_files"`
	MigratedFiles int    `json:"migrated_files"`
	FailedFiles   int    `json:"failed_files"`
	Error         string `json:"error"`
	CreatedAt     int64  `json:"created_at"`
	UpdatedAt     int64  `json:"updated_at"`
	FinishedAt    *int64 `json:"finished_at"`
	CreatedBy     *int64 `json:"created_by"`
	CreatedByName string `json:"created_by_name"`
	UpdatedBy     *int64 `json:"updated_by"`
	UpdatedByName string `json:"updated_by_name"`
}

// 已复制到目标后端、等待切换 storage_key 的暂存行。
type MigrationStaging struct {
	FileID         int64  `json:"file_id"`
	RunID          int64  `json:"run_id"`
	NewStorageKey  string `json:"new_storage_key"`
	ChecksumSHA256 string `json:"checksum_sha256"`
	MigratedAt     int64  `json:"migrated_at"`
	CreatedAt      int64  `json:"created_at"`
	UpdatedAt      int64  `json:"updated_at"`
	CreatedBy      *int64 `json:"created_by"`
	CreatedByName  string `json:"created_by_name"`
	UpdatedBy      *int64 `json:"updated_by"`
	UpdatedByName  string `json:"updated_by_name"`
}

// 用户操作审计事件，只追加不修改。
type OperationAudit struct {
	ID               int64  `json:"id"`
	ActorUsername    string `json:"actor_username"`
	ActorDisplayName string `json:"actor_display_name"`
	Method           string `json:"method"`
	Path             string `json:"path"`
	StatusCode       int    `json:"status_code"`
	ClientIP         string `json:"client_ip"`
	RequestID        string `json:"request_id"`
	CreatedAt        int64  `json:"created_at"`
	CreatedBy        *int64 `json:"created_by"`
}
