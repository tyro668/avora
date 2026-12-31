# 在线更新：签名、推广与验收

**本分支提供客户端、只读预检与离线签名准备工具，不是已经开通的生产更新服务。** 普通构建缺少受信根和启用标志，返回 `not_configured` 或提示使用原安装工具。旧版本需要手动安装一次可信起始版本。用户操作见[桌面指南](guide.md)和[独立 CLI](headless.md)。

## 发布与信任分离

1. `desktop-release.yml` 原规则不变：任意新标签完成构建和校验后公开发布 12 个包及 SHA256SUMS.txt；分支、PR、手动构建只产出 Artifact。每个包包含匹配的助手，组件身份来自版本、构建号、提交。普通 CI 没有签名权。
2. `promote-update.yml` 只从默认分支检出预检程序，不运行待推广标签或产物中的代码；只读核对仓库、成功的标签运行、受保护 main、工作流、作业、提交、公开资产与校验文件 Artifact。仅 `vX.Y.Z` 或 `X.Y.Z` 有资格。`candidate.json` 是短期未签名证据，不是客户端更新源。
3. 受保护环境需独立重验这些证据、核准构建来源与签名、锁住通道并加载可信历史账本。仅对已验收的发行方式生成候选。不得直接把来自 Artifact 的文件交给持钥进程。CLI 的构建和安装架构必须一致；Windows 安装版还需 Authenticode 发布者与清单指纹；macOS 桌面按下方双模式规则分别核验，不可用 ad-hoc 取代 Developer ID 公证。未完成的平台不发布规则。
4. 客户端只认内置根和固定的 `tyro668/avora` 仓库，使用 go-tuf/v2 的一致快照、过期/回退校验；官方包按标签原名下载，不将 SHA256SUMS.txt 作为独立信任依据。安装授权绑定同一目标，不接受远端命令。下载中断仅在强 ETag、区间和摘要匹配时续传。macOS 的 Sparkle 构建仅由 Sparkle 下载和切换；Ad-hoc 构建走内置独立助手。

## 离线准备与复核

以下为维护人员在隔离环境下的步骤，不会由普通 CI 自动执行。输入都必须受信，不能用客户端缓存替代历史账本。策略示例（提交、标签与版本替换为本次核准值）：

```json
{"commit":"<40位提交>","tag":"v2.10.0","routes":[
  {"distribution":"user-cli","platform":"linux-amd64","minFrom":"2.9.0","notes":{"zh":"改善启动检查。","en":"Improve startup checks."}}
]}
```

`ledger.json` 的 `version`、`macBuild` 是已发布最高版本和 macOS 构建号，撤回不降低。不同安装方式的策略字段和完整样例见 `scripts/test-draft-stable.py`。仅允许兼容数据升级。版本低于最小起点、缺少来源清单或需要不兼容迁移时，不要为其开通自动切换。

```sh
python3 scripts/draft-stable.py candidate.json policy.json ledger.json /private/new-draft
cd tools/updater
# 参数：独立核准的公开根、草案目录、单调递增的元数据版本、同一次签名作业的 UTC 时间
./stage-channel /private/root.json /private/new-draft "$SEQUENCE" "$EPOCH_UTC"
```

在干净、核准的源码中用 `go build -o stage-channel ./cmd/stage-channel` 构建工具。每次执行同一命令返回下一个角色名。将 `<role>.request.json` 的 signed 对象交给相应受保护的 **TUF 标准签名工具**，在同一目录放入完整的 `<role>.signed.json` 信封再执行，顺序为 targets、snapshot、timestamp。不得把私钥放在工作区。程序验证角色门限、内容一致性、版本、有效期及字节绑定；拒绝覆盖已有不同文件。`verified` 只表示本地链已复核。

