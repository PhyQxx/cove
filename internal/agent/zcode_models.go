package agent

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

const zcodePlanLabelKey = "model.zcode.codingPlan"

func zcodeCodingPlan(id string) bool {
	_, _, _, start, known := zcodeAccountProviderInfo(id)
	return (known && !start) || id == "account:bigmodel-coding-plan" || id == "account:zai-coding-plan"
}

// FetchZCodeModels keeps CLI default first and prefers configured Coding Plans
// over API providers. A built-in fallback must not shadow a qualified model.
func FetchZCodeModels() ([]ModelChoice, error) {
	base := strings.TrimSpace(os.Getenv("ZCODE_HOME"))
	if base == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return nil, err
		}
		base = filepath.Join(home, ".zcode")
	}
	configs, err := readZCodeModelConfigs(base, RunRequest{})
	if err != nil {
		return nil, err
	}
	parsed := zcodeModelChoices(configs)
	if len(parsed) == 0 {
		return nil, nil
	}

	defaults := DefaultModels(ProviderZCode)
	out := append([]ModelChoice{defaults[0]}, parsed...)
	seen := make(map[string]bool)
	for _, ch := range parsed {
		seen[strings.ToLower(ch.Label)] = true
	}
	for _, ch := range defaults[1:] {
		if !seen[strings.ToLower(ch.ID)] {
			out = append(out, ch)
		}
	}
	return out, nil
}

func readZCodeModelConfigs(base string, req RunRequest) ([]zcodeModelConfig, error) {
	var configs []zcodeModelConfig
	var lastErr error
	for _, rel := range []string{"v2/provider_config.json", "v2/config.json", "cli/config.json"} {
		raw, err := os.ReadFile(filepath.Join(base, rel))
		if err != nil {
			lastErr = err
			continue
		}
		var doc zcodeModelConfig
		if err := json.Unmarshal(raw, &doc); err != nil {
			lastErr = err
			continue
		}
		configs = append(configs, doc)
	}
	if len(configs) == 0 {
		return nil, lastErr
	}
	// modelOrder is a personal ordering preference, not a complete catalog.
	// Only expand Coding Plans already present in the user's configuration.
	var plans map[string][]string
	for _, doc := range configs {
		for i := range doc.Config.Providers.Rules {
			rule := &doc.Config.Providers.Rules[i]
			id := strings.TrimSpace(rule.ProviderID)
			if !zcodeCodingPlan(id) {
				continue
			}
			if plans == nil {
				plans = zcodeBuiltinPlans(base, req)
			}
			rule.Config.Builtin = append(rule.Config.Builtin, plans[id]...)
		}
	}
	return configs, nil
}

// ZCode packages its model catalog separately from the user's provider rules.
// Prefer the CLI override and shared catalog over the installation's copy.
func zcodeBuiltinPlans(base string, req RunRequest) map[string][]string {
	const name = "zcode-builtin.json"
	paths := []string{strings.TrimSpace(req.getenv("ZCODE_BUILTIN_PROVIDER_CONFIG_FILE"))}
	if paths[0] == "" {
		paths[0] = filepath.Join(base, "v2", "runtime", "provider", "bundled", name)
		if bin, err := req.resolveCLI("zcode"); err == nil {
			if target, err := filepath.EvalSymlinks(bin); err == nil {
				dir := filepath.Dir(target)
				paths = append(paths,
					filepath.Join(dir, "..", "vendor", "provider", name), // npm package
					filepath.Join(dir, "..", "config", "provider", name), // desktop bundle
					filepath.Join(dir, "provider", name),
					filepath.Join(dir, "node_modules", "zcode-app-cli", "vendor", "provider", name), // npm shim
				)
			}
		}
	}
	plans := make(map[string][]string)
	for _, path := range paths {
		raw, err := os.ReadFile(path)
		if err != nil {
			continue
		}
		var doc zcodeModelConfig
		if json.Unmarshal(raw, &doc) != nil || doc.Config.Providers.Rules == nil {
			continue
		}
		for _, r := range doc.Config.Providers.Rules {
			if zcodeCodingPlan(r.ProviderID) {
				plans[r.ProviderID] = r.Config.Builtin
			}
		}
		break
	}
	return plans
}

type zcodeProviderModels struct {
	ProviderID   string `json:"providerId"`
	ProviderName string `json:"providerName"`
	Enabled      *bool  `json:"enabled"`
	Config       struct {
		Visibility string   `json:"visibility"`
		ModelOrder []string `json:"modelOrder"`
		Builtin    []string `json:"builtinModelIds"`
		Personal   []string `json:"personalModelIds"`
		Models     []string `json:"modelIds"`
		Access     struct {
			Type string `json:"type"`
		} `json:"access"`
	} `json:"config"`
}

type zcodeModelConfig struct {
	Config struct {
		Default   zcodeCurrentModel `json:"defaultModelSelection"`
		Providers struct {
			Rules []zcodeProviderModels `json:"providerRules"`
		} `json:"providerConfigRules"`
		Models struct {
			Rules []struct {
				ProviderID string `json:"providerId"`
				ModelID    string `json:"modelId"`
				Config     struct {
					Enabled *bool `json:"enabled"`
				} `json:"config"`
			} `json:"providerModelRules"`
		} `json:"modelConfigRules"`
	} `json:"config"`
	Default zcodeCurrentModel `json:"defaultModelSelection"`
	Model   struct {
		Main    string `json:"main"`
		Default string `json:"default"`
	} `json:"model"`
}

