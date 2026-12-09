package verify

import (
	"fmt"
	"sort"

	"github.com/Rahul-8283/mockforge/config"
)

// DriftKind classifies a structural difference between a recorded baseline and a live response.
type DriftKind string

const (
	DriftClean           DriftKind = "CLEAN"
	DriftAddedField      DriftKind = "ADDED_FIELD"
	DriftRemovedField    DriftKind = "REMOVED_FIELD"
	DriftTypeChanged     DriftKind = "TYPE_CHANGED"
	DriftStatusChanged   DriftKind = "STATUS_CHANGED"
	DriftNonJSONResponse DriftKind = "NON_JSON_RESPONSE"
)

// Finding describes a single detected schema or HTTP contract difference.
type Finding struct {
	Kind         DriftKind `json:"kind"`
	Path         string    `json:"path"`
	ExpectedType string    `json:"expected_type,omitempty"`
	ActualType   string    `json:"actual_type,omitempty"`
	Message      string    `json:"message"`
	Breaking     bool      `json:"breaking"`
}

// DiffAST compares baseline vs live ASTs recursively and applies policy flags to mark Breaking.
func DiffAST(baseline, live ASTNode, policy config.VerifyConfig) []Finding {
	var findings []Finding
	diffRecursive("$", baseline, live, policy, &findings)
	return findings
}

func diffRecursive(path string, base, live ASTNode, policy config.VerifyConfig, out *[]Finding) {
	if base.Kind == KindAny || live.Kind == KindAny {
		return
	}

	// If baseline is a union (e.g., nullable field or polymorphic array elements), match against
	// compatible variant before declaring a type change.
	if base.Kind == KindUnion {
		for _, v := range base.Variants {
			if v.Kind == live.Kind || (v.Kind == KindNumber && live.Kind == KindInteger) {
				diffRecursive(path, v, live, policy, out)
				return
			}
		}
		*out = append(*out, Finding{
			Kind:         DriftTypeChanged,
			Path:         path,
			ExpectedType: base.TypeString(),
			ActualType:   live.TypeString(),
			Message:      fmt.Sprintf("%s changed type from %s to %s", path, base.TypeString(), live.TypeString()),
			Breaking:     policy.FailOnTypeChange,
		})
		return
	}

	// If live array contained mixed primitive/null shapes, evaluate compatible variant or report union drift.
	if live.Kind == KindUnion {
		var nonNull []ASTNode
		for _, v := range live.Variants {
			if v.Kind != KindNull {
				nonNull = append(nonNull, v)
			}
		}
		if len(nonNull) == 1 && (nonNull[0].Kind == base.Kind || (base.Kind == KindNumber && nonNull[0].Kind == KindInteger)) {
			diffRecursive(path, base, nonNull[0], policy, out)
			return
		}
		*out = append(*out, Finding{
			Kind:         DriftTypeChanged,
			Path:         path,
			ExpectedType: base.TypeString(),
			ActualType:   live.TypeString(),
			Message:      fmt.Sprintf("%s changed type from %s to %s", path, base.TypeString(), live.TypeString()),
			Breaking:     policy.FailOnTypeChange,
		})
		return
	}

	// Baseline null from an earlier sample should not mask later non-null schemas if optional/nullable,
	// nor crash; report as type change only if baseline wasn't a union.
	if !typesCompatible(base.Kind, live.Kind) {
		*out = append(*out, Finding{
			Kind:         DriftTypeChanged,
			Path:         path,
			ExpectedType: base.TypeString(),
			ActualType:   live.TypeString(),
			Message:      fmt.Sprintf("%s changed type from %s to %s", path, base.TypeString(), live.TypeString()),
			Breaking:     policy.FailOnTypeChange,
		})
		return
	}

	switch base.Kind {
	case KindObject:
		baseKeys := sortedFieldKeys(base.Fields)
		for _, k := range baseKeys {
			childPath := path + "." + k
			liveChild, exists := live.Fields[k]
			if !exists {
				if !base.isRequired(k) {
					continue
				}
				*out = append(*out, Finding{
					Kind:         DriftRemovedField,
					Path:         childPath,
					ExpectedType: base.Fields[k].TypeString(),
					Message:      fmt.Sprintf("%s removed in live response", childPath),
					Breaking:     policy.FailOnRemovedField,
				})
				continue
			}
			diffRecursive(childPath, base.Fields[k], liveChild, policy, out)
		}

		liveKeys := sortedFieldKeys(live.Fields)
		for _, k := range liveKeys {
			if _, exists := base.Fields[k]; !exists {
				childPath := path + "." + k
				*out = append(*out, Finding{
					Kind:       DriftAddedField,
					Path:       childPath,
					ActualType: live.Fields[k].TypeString(),
					Message:    fmt.Sprintf("%s added in live response (%s)", childPath, live.Fields[k].TypeString()),
					Breaking:   policy.FailOnAddedField,
				})
			}
		}

	case KindArray:
		if base.Element == nil || live.Element == nil {
			// Either recorded baseline or live array is empty; no concrete element drift.
			return
		}
		diffRecursive(path+"[]", *base.Element, *live.Element, policy, out)
	}
}

func typesCompatible(base, live Kind) bool {
	if base == live {
		return true
	}
	// A baseline float field can legally serialize whole-number values without decimals in JSON.
	if base == KindNumber && live == KindInteger {
		return true
	}
	return false
}

func sortedFieldKeys(m map[string]ASTNode) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}
