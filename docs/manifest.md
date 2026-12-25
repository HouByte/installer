# 产品清单

产品清单通常放在产品仓库的 `release/product.yaml`，也可以任意命名并由 `--manifest` 指定；本仓库在 `products/<product-id>/product.yaml` 保留参考清单。清单由 `schemas/product.schema.json` 约束，加载时同时执行严格字段检查和语义检查，未知字段直接失败。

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

`toolchains` 是环境声明。`go@<version>` 和 `node@<version>` 会投影到复用工作流的矩阵字段；其他工具链（例如 `wails`）由清单里的前置构建步骤准备。

`build.outputs` 把构建产物复制进归档的 `payload/`：

- `from`：相对于产品仓库根目录的源文件或目录，可用 `${version}` 模板。
- `to`：必须位于 `payload/` 下，不允许绝对路径和 `..`。

### 构建时版本注入

`release build` 解析到版本后：

1. 把版本写入 `INSTALLER_VERSION`，所有构建步骤都可直接读取；
2. 展开 `build.steps[].command` 中的已知模板变量；
3. 如果 `version` 同时声明了 `file` + `path`，在该目标构建步骤执行期间临时把版本写入对应 JSON/YAML 字段，步骤结束后恢复原文件。

这样产品不需要提交版本号或维护发布脚本；Wails、Node 等需要版本文件的工具可以在构建期间读到注入值，Go 等编译器则可以由清单命令直接使用 `-X ...=${version}` 或读取 `INSTALLER_VERSION`。

### 打包

- `format`：`zip` 或 `tar.gz`。
- `artifact`：归档文件名模板，必须包含 `${version}`，不能包含目录分隔符。
- `entry`：相对于 `payload/` 的主入口，安装后必须存在。

归档固定把 payload 放在 `payload/` 前缀下，避免不同产品对顶层目录布局作出隐式假设。

### 安装

- `root`：安装根目录，支持 `~`、`${VAR}` 和 `${VAR:-fallback}`。
- `entry`：安装根目录中的主入口。
- `data_dir`：用户数据目录。安装、升级、修复、回滚不会清理它。

安装根目录必须是用户可写且可安全归产品所有的目录，不能是 `/`、用户主目录、卷根目录，也不能与状态目录或数据目录重叠。

### 签名

```yaml
signing:
  required: true
  commands:
    - name: Sign macOS app
      command: ["sh", "./scripts/sign-macos.sh", "payload/flanker.app"]
```

签发命令同样使用 argv，不经过 shell，也不执行命令模板插值。需要参数化的签名身份、证书密码、公证 profile 由产品自己的包装脚本读取环境变量。密钥、证书、公证 profile 和 token 只能来自产品环境的 secrets 或受控 runner，不能写入清单。`required: true` 时，缺少签名命令或签名失败都会中止发布。

## 模板变量

以下字段支持模板变量：

- `build.outputs.from` / `to`
- `package.artifact`

可用变量：

- `${version}`
- `${product_id}`
- `${component}`
- `${target_id}`
- `${os}`
- `${arch}`

模板变量可用于声明式路径、名称字段和 `build.steps[].command` 参数；签名命令仍不插值，使用 `INSTALLER_*` 环境变量。安装路径使用操作系统环境变量展开，例如 `~/Applications/App`、`${LOCALAPPDATA}/Programs/App`、`${XDG_DATA_HOME:-~/.local/share}/App`。未知的模板变量会直接报错，避免静默生成错误路径。
