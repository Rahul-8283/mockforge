package state

import (
	"encoding/json"
	"net/http"
	"strings"
	"sync"
	"testing"
)

func ordersResource(strict bool) ResourceConfig {
	return ResourceConfig{
		Name:           "orders",
		CollectionPath: "/v1/orders",
		ItemTemplate:   "/v1/orders/:id",
		IDPrefix:       "order_",
		InitialStatus:  "created",
		Strict:         strict,
		Transitions: map[string]TransitionRule{
			"authorize": {From: []string{"created"}, To: "authorized", Event: "payment.authorized"},
			"capture":   {From: []string{"created", "authorized"}, To: "captured", Event: "payment.captured"},
			"refund":    {From: []string{"captured"}, To: "refunded", Event: "payment.refunded"},
		},
	}
}

func TestStateCreateGetTransitionAndHydration(t *testing.T) {
	reg := NewRegistry([]ResourceConfig{ordersResource(true)})

	// 1. POST /v1/orders with cassette template hydration
	template := []byte(`{"id":"order_static","status":"created","provider":"razorpay"}`)
	createRes := reg.HandleRequest(RequestInput{
		Method:  http.MethodPost,
		RawPath: "/v1/orders",
		Body:    []byte(`{"amount":50000,"currency":"INR"}`),
	}, template)
	if !createRes.Handled || createRes.StatusCode != http.StatusOK || createRes.Entity == nil {
		t.Fatalf("unexpected create result: %+v", createRes)
	}
	id := createRes.Entity.ID
	if !strings.HasPrefix(id, "order_") {
		t.Fatalf("expected order_ prefix, got %q", id)
	}

	var createdJSON map[string]any
	if err := json.Unmarshal(createRes.Body, &createdJSON); err != nil {
		t.Fatalf("unmarshal create body: %v", err)
	}
	if createdJSON["id"] != id || createdJSON["status"] != "created" || createdJSON["provider"] != "razorpay" {
		t.Fatalf("hydrated create JSON mismatch: %v", createdJSON)
	}

	// 2. GET /v1/orders/:id returns exact created entity
	getRes := reg.HandleRequest(RequestInput{
		Method:      http.MethodGet,
		RawPath:     "/v1/orders/" + id,
		RouteParams: map[string]string{"id": id},
	}, nil)
	if !getRes.Handled || getRes.StatusCode != http.StatusOK || getRes.Entity.ID != id {
		t.Fatalf("unexpected GET result: %+v", getRes)
	}

	// 3. Transitions: created -> authorized -> captured -> refunded
	authRes := reg.HandleRequest(RequestInput{
		Method:  http.MethodPost,
		RawPath: "/v1/orders/" + id + "/authorize",
	}, nil)
	if authRes.StatusCode != http.StatusOK || authRes.Entity.Status != "authorized" || authRes.Event != "payment.authorized" {
		t.Fatalf("unexpected authorize result: %+v", authRes)
	}

	capRes := reg.HandleRequest(RequestInput{
		Method:  http.MethodPost,
		RawPath: "/v1/orders/" + id + "/capture",
	}, nil)
	if capRes.StatusCode != http.StatusOK || capRes.Entity.Status != "captured" || capRes.Event != "payment.captured" {
		t.Fatalf("unexpected capture result: %+v", capRes)
	}

	refRes := reg.HandleRequest(RequestInput{
		Method:  http.MethodPost,
		RawPath: "/v1/orders/" + id + "/refund",
	}, nil)
	if refRes.StatusCode != http.StatusOK || refRes.Entity.Status != "refunded" || refRes.Event != "payment.refunded" {
		t.Fatalf("unexpected refund result: %+v", refRes)
	}

	// 4. Invalid transition: capturing an already refunded order -> 400 error JSON
	invalidRes := reg.HandleRequest(RequestInput{
		Method:  http.MethodPost,
		RawPath: "/v1/orders/" + id + "/capture",
	}, nil)
	if !invalidRes.Handled || invalidRes.StatusCode != http.StatusBadRequest {
		t.Fatalf("expected 400 on invalid transition, got %+v", invalidRes)
	}
	if !strings.Contains(string(invalidRes.Body), "invalid_state_transition") {
		t.Fatalf("expected invalid_state_transition code, got %s", string(invalidRes.Body))
	}
}

