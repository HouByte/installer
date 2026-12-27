# 应用更新对接

本文说明产品应用如何接入统一发布器与安装器，重点区分两类能力：

- **外部安装器更新**：用户先退出应用，再运行 `installer update`。当前已经可用。
- **应用内引导更新**：安装器提供预下载、NDJSON 事件、等待应用退出、暂存替换、重启和结果回传协议；产品应用负责展示更新、确认退出并接入该协议。

## 当前支持矩阵

| 能力 | 当前状态 |
|---|---|
| 清单驱动构建、打包、校验 | 已支持 |
| GitHub Release 更新源 `update-<channel>.json` | 已支持 |
| 外部 CLI `installer update --latest` | 已支持 |
| 下载、校验、暂存替换、回滚、修复、卸载 | 已支持 |
| 安装器 NDJSON 进度事件 | 已支持；应用内展示由产品接入 |
| 预下载并通知应用“更新已准备好” | 已支持 (`update --prepare`) |
| helper 等待应用退出、替换后重启 | 已支持 (`--wait-pid`、`--relaunch`) |
| 重启后向应用回传更新结果 | 已支持 (`update-result.json`) |
| 应用提供当前运行版本，安装器统一决策 | 已支持 (`--current-version`) |
| 已是最新版本 | 已支持 (`update.not_available`，`--latest` 的普通与 `--prepare` 模式) |
| Windows Restart Manager 外部更新兜底 | 未实现，见第 6 步 |
| macOS codesign / Windows Authenticode 校验 | 可选启用（清单 `signing.verify`）；未配置时跳过 |

当前 Flanker 项目自身也还没有接入应用内 updater；它现有的发布脚本和内置安装器仍按迁移期资产处理。

## 职责划分：应用自己实现什么

### 应用仓库自己实现

以下内容属于 Flanker 业务和产品环境，共享安装器不应替应用决定：

- **更新入口和交互**：检查更新按钮/自动检查策略、更新说明、下载进度、错误提示、保存工作和重启确认。
- **应用内 updater 适配层**：找到并启动 helper、读取 helper 的 NDJSON 事件、把进度转发为 Wails events、读取启动后的 `update-result.json`。
- **正常退出编排**：在确认更新后停止接收新操作，调用已有 `App.shutdown` / `core.Shutdown`，并在退出前确保 helper 已启动并持久运行。
- **helper 与清单分发**：把对应平台的 `installer` helper 和离线可用的 `release/product.yaml` 放进应用安装包/资源目录，并复制到安装目录之外再执行。
- **产品生命周期细节**：Flanker 数据库迁移、schema 兼容性检查、Todo/Connector/后台任务的有序停止、重启恢复。
- **产品专属测试**：安装、覆盖更新、保存后重启、更新失败回滚、Windows 文件锁、产品冒烟测试。
- **签名与发布凭据**：macOS Developer ID/公证、Windows 签名证书、GitHub Release 写权限。

### 应用只使用、不自己实现

以下由统一安装器和发布平台提供，Flanker 只调用：

- 产品清单 Schema 和语义校验。
- 构建矩阵、规范化打包、`RELEASE.json`、`SHA256SUMS`、更新 Feed。
- 从 GitHub Release 发现版本、下载归档、SHA-256 校验。
- 安全解包、版本缓存、暂存替换、journal 恢复、回滚、修复和卸载。
- 可复用发布工作流和对发布产物的校验。
- 读取并校验当前运行版本事实，比较 feed 最新版本与当前版本，并决定继续更新、正常结束还是拒绝更新。

### 共享平台提供的 helper 协议

下面这些由安装器实现，Flanker 通过命令、NDJSON 和结果文件使用：

- `prepare` / 预下载并校验，返回准备好的 release 元数据。
- `--current-version` 输入协议与安装器内的统一版本决策。
- `update.progress` 等 NDJSON 进度事件回调。
- `--wait-pid`、超时中止、`--relaunch` 和 `update-result.json` 写入。

Windows Restart Manager 只用于外部直接运行 `installer update` 时发现运行中的产品进程；应用内 helper 仍以 Flanker 正常退出、helper 等待 PID 为主路径，不依赖它。

## Flanker 已有的退出基础

