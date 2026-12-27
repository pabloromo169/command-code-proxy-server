package proxy

import "strings"

// normalizeModelName lowercases a model name and folds spaces and underscores
// into dashes so aliases like "DeepSeek V4.1 Flash" match too.
func normalizeModelName(name string) string {
	name = strings.ToLower(strings.TrimSpace(name))
	name = strings.NewReplacer(" ", "-", "_", "-").Replace(name)
	for strings.Contains(name, "--") {
		name = strings.ReplaceAll(name, "--", "-")
	}
	return name
}

// modelAliases maps short client-facing names to full CommandCode model IDs.
var modelAliases = map[string]string{
	// DeepSeek
	"deepseek-v4.1-flash":          "deepseek/deepseek-v4.1-flash",
	"deepseek-4.1-flash":           "deepseek/deepseek-v4.1-flash",
	"deepseek-v4.1":                "deepseek/deepseek-v4.1-flash",
	"deepseek-4.1":                 "deepseek/deepseek-v4.1-flash",
	"deepseek-v4.1-flash-fast":     "deepseek/deepseek-v4.1-flash-fast",
	"deepseek-4.1-flash-fast":      "deepseek/deepseek-v4.1-flash-fast",
	"deepseek-v4-pro":              "deepseek/deepseek-v4-pro",
	"deepseek-v4":                  "deepseek/deepseek-v4-pro",
	"deepseek-pro":                 "deepseek/deepseek-v4-pro",
	"deepseek-v4-flash":            "deepseek/deepseek-v4-flash",
	"deepseek-flash":               "deepseek/deepseek-v4-flash",
	"deepseek-v4-flash-fast":       "deepseek/deepseek-v4-flash-fast",
	"deepseek-v4-flash-vision-exp": "deepseek/deepseek-v4-flash-vision-exp",
	"deepseek-v4-flash-vision":     "deepseek/deepseek-v4-flash-vision-exp",
	// MoonshotAI
	"kimi-k3.1-pro":            "moonshotai/Kimi-K3.1-Pro",
	"kimi-k3":                  "moonshotai/Kimi-K3",
	"kimi-k2.7-code":           "moonshotai/Kimi-K2.7-Code",
	"kimi2.7-code":             "moonshotai/Kimi-K2.7-Code",
	"kimi-k2.7-code-highspeed": "moonshotai/Kimi-K2.7-Code-Highspeed",
	"kimi2.7-highspeed":        "moonshotai/Kimi-K2.7-Code-Highspeed",
	"kimi-k2.6":                "moonshotai/Kimi-K2.6",
	"kimi2.6":                  "moonshotai/Kimi-K2.6",
	"kimi-k2.5":                "moonshotai/Kimi-K2.5",
	"kimi2.5":                  "moonshotai/Kimi-K2.5",
	// Z.ai
	"glm-5.3":        "zai-org/GLM-5.3",
	"glm5.3":         "zai-org/GLM-5.3",
	"glm-5.3-flash":  "z-ai/glm-5.3-flash",
	"glm5.3-flash":   "z-ai/glm-5.3-flash",
	"glm-5.3-flashx": "z-ai/glm-5.3-flashx",
	"glm5.3-flashx":  "z-ai/glm-5.3-flashx",
	"glm-5.2":        "zai-org/GLM-5.2",
	"glm5.2":         "zai-org/GLM-5.2",
	"glm-5.2-fast":   "zai-org/GLM-5.2-Fast",
	"glm-5.1":        "zai-org/GLM-5.1",
	"glm-5":          "zai-org/GLM-5",
	"glm":            "zai-org/GLM-5",
	// MiniMax
	"minimax-m3":         "MiniMaxAI/MiniMax-M3",
	"minimax3":           "MiniMaxAI/MiniMax-M3",
	"minimax-m3.1-flash": "minimax/minimax-m3.1-flash",
	"minimax3.1-flash":   "minimax/minimax-m3.1-flash",
	"minimax-m2.7":       "MiniMaxAI/MiniMax-M2.7",
	"minimax2.7":         "MiniMaxAI/MiniMax-M2.7",
	"minimax-m2.5":       "MiniMaxAI/MiniMax-M2.5",
	"minimax2.5":         "MiniMaxAI/MiniMax-M2.5",
	"minimax":            "MiniMaxAI/MiniMax-M2.5",
	// Qwen
	"qwen-3.8-max":         "Qwen/Qwen3.8-Max",
	"qwen3.8-max":          "Qwen/Qwen3.8-Max",
	"qwen-3.8-max-0902":    "Qwen/Qwen3.8-Max-0902",
	"qwen3.8-max-0902":     "Qwen/Qwen3.8-Max-0902",
	"qwen-3.8-omni-flash":  "Qwen/Qwen3.8-Omni-Flash",
	"qwen3.8-omni-flash":   "Qwen/Qwen3.8-Omni-Flash",
	"qwen-3.8-flash":       "Qwen/Qwen3.8-Flash",
	"qwen3.8-flash":        "Qwen/Qwen3.8-Flash",
	"qwen-3.8-27b":         "Qwen/Qwen3.8-27B",
	"qwen3.8-27b":          "Qwen/Qwen3.8-27B",
	"qwen-3.7-max":         "Qwen/Qwen3.7-Max",
	"qwen3.7-max":          "Qwen/Qwen3.7-Max",
	"qwen-3.7-plus":        "Qwen/Qwen3.7-Plus",
	"qwen3.7-plus":         "Qwen/Qwen3.7-Plus",
	"qwen3.7":              "Qwen/Qwen3.7-Plus",
	"qwen-3.7-flash":       "Qwen/Qwen3.7-Flash",
	"qwen3.7-flash":        "Qwen/Qwen3.7-Flash",
	"qwen-3.6-max-preview": "Qwen/Qwen3.6-Max-Preview",
	"qwen3.6-max":          "Qwen/Qwen3.6-Max-Preview",
	"qwen-3.6-plus":        "Qwen/Qwen3.6-Plus",
	"qwen3.6-plus":         "Qwen/Qwen3.6-Plus",
	"qwen3.6":              "Qwen/Qwen3.6-Plus",
	// StepFun
	"step-5-preview": "stepfun/Step-5-Preview",
	"step5":          "stepfun/Step-5-Preview",
	"step-3.7-flash": "stepfun/Step-3.7-Flash",
	"step3.7":        "stepfun/Step-3.7-Flash",
	"step-3.5-flash": "stepfun/Step-3.5-Flash",
	"step3.5":        "stepfun/Step-3.5-Flash",
	// Xiaomi
	"mimo-v2.6-pro":   "xiaomi/mimo-v2.6-pro",
	"mimo2.6-pro":     "xiaomi/mimo-v2.6-pro",
	"mimo-v2.6-flash": "xiaomi/mimo-v2.6-flash",
	"mimo2.6-flash":   "xiaomi/mimo-v2.6-flash",
	// NVIDIA
	"nemotron-3":            "nvidia/nemotron-3-ultra-550b-a55b",
	"nemotron3":             "nvidia/nemotron-3-ultra-550b-a55b",
	"nemotron-3-ultra":      "nvidia/nemotron-3-ultra-550b-a55b",
	"nemotron-3.5-super-vl": "nvidia/nemotron-3.5-super-vl",
	// Tencent
	"tencent-hy3":         "tencent/hy3-paid",
	"hy3":                 "tencent/hy3-paid",
	"tencent-hy4-preview": "tencent/hy4-preview",
	"hy4-preview":         "tencent/hy4-preview",
	// OpenAI
	"gpt-6-luna":   "gpt-6-luna",
	"gpt-5.6-luna": "gpt-5.6-luna",
	// xAI
	"grok-4.5": "xai/grok-4.5",
	// Meituan
	"longcat-2.0": "meituan/LongCat-2.0",
	"longcat2":    "meituan/LongCat-2.0",
	// inclusionAI
	"ling-3.1-flash": "inclusionai/ling-3.1-flash",
	"ling3.1-flash":  "inclusionai/ling-3.1-flash",
	// Mistral
	"mistral-large-4": "mistral/mistral-large-4",
	"mistral-large4":  "mistral/mistral-large-4",
	// Meta
	"muse-spark-open":            "meta/muse-spark-open",
	"muse-spark-1.3-contributor": "meta/muse-spark-1.3-contributor",
	"muse-spark-1.2-contributor": "meta/muse-spark-1.2-contributor",
	// Thinking Machines
	"inkling":       "thinkingmachines/inkling",
	"inkling-small": "thinkingmachines/inkling-small",
	// Ornith
	"ornith-1.5-122b": "ornith/ornith-1.5-122b",
	// Free models on Go
	"beam":          "reflection/beam:free",
	"beam-free":     "reflection/beam:free",
	"glyph-cluster": "stealth/glyph-cluster:free",
}

