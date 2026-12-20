// Package credentials 是备份凭据的分段配置、探测与数据迁移：改的是备份配置文件，不动生效配置；整组提交并先实测连通性。

package credentials

import ()

// 五类整组配置，不设单字段目标：凭据可只填、其余留空沿用现值，整组提交探测。
const (
	CredentialKindDatabase = "database"

	CredentialKindCache = "cache"

	CredentialKindStorage = "storage"

	CredentialKindLDAP = "ldap"

	CredentialKindMail = "mail"
)

type CredentialTarget struct {
	Kind string `json:"kind"`

	// Field 是配置文件里的 YAML 段路径。
	Field string `json:"field"`

	// BindLabel 是信封绑定标识（信封 username）；算错表现为信封解不开。
	BindLabel string `json:"bind_label"`
}

// credentialBindLabelPrefix 与 setup 的绑定标识分开：标识不同派生密钥不同，信封不能跨用途复用。
const credentialBindLabelPrefix = "credential:"

func CredentialBindLabel(field string) string {
	return credentialBindLabelPrefix + field
}

// CredentialTargets 返回全部可改写目标；前端从接口取这份清单，避免两处漂移。
func CredentialTargets() []CredentialTarget {
	return []CredentialTarget{
		DatabaseTarget(),
		CacheTarget(),
		StorageTarget(),
		LDAPTarget(),
		MailTarget(),
	}
}

func DatabaseTarget() CredentialTarget {
	return CredentialTarget{
		Kind:      CredentialKindDatabase,
		Field:     "database",
		BindLabel: CredentialBindLabel("database"),
	}
}

func CacheTarget() CredentialTarget {
	return CredentialTarget{
		Kind:      CredentialKindCache,
		Field:     "cache",
		BindLabel: CredentialBindLabel("cache"),
	}
}

func StorageTarget() CredentialTarget {
	return CredentialTarget{
		Kind:      CredentialKindStorage,
		Field:     "storage",
		BindLabel: CredentialBindLabel("storage"),
	}
}

func LDAPTarget() CredentialTarget {
	return CredentialTarget{
		Kind:      CredentialKindLDAP,
		Field:     "ldap",
		BindLabel: CredentialBindLabel("ldap"),
	}
}

func MailTarget() CredentialTarget {
	return CredentialTarget{
		Kind:      CredentialKindMail,
		Field:     "mail",
		BindLabel: CredentialBindLabel("mail"),
	}
}
