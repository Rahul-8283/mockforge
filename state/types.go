package state

import (
	"errors"
	"maps"
)

var (
	// ErrNotFound indicates a requested entity ID or cursor does not exist in the registry.
	ErrNotFound = errors.New("resource not found")
	// ErrInvalidTransition indicates a state transition is disallowed from the entity's current status.
	ErrInvalidTransition = errors.New("invalid state transition")
	// ErrUnknownResource indicates no ResourceConfig is registered for the given resource type.
	ErrUnknownResource = errors.New("unknown resource type")
)

// TransitionRule defines a valid state transition triggered by an action endpoint.
type TransitionRule struct {
	From  []string `yaml:"from" json:"from"`
	To    string   `yaml:"to" json:"to"`
	Event string   `yaml:"event,omitempty" json:"event,omitempty"`
}

// ResourceConfig configures stateful tracking for a REST resource family (e.g., /v1/orders).
type ResourceConfig struct {
	Name           string                    `yaml:"name" json:"name"`
	CollectionPath string                    `yaml:"collection_path" json:"collection_path"`
	ItemTemplate   string                    `yaml:"item_template" json:"item_template"`
	IDPrefix       string                    `yaml:"id_prefix" json:"id_prefix"`
	IDParam        string                    `yaml:"id_param,omitempty" json:"id_param,omitempty"`
	InitialStatus  string                    `yaml:"initial_status,omitempty" json:"initial_status,omitempty"`
	Strict         bool                      `yaml:"strict,omitempty" json:"strict,omitempty"`
	Transitions    map[string]TransitionRule `yaml:"transitions,omitempty" json:"transitions,omitempty"`
}

// Entity represents a live in-memory tracked resource instance.
type Entity struct {
	ID         string         `json:"id"`
	Type       string         `json:"type"`
	Status     string         `json:"status"`
	Attributes map[string]any `json:"attributes,omitempty"`
	CreatedAt  int64          `json:"created_at"`
	UpdatedAt  int64          `json:"updated_at"`
}

// Clone returns a deep copy of the entity safe for concurrent callers.
func (e *Entity) Clone() *Entity {
	if e == nil {
		return nil
	}
	cp := *e
	if e.Attributes != nil {
		cp.Attributes = maps.Clone(e.Attributes)
	}
	return &cp
}

// ToJSONMap flattens the entity into a provider-style JSON object (id, status, created_at, attributes).
func (e *Entity) ToJSONMap() map[string]any {
	out := make(map[string]any, len(e.Attributes)+4)
	for k, v := range e.Attributes {
		out[k] = v
	}
	out["id"] = e.ID
	out["object"] = singularize(e.Type)
	out["status"] = e.Status
	out["created_at"] = e.CreatedAt
	out["updated_at"] = e.UpdatedAt
	return out
}

// ListPage holds a paginated slice of entities and cursor metadata.
type ListPage struct {
	Items      []*Entity `json:"data"`
	HasMore    bool      `json:"has_more"`
	NextCursor string    `json:"next_cursor,omitempty"`
}

func singularize(name string) string {
	if len(name) > 1 && name[len(name)-1] == 's' {
		return name[:len(name)-1]
	}
	return name
}
