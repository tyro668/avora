package main

import "github.com/tyro668/avora/internal/i18n"

// Human-facing strings only. Command names, flags and JSON fields are stable.
var (
	codexHelp = i18n.Message{
		ZH: "本机安装的官方 Codex CLI 可执行文件",
		EN: "locally installed official Codex CLI executable",
	}
	listenHelp = i18n.Message{
		ZH: "HTTP 监听地址；远程访问请使用 TLS 反向代理",
		EN: "HTTP listen address; use a TLS reverse proxy for remote access",
	}
	dbHelp = i18n.Message{
		ZH: "SQLite 数据库文件",
		EN: "SQLite database file",
	}
	tenantsHelp = i18n.Message{
		ZH: "以逗号分隔的“租户:API密钥环境变量名”列表",
		EN: "comma list of tenant:ENV_VAR_WITH_API_KEY",
	}
	retentionHelp = i18n.Message{
		ZH: "删除超过此时长的已完成任务（负值表示停用）",
		EN: "delete finished tasks older than this (negative disables)",
	}
	issuerHelp = i18n.Message{
		ZH: "网关的公开 HTTPS 源地址，如 https://gw.example.com（必填）",
		EN: "public https origin of this gateway, e.g. https://gw.example.com (required)",
	}
	profilesHelp = i18n.Message{
		ZH: "租户的 SaaS 展示信息 JSON 文件（可选：name、logo_uri、homepage_uri、policy_uri、requested_models、requested_scopes）",
		EN: "optional JSON file with per-tenant SaaS display identity (name, logo_uri, homepage_uri, policy_uri, requested_models, requested_scopes)",
	}
	coreHelp = i18n.Message{
		ZH: "仅协商 session.token 和 models.update，声明 core 和 openai，不提供 /v1/messages（用于一致性测试）",
		EN: "Core-only gateway: negotiate only session.token and models.update, advertise profiles core and openai, no /v1/messages (conformance testing)",
	}
	chatHelp = i18n.Message{
		ZH: "在 / 和 /chat 提供模拟 SaaS 对话页，仅供开发；需租户 API 密钥登录",
		EN: "serve the mock SaaS chat page (mock/web) at / and /chat; development only, sign-in needs a tenant API key",
	}
	remoteHelp = i18n.Message{
		ZH: "首次运行时提供 /.well-known/avora 的远程服务源地址",
		EN: "remote service origin that serves /.well-known/avora (first run)",
	}
	pairLinkHelp = i18n.Message{
		ZH: "首次运行可用 lmbp://pair?v=2&gateway=...&tenant=... 配对链接替代 -remote-url",
		EN: "lmbp://pair?v=2&gateway=...&tenant=... deep link (first run, alternative to -remote-url)",
	}
	approveHelp = i18n.Message{
		ZH: "自动同意配对（仅供自动化）",
		EN: "approve the pairing consent without prompting (automation only)",
	}
	identityHelp = i18n.Message{
		ZH: "设备身份文件（权限 0600，包含设备私钥）",
		EN: "device identity file (0600; holds the device private keys)",
	}
	adapterHelp = i18n.Message{
		ZH: "初始适配器 ID（可选）",
		EN: "optional initial adapter ID",
	}
	adapterTypeHelp = i18n.Message{
		ZH: "初始适配器类型：",
		EN: "initial adapter type: ",
	}
	ollamaHelp = i18n.Message{
		ZH: "本机批准的 Ollama 基础地址",
		EN: "locally approved Ollama base URL",
	}
	modelsHelp = i18n.Message{
		ZH: "允许使用的模型 ID，以逗号分隔",
		EN: "comma separated allowed model IDs",
	}
	capsHelp = i18n.Message{
		ZH: "初始适配器的模型能力，以逗号分隔（tools,vision,audio）",
		EN: "comma separated model capability flags for the initial adapter (tools,vision,audio)",
	}
	parallelHelp = i18n.Message{
		ZH: "并行处理的任务数",
		EN: "tasks served in parallel",
	}
	fileHelp = i18n.Message{
		ZH: "加密的适配器配置",
		EN: "encrypted adapter configuration",
	}
	auditHelp = i18n.Message{
		ZH: "本机请求审计日志（留空停用）",
		EN: "local per-request audit log (empty disables)",
	}
	auditRetentionHelp = i18n.Message{
		ZH: "删除超过此时长的审计记录",
		EN: "delete audit rows older than this",
	}
	unknownCommand = i18n.Message{
		ZH: "未知命令 %q\n",
		EN: "unknown command %q\n",
	}
	errPrefix = i18n.Message{
		ZH: "错误：",
		EN: "error:",
	}
	firstRun = i18n.Message{
		ZH: "首次运行请通过 -remote-url 或 -pair-link 配对设备",
		EN: "first run: -remote-url or -pair-link is required to pair this device",
	}
	consentPrompt = i18n.Message{
		ZH: "允许此服务使用本机模型吗？[y/N] ",
		EN: "Allow this service to use the models on this computer? [y/N] ",
	}
	pairingCode = i18n.Message{
		ZH: "\n  配对码：%s\n  登录后打开 %s 并确认\n\n",
		EN: "\n  pairing code: %s\n  open %s while signed in and confirm\n\n",
	}
	pairedAs = i18n.Message{
		ZH: "已配对，设备 ID：%s",
		EN: "paired as %s",
	}
	consentTitle = i18n.Message{
		ZH: "\n  %s 想使用本机模型\n",
		EN: "\n  %s wants to use models on this computer\n",
	}
	consentGateway = i18n.Message{
		ZH: "    网关：%s（签名已验证，密钥 %s）\n    租户：%s\n",
		EN: "    gateway:     %s (verified signature, key %s)\n    tenant:      %s\n",
	}
	consentModels = i18n.Message{
		ZH: "    模型：%s\n    权限：%s\n\n",
		EN: "    models:      %s\n    scopes:      %s\n\n",
	}
	auditDirHelp = i18n.Message{
		ZH: "Avora 数据目录（包含 audit.db）",
		EN: "Avora data directory (contains audit.db)",
	}
	auditFileHelp = i18n.Message{
		ZH: "直接指定审计数据库，而非 --data-dir",
		EN: "explicit audit database instead of --data-dir",
	}
	sinceHelp = i18n.Message{
		ZH: "只显示此时长内的记录",
		EN: "only rows newer than this",
	}
	saasHelp = i18n.Message{
		ZH: "按 SaaS（租户）ID 筛选",
		EN: "filter by SaaS (tenant) id",
	}
	modelHelp = i18n.Message{
		ZH: "按模型筛选",
		EN: "filter by model",
	}
	groupHelp = i18n.Message{
		ZH: "usage：分组维度，以逗号分隔，可选 saas,model,adapter,day,hour,status,connection",
		EN: "usage: comma list of saas,model,adapter,day,hour,status,connection",
	}
	localHelp = i18n.Message{
		ZH: "usage：按本地时间而非 UTC 进行日或小时分组",
		EN: "usage: bucket days/hours in local time instead of UTC",
	}
	limitHelp = i18n.Message{
		ZH: "audit：最多输出的行数",
		EN: "audit: max rows",
	}
	jsonHelp = i18n.Message{
		ZH: "输出 JSON",
		EN: "print JSON",
	}
	purgeHelp = i18n.Message{
		ZH: "audit：删除超过此时长的匹配记录（至少 1 秒）；仅显式指定 --since 时应用该条件",
		EN: "audit: delete matching older rows (minimum 1s); --since only if explicitly set",
	}
	confirmHelp = i18n.Message{
		ZH: "audit：允许不指定 --saas 和 --model 执行清理",
		EN: "audit: allow purge without --saas or --model",
	}
	unexpectedArg = i18n.Message{
		ZH: "未预期的参数 %q",
		EN: "unexpected argument %q",
	}
	purgeOptions = i18n.Message{
		ZH: "清理审计记录需指定至少 1 秒的正时长，不支持 --limit、--local-time 或 --group",
		EN: "audit purge requires a positive age >= 1s and does not support --limit, --local-time or --group",
	}
	requireFilter = i18n.Message{
		ZH: "请指定 --saas、--model 或显式传入 --confirm-all",
		EN: "specify --saas or --model, or explicitly pass --confirm-all",
	}
	requirePurge = i18n.Message{
		ZH: "--confirm-all 需要同时指定 --purge-older-than",
		EN: "--confirm-all requires --purge-older-than",
	}
	exclusiveAudit = i18n.Message{
		ZH: "--data-dir 和 --audit-db 只能指定一个",
		EN: "use either --data-dir or --audit-db",
	}
	emptyDir = i18n.Message{
		ZH: "--data-dir 不能为空",
		EN: "empty --data-dir",
	}
	emptyDB = i18n.Message{
		ZH: "--audit-db 不能为空",
		EN: "empty --audit-db",
	}
	removedRows = i18n.Message{
		ZH: "已删除 %d 条记录\n",
		EN: "removed %d rows\n",
	}
	auditColumns = i18n.Message{
		ZH: "时间\tSaaS\t模型\t状态\t错误\t输入令牌\t输出令牌\t耗时",
		EN: "TIME\tSAAS\tMODEL\tSTATUS\tERROR\tPROMPT\tCOMPL\tLATENCY",
	}
	usageColumns = i18n.Message{
		ZH: "请求数\t错误数\t输入令牌\t输出令牌\t总令牌\t平均耗时",
		EN: "REQUESTS\tERRORS\tPROMPT\tCOMPLETION\tTOTAL\tAVG LATENCY",
	}
	commandUsage = i18n.Message{
		ZH: `用法：avora <命令> [选项]

无界面设备（默认使用桌面端数据目录，可用 --data-dir 指定）：
  serve                              在前台运行内核
  pair <url|lmbp://pair?...>         配对 SaaS [--allow m,..|*] [--yes] [--max-concurrency n]
  scheme add --type ollama|openai|anthropic|codex|grok|antigravity [--id] [--name] [--base-url] [--models]
             [--api-key-env VAR | --api-key-stdin] [--codex-bin] [--capabilities]
  scheme list | update <id> [选项] | rm <id> | test <id>
  status | connections               查看状态或连接
  revoke <connection-id>             撤销连接
  models set <connection-id> <scheme/model,...|*|none>
  usage | audit                      查看本机用量统计与审计记录
  所有客户端命令都支持 --json 和 --data-dir。

其他命令：
  update [check|download|status|install-user]  检查、安装或查询更新
  server [选项]                      运行 LMBP 网关（SaaS 端）
  codex-models [选项]                列出本机 Codex CLI 模型
  connector [选项]                   单连接设备，使用独立身份文件（建议改用 serve）
`,
		EN: `usage: avora <command> [flags]

Headless device (same data directory as the desktop app; --data-dir overrides):
  serve                              run the kernel in the foreground
  pair <url|lmbp://pair?...>         pair a SaaS [--allow m,..|*] [--yes] [--max-concurrency n]
  scheme add --type ollama|openai|anthropic|codex|grok|antigravity [--id] [--name] [--base-url] [--models]
             [--api-key-env VAR | --api-key-stdin] [--codex-bin] [--capabilities]
  scheme list | update <id> [flags] | rm <id> | test <id>
  status | connections
  revoke <connection-id>
  models set <connection-id> <scheme/model,...|*|none>
  usage | audit                      local usage statistics and audit log
  (all client commands accept --json and --data-dir)

Other:
  update [check|download|status|install-user]  check, install or inspect updates
  server [flags]                     LMBP gateway (SaaS side)
  codex-models [flags]               list models of the local Codex CLI
  connector [flags]                  legacy single-connection device (own identity file; use serve)
`,
	}
	consentHomepage = i18n.Message{
		ZH: "首页",
		EN: "homepage",
	}
	consentPrivacy = i18n.Message{
		ZH: "隐私政策",
		EN: "privacy",
	}
	consentTerms = i18n.Message{
		ZH: "使用条款",
		EN: "terms",
	}
	consentLogo = i18n.Message{
		ZH: "标志",
		EN: "logo",
	}
	dataDirHelp = i18n.Message{
		ZH: "数据目录（默认与桌面端共用）",
		EN: "data directory (the desktop app's by default)",
	}
	replyHelp = i18n.Message{
		ZH: "输出内核返回的 JSON",
		EN: "print the kernel's JSON reply",
	}
	quietHelp = i18n.Message{
		ZH: "不记录连接状态变化",
		EN: "do not log connection state changes",
	}
	serveNoArgs = i18n.Message{
		ZH: "serve 不接受位置参数（收到 %q）",
		EN: "serve takes no arguments (got %q)",
	}
	serveNoJSON = i18n.Message{
		ZH: "serve 不支持 --json",
		EN: "serve does not support --json",
	}
	controlError = i18n.Message{
		ZH: "控制通道：%w",
		EN: "control channel: %w",
	}
	kernelError = i18n.Message{
		ZH: "启动内核：%w",
		EN: "start kernel: %w",
	}
	serveStart = i18n.Message{
		ZH: "avora serve：数据目录 %s，控制通道 %s",
		EN: "avora serve: data dir %s, control %s",
	}
	serveStop = i18n.Message{
		ZH: "avora serve：已停止",
		EN: "avora serve: stopped",
	}
	connChange = i18n.Message{
		ZH: "连接 %s %s：%s",
		EN: "connection %s %s: %s",
	}
	connRemoved = i18n.Message{
		ZH: "连接 %s：已移除",
		EN: "connection %s: removed",
	}
	statusNoArgs = i18n.Message{
		ZH: "status 不接受位置参数（收到 %q）",
		EN: "status takes no arguments (got %q)",
	}
	kernelLine = i18n.Message{
		ZH: "内核：运行中（数据目录 %s）\n",
		EN: "kernel:       running (data dir %s)\n",
	}
	connLine = i18n.Message{
		ZH: "连接：%d 个（%d 个在线）\n",
		EN: "connections:  %d (%d online)\n",
	}
	schemeLine = i18n.Message{
		ZH: "方案：%d 个（%d 个正常）\n",
		EN: "schemes:      %d (%d healthy)\n",
	}
	pairStateLine = i18n.Message{
		ZH: "配对：%s\n",
		EN: "pairing:      %s\n",
	}
	warningLine = i18n.Message{
		ZH: "警告：%s\n",
		EN: "warning:      %s\n",
	}
	connColumns = i18n.Message{
		ZH: "ID\tSaaS\t状态\t任务\t模型\t地址",
		EN: "ID\tSAAS\tSTATUS\tTASKS\tMODELS\tURL",
	}
	noneLabel = i18n.Message{
		ZH: "（无）",
		EN: "(none)",
	}
	connNoArgs = i18n.Message{
		ZH: "connections 不接受位置参数（收到 %q）",
		EN: "connections takes no arguments (got %q)",
	}
	noConnections = i18n.Message{
		ZH: "暂无连接，可用 avora pair <url> 配对",
		EN: "no connections (pair one with: avora pair <url>)",
	}
	revokeUsage = i18n.Message{
		ZH: "用法：avora revoke <connection-id>",
		EN: "usage: avora revoke <connection-id>",
	}
	revokedLine = i18n.Message{
		ZH: "已撤销 %s（如需重新连接，请重新配对）\n",
		EN: "revoked %s (pair again to reconnect)\n",
	}
	warningText = i18n.Message{
		ZH: "警告：%s\n",
		EN: "warning: %s\n",
	}
	modelsUsage = i18n.Message{
		ZH: "用法：avora models set <connection-id> <scheme/model,...|*|none>",
		EN: "usage: avora models set <connection-id> <scheme/model,...|*|none>",
	}
	deniedModels = i18n.Message{
		ZH: "%s：不允许使用任何模型\n",
		EN: "%s: no models allowed\n",
	}
	allowedModels = i18n.Message{
		ZH: "%s：允许使用 %s\n",
		EN: "%s: allowed %s\n",
	}
	allowHelp = i18n.Message{
		ZH: "此 SaaS 可使用的模型：scheme/model,... 或 *（省略则交互询问）",
		EN: "models this SaaS may use: scheme/model,... or * (asked interactively if omitted)",
	}
	yesHelp = i18n.Message{
		ZH: "自动同意授权（用于自动化）",
		EN: "approve the consent without prompting (automation)",
	}
	concurrencyHelp = i18n.Message{
		ZH: "此 SaaS 的并行任务数（0 表示默认）",
		EN: "tasks served in parallel for this SaaS (0 = default)",
	}
	waitHelp = i18n.Message{
		ZH: "等待 SaaS 端确认的最长时间",
		EN: "give up waiting for the SaaS-side confirmation after this",
	}
	pairUsage = i18n.Message{
		ZH: "用法：avora pair <https://saas.example | lmbp://pair?...> [--allow ...] [--yes]",
		EN: "usage: avora pair <https://saas.example | lmbp://pair?...> [--allow ...] [--yes]",
	}
	invalidTarget = i18n.Message{
		ZH: "不支持的配对目标 %q：请使用 https:// SaaS 地址或 lmbp://pair 链接",
		EN: "unsupported pairing target %q: use an https:// SaaS URL or an lmbp://pair link",
	}
	missingPairID = i18n.Message{
		ZH: "pair_prepare 未返回配对 ID",
		EN: "pair_prepare returned no pair ID",
	}
	localModels = i18n.Message{
		ZH: "本机模型：%s\n",
		EN: "Local models:    %s\n",
	}
	approvePrompt = i18n.Message{
		ZH: "允许此 SaaS 使用本机模型吗？[y/N] ",
		EN: "Approve this SaaS? [y/N] ",
	}
	pairDenied = i18n.Message{
		ZH: "已拒绝配对",
		EN: "pairing denied",
	}
	modelsPrompt = i18n.Message{
		ZH: "允许使用的模型（逗号分隔，* 表示全部，留空表示不允许）：",
		EN: "Models to allow (comma separated, * for all, empty for none): ",
	}
	confirmCode = i18n.Message{
		ZH: "\n请在 SaaS 端确认：\n  配对码：%s\n",
		EN: "\nConfirm on the SaaS side:\n  code: %s\n",
	}
	confirmURL = i18n.Message{
		ZH: "  链接：%s\n",
		EN: "  link: %s\n",
	}
	confirmWait = i18n.Message{
		ZH: "正在等待确认（按 Ctrl-C 取消）…",
		EN: "Waiting for confirmation (Ctrl-C cancels)...",
	}
	pairedLine = i18n.Message{
		ZH: "已配对：连接 %s（%s）\n",
		EN: "paired: connection %s (%s)\n",
	}
	pairFailure = i18n.Message{
		ZH: "配对 %s：%s",
		EN: "pairing %s: %s",
	}
	pairCancelled = i18n.Message{
		ZH: "已取消配对",
		EN: "pairing cancelled",
	}
	consentName = i18n.Message{
		ZH: "SaaS：%s\n",
		EN: "SaaS:            %s\n",
	}
	homepageLine = i18n.Message{
		ZH: "首页：%s\n",
		EN: "Homepage:        %s\n",
	}
	gatewayLine = i18n.Message{
		ZH: "网关：%s（租户 %s）\n",
		EN: "Gateway:         %s (tenant %s)\n",
	}
	signedLine = i18n.Message{
		ZH: "元数据已签名：%v\n",
		EN: "Signed metadata: %v\n",
	}
	requestedLine = i18n.Message{
		ZH: "请求的模型：%s\n",
		EN: "Requests models: %s\n",
	}
	unknownType = i18n.Message{
		ZH: "不支持的方案类型 %q（%s）",
		EN: "unsupported scheme type %q (%s)",
	}
	rejectKeys = i18n.Message{
		ZH: "禁止在命令行参数中传入 API 密钥，请使用 --api-key-env VAR 或 --api-key-stdin",
		EN: "API keys are never accepted as arguments: use --api-key-env VAR or --api-key-stdin",
	}
	idHelp = i18n.Message{
		ZH: "方案 ID（字母、数字、- 或 _；默认根据 --type 生成）",
		EN: "scheme ID (letters, digits, - or _; default derived from --type)",
	}
	nameHelp = i18n.Message{
		ZH: "显示名称（最多 %d 字节；默认取首个模型名）",
		EN: "display name (at most %d bytes; default from the first model)",
	}
	baseURLHelp = i18n.Message{
		ZH: "API 基础地址（HTTP 类型方案）",
		EN: "API base URL (HTTP scheme types)",
	}
	modelIDsHelp = i18n.Message{
		ZH: "模型 ID，以逗号分隔",
		EN: "comma separated model IDs",
	}
	executableHelp = i18n.Message{
		ZH: "CLI 可执行文件路径（默认使用 PATH 中的命令）",
		EN: "CLI executable path (default: the CLI's command on PATH)",
	}
	codexBinHelp = i18n.Message{
		ZH: "Codex CLI 可执行文件（codex）",
		EN: "Codex CLI executable (codex)",
	}
	capabilitiesHelp = i18n.Message{
		ZH: "以逗号分隔的能力标记：tools,vision,audio",
		EN: "comma separated capability flags: tools,vision,audio",
	}
	envHelp = i18n.Message{
		ZH: "从指定环境变量读取 API 密钥",
		EN: "read the API key from this environment variable",
	}
	stdinHelp = i18n.Message{
		ZH: "从标准输入第一行读取 API 密钥",
		EN: "read the API key from the first line of stdin",
	}
	providerHelp = i18n.Message{
		ZH: "服务商名称（可选）",
		EN: "provider label (optional)",
	}
	effortHint = i18n.Message{
		ZH: "推理强度，取决于模型：",
		EN: "reasoning effort, model-dependent: ",
	}
	schemeParallelHelp = i18n.Message{
		ZH: "此方案的并行任务数",
		EN: "parallel tasks on this scheme",
	}
	contextHelp = i18n.Message{
		ZH: "上下文窗口令牌数（HTTP 后端；执行前估算并检查）",
		EN: "context window tokens (HTTP backends; checked before execution by estimate)",
	}
	outputHelp = i18n.Message{
		ZH: "最大输出令牌数（HTTP 后端及 grok）",
		EN: "maximum output tokens (HTTP backends and grok)",
	}
	defaultHelp = i18n.Message{
		ZH: "设为默认方案",
		EN: "make this the default scheme",
	}
	requiredHelp = i18n.Message{
		ZH: "（必填）",
		EN: " (required)",
	}
	enableHelp = i18n.Message{
		ZH: "启用方案",
		EN: "enable the scheme",
	}
	disableHelp = i18n.Message{
		ZH: "停用方案",
		EN: "disable the scheme",
	}
	exclusiveKeys = i18n.Message{
		ZH: "--api-key-env 和 --api-key-stdin 只能指定一个",
		EN: "use either --api-key-env or --api-key-stdin",
	}
	missingEnv = i18n.Message{
		ZH: "未设置环境变量 %s",
		EN: "environment variable %s is not set",
	}
	emptyKey = i18n.Message{
		ZH: "未从标准输入读取到 API 密钥",
		EN: "no API key on stdin",
	}
	longName = i18n.Message{
		ZH: "方案名称占 %d 字节，最多允许 %d 字节",
		EN: "scheme name is %d bytes; the maximum is %d",
	}
	invalidName = i18n.Message{
		ZH: "方案名称不是有效的 UTF-8 文本",
		EN: "scheme name is not valid UTF-8",
	}
	schemeUsage = i18n.Message{
		ZH: "用法：avora scheme add|list|update|rm|test ...",
		EN: "usage: avora scheme add|list|update|rm|test ...",
	}
	badSubcommand = i18n.Message{
		ZH: "不支持的方案子命令 %q（add、list、update、rm、test）",
		EN: "unsupported scheme subcommand %q (add, list, update, rm, test)",
	}
	needsKey = i18n.Message{
		ZH: "此方案类型需要 API 密钥：--api-key-env VAR 或 --api-key-stdin",
		EN: "this scheme type needs an API key: --api-key-env VAR or --api-key-stdin",
	}
	noKeyType = i18n.Message{
		ZH: "%s 方案不接受 API 密钥",
		EN: "%s schemes do not take an API key",
	}
	addedLine = i18n.Message{
		ZH: "已添加方案 %s（%s，%s）：模型 %s\n",
		EN: "added scheme %s (%s, %s): models %s\n",
	}
	noSchemes = i18n.Message{
		ZH: "暂无方案，可用 avora scheme add --type ... 添加",
		EN: "no schemes (add one with: avora scheme add --type ...)",
	}
	schemeColumns = i18n.Message{
		ZH: "ID\t名称\t类型\t模型\t已启用\t健康状况",
		EN: "ID\tNAME\tTYPE\tMODELS\tENABLED\tHEALTH",
	}
	updateUsage = i18n.Message{
		ZH: "用法：avora scheme update <id> [--name ...] [--models ...] ...",
		EN: "usage: avora scheme update <id> [--name ...] [--models ...] ...",
	}
	immutableID = i18n.Message{
		ZH: "无法修改方案 ID，请添加新方案并移除旧方案",
		EN: "a scheme ID cannot be changed; add a new scheme and remove the old one",
	}
	exclusiveEnable = i18n.Message{
		ZH: "--enable 和 --disable 只能指定一个",
		EN: "use either --enable or --disable",
	}
	noUpdates = i18n.Message{
		ZH: "未指定要更新的内容",
		EN: "nothing to update",
	}
	updatedLine = i18n.Message{
		ZH: "已更新方案 %s（%s）：模型 %s，启用状态 %v\n",
		EN: "updated scheme %s (%s): models %s, enabled %v\n",
	}
	removeUsage = i18n.Message{
		ZH: "用法：avora scheme rm <id>",
		EN: "usage: avora scheme rm <id>",
	}
	removedLine = i18n.Message{
		ZH: "已移除方案 %s\n",
		EN: "removed scheme %s\n",
	}
	testUsage = i18n.Message{
		ZH: "用法：avora scheme test <id>",
		EN: "usage: avora scheme test <id>",
	}
	missingScheme = i18n.Message{
		ZH: "找不到方案 %q",
		EN: "scheme %q not found",
	}
	cannotTest = i18n.Message{
		ZH: "方案 %s 暂时无法测试：%s（请使用 scheme update 修复）",
		EN: "scheme %s cannot be tested: %s (fix it with scheme update)",
	}
	healthLine = i18n.Message{
		ZH: "%s：健康状况 %s，认证状态 %s，模型 %s\n",
		EN: "%s: health %s, auth %s, models %s\n",
	}
	healthError = i18n.Message{
		ZH: "错误：%s\n",
		EN: "error: %s\n",
	}
	testFailed = i18n.Message{
		ZH: "方案测试失败",
		EN: "scheme test failed",
	}
)
