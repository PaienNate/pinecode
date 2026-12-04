job "auth" {
  datacenters = ["dc1"]
  type        = "service"

  group "auth" {
    count = 1

    network {
      port "http" {
        static = 4007
      }
    }

    service {
      name = "auth"
      port = "http"

      check {
        type     = "tcp"
        port     = "http"
        interval = "10s"
        timeout  = "2s"
      }
    }

    task "auth" {
      driver = "docker"

      config {
        image = "your-registry/auth:latest"
        ports = ["http"]
      }

      # 方式1: 直接配置环境变量
      env {
        DB_HOST = "localhost"
        DB_NAME = "auth"
        DB_USER = "root"
        DB_PORT = "3306"
      }

      # 方式2: 从Vault获取敏感数据（推荐）
      # template {
      #   data = <<EOH
      # {{ with secret "secret/data/auth" }}
      # DB_PASSWORD={{ .Data.data.db_password }}
      # {{ end }}
      # EOH
      #   destination = "secrets/env.env"
      #   env         = true
      # }

      # 方式3: 从文件加载
      # template {
      #   source      = "local/config.env.tpl"
      #   destination = "secrets/config.env"
      #   env         = true
      # }

      resources {
        cpu    = 256
        memory = 128
      }
    }
  }
}
