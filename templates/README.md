# Templates

模板是统一清单和发布协议的**消费方**，不是第二套实现。

- `product/`：新项目的最小起始模板，包含 `release/product.yaml`、`version.json` 和薄的发布工作流。
- `products/flanker/`：第一个真实产品参考清单。Flanker 当前的 `scripts/package-release.sh` 和内置安装器属于迁移期资产，待替换为共享发布流程和安装器后，再将稳定部分提炼为更完整的模板。

模板不得包含产品签名密钥、公证凭据、GitHub token、业务数据库迁移或产品专属冒烟逻辑。
