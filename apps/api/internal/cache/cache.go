// Package cache 提供进程内与 Redis 两种缓存后端，运行期可通过 Holder 热切换。
package cache

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"math/rand"
	"net"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"github.com/redis/go-redis/v9"
)

// Redis TLS 最低 1.2（更低版本已弃用）。
var tlsConfig = tls.Config{MinVersion: tls.VersionTLS12}

// 缓存的统一接口。Get 未命中返回 (nil, false, nil)；SetNX 键已存在时不覆盖；ttl <= 0 表示不过期。
type Cache interface {
	// 进程内后端返回缓存里的切片本身而非副本，调用方不得修改。
	Get(ctx context.Context, key string) ([]byte, bool, error)
	// 进程内后端直接存传入的 []byte 不复制，写入后不得复用该缓冲区：
	// 缓存里可能放着口令加密私钥。
	Set(ctx context.Context, key string, value []byte, ttl time.Duration) error
	SetNX(ctx context.Context, key string, value []byte, ttl time.Duration) (bool, error)
	// 键不存在不算错误。
	Delete(ctx context.Context, key string) error
	// 原子读改写：fn 收到旧值与是否存在，返回新值、TTL 与错误；返回 nil 表示不改动。
	// fn 必须纯且不得修改 old（进程内后端传的是缓存里的切片本身），因为 Redis 侧
	// 用 WATCH 重试，fn 可能被调用多次。要写空值或删键请用 Set(nil)/Delete。
	Update(ctx context.Context, key string, fn func(old []byte, ok bool) (next []byte, ttl time.Duration, err error)) error
	// 进程内后端只停后台 janitor（读写仍可用），Redis 关闭连接。
	Close() error
	// 有些决策依赖后端类型，不能靠类型断言去猜。
	Driver() string
}

// 一条缓存记录；expires 为零值表示不过期。
type localEntry struct {
	val     []byte
	expires time.Time
	// seq 是写入序号：读写锁之间可能被写入新值，光比 expires 挡不住相同时间戳。
	seq uint64
}

// 包级变量只为让测试在毫秒级观察清理；生产值 1 分钟。
var janitorInterval = time.Minute

type Local struct {
	mu         sync.RWMutex
	items      map[string]localEntry
	maxEntries int
	seq        uint64
	stopCh     chan struct{}
	once       sync.Once
}

// maxEntries <= 0 时用默认 10000。
func NewLocal(maxEntries int) *Local {
	if maxEntries <= 0 {
		maxEntries = 10000
	}
	l := &Local{
		items:      make(map[string]localEntry),
		maxEntries: maxEntries,
		stopCh:     make(chan struct{}),
	}
	go l.janitor(janitorInterval)
	return l
}

// 间隔由调用方传入，避免运行期改包级变量与后台协程产生数据竞争。
func (l *Local) janitor(interval time.Duration) {
	t := time.NewTicker(interval)
	defer t.Stop()
	for {
		select {
		case <-t.C:
			l.evictExpired()
		case <-l.stopCh:
			return
		}
	}
}

func (l *Local) evictExpired() {
	now := time.Now()
	l.mu.Lock()
	defer l.mu.Unlock()
	for k, e := range l.items {
		if !e.expires.IsZero() && now.After(e.expires) {
			delete(l.items, k)
		}
	}
}

func (l *Local) Get(_ context.Context, key string) ([]byte, bool, error) {
	l.mu.RLock()
	e, ok := l.items[key]
	l.mu.RUnlock()
	if !ok {
		return nil, false, nil
	}
	if !e.expires.IsZero() && time.Now().After(e.expires) {
		l.mu.Lock()
		// 只有条目仍是原来那条过期记录时才删（读写锁之间可能已被写入新值）。
		l.deleteIfSameLocked(key, e)
		l.mu.Unlock()
		return nil, false, nil
	}
	return e.val, true, nil
}

// 调用方必须已持有 l.mu。
func (l *Local) deleteIfSameLocked(key string, e localEntry) bool {
	cur, ok := l.items[key]
	if !ok || cur.seq != e.seq {
		return false
	}
	delete(l.items, key)
	return true
}

func (l *Local) Set(_ context.Context, key string, value []byte, ttl time.Duration) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.setLocked(key, value, ttl)
	return nil
}

func (l *Local) SetNX(_ context.Context, key string, value []byte, ttl time.Duration) (bool, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if e, ok := l.items[key]; ok {
		if e.expires.IsZero() || time.Now().Before(e.expires) {
			return false, nil
		}
	}
	l.setLocked(key, value, ttl)
	return true, nil
}

