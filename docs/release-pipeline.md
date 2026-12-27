# CI 与发布流程

## 本仓库 CI

`.github/workflows/ci.yml` 在 pull request 和 push 上执行：

- JSON Schema 文件语法检查
- Go 格式、vet、测试和 race 测试
- 产品清单严格加载与语义校验
- CLI 构建
- 使用临时目录验证安装、升级、修复、回滚、卸载事务
- 秘密扫描与仓库卫生检查
- Windows 平台测试

GitHub 托管的 `macos-15` runner 偶尔会长时间没有实例可分配。为避免平台容量问题把 PR 检查永久留在 queued 状态，macOS 测试放在独立的 `.github/workflows/macos-platform.yml`，每周定时并支持手动执行；它保留完整的 `go test ./...` 覆盖，但不参与 PR 合并门禁。常规 CI 仍通过 Darwin 交叉构建验证 macOS 二进制可编译。

## 可复用工作流

除发布工作流外，共享仓库还提供 `reusable-changed-areas.yml`：按产品仓库声明的 area 配置比较基线，输出每个 area 是否被改动，用于跳过与本次改动无关的重编译、重打包任务。用法见 [CI 改动裁剪](ci.md)。

`.github/workflows/reusable-release.yml` 设计为产品仓库的薄入口，流程如下：

```text
读取 product.yaml
  → 统一解析版本：version 输入 / tag / manifest 默认值
  → 校验 SemVer；输入版本与 tag 同时存在时必须一致
  → 生成目标矩阵（所有目标共用同一个解析版本）
  → 每个目标在对应 runner 上执行 manifest.build.steps
      注入 INSTALLER_VERSION、展开构建命令模板、临时同步版本文件
  → 复制 build.outputs 到 payload/
  → 生成规范化归档
  → 写入 RELEASE.json / SHA256SUMS
  → 上传目标产物（签名由产品环境负责）
  → 汇总并按解析版本校验所有目标
  → 有 release_source（当前为 GitHub）或 base URL 时生成 update-<channel>.json
  → 都没有时执行 release seal
  → 重新 verify
```

版本解析只在 `plan` job 执行一次，并通过 job output 传给所有构建和最终校验步骤。产品配置只声明 `product.yaml` 中的 version 来源/版本文件和构建命令，不需要自己解析 tag、比较版本或维护发布脚本。

复用工作流接收可选的签名 / 公证 secret（Apple Developer ID 证书与公证凭据、Windows 证书、Azure Trusted Signing 凭据），全部为 `required: false`：产品通过 `secrets: inherit` 或显式映射提供时，`build` job 会导入证书并把环境传给 `release build` 的签名阶段；未提供时由清单的 `signing.requires_env` / `required` 决定跳过还是失败。工作流不保存任何产品凭据，也不默认发布 GitHub Release。默认的复用工作流只请求 `contents: read`，在共享 runner 上完成构建、打包、封存和校验；需要签名凭据的步骤放在产品仓库自己的受控环境中。当前内置发布来源为 GitHub Releases，后续来源通过 provider 扩展。产品仓库的调用入口负责：

1. 调用复用工作流，传入 `manifest` 路径；tag 发布会自动解析 tag 中的版本，手动触发可传 `version`。
2. 在受控环境执行产品签名 / 公证，把已签名产物交给共享校验步骤。
3. 使用产品仓库自己的 `GITHUB_TOKEN` 或发布权限创建 GitHub Release，并上传各目标归档和 `update-<channel>.json`。这样安装器 `--latest` 可以直接从 GitHub 发现新版本。

这样共享的是流程和引擎，不是产品发布权限。

## Flanker 接入路径

第一阶段产品仓库只增加：

```text
.github/workflows/release.yml   调用 HouByte/installer 的复用工作流
release/product.yaml            Flanker 产品仓库中的唯一产品清单
```

Flanker 现有 `scripts/package-release.sh` 和内置安装器暂时作为迁移期适配入口使用。迁移完成后，发布脚本和打包能力进入共享发布引擎，安装与维护进入统一安装器，Flanker 仓库只保留构建、签名、迁移和产品冒烟测试。届时可将 Flanker 的稳定组合提炼为完整产品模板。

第一阶段验证矩阵：

- macOS universal：Wails `.app` 构建、签名/公证（由 Flanker 环境完成）、DMG 产物与更新元数据、启动冒烟。
- Windows amd64：Wails 可执行文件构建、Authenticode 签名（由 Flanker 环境完成）、MSI 产物与更新元数据、启动冒烟。
- Linux amd64：Flanker server 构建、服务和备份/恢复冒烟。

真正涉及系统级目录、卸载注册表和驱动服务的测试，不在普通 GitHub runner 上直接改宿主环境，而是放进临时目录或受控虚拟机。

## 发布失败处理

- 清单或 Schema 校验失败：不启动构建。
- 任一目标构建或校验失败：默认不发布 Release。
- 哈希或元数据不一致：失败关闭，不覆盖旧 Feed。
- 产物上传失败：保留已成功目标供排查，不生成最终 Feed。
- 发布后校验：核对 Release 附件名、大小、SHA-256 和 Feed 中的 URL。
