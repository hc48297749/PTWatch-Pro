# Windows x64 部署

## 便携版

1. 运行 `scripts/windows/build-windows.ps1` 生成 `dist/PTWatch-Pro-Windows-x64.zip`。
2. 解压到任意目录（已考虑中文和空格路径），双击 `start-portable.cmd`。
3. 托盘菜单提供打开面板、立即采集、状态和退出。数据放在程序旁的 `data`。

首次密码位于 `data/initial-password.txt`。若从其他系统迁入，运行：

```powershell
.\ptwatch.exe restore .\ptwatch-backup-20260101-120000.zip
```

## Windows 服务

以管理员 PowerShell 运行：

```powershell
Set-ExecutionPolicy -Scope Process Bypass
.\install-service.ps1
```

服务名为 `PTWatchPro`，自动启动并在崩溃后重启；数据和结构化日志位于 `%PROGRAMDATA%\PTWatchPro`。卸载运行 `uninstall-service.ps1`，脚本会询问是否保留数据。防火墙端口仅在用户确认后创建。

常用命令：

```powershell
Restart-Service PTWatchPro
.\ptwatch.exe backup
.\ptwatch.exe collect
```

程序使用内置调度器和 IANA 时区数据，不依赖 Bash、cron、systemd 或 Windows 计划任务。
