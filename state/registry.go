package state

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"maps"
	"slices"
	"strings"
	"sync"
	"time"
)

const (
	defaultListLimit = 10
	maxListLimit     = 100
)

type resourceBucket struct {
	cfg      ResourceConfig
	entities map[string]*Entity
	order    []string
}

// Registry is a thread-safe in-memory store for tracked resources, state transitions, and pagination.
type Registry struct {
	mu      sync.RWMutex
	buckets map[string]*resourceBucket
	nowFn   func() time.Time
}

// NewRegistry initializes an in-memory Registry for the configured resource families.
func NewRegistry(resources []ResourceConfig) *Registry {
	buckets := make(map[string]*resourceBucket, len(resources))
	for _, rc := range resources {
		if rc.Name == "" {
			continue
		}
		if rc.IDParam == "" {
			rc.IDParam = "id"
		}
		if rc.InitialStatus == "" {
			rc.InitialStatus = "created"
		}
		if rc.IDPrefix == "" {
			rc.IDPrefix = singularize(rc.Name) + "_"
		}
		buckets[rc.Name] = &resourceBucket{
			cfg:      rc,
			entities: make(map[string]*Entity),
		}
	}
	return &Registry{
		buckets: buckets,
		nowFn:   time.Now,
	}
}

// Configs returns a copy of all registered ResourceConfigs.
func (r *Registry) Configs() []ResourceConfig {
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := make([]ResourceConfig, 0, len(r.buckets))
	for _, b := range r.buckets {
		out = append(out, b.cfg)
	}
	return out
}

// Create allocates a new entity with a prefixed ID and initial status, storing it in insertion order.
func (r *Registry) Create(resourceType string, attrs map[string]any) (*Entity, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	b, ok := r.buckets[resourceType]
	if !ok {
		return nil, fmt.Errorf("%w: %s", ErrUnknownResource, resourceType)
	}

	id := generatePrefixedID(b.cfg.IDPrefix)
	now := r.nowFn().UTC().Unix()

	var clonedAttrs map[string]any
	if attrs != nil {
		clonedAttrs = maps.Clone(attrs)
	}

	ent := &Entity{
		ID:         id,
		Type:       resourceType,
		Status:     b.cfg.InitialStatus,
		Attributes: clonedAttrs,
		CreatedAt:  now,
		UpdatedAt:  now,
	}
	b.entities[id] = ent
	b.order = append(b.order, id)
	return ent.Clone(), nil
}

// Get retrieves a tracked entity by (resourceType, id).
func (r *Registry) Get(resourceType, id string) (*Entity, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()

	b, ok := r.buckets[resourceType]
	if !ok {
		return nil, false
	}
	ent, found := b.entities[id]
	if !found {
		return nil, false
	}
	return ent.Clone(), true
}

// Transition validates and applies a configured state transition for (resourceType, id, action).
// It returns the updated entity snapshot and any configured lifecycle event name.
func (r *Registry) Transition(resourceType, id, action string, attrs map[string]any) (*Entity, string, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	b, ok := r.buckets[resourceType]
	if !ok {
		return nil, "", fmt.Errorf("%w: %s", ErrUnknownResource, resourceType)
	}
	ent, found := b.entities[id]
	if !found {
		return nil, "", fmt.Errorf("%w: %s %q", ErrNotFound, resourceType, id)
	}

	rule, hasRule := b.cfg.Transitions[strings.ToLower(strings.TrimSpace(action))]
	if !hasRule {
		return nil, "", fmt.Errorf("%w: action %q is not defined for %s", ErrInvalidTransition, action, resourceType)
	}
	if len(rule.From) > 0 && !slices.Contains(rule.From, ent.Status) {
		return nil, "", fmt.Errorf("%w: cannot %s %s %q from status %q", ErrInvalidTransition, action, resourceType, id, ent.Status)
	}

	ent.Status = rule.To
	ent.UpdatedAt = r.nowFn().UTC().Unix()
	if len(attrs) > 0 {
		if ent.Attributes == nil {
			ent.Attributes = make(map[string]any, len(attrs))
		}
		for k, v := range attrs {
			if k == "id" || k == "status" || k == "created_at" {
				continue
			}
			ent.Attributes[k] = v
		}
	}

	return ent.Clone(), rule.Event, nil
}

// List returns a cursor-paginated slice of entities in insertion order.
func (r *Registry) List(resourceType string, limit int, startingAfter string) (ListPage, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()

	b, ok := r.buckets[resourceType]
	if !ok {
		return ListPage{}, fmt.Errorf("%w: %s", ErrUnknownResource, resourceType)
	}

	if limit <= 0 {
		limit = defaultListLimit
	} else if limit > maxListLimit {
		limit = maxListLimit
	}

	startIdx := 0
	if startingAfter != "" {
		idx := slices.Index(b.order, startingAfter)
		if idx < 0 {
			if b.cfg.Strict {
				return ListPage{}, fmt.Errorf("%w: cursor %q", ErrNotFound, startingAfter)
			}
			return ListPage{Items: []*Entity{}, HasMore: false}, nil
		}
		startIdx = idx + 1
	}

	if startIdx >= len(b.order) {
		return ListPage{Items: []*Entity{}, HasMore: false}, nil
	}

	endIdx := startIdx + limit
	hasMore := false
	if endIdx < len(b.order) {
		hasMore = true
	} else {
		endIdx = len(b.order)
	}

	items := make([]*Entity, 0, endIdx-startIdx)
	for _, id := range b.order[startIdx:endIdx] {
		if ent, exists := b.entities[id]; exists {
			items = append(items, ent.Clone())
		}
	}

	nextCursor := ""
	if hasMore && len(items) > 0 {
		nextCursor = items[len(items)-1].ID
	}

	return ListPage{
		Items:      items,
		HasMore:    hasMore,
		NextCursor: nextCursor,
	}, nil
}

// Reset clears all tracked entities across all resource types without altering configuration.
func (r *Registry) Reset() {
	r.mu.Lock()
	defer r.mu.Unlock()

	for _, b := range r.buckets {
		b.entities = make(map[string]*Entity)
		b.order = nil
	}
}

func generatePrefixedID(prefix string) string {
	var buf [6]byte
	_, _ = rand.Read(buf[:])
	return prefix + hex.EncodeToString(buf[:])
}
