package verify

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"sort"
	"strings"
)

// Kind identifies the structural JSON AST node type.
type Kind string

const (
	KindObject  Kind = "object"
	KindArray   Kind = "array"
	KindString  Kind = "string"
	KindInteger Kind = "integer"
	KindNumber  Kind = "number"
	KindBoolean Kind = "boolean"
	KindNull    Kind = "null"
	KindUnion   Kind = "union"
	KindAny     Kind = "any"
)

// ASTNode captures structural JSON types and field presence while ignoring volatile scalar values.
type ASTNode struct {
	Kind     Kind
	Fields   map[string]ASTNode
	Required map[string]bool
	Element  *ASTNode
	Variants []ASTNode
}

// BuildASTFromJSON decodes raw JSON bytes into a structural ASTNode using json.Number to
// distinguish integer vs floating-point number shapes accurately.
func BuildASTFromJSON(raw []byte) (ASTNode, error) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 {
		return ASTNode{}, fmt.Errorf("empty JSON payload")
	}

	dec := json.NewDecoder(bytes.NewReader(trimmed))
	dec.UseNumber()

	var root any
	if err := dec.Decode(&root); err != nil {
		return ASTNode{}, err
	}
	var trailing any
	if err := dec.Decode(&trailing); err != io.EOF {
		return ASTNode{}, fmt.Errorf("unexpected trailing JSON token")
	}
	return nodeFromValue(root), nil
}

// MergeSchemaOptionality annotates an object/array AST using an inferred SchemaRecord JSON document
// so fields known to be optional from prior samples are not flagged as breaking if omitted.
func MergeSchemaOptionality(node ASTNode, schemaJSON []byte) ASTNode {
	var raw map[string]any
	if len(bytes.TrimSpace(schemaJSON)) == 0 {
		return node
	}
	if err := json.Unmarshal(schemaJSON, &raw); err != nil {
		return node
	}
	return mergeSchemaNode(node, raw)
}

func mergeSchemaNode(node ASTNode, raw map[string]any) ASTNode {
	if node.Kind == KindObject && len(node.Fields) > 0 {
		if props, ok := raw["properties"].(map[string]any); ok {
			reqSet := make(map[string]bool)
			if reqList, ok := raw["required"].([]any); ok {
				for _, r := range reqList {
					if name, ok := r.(string); ok {
						reqSet[name] = true
					}
				}
				if node.Required == nil {
					node.Required = make(map[string]bool, len(node.Fields))
				}
				for k := range node.Fields {
					// Preserve optionality when the inferred schema knows k is not required.
					if !reqSet[k] {
						node.Required[k] = false
					}
				}
			}
			for k, child := range node.Fields {
				if propMap, ok := props[k].(map[string]any); ok {
					node.Fields[k] = mergeSchemaNode(child, propMap)
				}
			}
		}
	}
	if node.Kind == KindArray && node.Element != nil {
		if items, ok := raw["items"].(map[string]any); ok {
			merged := mergeSchemaNode(*node.Element, items)
			node.Element = &merged
		}
	}
	return node
}

func nodeFromValue(v any) ASTNode {
	switch val := v.(type) {
	case nil:
		return ASTNode{Kind: KindNull}
	case bool:
		return ASTNode{Kind: KindBoolean}
	case string:
		return ASTNode{Kind: KindString}
	case json.Number:
		s := val.String()
		if strings.ContainsAny(s, ".eE") {
			return ASTNode{Kind: KindNumber}
		}
		return ASTNode{Kind: KindInteger}
	case []any:
		if len(val) == 0 {
			return ASTNode{Kind: KindArray}
		}
		mergedElem := nodeFromValue(val[0])
		for i := 1; i < len(val); i++ {
			mergedElem = mergeAST(mergedElem, nodeFromValue(val[i]))
		}
		return ASTNode{Kind: KindArray, Element: &mergedElem}
	case map[string]any:
		fields := make(map[string]ASTNode, len(val))
		req := make(map[string]bool, len(val))
		for k, child := range val {
			fields[k] = nodeFromValue(child)
			req[k] = true
		}
		return ASTNode{
			Kind:     KindObject,
			Fields:   fields,
			Required: req,
		}
	default:
		return ASTNode{Kind: KindAny}
	}
}

func mergeAST(a, b ASTNode) ASTNode {
	if a.Kind == KindAny {
		return b
	}
	if b.Kind == KindAny {
		return a
	}
	if a.Kind == b.Kind {
		switch a.Kind {
		case KindObject:
			fields := make(map[string]ASTNode)
			req := make(map[string]bool)
			for k, va := range a.Fields {
				if vb, ok := b.Fields[k]; ok {
					fields[k] = mergeAST(va, vb)
					req[k] = a.isRequired(k) && b.isRequired(k)
				} else {
					fields[k] = va
					req[k] = false
				}
			}
			for k, vb := range b.Fields {
				if _, ok := fields[k]; !ok {
					fields[k] = vb
					req[k] = false
				}
			}
			return ASTNode{Kind: KindObject, Fields: fields, Required: req}
		case KindArray:
			if a.Element == nil {
				return b
			}
			if b.Element == nil {
				return a
			}
			merged := mergeAST(*a.Element, *b.Element)
			return ASTNode{Kind: KindArray, Element: &merged}
		case KindUnion:
			variants := append([]ASTNode(nil), a.Variants...)
			for _, vb := range b.Variants {
				variants = addVariant(variants, vb)
			}
			return ASTNode{Kind: KindUnion, Variants: variants}
		default:
			return a
		}
	}

	if (a.Kind == KindInteger && b.Kind == KindNumber) || (a.Kind == KindNumber && b.Kind == KindInteger) {
		return ASTNode{Kind: KindNumber}
	}

	var variants []ASTNode
	variants = appendVariants(variants, a)
	variants = appendVariants(variants, b)
	return ASTNode{Kind: KindUnion, Variants: variants}
}

func appendVariants(dst []ASTNode, n ASTNode) []ASTNode {
	if n.Kind == KindUnion {
		for _, v := range n.Variants {
			dst = addVariant(dst, v)
		}
		return dst
	}
	return addVariant(dst, n)
}

func addVariant(dst []ASTNode, n ASTNode) []ASTNode {
	for i := range dst {
		if dst[i].Kind == n.Kind {
			dst[i] = mergeAST(dst[i], n)
			return dst
		}
	}
	return append(dst, n)
}

func (n ASTNode) isRequired(field string) bool {
	if n.Required == nil {
		return true
	}
	v, ok := n.Required[field]
	if !ok {
		return true
	}
	return v
}

// TypeString renders a deterministic human-readable type label for reports.
func (n ASTNode) TypeString() string {
	if n.Kind == KindUnion {
		parts := make([]string, 0, len(n.Variants))
		for _, v := range n.Variants {
			parts = append(parts, string(v.Kind))
		}
		sort.Strings(parts)
		return strings.Join(parts, "|")
	}
	return string(n.Kind)
}
