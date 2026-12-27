# 安装生命周期

## 命令

```text
installer install   --manifest ... --latest --channel stable
installer update    --manifest ... --latest --channel stable
installer install   --manifest ... --release <RELEASE.json>
installer update    --manifest ... --release <RELEASE.json>
installer install   --manifest ... --version ... --archive ... --sha256 ...
installer update    --manifest ... --version ... --archive ... --sha256 ...
installer update    --manifest ... --latest --channel stable --prepare --events ndjson
installer update    --manifest ... --latest --channel stable --prepare \
  --current-version 0.0.3 --events ndjson
installer update    --manifest ... --release <prepared-release.json> --wait-pid <pid> [--wait-timeout 30s] [--relaunch ...] [--result-file ...] --events ndjson
installer repair    --manifest ... [--target ...]
installer rollback  --manifest ... [--target ...]
installer uninstall --manifest ... [--purge-data]
installer status    --manifest ...
```

`--latest` 通过清单的 `release_source` 查询最新版本；当前 GitHub 来源会读取 GitHub Release 中的 `update-<channel>.json`，再按当前目标选择归档。`--release RELEASE.json` 会自动校验产品、目标、版本、归档名和 SHA-256，并推导归档路径。也可以手动传入 `--version`、`--archive` 和 `--sha256`。目标平台默认由当前主机的 OS/arch 匹配；精确匹配优先于 `universal`，也可以用 `--target` 指定。生命周期命令支持 `--state-dir`，便于 CI 和本地隔离验证。

`update --prepare` 只下载、校验并缓存目标版本，写出 prepared release 元数据，不替换当前安装。应用内更新通过 `--current-version` 提供正在运行的严格 SemVer（不带 `v`），安装器负责与 installer state 核对并比较 feed 版本；普通 update 与 `--prepare` 共享同一版本决策。没有 state 时，缺少当前版本、非法版本或需要升级未纳管安装都会在下载前失败；当前版本不低于 feed 版本时输出 `update.not_available` 并以退出码 0 结束。`--events ndjson` 把可用/不可用版本、下载校验安装进度、ready/complete 和错误输出成逐行 JSON。helper 模式使用 `--release <prepared-release.json> --wait-pid <pid>`，等待应用正常退出后再执行替换；`--wait-timeout` 到期时保留旧版本并写失败结果。`--relaunch` 在提交成功后以独立进程启动新版本，在应用退出后更新失败时启动旧版本；`--result-file` 指定持久化结果路径，默认是 `<state-root>/update-result.json`。完整协议见[应用更新对接](updater-integration.md)。

## 状态布局

```text
<state-root>/
  state.json
  journal.json
  update-result.json
  prepared/
    <version>/<target-id>.json
  cache/
    <version>/
      <target-id>/
        payload/
        payload.sha256
        record.json
```

状态文件记录当前版本、上一个版本、目标、归档 SHA-256、格式和安装时间。版本缓存保存已经校验并解包的 payload（`zip` / `tar.gz` / `dmg`）或原始 MSI 文件（`msi`），用于离线修复、回滚和 helper 更新。Prepared release 元数据把 manifest、目标、版本、渠道、归档哈希和已验证缓存绑定起来；后续 helper 只按该元数据重新校验缓存，不信任任意缓存路径。helper 完成参数和结果路径解析后，操作成功或失败都会写结果文件，默认写到状态目录。事务备份目录与安装根目录同级，成功后即删除，不进入对象状态目录。

每个产品的状态根目录旁有 `.<state-root-basename>.lifecycle.lock`，由操作系统文件锁保护。安装、更新、修复、回滚、卸载、状态恢复、预下载和 helper 替换都先获取独占锁；同时出现第二个生命周期操作时直接返回 `another installer operation is in progress`，不会并发修改 journal、状态或缓存。

包格式与生命周期：

- `zip` / `tar.gz`：解包后走暂存替换事务。
- `dmg`：`hdiutil attach -nobrowse -readonly` 挂载，只复制清单 `entry` 指向的目录/文件到缓存，随后 detach；之后与 zip 完全相同的暂存替换、回滚、修复、卸载流程。要求 macOS 主机。
- `msi`：安装器下载并校验 MSI，可选 Authenticode 校验后委托 `msiexec /i ... /qn /norestart` 安装；修复用 `REINSTALL=ALL REINSTALLMODE=vomus`，卸载用 `msiexec /x`，回滚为卸载当前版本后安装缓存中的上一版（失败时尝试恢复当前版本）。事务由 Windows Installer 负责，安装器记录版本、哈希与缓存路径。要求 Windows 主机。

当清单配置了 `signing.verify` 时，安装/升级/修复/回滚前会校验缓存里的入口（`codesign` / `stapler` 或 Authenticode）；校验失败直接失败，不触碰现有安装。未配置时跳过校验。

默认状态根目录：

- macOS：`~/Library/Application Support/installer/state/<product-id>`
- Windows：`%LOCALAPPDATA%\installer\state\<product-id>`
- Linux：`${XDG_STATE_HOME:-~/.local/state}/installer/<product-id>`

安装根目录和数据目录来自产品清单，与状态目录分离。

## 安装与升级事务

```text
校验参数
  → 下载或读取归档
  → 校验 SHA-256
  → 解包到临时目录
  → 校验路径安全与主入口
  → 写入版本缓存
  → 复制 payload 到安装根目录旁的暂存目录
  → 写 journal
  → 安装根目录改名为旧目录
  → 暂存目录改名为安装根目录
  → 原子写入 state.json
  → 清理旧目录与 journal
```

任何一步失败都执行恢复：

- 旧目录仍在：恢复旧安装根目录。
- 新目录已换入但状态未提交：删除新目录并恢复旧目录。
- 进程在交换中断开：下一次 `status` 或生命周期命令先读取 journal 并恢复。
- 校验、解包或哈希失败：不触碰现有安装。
- 新目录和 `state.json` 已提交后，如果 Windows 仍占用 backup 中的旧可执行文件，旧目录清理记为待处理；本次更新成功，journal 保留，后续操作重试清理。

升级不清理用户数据目录。产品专属数据库迁移不进入通用安装器；它由产品进程在新版本首次启动时执行，并负责自身备份和恢复。

## 修复

`repair` 使用本地版本缓存重新执行同一版本的暂存替换，不依赖网络。版本缓存缺失或损坏时，返回明确错误，要求重新下载对应版本。

## 回滚

`rollback` 交换当前版本与上一个版本。回滚先验证上一个版本的缓存仍存在且入口有效，再执行暂存替换。回滚成功后，两个版本在状态中互换，因此可以再次回滚。

## 卸载

普通 `uninstall`：

1. 恢复或完成未决事务。
2. 移除安装根目录。
3. 移除安装器状态和版本缓存。
4. 保留 `data_dir`。

只有显式传入 `--purge-data` 才删除声明的数据目录。数据目录如果与用户主目录、安装根目录或状态根目录重叠，必须拒绝删除。

## 权限与安全

- 归档解包拒绝绝对路径、`..`、反斜杠路径、符号链接、硬链接、设备文件和特殊文件。
- 解包限制文件数量与总大小，避免压缩炸弹耗尽磁盘。
- SHA-256 不匹配、`RELEASE.json` 字段不一致、入口缺失时终止。
- 临时目录和状态目录在 Unix 上使用 `0700` / `0600` 权限；Windows 依赖用户私有目录 ACL。
- 安装器不主动结束正在运行的应用。文件被占用时事务失败并保持原安装。
