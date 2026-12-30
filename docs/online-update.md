# 在线更新：签名、推广与验收

**本分支提供客户端、只读预检与离线签名准备工具，不是已经开通的生产更新服务。** 普通构建缺少受信根和启用标志，返回 `not_configured` 或提示使用原安装工具。旧版本需要手动安装一次可信起始版本。用户操作见[桌面指南](guide.md)和[独立 CLI](headless.md)。

## 发布与信任分离

1. `desktop-release.yml` 原规则不变：任意新标签完成构建和校验后公开发布 10 个包及 SHA256SUMS.txt；分支、PR、手动构建只产出 Artifact。每个包包含匹配的助手，组件身份来自版本、构建号、提交。普通 CI 没有签名权。
2. `promote-update.yml` 只从默认分支检出预检程序，不运行待推广标签或产物中的代码；只读核对仓库、成功的标签运行、受保护 main、工作流、作业、提交、公开资产与校验文件 Artifact。仅 `vX.Y.Z` 或 `X.Y.Z` 有资格。`candidate.json` 是短期未签名证据，不是客户端更新源。
3. 受保护环境需独立重验这些证据、核准构建来源与签名、锁住通道并加载可信历史账本。仅对已验收的发行方式生成候选。不得直接把来自 Artifact 的文件交给持钥进程。CLI 的构建和安装架构必须一致；Windows 安装版还需 Authenticode 发布者与清单指纹；macOS 桌面必须核验 Developer ID、公证、Sparkle ZIP 签名和签名订阅源。未完成的平台不发布规则。
4. 客户端只认内置根和固定的 `tyro668/avora` 仓库，使用 go-tuf/v2 的一致快照、过期/回退校验；官方包按标签原名下载，不将 SHA256SUMS.txt 作为独立信任依据。安装授权绑定同一目标，不接受远端命令。下载中断仅在强 ETag、区间和摘要匹配时续传。macOS 由 Sparkle 一次性负责下载、验签、替换和拉起。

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

- macOS：在受保护环境中核验最终 ZIP 与 EdDSA 公钥、长度、摘要及 appcast 中唯一 enclosure 的对应关系；用 Sparkle 官方工具签署 `appcast.unsigned.xml`，按 `sparkle/<ZIP 的 SHA-256>/appcast.xml` 的不可变路径发布。未经核验的 XML 不得上线。
- 复核锁内最新状态和资产，先将 `immutable/` 的内容及必要的版本化根、签名 feed 放到受保护的 `update-metadata` 分支，回读确认可用，再放 `publish-last/metadata/timestamp.json`，最后确认账本。保留旧根供轮换。不能用此命令自动写远程或修改账本。
- targets、snapshot、timestamp 分别为 90、30、7 天。上线前需落实分权签名、日常时间戳续期、根轮换、过期告警和撤回演练。续期不得复用旧版本号、重放旧清单或恢复撤回的目标。紧急全量撤回用 `[]` 的 stable 文件及其新长度和摘要，经完整签名流程发布；不对客户端自动降级。

## 可信起始构建与平台边界

在受保护、已核准的独立构建中提供 `tools/updater/trust/root.json` **公开**根（建议离线 2/3 门限）和 `AVORA_UPDATE_SEED=yes`；不允许通过运行时参数或环境变量切换根或源。`root.json.disabled` 只是占位文本。所有后续被推荐的目标也要保留受信更新能力。现有普通标签构建不等于可信起始构建，不能用未启用的包替换可信安装。

- macOS：`desktop/macos/sparkle.sh` 仅在配置 `AVORA_SPARKLE_PUBLIC_ED_KEY` 和签名、公证条件后启用锁定的 Sparkle 2.11.0。DMG 供初装；更新为 universal ZIP。需实机验证签名 feed、选中条目、拒绝额外条目、取消、退出竞争、公证和重启后回执。
- Windows：安装范围、安装登记和完整的 `avora-install.json` 用于区分安装版与便携版。同卷暂存，外部助手核验父进程、事务及受信清单。需 Windows 环境验证 Inno、UAC 取消、锁文件、断电恢复、跨用户隔离及便携目录切换。只有原文件清单和登记都匹配时才会在取消或恢复后拉起旧版；新旧两条启动路径都检查事务号、目标 ID、文件清单和本地组件身份。启动进程不等于升级成功。待系统重启、事务丢失或身份不明时转人工核查。
- Linux：受管安装使用用户目录和 `current` 指针，不提升权限。`systemd --user` 只接管符合示例布局的 `avora.service`。通过用户、进程、可执行文件、控制组、参数及本地套接字确认身份；若曾运行，切换后通过新助手确认运行版、磁盘版、内核响应及数据目录。新程序在打开业务数据前自检失败可恢复旧入口；启动后若状态不确定，保留现场并提示修复。需在真实用户会话中演练停机与恢复。
- 更新前等待空闲和暂停接单是两个不同阶段。后者保护接收中、执行中、已完成待确认的任务及审计写入，最长 10 分钟；失败则不安装，不能用普通退出兜底。尚未在本机登记的远端新请求可能短暂不可用，并非零停机。普通 CLI 控制接口不能发起更新停核。

## 回归

```sh
go vet ./... && go test ./...
go test -race ./cmd/avora ./internal/native ./internal/control ./internal/connector ./internal/lmbp/client
(cd tools/updater && go mod verify && go vet ./... && go test -race ./...)
(cd desktop && flutter analyze --no-pub && flutter test --no-pub)
python3 scripts/test-release-policy.py  # 需要 PyYAML
python3 scripts/test-update-candidate.py
python3 scripts/test-draft-stable.py
./scripts/test-user-update.sh          # 仅限普通用户 Linux 临时 HOME，不用生产密钥
```

最后一项使用真实 CLI 和更新助手、测试内临时签名仓库，检查撤回、锁冲突、自检失败恢复以及版本切换；不能替代系统服务、签名桌面和生产分发的端到端验收。
