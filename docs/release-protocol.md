# 发布协议

## 规范化产物

每个目标产物目录包含一个归档、一份发布元数据和一份校验和：

```text
dist/<target-id>/
  flanker-0.1.0-macos-universal.zip
  RELEASE.json
  SHA256SUMS
```

归档内部固定为：

```text
payload/
  flanker.app/...
```

`dist/SHA256SUMS` 固定所有目标目录中的文件；`dist/update-stable.json` 是某一渠道的更新 Feed。

## RELEASE.json

```json
{
  "schema_version": 1,
  "product_id": "flanker",
  "target_id": "macos-universal",
  "component": "desktop",
  "version": "0.1.0",
  "os": "darwin",
  "arch": "universal",
  "package": {
    "name": "flanker-0.1.0-macos-universal.zip",
    "format": "zip",
    "sha256": "64位小写十六进制",
    "size": 12345678
  },
  "entrypoint": "payload/flanker.app",
  "commit": {
    "sha": "40位提交哈希",
    "short": "12位短哈希",
    "date": "2026-12-25T00:00:00Z"
  },
  "built_at": "2026-12-25T00:10:00Z",
  "build": {
    "go_version": "go1.27.5",
    "node_version": "v24.0.0"
  },
  "signing": {
    "required": false,
    "verified": false
  }
}
```

字段约束由 `schemas/release.schema.json` 定义。关键规则：

- `product_id`、`target_id`、`component`、`version`、`os`、`arch` 必填。
- `version` 必须是合法 SemVer。
- `package.sha256` 必须是 64 位小写十六进制。
- `package.name` 只能是文件名，不允许路径。
- `package.format` 允许 `zip`、`tar.gz`、`dmg`、`msi`；`dmg` 仅用于 `darwin`，`msi` 仅用于 `windows`。
- `entrypoint`：`zip` / `tar.gz` 必须位于 `payload/` 下；`dmg` 是挂载卷里的入口路径（如 `Flanker.app`）；`msi` 是安装后的主入口（如 `Flanker.exe`）。
- `signing.required` 必须与清单一致；`signing.verified` 只在签名/公证步骤实际执行成功时为 `true`（缺少可选凭据而跳过时为 `false`）。
- `commit.sha` 为 40 位小写十六进制时才能用于可追溯发布。

对现有 Flanker `RELEASE.json` 的迁移方式是：保留原有 `version`、`component`、`os`、`arch`、`artifact_sha256` 等事实来源，由共享 `finalize` 生成标准包结构和校验和；迁移完成后以标准格式为唯一发布元数据。

## SHA256SUMS

使用标准文本格式：

```text
<64位小写十六进制>  <相对路径>
```

每个目标目录的 `SHA256SUMS` 至少固定归档文件；根 `SHA256SUMS` 固定全部目标目录内的文件和更新 Feed。验证时拒绝绝对路径、`..`、重复条目、格式错误和哈希不匹配。

## 更新 Feed

```json
{
  "schema_version": 1,
  "product_id": "flanker",
  "channel": "stable",
  "generated_at": "2026-12-25T00:10:00Z",
  "releases": [
    {
      "version": "0.1.0",
      "released_at": "2026-12-25T00:10:00Z",
      "targets": [
        {
          "target_id": "macos-universal",
          "os": "darwin",
          "arch": "universal",
          "url": "https://github.com/HouByte/flanker/releases/download/v0.1.0/flanker-0.1.0-macos-universal.zip",
          "sha256": "...",
          "size": 12345678,
          "min_installer_version": "0.1.0"
        }
      ]
    }
  ]
}
```

Feed 只描述已构建、已校验的版本。当前 GitHub 来源的 URL 由清单中的 `release_source` 自动生成；其他来源使用对应 provider，或通过 `--base-url` 生成自定义 HTTPS 地址。生产环境必须通过 HTTPS 提供，并确保 Feed 与归档来自受信任域名。产品签名密钥不放在 Feed 中，只保留签名验证所需的公开信息或验证结果。

## 版本与渠道

- 版本遵循 SemVer。
- `stable` 渠道不得包含 prerelease 版本。
- `beta` 渠道可以包含 prerelease 版本，也包含稳定版本。
- 同一渠道按 SemVer 降序读取；`prerelease` 排序遵循 SemVer 标识符规则。
- Feed target 携带 `target_id`，安装器用它精确匹配产品清单中的目标。
- 发布前必须验证归档哈希、`RELEASE.json`、`SHA256SUMS`、目标平台和渠道约束。
