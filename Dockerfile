FROM golang:1.24-alpine AS builder

ENV GOOS=linux
# ENV GOPROXY=https://goproxy.cn,direct

WORKDIR /build/zero

RUN apk update --no-cache && apk add --no-cache upx

ADD go.mod .
ADD go.sum .
RUN go mod download

COPY . .

RUN go build -ldflags="-s -w" -o /build/binary .
RUN upx -1 /build/binary && chmod +x /build/binary


FROM alpine:3.21

LABEL name=auth

# 替换Alpine镜像，方便安装构建包。
# RUN sed -i 's/dl-cdn.alpinelinux.org/mirrors.aliyun.com/g' /etc/apk/repositories

RUN apk update --no-cache && apk add --no-cache ca-certificates tzdata
ENV TZ=Asia/Shanghai

# 环境变量在运行时通过 docker -e 或 Nomad/Vault 传入
# DB_HOST, DB_NAME, DB_USER, DB_PASSWORD, DB_PORT, LOG_FILE

EXPOSE 4007

COPY --from=0 /build/binary /app/auth
WORKDIR /work
CMD ["/app/auth"]
