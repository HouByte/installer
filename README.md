# Installer

HouByte 多产品共用的安装器与发布平台。产品只提供一份 `product.yaml`，构建、打包、发布、安装、更新、修复、回滚和卸载共用同一套流程。

## 整体架构

```mermaid
flowchart LR
  product["产品仓库<br/>product.yaml + 构建"] --> ci["共享发布流程"]
  ci --> release["GitHub Releases<br/>版本 + 安装产物 + 更新源"]
  release --> installer["统一安装器"]
  installer --> lifecycle["安装 / 更新 / 修复 / 回滚 / 卸载"]
```

目标产品可以使用任何语言或桌面框架。安装器本身是 Go 单文件工具，不限制目标产品的技术栈。

## 版本来源

当前版本来源支持 **GitHub Releases**：

```yaml
release_source:
  type: github
  repository: HouByte/flanker
  tag_prefix: v
```

发布流程根据清单中的 `release_source` 生成更新源和下载地址，例如：

```text
https://github.com/HouByte/flanker/releases/download/v0.0.1/flanker-0.0.1-linux-amd64.tar.gz
```

安装器执行 `--latest` 时读取 GitHub Release 中的 `update-<channel>.json`，再按当前平台选择安装包。GitHub API 可通过 `GITHUB_TOKEN` 提高请求限额。

发布源是独立边界；后续接入其他来源时扩展 provider，不改变产品清单、安装器和生命周期协议。也可以通过 `--base-url` 临时指定其他 HTTPS 地址。

## 工作流程

```mermaid
flowchart LR
  a["读取 product.yaml"] --> b["生成目标矩阵"]
  b --> c["按平台构建并打包"]
  c --> d["校验产物 + 生成发布元数据"]
  d --> e["生成更新源 / 发布 GitHub Release"]
  e --> f["安装器发现版本"]
  f --> g["校验并安装"]
```

安装器只接受经过校验的产物。升级、修复和回滚使用本地版本缓存；失败或中断不会留下半个新版本。用户数据默认保留，只有显式执行 `uninstall --purge-data` 才会删除数据目录。

## 怎么使用

构建安装器：

```sh
make build
# 产物：bin/installer
```

校验产品清单和查看目标平台（清单由产品仓库提供）：

```sh
./bin/installer validate --manifest /path/to/product/release/product.yaml
./bin/installer version \
  --manifest /path/to/product/release/product.yaml \
  --root /path/to/product \
  --version 1.2.3
./bin/installer release matrix --manifest /path/to/product/release/product.yaml --version 1.2.3
```

本仓库的通用模板可以直接校验：

```sh
./bin/installer validate --manifest templates/product/release/product.yaml
```

构建一个目标并生成发布结果：

```sh
./bin/installer release build \
  --manifest /path/to/product/release/product.yaml \
  --root /path/to/product \
  --version 1.2.3 \
  --target server-linux-amd64 \
  --dist release-dist

# 使用清单中的 GitHub 来源生成更新源；没有 release_source 时只封存哈希
./bin/installer release finalize \
  --manifest /path/to/product/release/product.yaml \
  --version 1.2.3 \
  --dist release-dist
```

安装、更新和维护：

```sh
# 从 GitHub Releases 的 update-stable.json 发现最新版本和下载地址
./bin/installer install --manifest product.yaml --latest --channel stable
./bin/installer update  --manifest product.yaml --latest --channel stable

# 应用内更新：先预下载并校验；应用退出后由 helper 替换，并重启新版本或失败时的旧版本
./bin/installer update --manifest product.yaml --latest --channel stable \
  --prepare --current-version <app-running-version> --events ndjson
./bin/installer update --manifest product.yaml \
  --release <prepared-release.json> --wait-pid <pid> \
  --wait-timeout 30s --relaunch <absolute-app-path> \
  --result-file <update-result.json> --events ndjson

# 也可以直接使用发布目录里的 RELEASE.json
./bin/installer install --manifest product.yaml \
  --release release-dist/linux-amd64/RELEASE.json

./bin/installer repair  --manifest product.yaml
./bin/installer rollback --manifest product.yaml
./bin/installer status  --manifest product.yaml
./bin/installer uninstall --manifest product.yaml
```