// modelAliasesNoDots accepts version spellings without dots, e.g. "deepseek-v41-flash".
var modelAliasesNoDots = func() map[string]string {
	aliases := make(map[string]string, len(modelAliases))
	for alias, id := range modelAliases {
		if stripped := strings.ReplaceAll(alias, ".", ""); stripped != alias {
			aliases[stripped] = id
		}
	}
	return aliases
}()

// visionModels is the conservative allowlist of upstream model IDs that
// accept structured image parts. Source: template capabilities plus the
// A/B probe that proved deepseek/deepseek-v4.1-flash vision end to end.
// Do not add models here without evidence: unknown models stay text-only
// and receive a short image-omitted marker instead of the image.
var visionModels = map[string]bool{
	"deepseek/deepseek-v4.1-flash":          true,
	"deepseek/deepseek-v4-flash-vision-exp": true,
	"minimaxai/minimax-m3":                  true,
	"moonshotai/kimi-k2.5":                  true,
	"moonshotai/kimi-k2.6":                  true,
	"qwen/qwen3.8-27b":                      true,
	"qwen/qwen3.8-omni-flash":               true,
	"stepfun/step-3.7-flash":                true,
	"thinkingmachines/inkling":              true,
	"xiaomi/mimo-v2.6-flash":                true,
	"xiaomi/mimo-v2.6-pro":                  true,
}

// supportsVisionModel reports whether a mapped upstream model ID accepts
// structured image parts (case-insensitive comparison).
func supportsVisionModel(mappedModel string) bool {
	return visionModels[strings.ToLower(strings.TrimSpace(mappedModel))]
}

// MapModel resolves short model names to CommandCode model IDs. Full IDs and
// unknown names are passed through unchanged.
func MapModel(name string) string {
	normalized := normalizeModelName(name)
	if full, ok := modelAliases[normalized]; ok {
		return full
	}
	if full, ok := modelAliasesNoDots[strings.ReplaceAll(normalized, ".", "")]; ok {
		return full
	}
	return name
}
