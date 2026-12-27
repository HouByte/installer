# CI 改动裁剪

## 目的

只改文档、注释或不参与构建的文件时，CI 没有必要重编译、重打包、重跑冒烟。共享仓库提供一套通用的「改动区域（area）」机制：

- 产品仓库只声明一份 area 配置：哪个 area 由哪些路径决定。
- 共享实现负责比较基线与当前提交，输出每个 area 是否被改动。
- CI 按 area 跳过无关的重任务，重任务本身不受影响。

机制只影响 CI 调度，不影响发布产物、校验规则和安装生命周期。

## 组成

| 组件 | 位置 | 归属 |
| --- | --- | --- |
| area 配置 | 产品仓库，例如 `ci/areas.yaml` | 产品 |
| 比较与分类 | `installer ci areas`（`internal/ci`） | 共享 |
| 可复用工作流 | `.github/workflows/reusable-changed-areas.yml` | 共享 |
| 共享仓库自身的 area 配置 | `.github/ci-areas.yaml` | 共享 |

## area 配置

推荐从粗粒度开始，只排除确定不影响构建的路径：

```yaml
areas:
  build:
    - "**"
    - "!docs/**"
    - "!*.md"
```

读作「除 `docs` 目录和仓库根目录的 md 文件外，任何改动都算 `build`」。

需要按 job 细分时，用 `@area` 复用规则，不要复制清单：

```yaml
areas:
  backend:
    - "internal/**"
    - "cmd/**"
    - "*.go"
    - "go.mod"
  frontend:
    - "frontend/**"
  docs:
    - "docs/**"
    - "*.md"
  desktop:
    - "@backend"
    - "@frontend"
    - "wails.json"
    - "build/**"
```

### 匹配语法

- `*` 匹配单个路径段内的任意字符。
- `?` 匹配单个路径段内的一个字符。
- `**` 匹配零个或多个路径段，`docs/**` 覆盖 `docs/a.md` 和 `docs/a/b.md`。
- `!pattern`：排除。同一 area 内按声明顺序逐条匹配，最后命中的规则生效（与 `.gitignore` 相同），所以 `**` 之后写 `!docs/**` 就能表达「除 docs 外都算」；被排除的路径还可以用后面的正向规则重新包含。
- `@area`：展开另一个 area 的规则（递归展开）。被引用的 area 必须存在，且不能循环引用。

### 未归类路径

改动文件如果没有命中任何 area 的任何规则（包括排除规则），算「未归类」：

- 所有 area 一律置为 `true`，CI 按全量执行。
- stderr 打印 warning，`--json` 与 `--github-output` 里列出未归类的文件。

这样新增目录、新增文件类型时，默认结果是「多跑一次」，不会悄悄跳过验证。确认它确实与构建无关后，把它归进某个 area（例如 `docs`）或写一条排除规则即可。

约束：

- area 名字只允许小写字母、数字、`-`、`_`，且不能以数字开头。
- 每个 area 至少声明一条路径规则；`!` 和 `@` 后面必须是非空路径或 area 名。
- area 定义属于产品。共享仓库不内置任何产品目录名、文件名或构建目标。

## 命令行

```sh
installer ci areas --config ci/areas.yaml --base <base-sha> [--root <repo>] [--head <ref>] [--json] [--github-output]
```

`--github-output` 输出固定键名，可以直接追加到 `$GITHUB_OUTPUT`：

```
areas={"backend":false,"docs":true}
changed=true
unclassified=[]
area_backend=false
area_docs=true
```

- `areas`：全部 area 的 JSON 映射，适合在表达式里用 `fromJSON` 读取。
- `area_<名字>`：单个 area 的布尔值，适合声明成 step output 后直接引用。
- `changed`：比较范围内是否存在任何改动文件。
- `unclassified`：没有命中任何规则的改动文件列表；非空时所有 area 已被置为 `true`。

