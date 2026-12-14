# syntax=docker/dockerfile:1
# The binary carries the Web UI, so the image builds the frontend first and
# stages its output where //go:embed all:dist reads it.

FROM node:24-alpine AS ui

WORKDIR /src
RUN corepack enable

COPY ui/package.json ui/pnpm-lock.yaml ui/pnpm-workspace.yaml ui/tsconfig.json ./ui/
COPY ui/patches ./ui/patches
COPY ui/packages ./ui/packages
RUN cd ui && pnpm install --frozen-lockfile && pnpm -C packages/app build


FROM golang:1.25-alpine AS builder

ENV GOOS=linux CGO_ENABLED=0
WORKDIR /src
RUN apk add --no-cache git && git config --global --add safe.directory /src

ADD go.mod .
ADD go.sum .
RUN go mod download

COPY . .
COPY --from=ui /src/ui/packages/app/dist/ ./ui/dist/
RUN find ./ui/dist -name '*.map' -delete

ARG PINECODE_VERSION=""
ARG PINECODE_BUILD_TIME=""
RUN set -eu; \
    VER="${PINECODE_VERSION:-$(git describe --tags --long --match 'v*' --dirty 2>/dev/null || true)}"; \
    BT="${PINECODE_BUILD_TIME:-$(git show -s --format=%cI HEAD 2>/dev/null || date -u +%Y-%m-%dT%H:%M:%SZ)}"; \
    go build -trimpath -ldflags="-s -w -X auth/internal/host/version.buildVersion=${VER} -X auth/internal/host/version.buildTime=${BT}" -o /build/binary . && \
    chmod +x /build/binary


FROM alpine:3.21

LABEL name=pinecode

RUN apk update --no-cache && apk add --no-cache ca-certificates tzdata && \
    addgroup -S pinecode && adduser -S -G pinecode pinecode && \
    mkdir -p /app /work /work/data && chown -R pinecode:pinecode /app /work
ENV TZ=Asia/Shanghai
ENV PINECODE_NO_AUTH=false

# 环境变量在运行时通过 docker -e 传入
# DSN (或 DATABASE_URL), PINECODE_NO_AUTH

EXPOSE 4007

COPY --from=builder --chown=pinecode:pinecode /build/binary /app/pinecode
WORKDIR /work
USER pinecode
CMD ["/app/pinecode"]
