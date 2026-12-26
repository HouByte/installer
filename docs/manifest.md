# 产品清单

产品清单放在产品仓库的 `release/product.yaml`，也可以任意命名并由 `--manifest` 指定；本仓库只保留 `templates/` 和 `tests/fixtures/` 下的通用示例。清单由 `schemas/product.schema.json` 约束，加载时同时执行严格字段检查和语义检查，未知字段直接失败。

## 示例

```yaml
schema_version: 1
product:
  id: flanker
  name: Flanker
  publisher: HouByte
  bundle_id: com.houbyte.flanker
  homepage: https://github.com/HouByte/flanker
version:
  env: INSTALLER_VERSION
  file: wails.json
  path: info.productVersion
channels:
  - id: stable
    default: true
    prerelease: false
  - id: beta
    prerelease: true
release_source:
  type: github
  repository: HouByte/flanker
  tag_prefix: v
targets:
  - id: macos-universal
    os: darwin
    arch: universal
    component: desktop
    channels: [stable, beta]
    build:
      runner: macos-15
      toolchains: [go@1.27.x, node@24, wails]
      steps:
        - name: Build desktop app
          command: ["./scripts/package-release.sh", "macos"]
          env:
            TARGET_ARCH: universal
      outputs:
        - from: dist/flanker-${version}-macos-universal/flanker.app
          to: payload/flanker.app
    package:
      format: zip
      entry: flanker.app
      artifact: flanker-${version}-macos-universal.zip
    install:
      root: ~/Applications/Flanker
      entry: flanker.app
      data_dir: ~/Library/Application Support/flanker
    signing:
      required: false
```

## 顶层字段

| 字段 | 说明 |
|---|---|
| `schema_version` | 当前固定为 `1`。协议不兼容变更必须递增。 |
| `product` | 产品身份信息。`id` 只允许小写字母、数字和连字符，并在所有目标中唯一。 |
| `version` | 构建版本来源。`env` 读取环境变量，`file` + `path` 读取/同步 JSON/YAML 字段；两者可同时声明，此时 `env` 是版本来源，文件是构建时同步目标。 |
| `channels` | 更新渠道。必须有且只有一个 `default: true`。 |
| `release_source` | 已发布版本与产物的来源。当前内置 `github`（GitHub Releases），后续来源通过 provider 扩展。 |
| `targets` | 需要构建和安装的目标平台列表。 |

## 版本与发布来源

`version` 和 `release_source` 是两个不同概念：

- `version` 用于解析当前产品版本。`env` 从环境变量读取；`file` + `path` 从 JSON/YAML 文件读取；两者也可同时声明：`env` 作为版本来源，文件在构建步骤期间临时写入同一版本，结束后恢复，不会把发布版本提交回仓库。
- 构建版本优先使用 `--version` 或 `INSTALLER_VERSION`；共享发布工作流会先解析 tag/输入版本并统一传给所有目标。
- `release_source` 用于发现已发布版本并定位下载地址。当前支持 GitHub Releases：

```yaml
release_source:
  type: github
  repository: HouByte/flanker
  tag_prefix: v
```

GitHub 来源生成的目标地址为：

```text
https://github.com/<owner>/<repo>/releases/download/<tag_prefix><version>/<artifact>
```

`tag_prefix` 未填写时默认为 `v`。其他来源（例如对象存储、企业制品库或其他 Git 托管平台）按 provider 接口扩展；未知 `type` 会给出明确错误，不影响现有产品和生命周期协议。

`release finalize` 未传 `--base-url` 时使用清单中的 `release_source` 生成更新 Feed；`--base-url` 仅作为临时覆盖。没有 `release_source` 且没有 `--base-url` 时，只执行产物封存（`release seal` 等价行为），不生成更新 Feed。

## 目标字段

### 平台

- `os`：`darwin`、`windows`、`linux`。
- `arch`：`amd64`、`arm64`、`universal`。`universal` 只允许用于 macOS。
- `component`：逻辑组件名，例如 `desktop`、`server`、`cli`。
- `channels`：该目标参与的渠道，必须引用顶层已定义渠道。

### 构建

`build.runner` 是 GitHub Actions runner 标签。`toolchains` 是环境提示，不包含密钥。

`build.steps` 每一项只允许：

