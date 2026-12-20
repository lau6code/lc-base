package store

import (
	"database/sql"
	"fmt"
	"net"
	"net/url"
	"strings"

	"github.com/go-sql-driver/mysql"
)

// mysql / postgres 的结构化连接参数：不拼 DSN，避免特殊字符被拆错。
type ConnParams struct {
	Host string
	// Port 留空用驱动默认端口。
	Port string
	// Username / Password 留空表示不带凭据。
	Username string
	Password string
	Name     string
	// Schema 仅 postgres：search_path。
	Schema string
	// SSLMode 仅 postgres：sslmode，留空用驱动默认（pgconn 的 prefer）。
	SSLMode string
}

type Target struct {
	Driver      string
	Params      ConnParams
	SQLitePath  string
	TablePrefix string
}

// 去掉首尾空白：比较与建连都用它，避免空格差异被误判成换库而重建连接池。
func (t Target) normalized() Target {
	n := t
	n.Driver = strings.TrimSpace(t.Driver)
	n.SQLitePath = strings.TrimSpace(t.SQLitePath)
	n.Params.Host = strings.TrimSpace(t.Params.Host)
	n.Params.Port = strings.TrimSpace(t.Params.Port)
	n.Params.Username = strings.TrimSpace(t.Params.Username)
	n.Params.Name = strings.TrimSpace(t.Params.Name)
	n.Params.Schema = strings.TrimSpace(t.Params.Schema)
	n.Params.SSLMode = strings.TrimSpace(t.Params.SSLMode)
	n.TablePrefix = strings.TrimSpace(t.TablePrefix)
	return n
}

func (t Target) Same(o Target) bool { return t.normalized() == o.normalized() }

// 校验参数自洽；报错须点名具体配置项，否则用户分不清填错还是库没开。
func (t Target) Validate() error {
	n := t.normalized()
	if err := ValidateTablePrefix(n.TablePrefix); err != nil {
		return err
	}
	dialect, err := DialectFor(n.Driver)
	if err != nil {
		return err
	}
	if dialect == DialectSQLite {
		if n.SQLitePath == "" {
			return fmt.Errorf("sqlite 需要库文件路径（database.sqlite_path）")
		}
		return nil
	}
	if n.Params.Host == "" {
		return fmt.Errorf("%s 需要主机地址（database.host）", n.Driver)
	}
	if n.Params.Name == "" {
		return fmt.Errorf("%s 需要库名（database.name）", n.Driver)
	}
	if n.Params.Password != "" && n.Params.Username == "" {
		// 不挡住的话驱动会用空用户名连接，口令被静默丢掉。
		return fmt.Errorf("数据库口令必须配用户名（database.username）")
	}
	return nil
}

// 按方言打开连接池（不迁移）。mysql 用 NewConnector 不拼 DSN，避免特殊字符被拆错；
// postgres 用 URL（pgx 只收连接串，url.UserPassword 编码可逆）。
func (t Target) openSQL(dialect Dialect) (*sql.DB, dsnPlan, error) {
	n := t.normalized()
	if err := n.Validate(); err != nil {
		return nil, dsnPlan{}, err
	}
	switch dialect {
	case DialectSQLite:
		plan, err := planSQLiteDSN(n.SQLitePath)
		if err != nil {
			return nil, dsnPlan{}, err
		}
		db, err := sql.Open(sqlDriverName(n.Driver), plan.dsn)
		if err != nil {
			return nil, dsnPlan{}, fmt.Errorf("打开数据库: %w", err)
		}
		return db, plan, nil
	case DialectMySQL:
		cfg := mysql.NewConfig()
		cfg.User = n.Params.Username
		cfg.Passwd = n.Params.Password
		cfg.Net = "tcp"
		cfg.Addr = hostPort(n.Params.Host, n.Params.Port)
		cfg.DBName = n.Params.Name
		// 时间戳是 BIGINT（unix 秒），不能开 parseTime；charset 不能放进 Params（会被拼成无效的 SET charset），必须走 Charset 选项。
		if err := cfg.Apply(mysql.Charset("utf8mb4", "")); err != nil {
			return nil, dsnPlan{}, fmt.Errorf("设置数据库字符集: %w", err)
		}
		connector, err := mysql.NewConnector(cfg)
		if err != nil {
			return nil, dsnPlan{}, fmt.Errorf("打开数据库: %w", err)
		}
		return sql.OpenDB(connector), dsnPlan{}, nil
	case DialectPostgres:
		dsn, err := n.postgresURL()
		if err != nil {
			return nil, dsnPlan{}, err
		}
		db, err := sql.Open(sqlDriverName(n.Driver), dsn)
		if err != nil {
			return nil, dsnPlan{}, fmt.Errorf("打开数据库: %w", err)
		}
		return db, dsnPlan{}, nil
	}
	return nil, dsnPlan{}, fmt.Errorf("不支持的数据库驱动: %q", n.Driver)
}

// 打开裸连接池（不跑迁移），供实库验证共用同一条建连路径。
func (t Target) OpenSQL() (*sql.DB, error) {
	dialect, err := DialectFor(t.normalized().Driver)
	if err != nil {
		return nil, err
	}
	db, _, err := t.openSQL(dialect)
	return db, err
}

func (t Target) postgresURL() (string, error) {
	n := t.normalized()
	u := &url.URL{
		Scheme: "postgres",
		Host:   hostPort(n.Params.Host, n.Params.Port),
		Path:   "/" + n.Params.Name,
	}
	if n.Params.Username != "" {
		if n.Params.Password != "" {
			u.User = url.UserPassword(n.Params.Username, n.Params.Password)
		} else {
			u.User = url.User(n.Params.Username)
		}
	}
	q := url.Values{}
	if n.Params.SSLMode != "" {
		q.Set("sslmode", n.Params.SSLMode)
	}
	if n.Params.Schema != "" {
		q.Set("search_path", n.Params.Schema)
	}
	u.RawQuery = q.Encode()
	return u.String(), nil
}

func hostPort(host, port string) string {
	if port == "" {
		return host
	}
	return net.JoinHostPort(host, port)
}
