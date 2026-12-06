# The binary carries the Web UI, so the image builds the frontend first and
# stages its output where //go:embed all:dist reads it.

FROM node:24-alpine AS ui

WORKDIR /src
RUN corepack enable

COPY ui/package.json ui/pnpm-lock.yaml ui/pnpm-workspace.yaml ./ui/
COPY ui/packages ./ui/packages
RUN cd ui && pnpm install --frozen-lockfile && pnpm -C packages/app build


FROM golang:1.25-alpine AS builder

ENV GOOS=linux
WORKDIR /src

RUN apk update --no-cache && apk add --no-cache upx

ADD go.mod .
ADD go.sum .
RUN go mod download

COPY . .
COPY --from=ui /src/ui/packages/app/dist/ ./ui/dist/

RUN go build -trimpath -ldflags="-s -w" -o /build/binary .
RUN upx -1 /build/binary && chmod +x /build/binary


FROM alpine:3.21

LABEL name=auth

RUN apk update --no-cache && apk add --no-cache ca-certificates tzdata
ENV TZ=Asia/Shanghai

# 环境变量在运行时通过 docker -e 或 Nomad/Vault 传入
# DB_HOST, DB_NAME, DB_USER, DB_PASSWORD, DB_PORT, LOG_FILE

EXPOSE 4007

COPY --from=builder /build/binary /app/auth
WORKDIR /work
CMD ["/app/auth"]
