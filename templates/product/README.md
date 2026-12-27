# 产品模板

复制本目录到新产品仓库，再按下面顺序替换：

1. 修改 `release/product.yaml` 中的 `product`、`release_source.repository`、目标平台和安装路径。
2. 版本默认从发布 tag 或 `version` 输入解析，并注入 `INSTALLER_VERSION`；构建命令可以用 `${version}` 模板把版本写入产物，不要提交版本号。
3. 如果产品自己的 JSON/YAML 文件（例如 `package.json` 或 `wails.json`）也需要版本，在 `version` 中同时声明 `file` 和 `path`，共享构建会在构建步骤期间临时写入并恢复。
4. 把 `build.steps` 替换为产品实际构建命令，并调整 `build.outputs`、`package` 和 `install`。
5. 保留 `.github/workflows/release.yml`，它只调用共享发布工作流。
6. 在产品和产品环境中配置签名、公证、GitHub Release 权限和产品专属测试。
7. 可选：把 `ci/areas.yaml` 复制到产品仓库并按自己的目录结构改写，再按 [CI 改动裁剪](https://github.com/HouByte/installer/blob/main/docs/ci.md) 接上共享的改动检测，让只改文档的提交跳过重编译和重打包。

复制后先运行：

```sh
go run github.com/HouByte/installer/cmd/installer@v0.0.1 validate --manifest release/product.yaml
INSTALLER_VERSION=0.1.0 go run github.com/HouByte/installer/cmd/installer@v0.0.1 release matrix --manifest release/product.yaml
```

模板固定到发布 tag `v0.0.1`；升级安装器时同步更新 `uses:`、`installer-ref` 和 `go run` 的版本。签名、公证和 GitHub Release 上传始终留在产品仓库自己的受控 job 中。
