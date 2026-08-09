# PTWatch Pro 离线升级

## 第一次启用升级器

`v2.0.1` 及更早的 Docker 镜像没有升级监督器。升级到 `v2.1.0` 时需要最后一次导入完整 Docker ARM64 镜像并按原来的端口、环境变量和 `/data` 映射创建容器。不要删除原有 `/data` 目录。

从 `v2.1.0` 开始，后续升级不再需要导入 Docker 镜像或重建容器。

## 后续升级

1. 从 GitHub Release 下载与设备匹配的升级包。DH4300 Plus 使用：

   ```text
   PTWatch-Pro-v版本号-Upgrade-linux-arm64.ptup
   ```

2. 登录 PTWatch Pro，进入“系统设置 → 系统升级”。
3. 选择 `.ptup` 文件并点击“上传并升级”。
4. 页面会等待服务切换并显示新版本。升级会使当前登录会话失效，需要重新登录。

升级时系统会自动完成：

- 校验包格式、产品名称和目标版本；
- 拒绝同版本、降级包和错误平台包；
- 校验程序 SHA-256、Linux ELF 类型及 ARM64/AMD64 机器码；
- 执行新程序的 `version` 命令；
- 在 `/data/backups` 创建升级前备份；
- 原子切换程序并保留上一版；
- 新程序启动失败时自动回滚。

## 数据位置

升级程序存放在 `/data/runtime`，业务数据仍保存在原位置：

```text
/data/ptwatch.db
/data/config.json
/data/secret.key
/data/plugins/
/data/backups/
```

不要手动修改 `/data/runtime`。如升级被自动回滚，设置页会显示最近的回滚原因。