// fn 必须在锁内调用：读和写之间若有其他写入插入，后写的一方会覆盖前一方刚读到的结果，
// 并发登录会互相丢掉对方刚加的会话密钥。
func (l *Local) Update(_ context.Context, key string, fn func(old []byte, ok bool) ([]byte, time.Duration, error)) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	var old []byte
	var ok bool
	if e, found := l.items[key]; found {
		if e.expires.IsZero() || time.Now().Before(e.expires) {
			old, ok = e.val, true
		}
	}
	next, ttl, err := fn(old, ok)
	if err != nil {
		return err
	}
	if next == nil {
		return nil
	}
	l.setLocked(key, next, ttl)
	return nil
}

// 调用方必须已持有 l.mu；只在新增键时淘汰：覆写不增加条目数，误伤登录失败计数会让撞库锁定失效。
func (l *Local) setLocked(key string, value []byte, ttl time.Duration) {
	if _, exists := l.items[key]; !exists && len(l.items) >= l.maxEntries {
		l.evictSomeLocked(1)
	}
	var exp time.Time
	if ttl > 0 {
		exp = time.Now().Add(ttl)
	}
	l.seq++
	l.items[key] = localEntry{val: value, expires: exp, seq: l.seq}
}

func (l *Local) Delete(_ context.Context, key string) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	delete(l.items, key)
	return nil
}

// 只停后台清理：热切换时旧后端仍在被在途请求使用，不能一关就废。
func (l *Local) Close() error {
	l.once.Do(func() { close(l.stopCh) })
	return nil
}

func (l *Local) Driver() string { return "local" }

// 淘汰 n 条（优先过期项，否则任意）；调用方必须已持有 l.mu。
func (l *Local) evictSomeLocked(n int) {
	now := time.Now()
	for k, e := range l.items {
		if n <= 0 {
			return
		}
		if !e.expires.IsZero() && now.After(e.expires) {
			delete(l.items, k)
			n--
		}
	}
	for k := range l.items {
		if n <= 0 {
			return
		}
		delete(l.items, k)
		n--
	}
}

type Redis struct {
	client *redis.Client
	prefix string
}

// Redis 连接参数；主机与端口分开收，避免拼 "host:port" 时把 IPv6 或非法端口判错。
type RedisOptions struct {
	Host     string
	Port     int
	Password string
	DB       int
	// Prefix 为空时用 "lc:"。
	Prefix      string
	TLS         bool
	DialTimeout time.Duration
	ReadTimeout time.Duration
	// 连接池参数：零值留给 go-redis 默认；ConnMaxIdleTime 传 -1 表示不因空闲回收连接。
	PoolSize        int
	MinIdleConns    int
	MaxActiveConns  int
	PoolTimeout     time.Duration
	ConnMaxLifetime time.Duration
	ConnMaxIdleTime time.Duration
}

// 建立客户端（不立即连接）；主机为空必须报错，否则 go-redis 会兜底连 localhost 掩盖配置缺失。
func NewRedis(o RedisOptions) (*Redis, error) {
	if o.Host == "" {
		return nil, fmt.Errorf("cache.redis.host 不能为空")
	}
	if o.Port < 1 || o.Port > 65535 {
		return nil, fmt.Errorf("cache.redis.port 必须是 1..65535 的整数（实际 %d）", o.Port)
	}
	opts := &redis.Options{
		Addr:            net.JoinHostPort(o.Host, strconv.Itoa(o.Port)),
		Password:        o.Password,
		DB:              o.DB,
		DialTimeout:     o.DialTimeout,
		ReadTimeout:     o.ReadTimeout,
		WriteTimeout:    o.ReadTimeout,
		PoolSize:        o.PoolSize,
		MinIdleConns:    o.MinIdleConns,
		MaxActiveConns:  o.MaxActiveConns,
		PoolTimeout:     o.PoolTimeout,
		ConnMaxLifetime: o.ConnMaxLifetime,
		ConnMaxIdleTime: o.ConnMaxIdleTime,
	}
	if o.TLS {
		opts.TLSConfig = &tlsConfig
	}
	if o.Prefix == "" {
		o.Prefix = "lc:"
	}
	return &Redis{client: redis.NewClient(opts), prefix: o.Prefix}, nil
}

func (r *Redis) key(k string) string { return r.prefix + k }

func (r *Redis) Driver() string { return "redis" }

func (r *Redis) Get(ctx context.Context, key string) ([]byte, bool, error) {
	b, err := r.client.Get(ctx, r.key(key)).Bytes()
	if errors.Is(err, redis.Nil) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	return b, true, nil
}

func (r *Redis) Set(ctx context.Context, key string, value []byte, ttl time.Duration) error {
	return r.client.Set(ctx, r.key(key), value, ttl).Err()
}

