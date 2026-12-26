# 应用更新对接

本文说明产品应用如何接入统一发布器与安装器，重点区分两类能力：

- **外部安装器更新**：用户先退出应用，再运行 `installer update`。当前已经可用。
- **应用内引导更新**：应用内展示更新、下载进度和“更新已准备好”，引导应用正常退出后由 helper 替换并重启。当前尚未实现，本文给出约定。

## 当前支持矩阵

| 能力 | 当前状态 |
|---|---|
| 清单驱动构建、打包、校验 | 已支持 |
| GitHub Release 更新源 `update-<channel>.json` | 已支持 |
| 外部 CLI `installer update --latest` | 已支持 |
| 下载、校验、暂存替换、回滚、修复、卸载 | 已支持 |
| 下载进度事件、应用内进度显示 | 未实现 |
| 预下载并通知应用“更新已准备好” | 未实现 |
| helper 等待应用退出、替换后重启 | 未实现 |
| 重启后向应用回传更新结果 | 未实现 |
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

### 共享平台提供、但当前仍待实现

下面这些是 helper 协议的一部分，完成前 Flanker 不能展示真实下载进度或实现“更新已准备好”：

- `prepare` / 预下载并校验，返回准备好的 release 元数据。
- `update.progress` 等 NDJSON 进度事件回调。
- `--wait-pid`、超时中止、`--relaunch` 和 `update-result.json` 写入。
- Windows Restart Manager 兜底。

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
  ├─ update.progress
  ├─ update.ready
  └─ update.error
  │
  ▼
updater helper（稳定目录中的独立进程）
  │  等待 Flanker PID 退出
  ├─ 下载到版本缓存并校验 SHA-256
  ├─ 暂存替换安装目录
  ├─ 失败时恢复旧版本
  └─ 成功后重启 Flanker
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

### 建议流程

1. Flanker 启动后或用户点击“检查更新”时，由 helper 检查 `release_source`。
2. helper 下载目标归档到版本缓存并校验 SHA-256，期间输出进度事件。
3. 校验成功且 payload 准备好后，helper 输出 `update.ready`，带上版本、归档哈希和准备好的 `RELEASE.json` 路径。
4. Flanker 显示“发现新版本/已下载，准备更新”，用户确认保存工作并重启。
5. Flanker 启动 helper，传入当前 PID、准备好的 release、重启路径和结果文件路径。
6. Flanker 通过正常关闭流程退出。
7. helper 等待 Flanker 进程完全退出；超时则中止并让 Flanker 继续运行。
8. helper 使用现有版本缓存和暂存替换事务完成更新；失败时恢复旧版本。
9. 成功后 helper 重启 Flanker；无论成功失败都写入 `update-result.json`。
10. 新启动的 Flanker 读取结果文件，显示“已更新到 x.y.z”或失败原因。

## 建议的 helper 接口

以下接口是目标契约，尚未实现：

```sh
# 预下载并校验，输出 NDJSON 事件
installer update --manifest release/product.yaml \
  --latest --channel stable --prepare --events ndjson

# 应用退出后执行替换并重启
installer update --manifest release/product.yaml \
  --release <prepared-release.json> --wait-pid <pid> \
  --relaunch <flanker-app-path> --events ndjson
```

建议事件格式：

```json
{"event":"update.available","version":"0.2.0","channel":"stable"}
{"event":"update.progress","phase":"downloading","downloaded":1048576,"total":8388608}
{"event":"update.progress","phase":"verifying","downloaded":8388608,"total":8388608}
{"event":"update.ready","version":"0.2.0","release":"/path/to/prepared/RELEASE.json","sha256":"..."}
{"event":"update.error","code":"checksum_mismatch","message":"..."}
```

Flanker 后端读取 helper 的每行 JSON，并通过 Wails event（例如 `flanker:update-progress`）转发给前端。Flanker 前端只负责展示阶段、百分比、错误和“重启更新”按钮，不直接下载或替换文件。

重启结果文件建议放在 Flanker/安装器状态目录：

```json
{
  "version": "0.2.0",
  "status": "updated",
  "previous_version": "0.1.0",
  "at": "2026-12-25T00:00:00Z"
}
```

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

## 实施顺序

1. **安装器**：增加 `prepare`、进度事件、准备好的 release 元数据。
2. **安装器**：增加 `--wait-pid`、`--relaunch`、结果文件写入和超时。
3. **Flanker**：携带 helper 与清单，接入 updater 后端和 Wails 进度事件。
4. **Flanker**：前端增加更新确认、进度和结果提示。
5. **安全加固**：在 Flanker 清单启用 `signing.verify`（macOS `codesign` / `notarized`，Windows `authenticode`），并在产品发布环境提供签名/公证凭据。
6. **外部更新兜底**：评估 Windows Restart Manager，用于非应用内触发的更新。

在第 1、2 步完成前，Flanker 只能使用当前的外部 CLI 更新；不能宣称支持应用内进度或“更新已准备好”通知。
