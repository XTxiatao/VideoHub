# VideoHub 115 扫码续期设计

## 目标

当电视客户端访问 AList 的 115 存储失败，且 VideoHub 服务确认 AList 管理端可用但 115 目录不可读时，自动在电视上显示 115 App 登录二维码。扫码确认后，服务端更新 AList 的 `115 Open` 存储凭据、重新加载存储并验证目录，电视端随后自动重试原操作。

## 架构

- VideoHub 服务维护单个内存扫码会话，避免多个电视或重复失败并发生成二维码。
- 服务通过 AList 文档使用的 `api.alistgo.com/alist/115/auth_device_code` 创建设备码，通过 `api.alistgo.com/alist/115/get_token` 轮询授权结果。
- 服务端代理二维码图片，不把 `code_verifier`、AList 管理令牌、115 access token 或 refresh token 返回给电视。
- 服务使用已有 AList 管理账号登录，选择挂载路径与 `FOCUSLOCK_ALIST_ROOT` 匹配且驱动为 `115 Open` 的存储，保留原存储字段，只替换 `addition` 中的 `refresh_token` 和 `AccessToken`。
- 更新后调用 AList `storage/load_all`，再刷新读取 `/115/FocusLock`；只有验证成功才把会话标记为成功。
- TV 客户端继续直接访问 AList 获取数据库和播放地址。失败时请求 VideoHub 的扫码启动接口；服务返回健康状态时保持原错误，返回扫码会话时展示 TV 友好的对话框并轮询。

## HTTP 接口

- `POST /api/alist/115/auth/start`：先探测 115 目录。健康时返回 `healthy`；AList 可达但 115 存储失效时创建或复用扫码会话。
- `GET /api/alist/115/auth/status?sessionId=...`：返回 `waiting`、`scanned`、`updating`、`success`、`failed` 或 `expired`，以及不含秘密的提示和二维码版本。
- `GET /api/alist/115/auth/qr?sessionId=...&version=...`：返回当前会话的 PNG 二维码。

## 状态与错误处理

- 同一时间只允许一个活动会话；重复 start 返回同一个会话。
- 二维码超过 240 秒后，在活动会话内自动换新，电视端通过版本变化重新加载图片。
- AList 登录或网络本身不可用时不生成 115 二维码，接口返回明确的服务错误。
- 扫码成功但 AList 更新失败时会话进入 `failed`，电视允许重新发起。
- 服务重启后内存会话消失，电视下一次失败会创建新会话。
- Activity 销毁或对话框取消时停止轮询，避免 UI 泄漏；取消不撤销服务端短期会话。

## 测试与验收

- Go 单测覆盖健康短路、单会话复用、二维码代理、令牌兑换、存储选择、字段保留、AList 重新加载和验证。
- Kotlin 单测覆盖状态 JSON 解析、终态判断和二维码版本变化。
- 执行 Go 全量测试、Python 现有测试、服务端静态构建、Android 单测及 APK 构建。
- 安装新 APK 到 `192.168.8.109:5555`，部署 VideoHub 服务并验证健康接口与扫码路由。

## 范围外

- 不把 115 凭据存入 Android 客户端。
- 不恢复 FocusLock 的视频服务或手机视频模块。
- 不修改 115 媒体目录、SQLite 表结构或视频本体。