本地测试或 CI 验证可以加 `--state-dir /tmp/installer-test`，避免使用真实安装目录和数据。

## 快速接入提示词

把下面这段提示词直接粘贴给产品仓库里的 AI 编码助手，它会按当前仓库的契约完成接入（清单、工作流、CI 改动裁剪、可选签名脚本、校验与可选的应用内更新）：

```text
你正在把当前产品仓库接入 HouByte 共享安装器与发布平台（https://github.com/HouByte/installer）。

先阅读（不要凭记忆猜测，按仓库实际内容为准）：
- installer 仓库的 AGENTS.md、schemas/product.schema.json、docs/manifest.md、docs/release-protocol.md、docs/release-pipeline.md、docs/ci.md
- installer 仓库的 templates/product/release/product.yaml、templates/product/.github/workflows/release.yml、templates/product/ci/areas.yaml

版本固定：所有对 installer 的引用（工作流的 uses:、installer-ref、go run 的 @版本）都固定到同一个发布 tag（当前为 v0.0.6），不要指向 main。

然后检查本产品仓库（不要改业务代码，除非接入必须）：
- 产品 id、名称、publisher、主页、版本来源（package.json / wails.json / 环境变量）
- 需要支持的 OS / arch 组合及对应 GitHub Actions runner
- 现有构建与打包命令、最终产物路径
- 是否已有签名脚本；CI 中能否提供签名/公证凭据（没有就按可跳过处理）
- 现有 CI 有哪些 job、哪个 job 慢（打包、安装冒烟）、仓库的目录结构（决定 area 怎么划分）

输出物：
1. release/product.yaml（严格通过 product.schema.json 校验）：
   - 顶层：schema_version: 1、product、version、channels、release_source（GitHub owner/repo 与 tag_prefix）、targets
   - macOS 桌面应用：优先 package.format: dmg；build.steps 用 create-dmg 或 hdiutil 产出 DMG，package.source 指向该文件，package.entry 为 .app 名称；install.root 如 ~/Applications/<App>，install.entry 为 <App>.app，data_dir 如 ~/Library/Application Support/<id>
   - Windows 桌面应用：package.format: msi；build.steps 产出 MSI，package.source 指向该文件，package.entry 为 <App>.exe，install.root 如 ${LOCALAPPDATA}/Programs/<App>，data_dir 如 ${APPDATA}/<id>，install.msi_dir_property: INSTALLDIR
   - CLI 或暂时无法产出原生包：format 用 zip 或 tar.gz，用 build.outputs 把产物放到 payload/ 下，package.entry 为入口，install.entry 保持一致
   - 签名/公证按需声明：signing.required: false（未提供凭据时自动跳过）；signing.requires_env 列出需要存在的凭据环境变量；signing.commands 做代码签名（payload 格式在打包前执行，原生包在暂存后执行）；signing.post_commands 做 notarize + staple 或 DMG/MSI 签名（INSTALLER_ARTIFACT 指向最终产物）；macOS 写 verify: notarized（或 codesign），Windows 写 verify: authenticode。不要把任何证书、密码或 token 写进仓库
   - 模板变量只用已知变量（${version}/${product_id}/${target_id}/${os}/${arch} 等）；所有命令必须是 argv 数组，不拼 shell 字符串
   - 原生包（dmg/msi）不使用 build.outputs；zip/tar.gz 至少声明一个 output
2. .github/workflows/release.yml：从模板复制，调用 HouByte/installer/.github/workflows/reusable-release.yml@v0.0.6，加 secrets: inherit，传入 manifest、version、dist，并把 installer-ref 固定到同一个 tag
3. CI 改动裁剪（让只改文档的提交跳过重编译和重打包）：
   - ci/areas.yaml：按本仓库实际目录结构声明 area。先用粗粒度写法（areas.build = ["**", "!docs/**", "!*.md"]，读作「除文档外任何改动都算 build」）；只有当不同 job 的输入差别明显、需要分别跳过时才拆细粒度，并用 "@area" 引用复用规则，不要复制路径清单
   - .github/workflows/ci.yml：新增 changes job 调用 HouByte/installer/.github/workflows/reusable-changed-areas.yml@v0.0.6（config 指向 ci/areas.yaml，installer-ref 固定同一个 tag）；给要门控的 job 加 needs: changes 和 job 级 if: ${{ !cancelled() }}；在 job 内对重步骤加步骤级条件：
       if: needs.changes.outputs.areas == '' || fromJSON(needs.changes.outputs.areas || '{}').<area> == true
     注意右值是布尔 true（areas 输出的是 JSON 布尔值），写成 'true' 会让条件恒为假，重步骤永远不会执行
   - 保持 job 名称不变（分支保护的 required check 依赖它）；不要用 job 级跳过让 check 变成 skipped；不要给 on.pull_request 加 paths-ignore
   - 没有命中任何 area 的改动文件（新增目录、新文件类型）会自动触发全量并在日志里告警，这是预期行为，不要因此删掉兜底规则
4. 如需签名/公证：在产品仓库提供签名脚本，读取工作流注入的环境变量（APPLE_CERTIFICATE、APPLE_SIGNING_IDENTITY、APPLE_KEYCHAIN_PASSWORD、APPLE_ID、APPLE_PASSWORD、APPLE_TEAM_ID、APPLE_API_KEY、WINDOWS_CERTIFICATE_PATH、WINDOWS_CERTIFICATE_PASSWORD、AZURE_* 等），在脚本内调用 codesign / notarytool / stapler / signtool 或 Azure Trusted Signing；不得回显或提交密钥
5. 校验：在 installer 仓库运行：
   go run ./cmd/installer validate --manifest <product.yaml 路径>
   go run ./cmd/installer release matrix --manifest <product.yaml 路径> --version 0.0.0
   go run ./cmd/installer ci areas --config <ci/areas.yaml 路径> --base <基线 commit> --root .
   直到没有 schema 或语义错误
6. 如果产品需要应用内更新：再读 installer 仓库的 docs/updater-integration.md，按其中的 helper 协议接入（随包分发 installer helper 与离线 release/product.yaml，使用 installer update --prepare / --events ndjson / --wait-pid / --relaunch / --current-version）。产品只负责分发 helper、编排正常退出、消费事件与启动结果；版本判断与安装事务由 installer 负责。

约束：
- 遵循 product.schema.json，禁止未知字段；不要复制 Flanker 的历史打包脚本或内置安装器到产品仓库
- 不修改共享仓库代码；产品差异只放在 product.yaml、ci/areas.yaml 和产品自己的脚本里
- 完成后汇报：改动文件、生成的 targets 列表、需要的 GitHub secrets 名称、validate/matrix/ci areas 输出、area 与 job 的对应关系、仍需人工完成的事项（如配置凭据、发布权限）
```

