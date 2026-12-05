# Web 搜索与 Windows 服务托盘

## 配置和检测搜索引擎

打开 **设置 → 网页搜索**。使用本服务器的管理员身份加载设置；也可输入配置文件 `adminTokens` 中的令牌。选择会话使用的引擎并设置顺序，必要时配置 API 密钥或 SearXNG 基础地址，然后保存。会话搜索默认关闭，启用后在下一轮执行生效。SearXNG 实例必须启用 JSON 输出。

「测试」和「测试全部引擎」使用已保存的配置，发出固定的公开查询，不发送聊天内容，也不复用缓存。结果按引擎显示可用、无结果、不可用或请求错误，以及耗时和命中数。测试可能消耗引擎额度；第三方限流、拒绝、布局变化或凭据缺失不是「无结果」。

配置保存在服务工作目录下的 `data/websearch.json`，请保护该目录及其备份。密钥不会从设置 API 返回；空白输入保持原值，要删除请点「清除密钥」再保存。正常会话搜索与检测共用引擎，搜索结果使用普通工具时间线展示。

## Windows 后台服务托盘

在 Windows 交互会话直接运行 PineCode 可执行文件。托盘支持打开 Web 页面，选择目录或最近项目打开新会话、启用/关闭资源管理器右键入口，以及退出服务。关闭浏览器不会停止服务。资源管理器的经典菜单在 Windows 11 上可能位于「显示更多选项」。

非 Windows、系统服务或没有交互桌面的环境继续只运行 Web 服务。右键入口按当前用户注册，指向注册时的 PineCode 实例；迁移服务工作目录后，可从新实例重新注册。右键请求走本机认证控制通道，不向公网开放。

Windows 原生验收：检查图标和菜单，验证选择目录、最近项目及三个 Explorer 右键入口，验证关闭浏览器不退出、托盘退出有序关闭；另以非交互模式启动并检查 `/api/info`。Windows 交叉构建不能替代此验收。

## 2026-12-05 验证记录

在隔离 Linux 实例执行「测试全部引擎」，未配置第三方密钥。Exa、Firecrawl、Parallel、TinyFish、Tavily 各返回 5 条；SearXNG 通过本地假服务验证（1 条，不代表实网）。Brave、DDG 超时；Bing 返回 302（未跟随）；Google 连接被重置；DeepSeek 缺密钥。该记录只反映当次部署环境。

Windows amd64 无 CGO 交叉构建通过；Windows 原生验收已由操作者确认通过。

## Windows EXE 图标

Windows amd64 的普通 Go 构建会自动链接 `pine_icon_windows_amd64.syso`，使资源管理器显示与托盘相同的「派恩」图标。更换源 ICO 后，从仓库根目录重新生成资源对象：

```sh
printf '%s\n' '1 ICON "internal/servetray/assets/pine-tray.ico"' |
  x86_64-w64-mingw32-windres --preprocessor cat -J rc -O coff -o pine_icon_windows_amd64.syso
```

只在更新图标时需要 `windres`，普通构建不需要。
