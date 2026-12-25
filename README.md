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

# 也可以直接使用发布目录里的 RELEASE.json
./bin/installer install --manifest product.yaml \
  --release release-dist/linux-amd64/RELEASE.json

./bin/installer repair  --manifest product.yaml
./bin/installer rollback --manifest product.yaml
./bin/installer status  --manifest product.yaml
./bin/installer uninstall --manifest product.yaml
```

本地测试或 CI 验证可以加 `--state-dir /tmp/installer-test`，避免使用真实安装目录和数据。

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
    uses: HouByte/installer/.github/workflows/reusable-release.yml@main
    with:
      manifest: release/product.yaml
      version: ${{ github.event_name == 'workflow_dispatch' && inputs.version || '' }}
      dist: release-dist
```

共享工作流会从 tag 或 `version` 输入解析版本，注入 `INSTALLER_VERSION` 和构建命令模板，再根据清单生成目标矩阵，在对应平台 runner 上构建、打包、校验产物，并生成更新源或发布包。产品不需要提交版本号。生产环境建议把 `@main` 固定为发布 tag。

### 3. 在产品环境完成签名和发布

以下内容留在产品仓库和产品环境中，不进入共享仓库：

- Windows 签名证书、macOS Developer ID 和公证凭据
- GitHub Release 写权限
- 产品数据库和升级迁移
- 产品专属冒烟测试与验收

共享工作流只读取产品清单和构建产物；产品仓库在自己的受控 job 中完成签名，把各目标归档和 `update-<channel>.json` 作为 GitHub Release assets 上传，供安装器 `--latest` 使用。

## 职责边界

| 共享负责 | 产品负责 |
|---|---|
| 产品清单 Schema 与校验 | 产品信息和构建命令 |
| 版本解析、注入、构建矩阵、打包、产物校验 | 产品信息和构建命令 |
| 更新源和发布元数据协议 | GitHub 仓库和发布权限 |
| 安装、更新、修复、回滚、卸载 | 数据迁移和业务冒烟测试 |
| 可复用 CI 工作流 | 签名、公证和产品专属配置 |

## 文档

- [整体架构](docs/architecture.md)
- [产品清单](docs/manifest.md)
- [安装生命周期](docs/lifecycle.md)
- [发布协议](docs/release-protocol.md)
- [CI 与发布流程](docs/release-pipeline.md)
- [新产品接入](docs/product-onboarding.md)
- [应用更新对接](docs/updater-integration.md)

## 许可

[Apache License 2.0](LICENSE)
