# PTWatch Pro 插件格式

PTWatch 插件是 **纯 JSON 描述**，不会执行第三方代码。`kind: site` 用于站点采集；`kind: general` 为后续通知、导出和自动化能力保留，二者由同一个注册中心管理，但不会混入同一张站点选择列表。

最小插件：

```json
{
  "id": "newsite",
  "name": "NewSite",
  "kind": "site",
  "adapter": "nexusphp",
  "capabilities": ["site.collect", "site.signin"],
  "domains": ["tracker.example.com"],
  "login_regex": ["(?i)(login|登录)"],
  "fields": {
    "uploaded": [
      "(?is)(?:上传量|Uploaded)\\s*[:：]?\\s*([0-9.]+\\s*(?:GiB|TiB|GB|TB))"
    ],
    "downloaded": [
      "(?is)(?:下载量|Downloaded)\\s*[:：]?\\s*([0-9.]+\\s*(?:GiB|TiB|GB|TB))"
    ],
    "ratio": [
      "(?is)(?:分享率|Ratio)\\s*[:：]?\\s*([0-9.]+|∞)"
    ]
  }
}
```

## 字段

- `id`: 唯一 ID，仅允许 `a-z 0-9 - _`
- `name`: UI 显示名称
- `kind`: `site` 或 `general`；旧插件缺省时兼容为 `site`
- `adapter`: 采集适配器；Cookie/NexusPHP 站点为 `nexusphp`，M-Team 为 `mteam`
- `capabilities`: 能力 ID 数组，例如 `site.collect`、`site.signin`、`notify.send`
- `description`: 描述
- `domains`: 自动判断站点类型使用
- `user_path`: 固定用户详情路径，可为空
- `login_regex`: 判断 Cookie 已失效的正则数组
- `fields.username`
- `fields.uploaded`
- `fields.downloaded`
- `fields.ratio`
- `fields.bonus`
- `fields.seeding`
- `sign_path`: 签到 URL 路径
- `sign_method`: `GET` 或 `POST`
- `sign_success_regex`: 签到成功判断

所有字段正则都必须将目标值放在 **第一个捕获组**。

## 站点预设与插件绑定

添加站点页面只展示“站点预设”，选中后由前端和服务端共同绑定 `PluginID`。内置主流预设可搜索；找不到的站点选择“通用 / 其他站点”，绑定 `generic-nexusphp`。安装新的 `kind: site` 插件后，它会自动成为可搜索预设；`kind: general` 永远不会进入站点表单。

最小通用插件描述：

```json
{
  "id": "notify-demo",
  "name": "Notify Demo",
  "kind": "general",
  "capabilities": ["notify.send"]
}
```

## 安装

UI：

```text
插件 → 安装自定义插件 → 粘贴 JSON
```

或者直接写到：

```text
data/plugins/newsite.json
```

同 ID 的自定义规则优先于内置规则。

## 调试建议

站点是私有服务时，推荐在浏览器中保存脱敏后的 HTML 页面，然后针对其中的字段编写正则。

不要提交：

- Cookie
- passkey
- UID 对应的隐私信息
- 邀请码
