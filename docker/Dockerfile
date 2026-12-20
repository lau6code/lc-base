# ── 前端构建阶段 ────────────────────────────────────────────
FROM cr.lau6code.com/library/node:22-alpine AS web

WORKDIR /build/web
# 注意：**三个文件都要拷**：`package.json` / `pnpm-lock.yaml` / **`pnpm-workspace.yaml`**。
# 少了第三个，`pnpm install --frozen-lockfile` **退出码 1** ——
# pnpm 默认拦截依赖的构建脚本（esbuild / vue-demi），
# 不显式放行（`allowBuilds`）就装不上 ⇒ **Docker 构建第一步就挂**。
COPY apps/web/package.json apps/web/pnpm-lock.yaml apps/web/pnpm-workspace.yaml ./
# pnpm 版本钉死：锁文件与 `allowBuilds` 的行为随大版本变，
# 构建镜像不能靠 node 镜像里 corepack 的默认版本。
RUN corepack enable && corepack prepare pnpm@11 --activate && pnpm install --frozen-lockfile

COPY apps/web/ ./
RUN pnpm run build

# ── Go 构建阶段 ────────────────────────────────────────────
FROM cr.lau6code.com/library/golang:1.26-alpine AS api

WORKDIR /build/api
# Go 模块代理可覆盖：`docker compose build --build-arg GOPROXY=https://goproxy.cn,direct`。
# 默认值保持官方代理——换代理是部署环境的选择，不写死在镜像里。
ARG GOPROXY=https://proxy.golang.org,direct
ARG VERSION
ARG DOCS_URL
ENV GOPROXY=${GOPROXY}

COPY apps/api/go.mod apps/api/go.sum ./
RUN go mod download

COPY apps/api/ ./
# 先清空嵌入目录，避免构建上下文里残留的本地前端产物与本次产物混进同一个镜像。
RUN rm -rf ./internal/web/dist
# 前端产物拷进 embed 目录——顺序不能反：
# go:embed 在**编译期**固化内容，反了就嵌进旧产物。
COPY --from=web /build/web/dist/ ./internal/web/dist/

RUN test -n "${VERSION}" || { echo "VERSION build argument is required" >&2; exit 1; }; \
    BUILD_TIME="$(date '+%Y-%m-%d %H:%M:%S')" && \
    CGO_ENABLED=0 go build -trimpath \
    -ldflags="-s -w -X 'main.version=${VERSION}' -X 'main.buildTime=${BUILD_TIME}'" \
    -o /build/lc-base ./cmd

# ── 运行阶段 ────────────────────────────────────────────────
FROM cr.lau6code.com/library/ubuntu:26.04

ARG DOCS_URL

RUN apt-get update && \
    apt-get install -y --no-install-recommends ca-certificates tzdata curl && \
    rm -rf /var/lib/apt/lists/*

COPY --from=api /build/lc-base /usr/local/bin/lc-base

RUN mkdir -p /data/config /data/db /data/files /data/logs

WORKDIR /data

ENV LC_DATA_DIR=/data \
    LC_LISTEN_ADDR=0.0.0.0:8082 \
    LC_DOCS_URL=${DOCS_URL}

EXPOSE 8082
VOLUME ["/data"]

HEALTHCHECK --interval=30s --timeout=5s --start-period=10s --retries=3 \
  CMD curl -fsS http://127.0.0.1:8082/healthz || exit 1

ENTRYPOINT ["/usr/local/bin/lc-base"]
# 注意：**不写 CMD**：无参数即启动服务。写成 CMD ["serve"] 也对，但多一层没必要的转手。
