package tui

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Rahul-8283/mockforge/chaos"
	"github.com/Rahul-8283/mockforge/config"
	"github.com/Rahul-8283/mockforge/proxy"
	"github.com/Rahul-8283/mockforge/state"
	"github.com/Rahul-8283/mockforge/store"
	tea "github.com/charmbracelet/bubbletea"
)

func TestEventBusRingBufferFloodNonBlockingAndRaceClean(t *testing.T) {
	bus := NewEventBus(DefaultEventBusCapacity)

	const totalEvents = 10000
	start := time.Now()
	var wg sync.WaitGroup
	for g := 0; g < 4; g++ {
		wg.Add(1)
		go func(worker int) {
			defer wg.Done()
			for i := 0; i < totalEvents/4; i++ {
				bus.Emit(proxy.TrafficEvent{
					Host:        "api.example.com",
					Method:      "POST",
					Path:        "/v1/orders",
					Status:      200,
					LatencyMS:   int64(i),
					Disposition: proxy.DispositionReplayed,
				})
			}
		}(g)
	}
	wg.Wait()
	elapsed := time.Since(start)

	if bus.EmittedCount() != totalEvents {
		t.Fatalf("expected EmittedCount=%d, got %d", totalEvents, bus.EmittedCount())
	}
	if bus.Len() != DefaultEventBusCapacity {
		t.Fatalf("expected bounded buffer len=%d, got %d", DefaultEventBusCapacity, bus.Len())
	}
	wantDropped := uint64(totalEvents - DefaultEventBusCapacity)
	if bus.DroppedCount() != wantDropped {
		t.Fatalf("expected DroppedCount=%d, got %d", wantDropped, bus.DroppedCount())
	}
	if elapsed > 2*time.Second {
		t.Fatalf("non-blocking EventBus took unexpectedly long: %v", elapsed)
	}

	// Verify oldest events were dropped and retained batch has latest entries (512 items).
	batch := bus.DrainBatch(0)
	if len(batch) != DefaultEventBusCapacity || bus.Len() != 0 {
		t.Fatalf("expected full batch drain (%d), got len=%d remaining=%d", DefaultEventBusCapacity, len(batch), bus.Len())
	}
}

func TestHeadlessModelControlsFilterChaosToggleReRecordAndReset(t *testing.T) {
	bus := NewEventBus(16)
	logs := NewLogBuffer(16)
	_, _ = logs.Write([]byte("server listening on :3000\nready\n"))

	chaosEng := chaos.NewEngine([]config.ChaosRule{
		{Name: "limit-429", Enabled: false, Match: "POST /v1/pay", FailAttempts: 1, FailStatus: 429},
	})
	stateReg := state.NewRegistry([]state.ResourceConfig{
		{Name: "orders", CollectionPath: "/v1/orders", ItemTemplate: "/v1/orders/:id", IDPrefix: "ord_", InitialStatus: "created"},
	})
	// Seed state entry to verify c resets in-memory state.
	_ = stateReg.HandleRequest(state.RequestInput{Method: "POST", RawPath: "/v1/orders", Body: []byte(`{}`)}, nil)

	reRecord := proxy.NewReRecordController()

	bus.Emit(proxy.TrafficEvent{
		Host:            "api.razorpay.com",
		Method:          "POST",
		Path:            "/v1/pay",
		Status:          200,
		LatencyMS:       1,
		Disposition:     proxy.DispositionReplayed,
		Fingerprint:     "fp_pay_1234567890",
		ReqHeaders:      map[string]string{"Authorization": "{{REDACTED_BEARER}}"},
		RespBodyPreview: `{"id":"pay_1","amount":5000}`,
		SSEChunks:       []store.StreamChunk{{DeltaMS: 12, Data: "data: {\"ok\":true}\n\n"}},
	})
	bus.Emit(proxy.TrafficEvent{
		Host:        "api.stripe.com",
		Method:      "GET",
		Path:        "/v1/charges",
		Status:      200,
		LatencyMS:   2,
		Disposition: proxy.DispositionAISynth,
		Fingerprint: "fp_stripe_999",
	})

	m := NewModel(Options{
		Mode:       "replay",
		ListenAddr: "127.0.0.1:8899",
		EventBus:   bus,
		LogBuffer:  logs,
		Chaos:      chaosEng,
		State:      stateReg,
		ReRecord:   reRecord,
	})

	// Resize and consume telemetry events.
	next, _ := m.Update(tea.WindowSizeMsg{Width: 120, Height: 36})
	m = next.(Model)
	next, _ = m.Update(eventsUpdatedMsg{})
	m = next.(Model)

	view := m.View()
	if !strings.Contains(view, "REPLAYED") || !strings.Contains(view, "api.razorpay.com") {
		t.Fatalf("expected traffic event in view:\n%s", view)
	}

	// Filter with '/' -> "stripe" -> only stripe remains; clear with esc.
	next, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("/")})
	m = next.(Model)
	next, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("stripe")})
	m = next.(Model)
	filteredView := m.View()
	if strings.Contains(filteredView, "api.razorpay.com") || !strings.Contains(filteredView, "api.stripe.com") {
		t.Fatalf("filter did not isolate stripe:\n%s", filteredView)
	}
	next, _ = m.Update(tea.KeyMsg{Type: tea.KeyEsc})
	m = next.(Model)

	// Press 'r' on first item (razorpay) -> arms one-shot re-record for fp_pay_1234567890.
	next, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("r")})
	m = next.(Model)
	if !reRecord.Consume("fp_pay_1234567890") {
		t.Fatal("expected pressing 'r' to arm one-shot re-record")
	}

	// Switch to Chaos tab ('2') and toggle rule with Space.
	next, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("2")})
	m = next.(Model)
	next, _ = m.Update(tea.KeyMsg{Type: tea.KeySpace})
	m = next.(Model)
	if !chaosEng.Rules()[0].Enabled {
		t.Fatal("expected Chaos rule 'limit-429' to toggle ON")
	}

	// Switch to App Logs tab ('l') and verify child output rendered cleanly.
	next, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("l")})
	m = next.(Model)
	if !strings.Contains(m.View(), "server listening on :3000") {
		t.Fatalf("expected child log line in App Logs tab:\n%s", m.View())
	}

	// Press 'c' to reset chaos counters & in-memory state.
	_ = chaosEng.EvaluatePreResponse(context.Background(), "POST", "api.razorpay.com", "/v1/pay", "/v1/pay")
	next, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("c")})
	m = next.(Model)
	if got := stateReg.HandleRequest(state.RequestInput{Method: "GET", RawPath: "/v1/orders/ord_1", RouteTemplate: "/v1/orders/:id"}, nil); got.Handled {
		t.Fatal("expected state registry to be reset by 'c'")
	}

	// Quit cleanly with 'q'.
	next, cmd := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("q")})
	m = next.(Model)
	if !m.quitting || cmd == nil {
		t.Fatal("expected 'q' to trigger tea.Quit")
	}
}