- macOS `adhoc`：对最终 ZIP 全量字节作独立标准 Ed25519 签名（不是预哈希模式），在受保护环境中用起始构建内置的同一公钥验签，再核对 TUF 目标的长度与 SHA-256。草案内的 `edSignature` 仅作格式检查，不代表已验签。此模式不生成 appcast。
- macOS `sparkle`：在受保护环境中核验最终 ZIP 与 EdDSA 公钥、长度、摘要及 appcast 中唯一 enclosure 的对应关系；用 Sparkle 官方工具签署 `appcast.unsigned.xml`，按 `sparkle/<ZIP 的 SHA-256>/appcast.xml` 的不可变路径发布。未经核验的 XML 不得上线。
- 复核锁内最新状态和资产，先将 `immutable/` 的内容及必要的版本化根、签名 feed 放到受保护的 `update-metadata` 分支，回读确认可用，再放 `publish-last/metadata/timestamp.json`，最后确认账本。保留旧根供轮换。不能用此命令自动写远程或修改账本。
- targets、snapshot、timestamp 分别为 90、30、7 天。上线前需落实分权签名、日常时间戳续期、根轮换、过期告警和撤回演练。续期不得复用旧版本号、重放旧清单或恢复撤回的目标。紧急全量撤回用 `[]` 的 stable 文件及其新长度和摘要，经完整签名流程发布；不对客户端自动降级。

## 可信起始构建与平台边界

在受保护、已核准的独立构建中提供 `tools/updater/trust/root.json` **公开**根（建议离线 2/3 门限）和 `AVORA_UPDATE_SEED=yes`；不允许通过运行时参数或环境变量切换根或源。`root.json.disabled` 只是占位文本。所有后续被推荐的目标也要保留受信更新能力。现有普通标签构建不等于可信起始构建，不能用未启用的包替换可信安装。

- macOS 桌面版：Rust 桌面端按架构分别打包（`macos-arm64` / `macos-x64`），使用内置独立助手的 Ad-hoc 更新模式（`packaging/macos/update-mode.sh`）；DMG 供初装，更新为对应架构 ZIP。暂不链接 Sparkle 框架。
- Windows：安装范围、安装登记和完整的 `avora-install.json` 用于区分安装版与便携版。同卷暂存，外部助手核验父进程、事务及受信清单。需 Windows 环境验证 Inno、UAC 取消、锁文件、断电恢复、跨用户隔离及便携目录切换。只有原文件清单和登记都匹配时才会在取消或恢复后拉起旧版；新旧两条启动路径都检查事务号、目标 ID、文件清单和本地组件身份。启动进程不等于升级成功。待系统重启、事务丢失或身份不明时转人工核查。
- Linux：受管安装使用用户目录和 `current` 指针，不提升权限。`systemd --user` 只接管符合示例布局的 `avora.service`。通过用户、进程、可执行文件、控制组、参数及本地套接字确认身份；若曾运行，切换后通过新助手确认运行版、磁盘版、内核响应及数据目录。新程序在打开业务数据前自检失败可恢复旧入口；启动后若状态不确定，保留现场并提示修复。需在真实用户会话中演练停机与恢复。
- 更新前等待空闲和暂停接单是两个不同阶段。后者保护接收中、执行中、已完成待确认的任务及审计写入，最长 10 分钟；失败则不安装，不能用普通退出兜底。尚未在本机登记的远端新请求可能短暂不可用，并非零停机。普通 CLI 控制接口不能发起更新停核。

## macOS 双模式

**构建时二选一，客户端无切换按钮。** 两者使用相同的 TUF 目录、任务排空与组件身份验证，各自只接受自己的 `distribution` 和 `installMode`。一个版本的 macOS ZIP 只能绑定一种方式。更换发行方式或独立归档公钥需手动安装新的可信起始包。切勿把私钥、临时测试根或未验收的应用作为发布输入。

### Ad-hoc 构建和推广

1. 在隔离构建中核准源提交、公开的 `tools/updater/trust/root.json` 和独立于 TUF 的 Ed25519 **公钥**。要求构建号和正式版本都严格递增。不要设置 `MACOS_SIGN_IDENTITY`、Sparkle 公钥或 `NOTARIZE=1`。普通 CI 仍不启用更新。
2. 在 Mac 上执行以下命令。变量 `APP_VERSION`、`MAC_BUILD`、`PUBLIC_KEY_B64` 由构建环境提供；最后一项是 32 字节公钥的标准 Base64 形式。脚本在打包后用客户端同一解包器复读真实 ZIP，检查目标架构与 ad-hoc 签名；失败即停止。

   ```sh
   ARCH=all AVORA_UPDATE_SEED=yes PACKAGE=1 NOTARIZE=0 \
   BUILD_NAME="$APP_VERSION" BUILD_NUMBER="$MAC_BUILD" \
   AVORA_ADHOC_PUBLIC_ED_KEY="$PUBLIC_KEY_B64" ./scripts/build-macos.sh
   ```