- `name`：日志名称。
- `command`：非空 argv 数组，不经过 shell；支持已知 `${...}` 模板变量（例如 `${version}`），未知模板变量直接失败；不支持 shell 变量/命令替换。
- `working_directory`：相对于产品仓库根目录的可选路径。
- `env`：字符串键值对，不能覆盖保留的 `INSTALLER_*` 变量。

构建命令参数中的已知模板变量会在执行前展开，同时构建步骤也可以通过进程环境读取上下文：

| 变量 | 含义 |
|---|---|
| `INSTALLER_PRODUCT_ID` | 产品 ID |
| `INSTALLER_COMPONENT` | 组件名 |
| `INSTALLER_TARGET_ID` | 目标 ID |
| `INSTALLER_TARGET_OS` | 目标操作系统 |
| `INSTALLER_TARGET_ARCH` | 目标架构 |
| `INSTALLER_VERSION` | 已解析版本 |
| `INSTALLER_WORK_DIR` | 发布工作目录 |
| `INSTALLER_PAYLOAD_DIR` | 待打包的 payload 目录 |
| `INSTALLER_ARTIFACT` | 当前最终产物路径；原生包以及 `signing.post_commands` 可用 |

`toolchains` 是环境声明。`go@<version>` 和 `node@<version>` 会投影到复用工作流的矩阵字段；其他工具链（例如 `wails`）由清单里的前置构建步骤准备。

`build.outputs` 把构建产物复制进归档的 `payload/`（仅 `zip` / `tar.gz` 打包格式）：

- `from`：相对于产品仓库根目录的源文件或目录，可用 `${version}` 模板。
- `to`：必须位于 `payload/` 下，不允许绝对路径和 `..`。
- payload 打包格式至少需要一个 output；`dmg` / `msi` 原生包不使用 `build.outputs`。

### 构建时版本注入

`release build` 解析到版本后：

1. 把版本写入 `INSTALLER_VERSION`，所有构建步骤都可直接读取；
2. 展开 `build.steps[].command` 中的已知模板变量；
3. 如果 `version` 同时声明了 `file` + `path`，在该目标构建步骤执行期间临时把版本写入对应 JSON/YAML 字段，步骤结束后恢复原文件。

这样产品不需要提交版本号或维护发布脚本；Wails、Node 等需要版本文件的工具可以在构建期间读到注入值，Go 等编译器则可以由清单命令直接使用 `-X ...=${version}` 或读取 `INSTALLER_VERSION`。

### 打包

- `format`：`zip`、`tar.gz`、`dmg` 或 `msi`。
- `artifact`：产物文件名模板，必须包含 `${version}`，不能包含目录分隔符。
- `entry`：主入口。payload 打包格式下是相对于 `payload/` 的路径；`dmg` 下是挂载卷里的路径（例如 `Flanker.app`）；`msi` 下是安装后的主入口（例如 `Flanker.exe`）。
- `source`：原生包（`dmg` / `msi`）由产品 `build.steps` 产出的最终文件路径，相对产品仓库根目录，支持模板变量。`zip` / `tar.gz` 不允许设置 `source`；`dmg` / `msi` 必须设置。

`zip` / `tar.gz` 归档固定把 payload 放在 `payload/` 前缀下；`dmg` 由产品在 macOS runner 上用 `hdiutil` / create-dmg 生成，`msi` 由产品在 Windows runner 上用 WiX / NSIS / tauri bundler 生成。共享引擎只负责对产物计算哈希、封存元数据并发布。

`dmg` 挂载后只把 `entry` 指向的目录/文件复制进版本缓存，再走现有目录事务；`msi` 由 Windows Installer (`msiexec`) 执行安装/修复/卸载，安装器负责下载、校验、调用原生引擎并记录状态，版本缓存里保存原始 MSI 文件。

### 安装

- `root`：安装根目录，支持 `~`、`${VAR}` 和 `${VAR:-fallback}`。
- `entry`：安装根目录中的主入口。
- `data_dir`：用户数据目录。安装、升级、修复、回滚不会清理它。
- `msi_dir_property`：仅 `msi` 允许。MSI 属性名（例如 `INSTALLDIR`）；设置后安装器会把 `root=<安装根目录>` 传给 `msiexec`，并在安装后校验 `root/entry` 存在。