手动接入步骤见下一节；完整字段说明见 [产品清单](docs/manifest.md)。

## 接入一个产品

### 1. 提供产品清单

最快的方式是复制 [`templates/product/`](templates/product/README.md) 到产品仓库，再替换产品标识、构建命令和安装路径。清单放在 `release/product.yaml`：

```yaml
schema_version: 1
product:
  id: my-app
  name: My App
  publisher: HouByte
version:
  env: INSTALLER_VERSION
  file: package.json
  path: version
channels:
  - id: stable
    default: true
  - id: beta
    prerelease: true
release_source:
  type: github
  repository: HouByte/my-app
  tag_prefix: v
targets:
  - id: linux-amd64
    os: linux
    arch: amd64
    component: app
    channels: [stable, beta]
    build:
      runner: ubuntu-24.04
      toolchains: [go@1.24.x]
      steps:
        - name: Build
          command:
            - go
            - build
            - -ldflags
            - -X main.version=${version}
            - -o
            - build/app
            - ./cmd/app
      outputs:
        - from: build/app
          to: payload/app
    package:
      format: tar.gz
      entry: app
      artifact: my-app-${version}-linux-amd64.tar.gz
    install:
      root: ~/.local/share/MyApp
      entry: app
      data_dir: ~/.config/my-app
```

