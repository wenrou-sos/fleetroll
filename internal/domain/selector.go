package domain

import (
	"fmt"
	"sort"
	"strings"
)

type Selector struct {
	Match map[string]string `json:"match"`
}

func NewSelector(match map[string]string) (Selector, error) {
	if len(match) == 0 {
		return Selector{}, Validation("empty_selector", "rollout selector is required", map[string]string{
			"selector": "provide at least one label",
		})
	}
	if len(match) > 16 {
		return Selector{}, Validation("selector_too_large", "rollout selector has too many labels", map[string]string{
			"selector": "at most 16 labels are allowed",
		})
	}
	normalized := make(map[string]string, len(match))
	for key, value := range match {
		key = strings.ToLower(strings.TrimSpace(key))
		value = strings.TrimSpace(value)
		if err := ValidateIdentifier("selector."+key, key); err != nil {
			return Selector{}, err
		}
		if value == "" || len(value) > 100 {
			return Selector{}, Validation("invalid_selector_value", "selector value is invalid", map[string]string{
				"selector." + key: "must contain 1-100 characters",
			})
		}
		normalized[key] = value
	}
	return Selector{Match: normalized}, nil
}

func (s Selector) Matches(labels map[string]string) bool {
	if len(s.Match) == 0 {
		return false
	}
	for key, expected := range s.Match {
		if labels[key] != expected {
			return false
		}
	}
	return true
}

func (s Selector) String() string {
	keys := make([]string, 0, len(s.Match))
	for key := range s.Match {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	parts := make([]string, 0, len(keys))
	for _, key := range keys {
		parts = append(parts, fmt.Sprintf("%s=%s", key, s.Match[key]))
	}
	return strings.Join(parts, ",")
}