安装根目录必须是用户可写且可安全归产品所有的目录，不能是 `/`、用户主目录、卷根目录，也不能与状态目录或数据目录重叠。

### 签名与公证

```yaml
signing:
  required: false
  requires_env: [APPLE_CERTIFICATE, APPLE_ID, APPLE_PASSWORD, APPLE_TEAM_ID]
  verify: notarized
  commands:
    - name: Sign macOS app
      command: ["sh", "./scripts/sign-macos.sh"]
  post_commands:
    - name: Notarize and staple DMG
      command: ["sh", "./scripts/notarize-macos.sh"]
```

- `required`：`true` 时缺少凭据或签名步骤失败都会中止构建；`false` 时缺省凭据会跳过签名步骤。
- `requires_env`：需要存在的环境变量名列表（只写名字，不写值）。任一变量为空时：`required: false` 跳过全部签名命令并记录 `verified: false`；`required: true` 直接失败。产品 CI 通过 secrets 注入同名环境变量即可。
- `commands`：payload 打包格式在打包前执行（可对 `payload/` 内文件签名）；`dmg` / `msi` 在该阶段拿到已暂存的最终产物，路径由 `INSTALLER_ARTIFACT` 提供。
- `post_commands`：最终产物生成之后、哈希与 `RELEASE.json` 之前执行，`INSTALLER_ARTIFACT` 指向最终产物路径，用于 `notarytool submit --wait` + `stapler staple` 或给 DMG/MSI 签名。
- `verify`：安装期可选校验模式。`codesign`（macOS 校验代码签名）、`notarized`（额外用 `xcrun stapler validate` 校验公证票据；`dmg` 校验磁盘镜像上的票据，`zip` / `tar.gz` 校验入口 `.app` 上的票据，因此产物需要按常见做法先给 `.app` 公证并 staple，或对 DMG 本身完成公证并 staple）、`authenticode`（Windows `Get-AuthenticodeSignature` 校验）。未配置时安装器跳过校验；配置后校验失败则中止安装，不触碰现有安装。
- `required: true` 时至少需要一条 `commands` 或 `post_commands`。

签名命令同样使用 argv，不经过 shell，也不做模板插值。清单不保存任何证书、密码或 token；凭据只能来自产品仓库的 secrets 或受控 runner，由产品自己的包装脚本读取环境变量。复用工作流声明了可选的 Apple / Windows 签名 secret，产品调用时通过 `secrets: inherit` 或显式映射传入；未传时对应的签名步骤按 `requires_env` 规则跳过。

复用工作流传入并暴露给构建步骤的可选环境变量：

- Apple：`APPLE_CERTIFICATE`（base64 p12）、`APPLE_CERTIFICATE_PASSWORD`、`APPLE_KEYCHAIN_PASSWORD`、`APPLE_SIGNING_IDENTITY`（导入后可用）、`APPLE_ID`、`APPLE_PASSWORD`、`APPLE_TEAM_ID`、`APPLE_API_KEY`、`APPLE_API_KEY_ID`、`APPLE_API_ISSUER`。
- Windows：`WINDOWS_CERTIFICATE`（base64 pfx）、`WINDOWS_CERTIFICATE_PASSWORD`、`WINDOWS_CERTIFICATE_PATH`（解码后的 pfx 临时路径）、`AZURE_TENANT_ID`、`AZURE_CLIENT_ID`、`AZURE_CLIENT_SECRET`、`AZURE_CODE_SIGNING_ACCOUNT`、`AZURE_CERTIFICATE_PROFILE`。

macOS 证书导入使用临时 keychain，Windows 证书只在 runner 临时目录解码，签名材料在 job 结束时由 `if: always()` 清理步骤删除。

## 模板变量

以下字段支持模板变量：

- `build.outputs.from` / `to`
- `package.artifact`
- `package.source`

可用变量：

- `${version}`
- `${product_id}`
- `${component}`
- `${target_id}`
- `${os}`
- `${arch}`

模板变量可用于声明式路径、名称字段和 `build.steps[].command` 参数；签名命令仍不插值，使用 `INSTALLER_*` 环境变量。安装路径使用操作系统环境变量展开，例如 `~/Applications/App`、`${LOCALAPPDATA}/Programs/App`、`${XDG_DATA_HOME:-~/.local/share}/App`。未知的模板变量会直接报错，避免静默生成错误路径。
