# Simple Auth

用户认证服务，以独立服务方式提供用户登录、注册、修改密码等功能。

- deploy 目录有docker-compose可以一键启动
- 支持第三方登录（GitHub/Google）：`docs/oauth.md`
- 支持对外提供 OAuth Server（别人用我们的账号登录）：`docs/oauth_server.md`（授权端点 `/oauth/authorize`）
- 登录页支持 `redirect` 参数，登录后跳转到指定路径，例如：`/index.html?redirect=/dashboard`

sdk 目录提供go的sdk，第一次运行后，自动出现 config.yaml

自行在其中填入 admin_tokens

随后配合sdk可以用管理员身份进行操作

# 项目风格
使用huma + fiber
前端使用heyapi + solid query + Solid.js。
纯粹提供webui服务，不提供任何额外的冗余服务，包括TUI。
存储使用GORM + SQLITE。
设计时支持多个用户同时登录使用、配置。但相同目录下只有一个用户可以进行操作。
只需要支持中文和英文（若复杂，英文也可以不支持）
配置文件存储在SQLite来实现
internal为参考的其他项目（coddy）的实现。我们尽可能将它和该项目进行融合，以桥接等形式让其正常工作。
ui为opencode提取的UI。它提供了openapi.json。故而我们可以根据当前项目拥有的代码，opencode提供了openapi.json，反推我们现在需要补全什么代码，并和我进行讨论以进行决策和代码的参考的拷贝补全。
当前代码无法编译。
ui最终要使用heyapi + tanstack query对接huma进行维护，否则我们难以维护。
考虑使用状态机进行改造维护。但如果对本次对接影响面修改太大，可以先保本，后期我们再挨个处理。
部分功能可能在原有的coddy或者openapi.json内有，但是我不关心，可以和我讨论，而后降级处理。
## Web 搜索与服务托盘

多引擎 Web 搜索的配置、逐引擎实网诊断和 Windows 服务托盘用法见 [操作说明](docs/websearch-and-serve-tray.md)。托盘只控制浏览器 Web 服务，不包含桌面壳。

PineCode Web 使用指南：[文件管理与 Canvas](docs/files-and-canvas.md)。
