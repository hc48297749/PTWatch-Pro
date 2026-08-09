# 安全建议

1. 修改首次管理员密码。
2. `data/secret.key` 权限保持仅管理员可读，并做好备份。
3. 不要把 `data/` 提交到 Git。
4. 不要将 NAS 的 18080 直接暴露公网。
5. 外网访问使用 Nginx HTTPS。
6. FRP `7000` 控制端口使用随机 Token，并在阿里云安全组尽可能限制来源。
7. 若 Nginx 是可信反向代理，可设置：
   `PTWATCH_TRUST_PROXY=true`
8. Cookie、passkey、Bark Key 不应进入源码。
