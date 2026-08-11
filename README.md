# PTWatch Pro v2.2.0 — 完整源代码

PTWatch Pro 是跨平台、自托管的 PT 站历史数据面板。浏览器负责查看、配置和导出图片，后台负责采集、SQLite 历史存储、清理、备份和定时任务。Docker 与 Windows 使用同一数据结构和界面。

## 主要功能

- SQLite 历史快照：上传、下载、做种数、做种体积、积分/魔力、分享率、等级、用户名/UID、采集状态与 UTC 时间。
- 自动迁移 v1.4 `history.jsonl`；迁移标记保证只执行一次。
- 1 分钟起的自定义采集间隔、历史保留天数、每日自动清理、手动单站/全部采集。
- 异常下降过滤：异常与失败点会保存并标记，但不参与正常趋势计算。
- 趋势页：单站、多站、全部站；7/30/90 天、1 年、自定义范围；累计与每日增量分图；悬停、滚轮缩放、异常与缺失标记。
- PTD 风格图片：站点履历长图、趋势总结图、月度报告图；PNG/WebP、1×/2×、竖版/横版、深浅/自定义主题、指标与隐私控制；内置 Noto Sans SC Web 字体，Windows 与 Docker 输出一致。
- 一键刷新并测试连通性、站点插件、自动签到、分享率告警、Bark、每日摘要。
- U2 专用 Cookie 适配器，以及使用 `x-api-key` 的 M-Team 官方 API 适配器；两类凭证均使用 AES-GCM 加密保存。
- ZIP 备份/恢复与 Windows ↔ Docker 迁移。
- Docker 离线原地升级：设置页上传 `.ptup`，自动校验、备份、切换与启动失败回滚。
- `/health` 和 `/healthz`、JSON 结构化日志与按大小轮转、SIGTERM 优雅停止。
- `PTWATCH_BASE_PATH=/ptwatch` 子路径部署；前端不写死主机、端口或目录。
- iOS 主屏 PWA 升级恢复页、Service Worker 自动接管与完整安全区适配，升级重启时不再停在白屏。
- 可搜索的主流站点预设会自动绑定站点插件；`site`/`general` 插件类型为非站点扩展保留独立接口。
- 首页移动端流量 Widget、全局 HTTP/后台任务 panic 保护、浏览器异常上报与设置页日志下载。

数据库配置保留 `database_driver`/`PTWATCH_DATABASE_DRIVER` 与 DSN 接口；当前单机发行版只启用无需 CGO 的 SQLite。PostgreSQL/MySQL 可在多用户版本中接入而无需改变配置契约。

## U2 与 M-Team

- U2：使用 `https://u2.dmhy.org` 和登录后的完整 Cookie；插件优先从安全 Cookie 字段发现 UID 并直达用户详情页，读取账户、UCoin 与做种统计，慢响应和临时 502 会给出明确中文诊断。
- M-Team（馒头）：使用 `https://api.m-team.cc`，在“控制面板 → 实验室 → Access Token”生成 API Key；程序通过 `x-api-key` 请求官方 API，不使用 Cookie。参见 [M-Team API 官方说明](https://wiki.m-team.cc/zh-tw/api)。
- Cookie 与 API Key 均只以 AES-GCM 密文写入 `sites.json`，不会出现在站点 JSON API 中。

## 配置优先级

环境变量 → `/data/config.json`（或 `PTWATCH_CONFIG` 指定文件）→ 默认值。

| 环境变量 | 默认值 | 说明 |
|---|---:|---|
| `PTWATCH_DATA` | `./data`；Windows 服务为 ProgramData | 持久化目录 |
| `PTWATCH_LISTEN` | `:8000` | Web 监听地址 |
| `PTWATCH_DATABASE_DRIVER` | `sqlite` | 数据库驱动 |
| `PTWATCH_DATABASE_URL` | `<data>/ptwatch.db` | SQLite 路径/预留数据库 DSN |
| `TZ` | `Asia/Shanghai` | 用户显示时区；数据库仍存 UTC |
| `PTWATCH_COLLECTION_MINUTES` | `60` | 采集间隔 |
| `PTWATCH_HISTORY_RETENTION_DAYS` | `365` | 历史保留天数 |
| `PTWATCH_LOG_LEVEL` | `info` | debug/info/warn/error |
| `PTWATCH_TRUST_PROXY` | `false` | 信任反向代理 HTTPS 标头 |
| `PTWATCH_BASE_PATH` | 空 | 例如 `/ptwatch` |

示例见 `config.example.json`。

## Docker

```bash
docker compose up -d --build
docker compose ps
curl http://127.0.0.1:18080/health
```

多架构发布：

```bash
docker buildx build --platform linux/amd64,linux/arm64 -t yourname/ptwatchpro:2.2.0 --push .
```

镜像使用非 root 用户，内置健康检查、CA、时区和 Noto CJK 字体；`SIGTERM` 会等待 HTTP 与采集任务结束。所有持久数据只写 `/data`：

```text
/data/
  ptwatch.db
  config.json / settings.json / sites.json
  secret.key / initial-password.txt
  logs/  backups/  exports/  plugins/
```

首次密码在 `/data/initial-password.txt`，用户名为 `admin`。修改密码后该文件自动删除。

### Docker 离线升级

从 v2.1.0 开始，进入“系统设置 → 系统升级”，上传与设备架构匹配的 `.ptup`：

```text
PTWatch-Pro-v2.x.x-Upgrade-linux-arm64.ptup
```

程序会验证产品、版本、SHA-256、操作系统、CPU 架构和 ELF 机器码，升级前自动备份数据库。新程序无法启动时，容器内的升级监督器会恢复上一版。站点、Cookie 和统计数据始终保存在 `/data`。

从 v2.0.1 或更早版本升级到 v2.1.0 时，需要最后一次导入完整 Docker 镜像；此后的版本只需上传 `.ptup`。详见 `docs/UPGRADING.md`。

## Windows

要求 Go 1.23+ 构建发行包：

```powershell
.\scripts\windows\build-windows.ps1
```

生成 `dist/PTWatch-Pro-Windows-x64.zip`。便携版带托盘菜单；同一份 `ptwatch.exe` 也原生响应 Windows Service Control Manager 的启动、停止和关机事件。完整步骤见 `docs/WINDOWS.md`。

## 备份与命令行

```bash
ptwatch backup
ptwatch restore /path/to/ptwatch-backup.zip
ptwatch collect
ptwatch version
```

恢复前停止正在运行的实例。跨平台步骤见 `docs/BACKUP-MIGRATION.md`。

## 反向代理与 HTTPS

- Nginx：`deploy/nginx/ptwatch.conf.example`
- Nginx 子路径：`deploy/nginx/ptwatch-subpath.conf.example`
- Caddy 自动 HTTPS：`deploy/caddy/Caddyfile.example`
- FRP + 阿里云：`docs/FRP-NGINX-HTTPS.md`

可信代理后设置 `PTWATCH_TRUST_PROXY=true`。不要直接把 NAS 管理端口暴露到公网。

## 本地构建与检查

```bash
gofmt -w cmd internal
go mod tidy
go test ./...
sh scripts/build-multiarch.sh
```

站点 Cookie 使用 AES-256-GCM 加密；`secret.key` 必须与备份一起保留。不要把 Cookie、passkey、Token、数据库或 `/data` 提交到 Git。
