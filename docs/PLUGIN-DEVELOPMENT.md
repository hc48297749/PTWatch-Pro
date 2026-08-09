# PTWatch Pro 站点插件格式

PTWatch 的站点插件是 **纯 JSON 数据规则**，不会执行第三方代码。

最小插件：

```json
{
  "id": "newsite",
  "name": "NewSite",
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
