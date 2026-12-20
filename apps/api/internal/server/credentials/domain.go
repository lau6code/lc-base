// Package credentials 是备份凭据的分段配置与数据迁移的 HTTP 端点。
package credentials

import (
	"github.com/go-chi/chi/v5"
	"github.com/lau6code/lc-base/apps/api/internal/server/webapp"
)

type Handlers struct {
	*webapp.App
}

func New(app *webapp.App) *Handlers {
	return &Handlers{App: app}
}

func (h *Handlers) Register(r chi.Router, g webapp.Guards) {
	// 备份配置调整：只写备份配置，不碰生效配置。
	r.With(g.RoleAdmin, g.ReadOnlyToken, g.SetupDone).Get("/admin/credentials/targets", h.handleListCredentialTargets)
	// 五段服务配置：整组提交，写之前后端先实测连通性。
	r.With(g.RoleAdmin, g.ReadWriteToken, g.SetupDone).Post("/admin/credentials/database-into-backup", h.handleWriteDatabaseSectionIntoBackup)
	r.With(g.RoleAdmin, g.ReadWriteToken, g.SetupDone).Post("/admin/credentials/cache-into-backup", h.handleWriteCacheSectionIntoBackup)
	r.With(g.RoleAdmin, g.ReadWriteToken, g.SetupDone).Post("/admin/credentials/storage-into-backup", h.handleWriteStorageSectionIntoBackup)
	r.With(g.RoleAdmin, g.ReadWriteToken, g.SetupDone).Post("/admin/credentials/mail-into-backup", h.handleWriteMailSectionIntoBackup)
	// 测试连接：按「备份现值 + 新填参数」实测，不写回备份。
	r.With(g.RoleAdmin, g.ReadWriteToken, g.SetupDone).Post("/admin/credentials/test/database", h.handleTestDatabaseSection)
	r.With(g.RoleAdmin, g.ReadWriteToken, g.SetupDone).Post("/admin/credentials/test/cache", h.handleTestCacheSection)
	r.With(g.RoleAdmin, g.ReadWriteToken, g.SetupDone).Post("/admin/credentials/test/storage", h.handleTestStorageSection)
	r.With(g.RoleAdmin, g.ReadWriteToken, g.SetupDone).Post("/admin/credentials/test/mail", h.handleTestMailSection)
	// LDAP 认证配置：整组参数写备份；测试连接用测试账号跑一次真实认证。
	r.With(g.RoleAdmin, g.ReadWriteToken, g.SetupDone).Post("/admin/credentials/ldap-into-backup", h.handleWriteLDAPSectionIntoBackup)
	r.With(g.RoleAdmin, g.ReadWriteToken, g.SetupDone).Post("/admin/credentials/test/ldap", h.handleTestLDAPSection)
	// 备份配置里五段的当前值，供表单预填。
	r.With(g.RoleAdmin, g.ReadOnlyToken, g.SetupDone).Get("/admin/credentials/sections", h.handleCredentialSections)
	// 迁移数据：把真实数据搬到备份配置指向的新目标（生效实例不动）。
	r.With(g.RoleAdmin, g.ReadWriteToken, g.SetupDone).Post("/admin/credentials/migrate-data/database", h.handleMigrateDatabaseData)
	r.With(g.RoleAdmin, g.ReadWriteToken, g.SetupDone).Post("/admin/credentials/migrate-data/storage", h.handleMigrateStorageData)
}
