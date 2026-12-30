# Avora · 安若拉

**安若拉**，如极光般绚丽，安静而充满力量。

Avora 是一款 macOS / Windows 桌面应用（同时提供跨平台无界面 CLI），让你授权的远端服务（SaaS）安全调用本机模型——支持 **ChatGPT 订阅**、**Grok Build**、**Antigravity ACP**、本地 **Ollama**，以及 **OpenAI / Anthropic 兼容 API**。

API 密钥与订阅凭据始终留在本机，本机无需开放端口，SaaS 只能调用你显式授权的模型。

**使用已接入 Avora 的应用？** 启动 Avora，配置好模型，就能在已授权的应用中使用。首次连接一台电脑时，按应用提示核对身份、确认允许使用哪些模型。之后 Avora 会自动恢复有效连接。详见[桌面端使用教程](docs/guide.md)。

**为你的产品接入 Avora？** 请看 [SaaS 开发者快速接入](docs/saas-quickstart.md)。

## 快速上手

桌面端启动时跟随系统语言：中文环境显示简体中文，其他语言默认显示英文。如需指定语言，启动前设置 `AVORA_LANG=zh` 或 `AVORA_LANG=en`，完全退出托盘应用后重新启动即可。

`avora` 和 `lmbp-conformance` 的命令帮助与应用提示按 `AVORA_LANG`、`LC_ALL`、`LC_MESSAGES`、`LANG` 的顺序选择语言。`-list-lang zh|en` 单独控制协议检查清单的语言。命令名、参数、JSON 字段和模型原文不翻译。

1. **安装**：从 [Releases](https://github.com/tyro668/avora/releases) 下载对应安装包（macOS `.dmg` / Windows `setup.exe`）。首次打开如遇未签名拦截，见 [未签名构建处理方式](docs/release.md#未签名构建的注意事项)。
2. **添加方案**：点击「添加方案」，选择模型服务并填写配置，点击「测试连接」通过后保存。
   - **ChatGPT 订阅**：先在本机安装 Codex CLI，点击「连接订阅」并在浏览器中登录 ChatGPT。
   - **Grok Build / Antigravity ACP**：需先在本机使用官方 CLI 完成登录（如 `grok login`、`agy`），再在方案中「获取模型」。
   - **OpenAI / Anthropic / Ollama**：填写 API 地址（及密钥）并获取模型。

   ![测试连接通过的方案](docs/images/guide/03-openai-tested.png)

3. **首次授权**：从要使用的应用复制配对链接或服务地址，在 Avora 底部点击「立即连接 ›」并粘贴。核对应用身份，勾选允许使用的模型，回到应用页面确认配对。已有有效连接可跳过。

   ![确认身份并选择模型](docs/images/guide/08-pair-consent.png)

4. **管理连接与用量**：点击状态栏左侧状态标签可查看连接、调整授权模型、随时断开或撤销；点击右侧「用量统计」可查看本机近 7 天 Token 用量（本地 `audit.db` 不记录对话原文，默认保留 90 天）。有任务运行时，点击状态栏「N 个任务」可在「实时任务输出」中查看进行中任务的增量输出（仅本机内存预览，不落盘）。

   ![连接列表](docs/images/guide/10-connections.png)

完整图文操作与排障指南见 **[docs/guide.md](docs/guide.md)**；关闭窗口默认退至系统托盘后台运行。

## 支持的模型后端

| 类型 | 认证方式 | 能力说明 |
|---|---|---|
| OpenAI / Anthropic 兼容 | API Key | 文本、工具调用、多模态与完整采样参数 |
| Ollama（本地模型） | 无需密钥 | 本机模型推理、工具调用、自动检测上下文窗口 |
| ChatGPT 订阅 | 通过 Codex CLI 登录 ChatGPT | 文本；模型目录声明图片能力时支持图片上传 |
| Grok Build（CLI） | `grok login` | 文本与客户端工具调用（需 CLI 支持 `--json-schema`） |
| Antigravity ACP | `agy` 登录，需支持 `agy acp` | 流式文本、内联图片（依服务端能力）、客户端工具调用 |

CLI 方案的隔离边界与限制见 [本地后端架构](docs/backend-architecture.md#cli-后端)，参数支持见 [规范 §16.4](docs/lmbp-spec.md#164-请求参数能力)。

## SaaS 开发者接入

先看 **[SaaS 快速接入指南](docs/saas-quickstart.md)**：后端绑定登录用户、确认配对、选择在线模型，再用进程内 SDK 或官方 `openai` / `anthropic` 客户端调用。

| 语言 | SDK | 示例 |
|---|---|---|
| Go（参考实现） | [sdk/go](sdk/go/README.md) | [examples/go-nethttp](examples/go-nethttp) |
| Node.js | [sdk/node](sdk/node/README.md) | [examples/express](examples/express) |
| Python（ASGI） | [sdk/python](sdk/python/README.md) | [examples/fastapi](examples/fastapi) |
| Java（Spring Boot） | [sdk/java](sdk/java/README.md) | [examples/spring-boot-demo](examples/spring-boot-demo/README.md) |

![Avora 架构图](docs/images/architecture.svg)

> 设备主动通过 **LMBP 2.0** 协议（[规范](docs/lmbp-spec.md)）连出到网关。2.0 不兼容 1.x，升级前请先阅读 [LMBP 2.0 升级说明](docs/release.md#lmbp-20-升级)。

- 各语言实现差异与成熟度：[docs/implementations.md](docs/implementations.md)
- 本机一键联调（假模型 + 网关 + 聊天页）：`scripts/mock-start.sh [go|node|python|java|rust]`，见 [mock/README.md](mock/README.md)

## 文档导航

完整文档目录见 **[docs/README.md](docs/README.md)**。常用入口：

- 桌面端教程：[docs/guide.md](docs/guide.md) · 无界面服务器模式：[docs/headless.md](docs/headless.md)
- LMBP 2.0 协议规范：[docs/lmbp-spec.md](docs/lmbp-spec.md) · 网关实现指南：[docs/implementers-guide.md](docs/implementers-guide.md)
- 后端适配架构：[docs/backend-architecture.md](docs/backend-architecture.md) · 构建与发布：[docs/release.md](docs/release.md)

## 从源码构建与验证

- **桌面端构建**：macOS `./scripts/build-macos.sh`，Windows `.\scripts\build-windows.ps1`（需 Go ≥ 1.27（更新器独立模块，核心模块仍为 1.24.6）、Rust 1.101+），详见 [docs/release.md](docs/release.md)。
- **全量校验**：`scripts/verify-all.sh`（覆盖路由检查、规范与测试向量、全语言 SDK / mock、互通测试及聊天页 E2E，任何跳过均判失败）。
