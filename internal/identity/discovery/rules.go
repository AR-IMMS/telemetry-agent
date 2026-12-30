package discovery

import (
	_ "embed"
	"fmt"
	"io"
	"os"
	"path"
	"slices"
	"strings"

	"gopkg.in/yaml.v3"
)

// EnvDiscoveryRulesFile optionally overrides or extends embedded stack discovery rules.
const (
	EnvDiscoveryRulesFile = "AR_IMMS_DISCOVERY_RULES_FILE"
	maxRulesFileBytes     = 1 << 20 // 1 MiB safety limit
)

//go:embed default_rules.yaml
var defaultRulesYAML []byte

// StackRule declares multi-signal matching criteria for one service/stack.
type StackRule struct {
	ID                   string   `yaml:"id"`
	Stack                string   `yaml:"stack"`
	Supported            bool     `yaml:"supported"`
	Priority             int      `yaml:"priority"`
	TelemetryTemplate    string   `yaml:"telemetry_template,omitempty"`
	ImagePatterns        []string `yaml:"image_patterns,omitempty"`
	ExcludeImagePatterns []string `yaml:"exclude_image_patterns,omitempty"`
	ProcessNames           []string `yaml:"process_names,omitempty"`
	ExcludeProcessNames    []string `yaml:"exclude_process_names,omitempty"`
	CmdlinePatterns        []string `yaml:"cmdline_patterns,omitempty"`
	ExcludeCmdlinePatterns []string `yaml:"exclude_cmdline_patterns,omitempty"`
	SystemdUnits         []string `yaml:"systemd_units,omitempty"`
	DefaultPorts         []int    `yaml:"default_ports,omitempty"`
	ConfigPaths          []string `yaml:"config_paths,omitempty"`
	EnvKeyHints          []string `yaml:"env_key_hints,omitempty"`
}

type ruleFileDoc struct {
	Rules []StackRule `yaml:"rules"`
}

// RuleSet holds normalized discovery rules sorted by descending priority.
type RuleSet struct {
	rules []StackRule
}

// DefaultRules parses the embedded default_rules.yaml catalog.
func DefaultRules() *RuleSet {
	rs, err := ParseRulesYAML(defaultRulesYAML)
	if err != nil {
		// Embedded YAML is covered by unit tests; fail soft with empty RuleSet at runtime.
		return &RuleSet{}
	}
	return rs
}

// LoadRulesFromEnv returns DefaultRules merged with AR_IMMS_DISCOVERY_RULES_FILE when configured.
func LoadRulesFromEnv() (*RuleSet, error) {
	base := DefaultRules()
	customPath := strings.TrimSpace(os.Getenv(EnvDiscoveryRulesFile))
	if customPath == "" {
		return base, nil
	}
	f, err := os.Open(customPath)
	if err != nil {
		return base, fmt.Errorf("read discovery rules file %q: %w", customPath, err)
	}
	defer func() { _ = f.Close() }()
	raw, err := io.ReadAll(io.LimitReader(f, maxRulesFileBytes+1))
	if err != nil {
		return base, fmt.Errorf("read discovery rules file %q: %w", customPath, err)
	}
	if len(raw) > maxRulesFileBytes {
		return base, fmt.Errorf("discovery rules file %q exceeds %d bytes", customPath, maxRulesFileBytes)
	}
	override, err := ParseRulesYAML(raw)
	if err != nil {
		return base, fmt.Errorf("parse discovery rules file %q: %w", customPath, err)
	}
	return MergeRuleSets(base, override), nil
}

// ParseRulesYAML parses and normalizes a YAML rule document.
func ParseRulesYAML(data []byte) (*RuleSet, error) {
	var doc ruleFileDoc
	if err := yaml.Unmarshal(data, &doc); err != nil {
		return nil, err
	}
	rules := make([]StackRule, 0, len(doc.Rules))
	for _, r := range doc.Rules {
		norm := normalizeRule(r)
		if norm.ID == "" || norm.Stack == "" {
			continue
		}
		rules = append(rules, norm)
	}
	sortRules(rules)
	return &RuleSet{rules: rules}, nil
}

// MergeRuleSets merges override rules into base, replacing rules with matching IDs.
func MergeRuleSets(base, override *RuleSet) *RuleSet {
	byID := make(map[string]StackRule)
	if base != nil {
		for _, r := range base.rules {
			byID[r.ID] = normalizeRule(r)
		}
	}
	if override != nil {
		for _, r := range override.rules {
			byID[r.ID] = normalizeRule(r)
		}
	}
	merged := make([]StackRule, 0, len(byID))
	for _, r := range byID {
		merged = append(merged, r)
	}
	sortRules(merged)
	return &RuleSet{rules: merged}
}

// Rules returns a copy of all rules ordered by descending priority.
func (rs *RuleSet) Rules() []StackRule {
	if rs == nil || len(rs.rules) == 0 {
		return nil
	}
	out := make([]StackRule, len(rs.rules))
	copy(out, rs.rules)
	return out
}