// ParseZCodeConfigModels extracts configured provider/model pairs without reading credentials.
func ParseZCodeConfigModels(raw []byte) []ModelChoice {
	var doc zcodeModelConfig
	if json.Unmarshal(raw, &doc) != nil {
		return nil
	}
	return zcodeModelChoices([]zcodeModelConfig{doc})
}

func zcodeModelChoices(configs []zcodeModelConfig) []ModelChoice {
	providers := map[string]zcodeProviderModels{}
	disabled := map[string]bool{}
	seen := map[string]bool{}
	var choices []ModelChoice
	add := func(provider, model string) {
		provider, model = strings.TrimSpace(provider), strings.TrimSpace(model)
		if p, m, ok := strings.Cut(model, "::"); ok {
			provider, model = strings.TrimSpace(p), strings.TrimSpace(m)
		}
		id := model
		if provider != "" {
			id = provider + "::" + model
		}
		rule := providers[provider]
		if model == "" || seen[id] || disabled[id] {
			return
		}
		if (rule.Enabled != nil && !*rule.Enabled) || strings.EqualFold(rule.Config.Visibility, "hidden") {
			return
		}
		seen[id] = true
		ch := ModelChoice{ID: id, Label: model, IconKind: inferIconKindWithFallback(model, model, "zcode")}
		switch {
		case zcodeCodingPlan(provider):
			ch.SourceLabelKey = zcodePlanLabelKey
		case strings.HasSuffix(rule.Config.Access.Type, "api-key"):
			ch.SourceLabelKey = "model.zcode.apiKey"
		case provider != "":
			ch.SourceName = firstNonEmpty(strings.TrimSpace(rule.ProviderName), provider)
		}
		choices = append(choices, ch)
	}
	for _, doc := range configs {
		for _, r := range doc.Config.Providers.Rules {
			p := strings.TrimSpace(r.ProviderID)
			if _, exists := providers[p]; !exists && p != "" {
				providers[p] = r
			}
		}
		for _, r := range doc.Config.Models.Rules {
			if r.Config.Enabled != nil && !*r.Config.Enabled {
				disabled[r.ProviderID+"::"+r.ModelID] = true
			}
		}
		add(doc.Config.Default.ProviderID, doc.Config.Default.ModelID)
		for _, r := range doc.Config.Providers.Rules {
			for _, ids := range [][]string{r.Config.ModelOrder, r.Config.Builtin, r.Config.Personal, r.Config.Models} {
				for _, id := range ids {
					add(r.ProviderID, id)
				}
			}
		}
		add(doc.Default.ProviderID, doc.Default.ModelID)
		add("", doc.Model.Main)
		add("", doc.Model.Default)
	}
	sort.SliceStable(choices, func(i, j int) bool {
		return choices[i].SourceLabelKey == zcodePlanLabelKey && choices[j].SourceLabelKey != zcodePlanLabelKey
	})
	// Resolve a legacy bare ID to one row only. Keep different accounts or
	// gateways offering the same model individually selectable.
	counts := map[string]int{}
	preferred := map[string]string{}
	for _, ch := range choices {
		if ch.ID == ch.Label {
			continue
		}
		name := strings.ToLower(ch.Label)
		if preferred[name] == "" {
			preferred[name] = ch.ID
		}
		counts[ch.SourceLabelKey+":"+name]++
	}
	out := choices[:0]
	for _, ch := range choices {
		name := strings.ToLower(ch.Label)
		if ch.ID == ch.Label && preferred[name] != "" {
			continue
		}
		if ch.SourceLabelKey == zcodePlanLabelKey && preferred[name] == ch.ID {
			ch.BareID = ch.Label
		}
		if ch.SourceLabelKey != "" && counts[ch.SourceLabelKey+":"+name] > 1 {
			provider, _, _ := strings.Cut(ch.ID, "::")
			ch.SourceName = firstNonEmpty(strings.TrimSpace(providers[provider].ProviderName), strings.TrimPrefix(provider, "account:"))
		}
		out = append(out, ch)
	}
	return out
}

// Older servers can omit the session catalog. Use the same local plan as
// the picker in that case, but never replace an explicit provider selection.
func (info zcodeSessionInfo) modelSelection(req RunRequest) (map[string]any, bool) {
	model := strings.TrimSpace(req.Model)
	provider := info.DefaultProvider
	if model == "" || req.wsl != nil || strings.Contains(model, "::") || (provider != "" && len(info.AvailableModels) != 0) {
		return resolveZCodeModelSelection(model, info.AvailableModels, provider)
	}
	base := strings.TrimSpace(req.getenv("ZCODE_HOME"))
	if home := req.getenv("HOME"); base == "" && home != "" {
		base = filepath.Join(home, ".zcode")
	}
	if base != "" {
		configs, _ := readZCodeModelConfigs(base, req)
		if provider == "" {
			provider = zcodeDefaultProvider(configs)
		}
		if len(info.AvailableModels) == 0 {
			for _, ch := range zcodeModelChoices(configs) {
				if ch.BareID != "" && strings.EqualFold(model, ch.BareID) {
					model = ch.ID
					break
				}
			}
		}
	}
	return resolveZCodeModelSelection(model, info.AvailableModels, provider)
}

func zcodeDefaultProvider(configs []zcodeModelConfig) string {
	for _, doc := range configs {
		for _, id := range []string{doc.Config.Default.ProviderID, doc.Default.ProviderID} {
			if p := strings.TrimSpace(id); p != "" {
				return p
			}
		}
		for _, m := range []string{doc.Model.Main, doc.Model.Default} {
			if prov, id, ok := strings.Cut(m, "/"); ok && strings.TrimSpace(prov) != "" && strings.TrimSpace(id) != "" {
				return strings.TrimSpace(prov)
			}
		}
	}
	return ""
}
