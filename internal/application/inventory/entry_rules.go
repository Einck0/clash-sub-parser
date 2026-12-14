package inventory

import (
	"context"
	"regexp"
	"strings"

	"clash-sub-parser/internal/domain"
	"clash-sub-parser/internal/parser"
)

// Prepare once per fetch, before taking the writer lock. Keep the original
// name on the parser item for classification and durable source anchors.
type entryDecision struct {
	name     string
	filtered bool
}

func prepareEntries(ctx context.Context, items []parser.ParsedNodeWithCredentials, cfg domain.SubscriptionConfig) ([]entryDecision, map[string]int, int, error) {
	renamers := make([]func(string) string, 0, len(cfg.RenameRules))
	for _, rule := range cfg.RenameRules {
		if rule.Pattern == "" {
			continue
		}
		re, err := regexp.Compile(rule.Pattern)
		if err != nil {
			renamers = append(renamers, func(name string) string { return strings.ReplaceAll(name, rule.Pattern, rule.Replace) })
		} else {
			renamers = append(renamers, func(name string) string { return re.ReplaceAllString(name, rule.Replace) })
		}
	}
	var includes, excludes []func(string) bool
	for _, rule := range cfg.FilterRules {
		pattern := strings.TrimSpace(rule.Pattern)
		if pattern == "" {
			continue
		}
		var match func(string) bool
		if re, err := regexp.Compile("(?i)" + pattern); err == nil {
			match = re.MatchString
		} else {
			literal := strings.ToLower(pattern)
			match = func(name string) bool { return strings.Contains(strings.ToLower(name), literal) }
		}
		if strings.EqualFold(strings.TrimSpace(rule.Type), "exclude") {
			excludes = append(excludes, match)
		} else {
			includes = append(includes, match)
		}
	}
	matches := func(patterns []func(string) bool, name, raw string) bool {
		for _, match := range patterns {
			if match(name) || (raw != name && match(raw)) {
				return true
			}
		}
		return false
	}
	decisions := make([]entryDecision, len(items))
	counts := make(map[string]int, len(items))
	filteredCount := 0
	for i := range items {
		if err := ctx.Err(); err != nil {
			return nil, nil, 0, err
		}
		node := &items[i].Normalized.Node
		name := node.DisplayName
		for _, rename := range renamers {
			name = rename(name)
		}
		filtered := matches(excludes, name, node.DisplayName) || (len(includes) > 0 && !matches(includes, name, node.DisplayName))
		decisions[i] = entryDecision{name: name, filtered: filtered}
		if filtered {
			filteredCount++
		} else {
			counts[name+"|"+string(node.Protocol)]++
		}
	}
	return decisions, counts, filteredCount, nil
}