// MatchImage returns the highest-priority rule matching a container image reference.
func (rs *RuleSet) MatchImage(rawImage string) (StackRule, string, bool) {
	repo := NormalizeImageRepo(rawImage)
	if repo == "" || rs == nil {
		return StackRule{}, repo, false
	}
	base := path.Base(repo)
	for _, r := range rs.rules {
		if excludedByPattern(base, r.ExcludeImagePatterns) {
			continue
		}
		for _, pat := range r.ImagePatterns {
			if matchImagePattern(repo, base, pat) {
				return r, repo, true
			}
		}
	}
	return StackRule{}, repo, false
}

// MatchProcess returns the highest-priority rule matching process name or sanitized cmdline.
func (rs *RuleSet) MatchProcess(procName, cmdline string) (StackRule, []string, bool) {
	if rs == nil {
		return StackRule{}, nil, false
	}
	name := strings.ToLower(strings.TrimSuffix(strings.TrimSpace(procName), ".exe"))
	cmd := strings.ToLower(strings.TrimSpace(cmdline))
	for _, r := range rs.rules {
		if name != "" && slices.Contains(r.ExcludeProcessNames, name) {
			continue
		}
		if cmd != "" && excludedByPattern(cmd, r.ExcludeCmdlinePatterns) {
			continue
		}
		var sigs []string
		if name != "" && slices.Contains(r.ProcessNames, name) {
			sigs = append(sigs, "process:"+name)
		}
		if cmd != "" {
			for _, pat := range r.CmdlinePatterns {
				if strings.Contains(cmd, pat) {
					sigs = append(sigs, "cmdline:"+pat)
					break
				}
			}
		}
		if len(sigs) > 0 {
			return r, sigs, true
		}
	}
	return StackRule{}, nil, false
}

// MatchSystemdUnit returns the highest-priority rule matching a running systemd service unit.
func (rs *RuleSet) MatchSystemdUnit(unitName string) (StackRule, bool) {
	if rs == nil {
		return StackRule{}, false
	}
	norm := strings.ToLower(strings.TrimSuffix(strings.TrimSpace(unitName), ".service"))
	if norm == "" {
		return StackRule{}, false
	}
	for _, r := range rs.rules {
		for _, pat := range r.SystemdUnits {
			if strings.HasSuffix(pat, "@") {
				if strings.HasPrefix(norm, pat) {
					return r, true
				}
				continue
			}
			if norm == pat {
				return r, true
			}
		}
	}
	return StackRule{}, false
}

// MatchDefaultPort returns the highest-priority supported rule owning port as a default port.
func (rs *RuleSet) MatchDefaultPort(port int) (StackRule, bool) {
	if rs == nil || port <= 0 {
		return StackRule{}, false
	}
	for _, r := range rs.rules {
		if slices.Contains(r.DefaultPorts, port) {
			return r, true
		}
	}
	return StackRule{}, false
}

func normalizeRule(r StackRule) StackRule {
	r.ID = strings.ToLower(strings.TrimSpace(r.ID))
	r.Stack = strings.ToLower(strings.TrimSpace(r.Stack))
	r.TelemetryTemplate = strings.TrimSpace(r.TelemetryTemplate)
	r.ImagePatterns = lowerTrimSlice(r.ImagePatterns)
	r.ExcludeImagePatterns = lowerTrimSlice(r.ExcludeImagePatterns)
	r.ProcessNames = lowerTrimSlice(r.ProcessNames)
	r.ExcludeProcessNames = lowerTrimSlice(r.ExcludeProcessNames)
	r.CmdlinePatterns = lowerTrimSlice(r.CmdlinePatterns)
	r.ExcludeCmdlinePatterns = lowerTrimSlice(r.ExcludeCmdlinePatterns)
	r.SystemdUnits = lowerTrimSlice(r.SystemdUnits)
	return r
}

func lowerTrimSlice(in []string) []string {
	if len(in) == 0 {
		return nil
	}
	out := make([]string, 0, len(in))
	for _, item := range in {
		if v := strings.ToLower(strings.TrimSpace(item)); v != "" {
			out = append(out, v)
		}
	}
	return out
}

func sortRules(rules []StackRule) {
	slices.SortFunc(rules, func(a, b StackRule) int {
		if a.Priority != b.Priority {
			if a.Priority > b.Priority {
				return -1
			}
			return 1
		}
		return strings.Compare(a.ID, b.ID)
	})
}

func excludedByPattern(base string, excludes []string) bool {
	for _, ex := range excludes {
		if strings.Contains(base, ex) {
			return true
		}
	}
	return false
}

func matchImagePattern(repo, base, pat string) bool {
	if strings.Contains(pat, "/") {
		// Exact repo match or registry-prefixed suffix match (e.g. docker.io/bitnami/redis).
		return repo == pat || strings.HasSuffix(repo, "/"+pat)
	}
	return base == pat
}
