# syntax=docker/dockerfile:1
# 单镜像：前端 dist 由 Vite 构建后嵌进 Go 二进制（frontend/embed.go 的 go:embed），
# 运行期只需一个 majortom 二进制，不需要 nginx 或外部静态目录。
#
# 基础镜像可用 build-arg 覆盖，便于内网/离线环境从私有 registry 拉取：
#   docker build --build-arg NODE_IMAGE=192.168.1.2:5000/mirror/node:24-alpine ...
ARG NODE_IMAGE=node:24-alpine
ARG GOLANG_IMAGE=golang:1.27-alpine
# 运行阶段：Ubuntu 24.04（默认；内网/离线环境可用 --build-arg 换成私有 registry 的镜像）
ARG UBUNTU_IMAGE=ubuntu:24.04

FROM ${NODE_IMAGE} AS frontend

# 小内存机器（如 1.6G VPS）构建时用 --build-arg NODE_MAX_OLD_SPACE=1280 限制 Node 堆，
# 否则 Vite/rollup 会把内存和 swap 打满，导致整机失联。
ARG NODE_MAX_OLD_SPACE=4096
ENV NODE_OPTIONS=--max-old-space-size=${NODE_MAX_OLD_SPACE}

WORKDIR /src/frontend
COPY frontend/package.json frontend/package-lock.json* ./
RUN npm ci --no-audit --no-fund || npm install --no-audit --no-fund

COPY frontend/ ./
# 产物落在 frontend/dist，下一步随 Go 源码一起进 backend 阶段做 go:embed。
RUN npm run build

FROM ${GOLANG_IMAGE} AS backend

WORKDIR /src
COPY go.mod go.sum ./
# 国内网络直连 proxy.golang.org 不稳定，走 goproxy.cn。
# go.sum 已锁定，关掉 sumdb 校验避免构建卡住。
ENV GOPROXY=https://goproxy.cn,direct \
    GOSUMDB=off \
    GOTOOLCHAIN=local
# 新打 tag 的模块 goproxy.cn 可能一段时间内 404，回退 direct（GitHub HTTPS）；
# golang:alpine 不带 git，缺了会直接构建失败。
# 构建机如果直连 cdn.alpinelinux.org 不通（国内常见），先换到阿里云镜像源。
RUN sed -i 's#dl-cdn.alpinelinux.org#mirrors.aliyun.com#g; s#cdn.alpinelinux.org#mirrors.aliyun.com#g' /etc/apk/repositories \
    && apk add --no-cache git
RUN go mod download

COPY . ./
# 前端产物必须先进来，否则 go:embed dist 会因目录为空而编译失败。
COPY --from=frontend /src/frontend/dist ./frontend/dist
RUN CGO_ENABLED=0 GOOS=linux go build -trimpath -ldflags="-s -w" -o /out/majortom ./cmd/server

FROM ${UBUNTU_IMAGE}

# 国内网络访问 archive.ubuntu.com 极慢，构建期切到阿里云镜像（先换源再安装）。
RUN sed -i 's#archive.ubuntu.com#mirrors.aliyun.com#g; s#security.ubuntu.com#mirrors.aliyun.com#g' \
        /etc/apt/sources.list.d/ubuntu.sources \
    && apt-get update \
    && DEBIAN_FRONTEND=noninteractive apt-get install -y --no-install-recommends \
        ca-certificates tzdata git curl ripgrep jq file unzip poppler-utils \
    && ln -sf /usr/share/zoneinfo/Asia/Shanghai /etc/localtime \
    && rm -rf /var/lib/apt/lists/* \
    && for c in git curl rg jq file unzip pdftotext; do \
         command -v "$c" >/dev/null || { echo "missing CLI: $c" >&2; exit 1; }; \
       done

COPY --from=backend /out/majortom /usr/local/bin/majortom

# MAJORTOM_HOME 决定 ~/.majortom 的位置：config.toml、AGENTS.md、skills/、sessions/、
# traces/ 等全部落在 /data 下，挂卷即可持久化（会话、笔记、审计日志都在这里）。
ENV MAJORTOM_HOME=/data \
    MAJORTOM_LISTEN=:8787 \
    TZ=Asia/Shanghai

VOLUME ["/data"]
# 8787 HTTP + WebSocket（Web 控制台挂在 /）。
EXPOSE 8787

# serve 子命令启动 HTTP/WS 服务；首次启动自动创建 /data 目录骨架。
ENTRYPOINT ["majortom"]
CMD ["serve", "--listen", ":8787"]
