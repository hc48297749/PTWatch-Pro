# 绿联 NAS → FRP → 阿里云 → Nginx HTTPS

示例服务端 IP：`47.103.111.141`

推荐：

```text
iPhone
  ↓ HTTPS
ptwatch.example.com:443
  ↓
Nginx
  ↓ 127.0.0.1:18081
frps
  ↓ TLS
frpc（绿联 NAS）
  ↓
PTWatch 192.168.0.157:18080
```

## 阿里云

部署 `frps` 并加载：

```text
deploy/frp/frps.toml.example
```

安全组公网开放：

- TCP 80
- TCP 443
- TCP 7000（最好限制来源）

不需要对公网开放 18081。

## NAS

配置 `frpc`：

```text
deploy/frp/frpc.toml.example
```

如果 frpc 使用 host 网络，也可按实际网络环境将 `localIP` 改为 `127.0.0.1`。

## Nginx

复制：

```text
deploy/nginx/ptwatch.conf.example
```

修改域名与证书路径。

通过可信 Nginx HTTPS 访问时，PTWatch Compose 设置：

```yaml
PTWATCH_TRUST_PROXY: "true"
```
