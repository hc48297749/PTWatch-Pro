# 备份、恢复与跨平台迁移

备份 ZIP 包含 SQLite 数据库、站点配置、加密密钥和通知记录。`secret.key` 与数据库必须一起保存，否则 Cookie 无法解密。

## 创建备份

```bash
./ptwatch backup
```

也可在“设置 → 下载完整备份”直接下载。

## 恢复

先停止正在运行的实例，再执行：

```bash
./ptwatch restore /path/to/ptwatch-backup.zip
```

## Windows → Docker

1. 在 Windows 执行 `ptwatch.exe backup`。
2. 将 ZIP 复制到 Docker 主机。
3. `docker compose stop ptwatch`。
4. `docker compose run --rm ptwatch restore /data/ptwatch-backup.zip`。
5. `docker compose up -d`。

## Docker → Windows

1. `docker compose exec ptwatch ptwatch backup`。
2. 从映射的 `data/backups` 取出 ZIP。
3. 停止 Windows 服务，执行 `ptwatch.exe restore <zip>`，再启动服务。

SQLite 中时间统一为 UTC，界面按设置的用户时区显示，因此迁移不会改变采集时间。
