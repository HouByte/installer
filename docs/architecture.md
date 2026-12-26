# 整体架构

## 目标

Installer 是 HouByte 产品共用的安装器与发布基础设施。它把产品差异压缩到一份受 Schema 约束的 `product.yaml`，把安装、升级、修复、回滚、卸载和发布校验收敛为共享协议。

安装器使用 Go 实现，是为了生成小体积、跨平台、少依赖的单文件工具。目标产品可以是 Go、Rust、Node、Python、Wails、Electron、Tauri、CLI 或后台服务，不需要采用安装器的实现语言。

## 分层

```text
产品仓库
  product.yaml
  产品源码 / 构建命令 / 产品专属测试 / 签名凭据
        │
        ▼
通用合同层
  schemas/product.schema.json
  schemas/release.schema.json
  schemas/update-feed.schema.json
        │
        ├── 发布引擎：matrix / build / package / finalize / verify
        ├── 来源适配：GitHub Releases（内置）/ 后续 provider
        └── 生命周期引擎：install / update / repair / rollback / uninstall
        │
        ▼
平台适配层
  OS 路径、文件权限、归档格式、后续原生包适配器
```

## 共享与隔离

共享的是流程、数据格式和事务实现：

- 版本解析、注入与一致性检查
- 已发布版本与更新源发现（当前内置 GitHub Releases）
- 构建矩阵
- 产物目录与命名
- 规范化归档打包
- `RELEASE.json`、`SHA256SUMS`、更新 Feed
- 事务式安装、升级、修复、回滚和卸载
- 校验失败时 fail-closed 的行为
- 可复用的 CI 工作流

不共享的是产品资产和业务实现：

- 签名证书、私钥、公证凭据
- 产品 GitHub Release 写权限
- 数据迁移脚本
- 产品专属冒烟测试和业务验收逻辑
- 产品图标、许可证和第三方声明

共享工作流可以“调用”产品环境里的凭据，但不能把凭据复制到本仓库或写成默认值。凭据作用域必须仍是产品仓库或产品环境。

## 产品清单

产品清单是产品接入的唯一配置入口，由各产品仓库以 `release/product.yaml` 提供；本仓库只保留 `templates/` 和 `tests/fixtures/` 下的通用示例。所有清单一律由 `schemas/product.schema.json` 校验，并由 Go 运行时再做语义校验。

清单可以声明：

- 产品标识、名称、发布者、Bundle ID
- 构建版本的文件或环境变量来源
- 发布来源（当前 GitHub Releases）
- 目标平台、架构、组件
- 构建 runner、工具链和 argv 步骤
- 构建输出到 `payload/` 的映射
- 打包格式、归档命名和安装入口
- 安装根目录、数据目录和渠道
- 可选签名步骤

命令必须是 argv 数组，例如 `["go", "build", "-trimpath", "./cmd/server"]`。通用代码不拼接 shell 字符串，也不把环境变量直接插入命令文本。

## 发布协议

每个目标产物周围固定生成：

```text
dist/<target-id>/
  <artifact>.zip 或 .tar.gz
  RELEASE.json
  SHA256SUMS
dist/SHA256SUMS
dist/update-<channel>.json
```

`RELEASE.json` 描述产品、组件、版本、目标平台、归档哈希、入口、提交信息和可选签名状态。`SHA256SUMS` 固定归档和元数据。更新 Feed 把多个目标汇总为一条渠道更新记录。

安装器只接受已校验的归档和显式 SHA-256。远端下载必须使用 HTTPS，并最终由产品签名或受信任的更新源提供真实性。

## 生命周期引擎

生命周期引擎以“版本缓存 + 安装根目录 + 状态文件”为核心：

- 版本缓存保存已校验、已解包的 payload，支持离线修复和回滚。
- 安装根目录只包含产品 payload，不混入状态或数据。
- 安装和升级先在安装根目录旁创建暂存目录，再通过恢复日志执行交换。
- 用户数据目录与安装目录分离，普通升级和卸载默认不触碰数据。
- 回滚使用本地版本缓存，不依赖网络。

完整状态机见 [lifecycle.md](lifecycle.md)。

## 扩展边界

新增归档格式、原生安装包或系统集成时，应扩展接口而不是在产品分支里堆条件：

- 归档适配器：负责安全解包、元数据检查和可选的平台校验。
- 系统集成适配器：负责快捷方式、协议注册、文件关联、后台服务登记。
- 签名验证适配器：负责 Windows Authenticode、macOS codesign / notarization、其他平台签名验证。

当前实现 `zip`、`tar.gz`、`dmg` 和 `msi`：前两者与 `dmg` 解包后复用目录级暂存替换事务；`msi` 委托 `msiexec` 执行原生生命周期。PKG、NSIS 等其余原生格式作为后续适配器接入，复用同一份清单和元数据协议。签名与公证能力通过清单 `signing` 阶段钩子和安装期可选校验内建在共享引擎中，凭据由产品 CI 提供。

## 模板与 Flanker 迁移

`templates/product/` 是新项目的最小复制模板；它只包含产品清单、构建时版本注入示例和薄的发布工作流，不复制共享引擎。

Flanker 当前的 `scripts/package-release.sh` 和内置安装器按迁移期资产处理：

1. 先由共享发布工作流接管构建、打包、校验和 GitHub 更新源。
2. 再由统一安装器接管安装、更新、修复、回滚和卸载。
3. Flanker 稳定后，将其经过实际验证的产品组合提炼为更完整的产品模板。

模板始终消费同一份 `product.yaml` Schema、发布协议和生命周期引擎，不形成第二套实现，也不携带签名密钥或业务迁移逻辑。