清单字段说明见 [产品清单](docs/manifest.md)。

### 2. 调用共享发布工作流

产品仓库只需要一个很薄的调用入口：

```yaml
name: Release

on:
  push:
    tags:
      - 'v*'
  workflow_dispatch:
    inputs:
      version:
        description: Release version without a leading v
        required: true
        type: string

jobs:
  package:
    uses: HouByte/installer/.github/workflows/reusable-release.yml@v0.0.6
    # 可选：把产品仓库的签名/公证 secrets 传给共享工作流；没有则不传
    secrets: inherit
    with:
      manifest: release/product.yaml
      installer-ref: v0.0.6
      version: ${{ github.event_name == 'workflow_dispatch' && inputs.version || '' }}
      dist: release-dist
```

共享工作流会从 tag 或 `version` 输入解析版本，注入 `INSTALLER_VERSION` 和构建命令模板，再根据清单生成目标矩阵，在对应平台 runner 上构建、打包、运行可选的签名/公证阶段、校验产物，并生成更新源或发布包。产品不需要提交版本号。工作流 `uses:` 与 `installer-ref` 应固定到同一个发布 tag（当前为 `v0.0.6`），升级安装器时同步修改。

### 3. 签名、公证与发布（可选但内建支持）

共享引擎已内建签名/公证阶段与安装期校验，但**是否签名、用什么证书、是否强制由产品自己决定**：

- `signing.commands`：payload 打包前执行（签 `.app` / `.exe` 等）；`dmg` / `msi` 原生包阶段已暂存最终产物，可用 `INSTALLER_ARTIFACT`。
- `signing.post_commands`：最终产物生成后、计算哈希前执行，用于 `notarytool submit --wait` + `stapler staple` 或给 DMG/MSI 签名。
- `signing.requires_env` + `signing.required`：凭据环境变量未提供时，`required: false` 自动跳过并记录 `signing.verified: false`，`required: true` 让构建失败。
- `signing.verify`：安装期可选的校验模式（`codesign` / `notarized` / `authenticode`），配置后校验失败即拒绝安装；未配置则跳过。

复用工作流声明了一组全部 `required: false` 的 secrets（Apple 证书 / keychain / 公证凭据 / App Store Connect API key、Windows PFX、Azure Trusted Signing），产品调用时用 `secrets: inherit` 或显式映射传入。工作流只在 runner 临时 keychain/临时目录中导入，结束时由 `if: always()` 清理；凭据不进入共享仓库或产品清单。

发布仍由产品仓库负责：把各目标目录（归档 + `RELEASE.json` + `SHA256SUMS`）和更新 Feed `update-<channel>.json` 作为 GitHub Release assets 上传，供安装器 `--latest` 使用。产品数据库/升级迁移、产品专属冒烟测试与验收同样留在产品仓库。

## 职责边界

| 共享负责 | 产品负责 |
|---|---|
| 产品清单 Schema 与校验 | 产品信息和构建命令 |
| 版本解析、注入、构建矩阵、打包、产物校验 | 产品信息和构建命令 |
| 更新源和发布元数据协议 | GitHub 仓库和发布权限 |
| 安装、更新、修复、回滚、卸载（含 dmg/msi） | 数据迁移和业务冒烟测试 |
| 可复用 CI 工作流（含可选签名/公证 secret 通道） | 签名/公证凭据与开关、签名脚本 |
| 签名阶段钩子与安装期可选签名校验 | 是否签名、签名身份、是否强制 |

## 文档

- [整体架构](docs/architecture.md)
- [产品清单](docs/manifest.md)
- [安装生命周期](docs/lifecycle.md)
- [发布协议](docs/release-protocol.md)
- [CI 与发布流程](docs/release-pipeline.md)
- [CI 改动裁剪](docs/ci.md)
- [新产品接入](docs/product-onboarding.md)
- [应用更新对接](docs/updater-integration.md)

## 许可

[MIT License](LICENSE)
