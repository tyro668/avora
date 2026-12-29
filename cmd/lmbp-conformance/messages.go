package main

import "github.com/tyro668/avora/internal/i18n"

// Human-facing strings only. Command names, flags and JSON fields are stable.
var (
	gatewayHelp = i18n.Message{
		ZH: "网关基础地址",
		EN: "gateway base URL",
	}
	tenantHelp = i18n.Message{
		ZH: "租户 ID",
		EN: "tenant id",
	}
	endUserHelp = i18n.Message{
		ZH: "租户调用的 X-End-User",
		EN: "X-End-User for tenant calls",
	}
	schemaHelp = i18n.Message{
		ZH: "JSON Schema 目录（留空则跳过帧校验）",
		EN: "JSON Schema directory (empty to skip frame validation)",
	}
	timeoutHelp = i18n.Message{
		ZH: "单步超时时间",
		EN: "per-step timeout",
	}
	issuerHelp = i18n.Message{
		ZH: "预期的网关签发地址（默认使用 -gateway 的源地址）",
		EN: "expected gateway issuer origin (default: origin of -gateway)",
	}
	jsonHelp = i18n.Message{
		ZH: "以 JSON 格式输出结果",
		EN: "print results as JSON",
	}
	listLangHelp = i18n.Message{
		ZH: "-list 表格的语言（zh 或 en）",
		EN: "language of the -list table (zh or en)",
	}
	listHelp = i18n.Message{
		ZH: "输出规范第 13.2 节的要求与检查项对照表并退出",
		EN: "print the requirement ↔ check table (spec §13.2) and exit",
	}
	retentionHelp = i18n.Message{
		ZH: "网关保留期；设置后验证到期的任务及幂等记录已删除（E6）",
		EN: "the gateway's retention period; when set, check that finished tasks and idempotency records are purged after it (E6)",
	}
	invalidListLang = i18n.Message{
		ZH: "-list-lang 必须为 zh 或 en",
		EN: "-list-lang must be zh or en",
	}
	missingTenantKey = i18n.Message{
		ZH: "请通过 LMBP_TENANT_KEY 设置租户 API 密钥",
		EN: "LMBP_TENANT_KEY must hold the tenant API key",
	}
	unmapped = i18n.Message{
		ZH: "（未归类）",
		EN: "(unmapped)",
	}
	profileSummary = i18n.Message{
		ZH: "配置 %-10s 通过 %3d 项，失败 %d 项，跳过 %d 项\n",
		EN: "profile %-10s %3d passed, %d failed, %d skipped\n",
	}
	summarySkipped = i18n.Message{
		ZH: "\n共 %d 项检查，失败 %d 项，跳过 %d 项\n",
		EN: "\n%d checks, %d failed, %d skipped\n",
	}
	summary = i18n.Message{
		ZH: "\n共 %d 项检查，失败 %d 项\n",
		EN: "\n%d checks, %d failed\n",
	}
)
