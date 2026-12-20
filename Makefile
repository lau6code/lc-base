.PHONY: help build build-api build-web embed-web test-live vet fmt run setup smoke clean check-i18n check-crypto check-settings-keys

API_DIR    := apps/api
WEB_DIR    := apps/web
WEB_DIST   := $(WEB_DIR)/dist
EMBED_DIST := $(API_DIR)/internal/web/dist
BIN        := bin/lc-base
VERSION    ?=

help: ## 显示可用命令
	@grep -E '^[a-zA-Z_-]+:.*?## .*$$' $(MAKEFILE_LIST) | \
		awk 'BEGIN {FS = ":.*?## "}; {printf "  \033[36m%-18s\033[0m %s\n", $$1, $$2}'

# 顺序必须是前端 → 拷贝 → 编译 Go：go:embed 在编译期固化内容。
build: check-version build-web embed-web build-api ## 构建前端 → 嵌入 → 编译后端

check-version:
	@test -n "$(VERSION)" || { echo "VERSION is required; run make build VERSION=v1.0.0" >&2; exit 1; }

.PHONY: check-version

build-api: check-version ## 编译后端二进制到 bin/
	cd $(API_DIR) && BUILD_TIME="$$(date '+%Y-%m-%d %H:%M:%S')" && \
		CGO_ENABLED=0 go build -trimpath \
		-ldflags="-s -w -X 'main.version=$(VERSION)' -X 'main.buildTime=$$BUILD_TIME'" \
		-o ../../$(BIN) ./cmd

build-web: ## 构建前端到 apps/web/dist
	cd $(WEB_DIR) && pnpm install --frozen-lockfile && pnpm run build

# 占位文件不能删，否则干净 checkout 时 go:embed 目录为空编译不过。
embed-web: ## 把前端产物拷进 Go 的嵌入目录
	find $(EMBED_DIST) -mindepth 1 -maxdepth 1 ! -name placeholder ! -name .gitkeep -exec rm -rf {} +
	cp -R $(WEB_DIST)/. $(EMBED_DIST)/

# 方言差异只有连真库才验得出来；没配 LAU6_LIVE_* 时相关子测试跳过。
test-live: ## 跑实库验证（需配 LAU6_LIVE_POSTGRES_* / LAU6_LIVE_MYSQL_*）
	cd $(API_DIR) && go test ./internal/storage/ ./internal/store/ -run Live -v -count=1

vet: ## 静态检查
	cd $(API_DIR) && go vet ./...

fmt: ## 格式化 Go 代码
	cd $(API_DIR) && gofmt -w .

run: ## 本地跑后端（启动 HTTP 服务）
	cd $(API_DIR) && LC_DATA_DIR="$${LC_DATA_DIR:-$(CURDIR)/.dev-scratch/data}" go run ./cmd

check-i18n: ## 校验三种语言包的一致性
	node scripts/check-i18n.mjs

check-crypto: ## 校验前后端口令传输协议一致
	node scripts/check-password-crypto.mjs

check-settings-keys: ## 校验设置项清单三处一致
	node scripts/check-settings-keys.mjs

smoke: ## 端到端冒烟测试
	./scripts/smoke.sh

clean: ## 清理构建产物
	rm -rf bin $(WEB_DIST)
	find $(EMBED_DIST) -mindepth 1 -maxdepth 1 ! -name placeholder ! -name .gitkeep -exec rm -rf {} +