func TestStateUnknownIDStrictVsFallback(t *testing.T) {
	strictReg := NewRegistry([]ResourceConfig{ordersResource(true)})
	strictRes := strictReg.HandleRequest(RequestInput{
		Method:  http.MethodGet,
		RawPath: "/v1/orders/order_missing",
	}, nil)
	if !strictRes.Handled || strictRes.StatusCode != http.StatusNotFound {
		t.Fatalf("expected 404 in strict mode, got %+v", strictRes)
	}
	if !strings.Contains(string(strictRes.Body), "resource_not_found") {
		t.Fatalf("expected resource_not_found JSON, got %s", string(strictRes.Body))
	}

	nonStrictReg := NewRegistry([]ResourceConfig{ordersResource(false)})
	fallbackRes := nonStrictReg.HandleRequest(RequestInput{
		Method:  http.MethodGet,
		RawPath: "/v1/orders/order_missing",
	}, nil)
	if fallbackRes.Handled {
		t.Fatalf("expected Handled=false fallback in non-strict mode, got %+v", fallbackRes)
	}
}

func TestStatePaginationCursorsAndReset(t *testing.T) {
	reg := NewRegistry([]ResourceConfig{
		ordersResource(true),
		{Name: "payments", CollectionPath: "/v1/payments", ItemTemplate: "/v1/payments/:id", IDPrefix: "pay_"},
		{Name: "messages", CollectionPath: "/v1/messages", ItemTemplate: "/v1/messages/:id", IDPrefix: "msg_"},
	})

	var ids []string
	for i := 0; i < 5; i++ {
		ent, err := reg.Create("orders", map[string]any{"seq": i})
		if err != nil {
			t.Fatalf("Create %d failed: %v", i, err)
		}
		ids = append(ids, ent.ID)
	}

	page1 := reg.HandleRequest(RequestInput{
		Method:   http.MethodGet,
		RawPath:  "/v1/orders",
		RawQuery: "limit=2",
	}, nil)
	if page1.StatusCode != http.StatusOK {
		t.Fatalf("page1 status=%d", page1.StatusCode)
	}
	var p1 struct {
		Data       []map[string]any `json:"data"`
		HasMore    bool             `json:"has_more"`
		NextCursor string           `json:"next_cursor"`
	}
	if err := json.Unmarshal(page1.Body, &p1); err != nil {
		t.Fatalf("unmarshal page1: %v", err)
	}
	if len(p1.Data) != 2 || !p1.HasMore || p1.NextCursor != ids[1] || p1.Data[0]["id"] != ids[0] {
		t.Fatalf("unexpected page1: %+v", p1)
	}

	page2 := reg.HandleRequest(RequestInput{
		Method:   http.MethodGet,
		RawPath:  "/v1/orders",
		RawQuery: "limit=2&starting_after=" + p1.NextCursor,
	}, nil)
	var p2 struct {
		Data       []map[string]any `json:"data"`
		HasMore    bool             `json:"has_more"`
		NextCursor string           `json:"next_cursor"`
	}
	if err := json.Unmarshal(page2.Body, &p2); err != nil {
		t.Fatalf("unmarshal page2: %v", err)
	}
	if len(p2.Data) != 2 || !p2.HasMore || p2.Data[0]["id"] != ids[2] || p2.Data[1]["id"] != ids[3] {
		t.Fatalf("unexpected page2: %+v", p2)
	}

	page3 := reg.HandleRequest(RequestInput{
		Method:   http.MethodGet,
		RawPath:  "/v1/orders",
		RawQuery: "limit=2&starting_after=" + p2.NextCursor,
	}, nil)
	var p3 struct {
		Data    []map[string]any `json:"data"`
		HasMore bool             `json:"has_more"`
	}
	_ = json.Unmarshal(page3.Body, &p3)
	if len(p3.Data) != 1 || p3.HasMore || p3.Data[0]["id"] != ids[4] {
		t.Fatalf("unexpected page3: %+v", p3)
	}

	// Reset clears all entities.
	reg.Reset()
	afterReset, err := reg.List("orders", 10, "")
	if err != nil || len(afterReset.Items) != 0 || afterReset.HasMore {
		t.Fatalf("expected empty list after Reset(), got %+v (err=%v)", afterReset, err)
	}
}

func TestStateConcurrentTransitionsUnderRace(t *testing.T) {
	reg := NewRegistry([]ResourceConfig{ordersResource(true)})
	ent, err := reg.Create("orders", map[string]any{"amount": 100})
	if err != nil {
		t.Fatalf("Create failed: %v", err)
	}

	const workers = 20
	var wg sync.WaitGroup
	var successCount int
	var mu sync.Mutex

	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			res := reg.HandleRequest(RequestInput{
				Method:  http.MethodPost,
				RawPath: "/v1/orders/" + ent.ID + "/authorize",
			}, nil)
			if res.StatusCode == http.StatusOK {
				mu.Lock()
				successCount++
				mu.Unlock()
			}
			_ = reg.HandleRequest(RequestInput{
				Method:  http.MethodGet,
				RawPath: "/v1/orders/" + ent.ID,
			}, nil)
		}()
	}
	wg.Wait()

	// Only 1 goroutine should win the created -> authorized transition.
	if successCount != 1 {
		t.Fatalf("expected exactly 1 winning authorize transition, got %d", successCount)
	}
}