Flanker 桌面端已经具备正常关闭的基础：

- `internal/desktop/app.go` 在 Wails 配置中设置 `OnShutdown: app.shutdown`。
- `App.shutdown` 会停止后台任务、关闭本地能力，并以 5 秒超时调用 `core.Shutdown`。
- `core.Shutdown` 会停止 worker 并关闭 SQLite。
- Wails 运行时提供 `runtime.Quit` 和前端 `Quit()` 退出入口。
- 独立 server 也有 HTTP graceful shutdown。

因此，应用更新应优先采用“Flanker 主动正常退出”，而不是让安装器强杀进程。这样 SQLite、事件流和后台 worker 都有机会有序关闭，也能避免 Windows 上运行中 exe 被锁导致替换失败。

## 目标架构

```text
Flanker UI
  │  检查更新 / 显示进度 / 确认重启
  ▼
Flanker backend ── 启动 helper，读取 NDJSON 事件
  │
  ├─ update.available
  ├─ update.not_available
  ├─ update.progress
  ├─ update.ready
  └─ update.error
  │
  ▼
updater helper（稳定目录中的独立进程）
  │  等待 Flanker PID 退出
  ├─ 下载到版本缓存并校验 SHA-256
  ├─ 暂存替换安装目录
  ├─ 失败时保留或恢复旧版本
  ├─ 先写 update-result.json
  └─ 成功重启新版本 / 退出后失败重启旧版本
        │
        ▼
Flanker 启动时读取 update-result.json 并提示结果
```

### helper 的位置

helper 不能放在即将被替换的安装目录里：

- Windows：放在 `%LOCALAPPDATA%\Flanker\updater\`（或应用状态目录）。
- macOS：放在 `~/Library/Application Support/Flanker/updater/` 或临时目录。
- Linux：放在 `${XDG_STATE_HOME:-~/.local/state}/Flanker/updater/`。

Flanker 打包时应携带对应平台的 `installer` helper，并携带一份离线可用的 `release/product.yaml`。helper 必须能在 Flanker 退出后独立运行，不能依赖 Flanker 进程内状态。

### 执行流程

1. Flanker 启动后或用户点击“检查更新”时，由 helper 检查 `release_source`。
2. helper 下载目标归档到版本缓存并校验 SHA-256，期间输出进度事件。
3. 校验成功且 payload 准备好后，helper 输出 `update.ready`，带上版本、归档哈希和准备好的 update 元数据路径。
4. Flanker 显示“发现新版本/已下载，准备更新”，用户确认保存工作并重启。
5. Flanker 启动 helper，传入当前 PID、准备好的 release、等待超时、重启路径和结果文件路径。
6. Flanker 通过正常关闭流程退出。
7. helper 等待 Flanker 进程完全退出；超时则不替换，也不启动第二个实例，并让仍然运行的 Flanker 接收错误事件。
8. helper 使用现有版本缓存和暂存替换事务完成更新；失败时保留或恢复旧版本，先写失败结果，再通过 `--relaunch` 重新启动旧版本，让用户能看到失败原因。
9. 成功后 helper 先写结果，再通过 `--relaunch` 启动新版本。
10. 新启动的 Flanker 读取结果文件，显示“已更新到 x.y.z”或失败原因。

## helper 接口

```sh
# 预下载并校验，输出 NDJSON 事件
installer update --manifest release/product.yaml \
  --latest --channel stable --prepare \
  --current-version <app-running-version> --events ndjson

# 应用退出后执行替换并重启
installer update --manifest release/product.yaml \
  --release <prepared-release.json> --wait-pid <pid> \
  --wait-timeout 30s --relaunch <flanker-app-path> \
  --result-file <update-result.json> --events ndjson
```

`--prepare` 会下载归档、校验大小与 SHA-256、安全解包、写入版本缓存，并在配置签名校验时提前验证签名；它不会改动现有安装。成功后事件流包含 `update.ready`，其中的 `release` 是私有的 prepared release 元数据文件，结构由 `schemas/prepared-release.schema.json` 约束。普通 `--release RELEASE.json` 仍用于发布目录里的标准发布元数据。

### 当前运行版本与版本决策

应用内 updater 通过 `--current-version` 把应用实际正在运行的版本交给安装器，例如：

```sh
installer update --manifest release/product.yaml \
  --latest --channel stable --prepare \
  --current-version 0.0.3 --events ndjson
