# 新产品接入

## 快速接入提示词

README 的“快速接入提示词”一节提供了一段可直接粘贴给产品仓库 AI 编码助手的提示词，覆盖清单、工作流、CI 改动裁剪、可选签名/公证脚本、校验步骤，以及可选的应用内更新接入。

## 最小接入步骤

1. 复制 `templates/product/` 到产品仓库，替换 `sample-app`、构建命令、安装路径和数据目录；清单放在 `release/product.yaml`。
2. 填写产品身份、版本来源（默认使用 tag/`INSTALLER_VERSION` 注入）、`release_source`（当前使用 GitHub）、渠道、目标平台、构建步骤、输出映射、安装路径和数据目录。
3. 用 Schema 和 CLI 校验清单：

```sh
go run ./cmd/installer validate --manifest /path/to/product/release/product.yaml
go run ./cmd/installer version --manifest /path/to/product/release/product.yaml --root /path/to/product
go run ./cmd/installer release matrix --manifest /path/to/product/release/product.yaml
```

4. 保留模板中的薄工作流，引用本仓库的复用发布工作流。
5. 按仓库目录结构写一份 `ci/areas.yaml`，并用 `reusable-changed-areas.yml` 门控 CI 中的重任务，让只改文档的提交跳过重编译和重打包；细节见 [CI 改动裁剪](ci.md)。
6. 在产品仓库自己的环境中配置签名、公证和发布凭据。
7. 先跑一组临时目录生命周期测试，再启用真实系统集成测试。

## 禁止事项

- 不要在通用代码中增加按产品 ID 分支的逻辑。
- 不要把产品签名密钥、公证凭据或 GitHub token 放进本仓库。
- 不要把业务数据迁移脚本塞进通用安装事务。
- 不要把 Flanker 当前的 `scripts/package-release.sh` 或内置安装器复制到新产品；它们是迁移期资产。
- 不要在产品仓库复制一套发布元数据生成和哈希校验脚本。
- 不要用字符串拼接 shell 命令代替清单里的 argv 命令。

## 接入完成标准

- 清单通过 Schema 与 CLI 语义校验。
- 同一份清单能生成发布矩阵、规范化产物和更新 Feed（GitHub 来源为主，其他来源通过 provider 扩展）。
- 安装器能验证哈希、完成安装、覆盖升级、修复、回滚和卸载。
- 升级保留用户数据，`--purge-data` 才删除数据目录。
- 签名和公证由产品环境完成，通用工作流可验证结果但不持有密钥。
- 产品仓库没有复制通用发布脚本。
