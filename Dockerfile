# syntax=docker/dockerfile:1.7

# ==============================================================================
# Stage 1: Build Frontend SPA (React + TypeScript + Tailwind CSS)
# ==============================================================================
FROM --platform=$BUILDPLATFORM node:22-alpine AS web-builder
WORKDIR /build/web

COPY web/package.json web/package-lock.json* ./
RUN if [ -f package-lock.json ]; then \
      npm ci --no-audit --no-fund --legacy-peer-deps; \
    else \
      npm install --no-audit --no-fund --legacy-peer-deps; \
    fi
COPY web/ ./
RUN npm run build

# ==============================================================================
# Stage 2: Compile Pure Static Go Binary with Embedded Frontend (go:embed)
# ==============================================================================
FROM --platform=$BUILDPLATFORM golang:1.24-alpine AS go-builder
ARG TARGETOS=linux
ARG TARGETARCH=amd64
ARG GIT_SHA=dev
ARG GOPROXY=https://proxy.golang.org,direct
ENV GOPROXY=${GOPROXY}

WORKDIR /build

RUN apk add --no-cache git ca-certificates

COPY go.mod go.sum* ./
RUN go mod download

COPY cmd/ ./cmd/
COPY internal/ ./internal/
COPY web/embed.go ./web/embed.go
COPY --from=web-builder /build/web/dist ./web/dist

RUN go mod tidy && \
    CGO_ENABLED=0 GOOS=${TARGETOS} GOARCH=${TARGETARCH} \
    go build -trimpath -ldflags="-s -w -X main.BuildCommit=${GIT_SHA}" \
    -o /out/sn ./cmd/sn

# ==============================================================================
# Stage 3: Minimal Non-Root Production Runtime
# ==============================================================================
FROM alpine:3.21 AS runtime

RUN apk add --no-cache ca-certificates tzdata && \
    addgroup -g 10001 -S sn && \
    adduser -u 10001 -S -G sn -h /app -s /sbin/nologin sn && \
    mkdir -p /app /data /data/backups /data/certs /certs && \
    chown -R 10001:10001 /app /data && \
    chmod 750 /data /data/backups /data/certs && \
    chmod 755 /certs

WORKDIR /app

COPY --from=go-builder /out/sn /app/sn

# /app/sn 启动时先读取宿主机挂载的 TLS 证书（兼容宝塔面板默认 root:root 0600 私钥）
# 并修正 /data 属主，随后在进程内通过 setgroups/setgid/setuid 降权到 SN_RUN_UID:SN_RUN_GID
# （默认 10001:10001）再启动数据库与 HTTP/HTTPS 监听。
ENV SN_DATA_DIR=/data \
    SN_CERTS_DIR=/certs \
    SN_HTTP_ADDR=:8080 \
    SN_HTTPS_ADDR=:8443 \
    SN_RUN_UID=10001 \
    SN_RUN_GID=10001 \
    SN_ENV=production

VOLUME ["/data"]
EXPOSE 8080 8443

HEALTHCHECK --interval=30s --timeout=5s --start-period=10s --retries=3 \
  CMD wget -qO- --no-check-certificate https://127.0.0.1:8443/healthz || wget -qO- http://127.0.0.1:8080/healthz || exit 1

# 静态二进制直接作为 PID 1。TLS 证书发现与自签生成已内聚到 Go 程序
# (internal/config/tls.go)，不再需要 shell entrypoint / openssl，也规避了
# Windows CRLF 脚本导致 "exec /app/entrypoint.sh: no such file or directory"。
ENTRYPOINT ["/app/sn"]