不带 `--github-output` 时输出人类可读摘要；`--json` 输出完整报告（基线、头提交、改动文件、各 area 结果与未归类文件）。

## 产品仓库用法

### 方式一：调用共享工作流

```yaml
jobs:
  changes:
    uses: HouByte/installer/.github/workflows/reusable-changed-areas.yml@v0.0.7
    with:
      config: ci/areas.yaml
      installer-ref: v0.0.7

  desktop:
    name: Desktop packaging
    needs: changes
    if: ${{ !cancelled() }}
    runs-on: macos-15
    steps:
      - uses: actions/checkout@v7
      - name: Package desktop app
        if: needs.changes.outputs.areas == '' || fromJSON(needs.changes.outputs.areas || '{}').desktop == true
        run: ./scripts/package-release.sh macos
```

共享工作流会 checkout 调用方仓库与安装器仓库，解析基线（默认取 pull request 的 base commit），再输出两个结果：

- `areas`：area 名称到布尔值的 JSON 映射。
- `changed`：是否存在改动文件。

`uses:` 与 `installer-ref` 应固定到同一个发布 tag（当前为 `v0.0.7`），升级安装器时同步修改。

### 方式二：产品自己调用安装器

不需要额外工作流时，产品可以直接运行安装器：

```yaml
      - name: Detect changed areas
        id: detect
        env:
          BASE_SHA: ${{ github.event.pull_request.base.sha }}
        run: |
          go run github.com/HouByte/installer/cmd/installer@v0.0.7 ci areas \
            --config ci/areas.yaml --root . --base "$BASE_SHA" \
            --github-output >> "$GITHUB_OUTPUT"
        # outputs:
        #   backend: ${{ steps.detect.outputs.area_backend }}
```

随后按静态 step output 门控，不需要解析 JSON：

```yaml
      - name: Run backend tests
        if: steps.detect.outputs.backend == 'true'
        run: make test
```

## 门控位置

- **步骤级门控（推荐）**：job 仍然运行并上报成功。分支保护把该 job 列为 required check 时，check 状态保持 success，不会变成 skipped。
- **布尔值别写成字符串**：`areas` 输出的是 JSON 布尔值，比较时右边写 `true`；写成 `'true'` 会恒为假，重步骤永远不执行。step output（`area_<名字>`）才是字符串，那种场景用 `== 'true'`。
- **job 级门控**：整个 job 变成 skipped。分支保护要求该 check 时要先确认 skipped 的语义，或者给 job 加 `if: ${{ !cancelled() }}`（依赖失败时仍执行，取消时不执行）并把重步骤放在步骤级条件里。
- **检测不可用时按全部执行处理**：条件写成 `needs.changes.outputs.areas == '' || fromJSON(needs.changes.outputs.areas || '{}').<area> == true`。输出为空说明检测没有产出结果，此时条件为真，重任务照常执行。两个分支都能安全求值，不会因为 JSON 解析失败而误判。

## 失败策略

- 基线无法解析（不是 pull request、缺少 base sha、`git diff` 失败）时，安装器把全部 area 置为 `true`，在 stderr 打印 warning，退出码仍为 0。宁可多跑，不漏跑。
- 改动文件未归类时同样把全部 area 置为 `true` 并告警，退出码 0。
- area 配置缺失、无法解析或非法（未知引用、循环引用、空规则）时是硬错误，退出码非 0，CI 直接失败。
- 共享实现不吞掉 git 错误信息，warning 里包含原始错误。

## 边界

- area 规则由产品定义，共享仓库只提供比较、匹配和输出机制。
- 机制不改变发布产物格式、校验规则和事务语义。
- 共享仓库自己的 CI 用同一套机制（`.github/ci-areas.yaml`），跨平台编译只在 Go 代码变化时执行。Windows 平台测试随 PR CI 执行；受 GitHub 托管 macOS runner 可用性影响的完整 macOS 测试由独立的 `.github/workflows/macos-platform.yml` 每周定时和手动执行，不阻塞 PR 门禁。
