# 产品模板

复制本目录到新产品仓库，再按下面顺序替换：

1. 修改 `release/product.yaml` 中的 `product`、`release_source.repository`、目标平台和安装路径。
2. 修改 `version.json` 的内容，或把 `version` 改为产品已有的版本文件。
3. 把 `build.steps` 替换为产品实际构建命令，并调整 `build.outputs`、`package` 和 `install`。
4. 保留 `.github/workflows/release.yml`，它只调用共享发布工作流。
5. 在产品和产品环境中配置签名、公证、GitHub Release 权限和产品专属测试。

复制后先运行：

```sh
go run github.com/HouByte/installer/cmd/installer@main validate --manifest release/product.yaml
go run github.com/HouByte/installer/cmd/installer@main release matrix --manifest release/product.yaml
```

模板中的 `@main` 只是默认值；生产项目应固定到发布 tag。签名、公证和 GitHub Release 上传始终留在产品仓库自己的受控 job 中。
