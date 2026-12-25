# Flanker 产品清单

本目录是 Flanker 接入统一安装与发布平台的唯一配置入口。

- `product.yaml`：Flanker 的构建目标、产物命名、安装路径、数据目录、渠道和发布来源（当前为 GitHub Releases）。
- 产品仓库：`https://github.com/HouByte/flanker`
- 首个阶段覆盖：macOS universal 桌面端、Windows amd64 桌面端、Linux amd64 独立服务。
- 应用内引导更新、进度事件和 helper 重启对接：[updater-integration.md](../../docs/updater-integration.md)。

## 迁移顺序

1. Flanker 仓库增加对本仓库复用发布工作流的调用。
2. 在 Flanker 仓库准备 `release/product.yaml`，或直接复用本仓库 `products/flanker/product.yaml` 作为参考基线。
3. 保留 Flanker 现有 `scripts/package-release.sh` 作为临时构建适配器。
4. 由 Flanker 产品环境完成签名、公证和发布权限配置。
5. 把 Flanker 的真实冒烟测试接入发布后校验。
6. 由统一安装器替换 Flanker 当前内置安装器，再移除发布脚本中的通用打包逻辑。

迁移完成后，Flanker 作为第一个完整接入样本，可以将其稳定配置提炼为新产品模板。安装器本身不读取 Flanker 的业务数据库，也不执行 Flanker 的业务迁移；产品数据保留和数据兼容性由 Flanker 自己负责。