func (r *Redis) SetNX(ctx context.Context, key string, value []byte, ttl time.Duration) (bool, error) {
	ok, err := r.client.SetNX(ctx, r.key(key), value, ttl).Result()
	return ok, err
}

func (r *Redis) Delete(ctx context.Context, key string) error {
	return r.client.Del(ctx, r.key(key)).Err()
}

// WATCH 冲突后的重试上限；重试耗尽必须把错误抛给调用方，不能默默丢掉更新
// （丢一次就可能少一个会话密钥，账号会莫名掉线）。
const updateMaxAttempts = 64

// 冲突后的退避基数；不立刻重试，避免并发方继续互相碰撞。
const updateRetryBaseBackoff = time.Millisecond

// 退避上限。
const updateRetryMaxBackoff = 50 * time.Millisecond

// WATCH 乐观并发控制：EXEC 时键被改过则事务失败并重试，不会后写覆盖先写的丢更新。
func (r *Redis) Update(ctx context.Context, key string, fn func(old []byte, ok bool) ([]byte, time.Duration, error)) error {
	redisKey := r.key(key)
	for attempt := 0; attempt < updateMaxAttempts; attempt++ {
		err := r.client.Watch(ctx, func(tx *redis.Tx) error {
			next, ttl, err := r.updateOnce(ctx, tx, redisKey, fn)
			if err != nil {
				// fn 报了错（或读失败）就退出事务，让 Watch 原样把它带出去。
				return err
			}
			if next == nil {
				return nil
			}
			_, err = tx.TxPipelined(ctx, func(pipe redis.Pipeliner) error {
				pipe.Set(ctx, redisKey, next, ttl)
				return nil
			})
			return err
		}, redisKey)
		if !errors.Is(err, redis.TxFailedErr) {
			return err
		}
		// 退避后再重试：随机抖动让并发方错开重试的时机，避免继续正面碰撞。
		if waitErr := sleepWithJitter(ctx, updateRetryDelay(attempt)); waitErr != nil {
			return waitErr
		}
	}
	return fmt.Errorf("缓存键 %q 在 %d 次重试后仍被并发修改，放弃更新", key, updateMaxAttempts)
}

// 按重试次数算退避时长：指数增长并封顶。
func updateRetryDelay(attempt int) time.Duration {
	d := updateRetryBaseBackoff << attempt
	if d > updateRetryMaxBackoff || d <= 0 {
		return updateRetryMaxBackoff
	}
	return d
}

// 睡一段带随机抖动的时长，让并发方重试时刻散开。
func sleepWithJitter(ctx context.Context, d time.Duration) error {
	jitter := time.Duration(rand.Int63n(int64(d) + 1))
	timer := time.NewTimer(d + jitter)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

// 在事务连接上读当前值并调用 fn。返回 next == nil 表示调用方要求不改动。
func (r *Redis) updateOnce(ctx context.Context, tx *redis.Tx, redisKey string, fn func(old []byte, ok bool) ([]byte, time.Duration, error)) ([]byte, time.Duration, error) {
	old, err := tx.Get(ctx, redisKey).Bytes()
	ok := true
	if errors.Is(err, redis.Nil) {
		old, ok = nil, false
	} else if err != nil {
		return nil, 0, err
	}
	return fn(old, ok)
}

func (r *Redis) Close() error { return r.client.Close() }

// 用于 setup 时的连接检测。
func (r *Redis) Ping(ctx context.Context) error {
	return r.client.Ping(ctx).Err()
}

type Options struct {
	// 后端名：local | redis，空按 local。
	Driver     string
	MaxEntries int
	Redis      RedisOptions
}

func New(o Options) (Cache, error) {
	switch o.Driver {
	case "local", "":
		return NewLocal(o.MaxEntries), nil
	case "redis":
		r, err := NewRedis(o.Redis)
		if err != nil {
			return nil, err
		}
		return r, nil
	}
	return nil, fmt.Errorf("cache.driver 非法（%q）：支持 local|redis", o.Driver)
}

// 持有当前缓存后端；Swap 只换指针，旧后端须等在途请求用完再由调用方关闭。
type Holder struct {
	v atomic.Pointer[Cache]
}

func NewHolder(c Cache) *Holder {
	h := &Holder{}
	h.v.Store(&c)
	return h
}

func (h *Holder) Get() Cache {
	p := h.v.Load()
	if p == nil {
		return nil
	}
	return *p
}

// 换掉当前后端并返回旧后端；原子一步完成，避免并发下漏关一个后端。
func (h *Holder) Swap(c Cache) Cache {
	old := h.v.Swap(&c)
	if old == nil {
		return nil
	}
	return *old
}