```

职责边界如下：

- 产品应用只提供“当前运行的是哪个版本”这一事实；它不比较版本大小，也不决定是否更新。
- 安装器读取 installer state，核对应用提供的事实与 state，使用统一的 SemVer 规则比较 feed 最新版本和当前版本，并决定后续行为。
- `--current-version` 使用不带 `v` 前缀的严格 SemVer 2.0.0。非法值（包括空字符串）发出 `update.error`，错误码为 `invalid_current_version`，退出码非零；安装器不查询 feed 或归档，也不发 `update.available` 或 `update.ready`。
- `--current-version` 只允许与 `--latest` 一起使用。与 `--release`、显式 `--version` / `--archive` / `--sha256` 或 helper 模式组合时按 usage error 失败，退出码为 2，不查询 feed 或归档。

安装器按以下规则处理 installer state：

1. 有 state 且传入 `--current-version`：两者必须逐字一致。一致时使用该版本做比较；不一致时发出 `installed_version_mismatch`，退出码非零，不查询 feed 或归档。
2. 有 state 且未传入 `--current-version`：保持兼容行为，使用 `state.Current.Version`。
3. 没有 state 且未传入 `--current-version`：发出 `current_version_required`，退出码非零，不查询 feed 或归档。
4. 没有 state 但传入 `--current-version`：可用于判断是否已是最新版本。feed 最新版本不高于当前版本时正常结束；feed 最新版本高于当前版本时不能准备无法 apply 的结果，发出 `unmanaged_installation`，退出码非零，不下载归档。隐式纳管或升级未纳管构建应另立显式 adoption 契约。

feed 最新版本等于或低于当前版本时，普通 `update --latest` 与 `update --latest --prepare` 都正常结束。NDJSON 模式只发出 `update.not_available`（带 `version`、`current_version`、`channel`），退出码为 0；普通模式输出 `available: false`。该路径不查询归档、不下载、不写 prepared 元数据，也不发 `update.available` 或 `update.ready`。

feed 有可用的更高版本且安装由 installer 管理时，普通 update 和 `--prepare` 都使用同一个决策结果继续各自流程。所有失败都发生在 `update.available` 之前：`update.error` 保持非零退出码，`update.not_available` 保持退出码 0。

`--wait-pid` 会先等待指定应用进程消失。默认超时 30 秒，可用 `--wait-timeout` 覆盖；超时后不会继续替换或启动新进程，而是写入失败结果并退出。`--relaunch` 只允许与 `--wait-pid` 一起使用，路径必须是已存在的绝对路径：更新成功时启动新版本；应用已经退出后替换失败时，先写失败结果再启动旧版本。如果应用仍在运行（例如等待超时），不会重复启动。`--result-file` 也要求 `--wait-pid`；省略时写到 `<state-root>/update-result.json`。结果路径必须位于安装目录之外，避免结果文件跟随新旧版本目录被替换。

helper 参数通过解析并确定结果路径后，prepared 元数据无效、安装状态损坏、替换失败、超时和重启失败都会写入结果文件。`--result-file` 自身不安全或无法写入时，自然无法把结果写入该文件。

NDJSON 事件写到标准输出，每行一个 JSON。错误事件仍保留非零退出码；普通诊断文字只写标准错误。Flanker 退出后它的 stdout 管道可能关闭，helper 会把之后的事件当作尽力发送，不因管道关闭中止替换；磁盘上的 `update-result.json` 是最终结果依据。

事件格式：

```json
{"event":"update.available","version":"0.2.0","channel":"stable"}
{"event":"update.not_available","version":"0.0.2","current_version":"0.0.3","channel":"stable"}
{"event":"update.progress","phase":"downloading","downloaded":1048576,"total":8388608}
{"event":"update.progress","phase":"verifying","downloaded":8388608,"total":8388608}
{"event":"update.ready","version":"0.2.0","release":"/path/to/prepared-release.json","sha256":"..."}
{"event":"update.error","code":"checksum_mismatch","message":"..."}
```

实际事件还包括 `update.not_available`、`update.complete`，以及 `phase: "waiting"` 的 `update.progress`。进度阶段为 `waiting`、`downloading`、`verifying`、`installing`；已知字节数时，下载和校验事件带 `downloaded` / `total`。事件结构由 `schemas/update-event.schema.json` 约束。

当前运行版本相关错误码为 `invalid_current_version`、`installed_version_mismatch`、`current_version_required` 和 `unmanaged_installation`。错误事件沿用 `update.error` 的 `code` / `message` 字段，不增加协议字段。

Flanker 后端读取 helper 的每行 JSON，并通过 Wails event（例如 `flanker:update-progress`）转发给前端。Flanker 前端只负责展示阶段、百分比、错误和“重启更新”按钮，不直接下载或替换文件。

结果文件默认放在 Flanker/安装器状态目录，也可由 `--result-file` 指定：

```json
{
  "schema_version": 1,
  "product_id": "flanker",
  "target_id": "macos-arm64",
  "version": "0.2.0",
  "status": "updated",
  "previous_version": "0.1.0",
  "at": "2026-12-25T00:00:00Z"
}
```

`status` 为 `updated`、`failed` 或 `relaunch_failed`。后两种状态带 `error.code` 和 `error.message`。替换成功但启动新版本失败时写 `relaunch_failed`，此时磁盘上已经是新版本；其余失败会保留原来的可运行安装。替换失败后如果旧版本也启动失败，结果仍以原更新错误作为 `error`，并用 `relaunch_error.code: "previous_relaunch_failed"` 记录二次失败。结果结构由 `schemas/update-result.schema.json` 约束，产品读取后可按自身策略消费或清理。

## Flanker 侧的接入点

建议在 Flanker 仓库增加一个独立的 updater 适配层，而不是把安装逻辑塞进 Todo/Workspace 业务模块：

- `internal/updater`：查找 helper、启动 helper、解析 NDJSON、管理结果文件。
- desktop 后端：提供“检查更新/开始下载/重启更新”能力，并通过 Wails events 转发进度。
- frontend：展示更新状态、下载进度、更新说明和重启确认。
- shutdown 流程：复用已有 `App.shutdown` / `core.Shutdown`，确认 helper 已启动监听后再退出。
- 启动流程：读取上次更新结果并给出一次性提示。

Flanker 的数据库迁移仍由 Flanker 自己在新版本启动时执行，不进入 helper 或通用安装器。

## Windows 注意事项

- Flanker 自己触发的引导更新不需要 Restart Manager 作为主路径：Flanker 主动退出，helper 等待 PID 结束后替换。
- 如果用户从外部直接运行 `installer update`，且 Flanker 仍在运行，需要额外实现 Windows Restart Manager 兜底，或提示用户先关闭 Flanker。
- helper 自身必须位于安装目录之外，否则 Windows 上运行中的 helper 会妨碍目录替换。
- helper 等待进程退出必须有超时；超时后不得继续替换，应保留旧版本并写出失败结果。
- Windows 在子进程仍占用旧可执行文件时允许先换入新目录，但可能拒绝删除已改名为 backup 的旧目录。此时新版本已经提交，helper 仍应把更新视为成功；journal 会保留，等占用解除后的下一次状态查询或生命周期操作再清理旧目录，不能把已提交更新误报为失败。

## 实施顺序

1. ~~**安装器**：增加 `prepare`、进度事件、准备好的 release 元数据。~~ 已完成。
2. ~~**安装器**：增加 `--wait-pid`、`--relaunch`、结果文件写入和超时。~~ 已完成。
3. **Flanker**：携带 helper 与清单，接入 updater 后端和 Wails 进度事件。
4. **Flanker**：前端增加更新确认、进度和结果提示。
5. **安全加固**：在 Flanker 清单启用 `signing.verify`（macOS `codesign` / `notarized`，Windows `authenticode`），并在产品发布环境提供签名/公证凭据。
6. **外部更新兜底**：评估 Windows Restart Manager，用于非应用内触发的更新。

安装器侧协议已经可用。Flanker 仍需完成第 3、4 步后，才能对用户展示真实应用内进度和“更新已准备好”通知。
