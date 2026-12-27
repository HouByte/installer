# Schema

- `product.schema.json`：产品仓库 `release/product.yaml` 的声明式合同。
- `release.schema.json`：每个发布目标的 `RELEASE.json` 合同。
- `update-feed.schema.json`：`update-<channel>.json` 更新源合同。
- `prepared-release.schema.json`：`update --prepare` 写出的已校验缓存元数据。
- `update-event.schema.json`：helper 标准输出的 NDJSON 事件合同。
- `update-result.schema.json`：helper 留给下次应用启动读取的更新结果合同。

Schema 只约束结构、类型和基础格式；唯一性、路径归一化、归档安全、平台组合和事务约束由 Go 校验器补充。修改字段时必须同时更新 Schema、Go 结构、测试和对应文档。
