# Schema

- `product.schema.json`：`products/<id>/product.yaml` 的声明式合同。
- `release.schema.json`：每个发布目标的 `RELEASE.json` 合同。
- `update-feed.schema.json`：`update-<channel>.json` 更新源合同。

Schema 只约束结构、类型和基础格式；唯一性、路径归一化、归档安全、平台组合和事务约束由 Go 校验器补充。修改字段时必须同时更新 Schema、Go 结构、测试和对应文档。