3. 初装使用对应架构的 DMG。由隔离签名端分别核验并签署最终的 `Avora-<版本>-macos-arm64.zip` 与 `Avora-<版本>-macos-x64.zip`，不可在验签后重新压缩。策略字段见 `scripts/test-draft-stable.py`：`platform=macos-arm64` 或 `macos-x64`、`distribution=adhoc`、`minFrom`、中英双语 `notes`、标准 Base64 的 64 字节 `edSignature`。继续执行前述 TUF 审批和签名流程。Ad-hoc 只封装应用内容，**不证明发布者身份，不能替代 Apple 公证**。

### 运行和恢复

- 仅支持当前用户拥有、父目录可写、位于本地卷的 `/Applications/Avora.app` 或 `~/Applications/Avora.app`。不提权，不从 DMG、重命名副本、路径别名或 App Translocation 目录更新。
- 首次安装按 macOS 的正常流程确认。后续应用内更新每次都要验签，助手不再为每个新版额外创建下载隔离标记。若 macOS 已标记 ZIP，助手会将该标记保留到解包后的应用上，不覆盖系统已有标记，也不复制旧版的放行记录。启动仍由 Launch Services 处理，macOS 可能要求确认或拒绝启动。
- 用户确认后，先确认 TUF 路由、版本、构建号、长度、摘要和独立签名。完成任务和交付后再停核。独立助手重新取证，对同一份已验签字节限量解包，拒绝路径冲突和越界链接；校验 bundle ID、架构、签名、版本与公钥后才通知旧应用退出。退出后再次核查撤回状态，同卷原子交换目录，不支持原子交换时不覆盖安装。
- 新进程使用同一事务、候选 ID、路径、版本、构建号和 PID 分两次回执。组件身份一致、内核已启动且收到确认后才清理备份。安装前撤回或交换失败时尝试重新启动原版。新版明确启动失败且确认进程已退出时，校验备份、交换还原并验证旧版启动。**超时不等于进程已退出**；状态不确定或断电时不得覆盖运行中的程序。保留安装目录、同级 `.avora-update-<事务号>`（如有）、更新记录与业务数据，人工确认进程退出并核验原版后再修复，不盲目删除或直接启动备份。

### 上线前实机验收

更新由已安装版本的助手执行。验证首次确认体验时，先安装包含新助手和可信更新源的起始包，再连续升级两次。每次都应核对系统提示、内核回执和备份清理情况。另用已标记的 ZIP 检查隔离标记保留情况，并重复用失效事务启动，确认新进程能在打开内核前拒绝失效回执并退出。

在 Apple Silicon 和 Intel Mac 上分别验证两次正式构建、Xcode RunnerTests、`go test ./...`（含系统 ditto 用例）、DMG 首装、ZIP 更新、真实 Gatekeeper 允许与拒绝、内核启动失败、更新撤回、断电、双开和只读目录。核对旧版恢复、配置和配对不丢失，确保公证版不能退回 Ad-hoc。Linux 上的目录交换、模拟启动和交叉编译不算通过此项。

## 回归

```sh
go vet ./... && go test ./...
go test -race ./cmd/avora ./internal/native ./internal/control ./internal/connector ./internal/lmbp/client
(cd tools/updater && go mod verify && go vet ./... && go test -race ./...)
(cd desktop && cargo fmt --check && cargo clippy --locked --all-targets -- -D warnings && cargo test --locked)
python3 scripts/test-release-policy.py  # 需要 PyYAML
python3 scripts/test-update-candidate.py
python3 scripts/test-draft-stable.py
./scripts/test-user-update.sh          # 仅限普通用户 Linux 临时 HOME，不用生产密钥
```

最后一项使用真实 CLI 和更新助手、测试内临时签名仓库，检查撤回、锁冲突、自检失败恢复以及版本切换；不能替代系统服务、签名桌面和生产分发的端到端验收。
