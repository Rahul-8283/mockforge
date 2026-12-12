package tui

import (
	"bytes"
	"io"
	"os"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/Rahul-8283/mockforge/proxy"
	"github.com/mattn/go-isatty"
)

// DefaultEventBusCapacity is the bounded ring size for non-blocking proxy telemetry delivery.
const DefaultEventBusCapacity = 512

// EventBus is a non-blocking, bounded ring-buffered sink for proxy.TrafficEvent telemetry.
// Under high throughput bursts where UI rendering lags, the oldest unconsumed events are
// overwritten in memory so proxy request handling is never stalled.
type EventBus struct {
	mu       sync.Mutex
	ring     []proxy.TrafficEvent
	head     int
	count    int
	cap      int
	notifyCh chan struct{}
	emitted  atomic.Uint64
	dropped  atomic.Uint64
}

// NewEventBus constructs an EventBus with the requested bounded capacity (defaults to 512).
func NewEventBus(capacity int) *EventBus {
	if capacity <= 0 {
		capacity = DefaultEventBusCapacity
	}
	return &EventBus{
		ring:     make([]proxy.TrafficEvent, capacity),
		cap:      capacity,
		notifyCh: make(chan struct{}, 1),
	}
}

// Emit implements proxy.EventSink without blocking producers.
func (b *EventBus) Emit(ev proxy.TrafficEvent) {
	if b == nil {
		return
	}
	b.emitted.Add(1)

	b.mu.Lock()
	if b.count == b.cap {
		// Drop oldest unconsumed event and advance read head.
		b.ring[b.head] = ev
		b.head = (b.head + 1) % b.cap
		b.dropped.Add(1)
	} else {
		tail := (b.head + b.count) % b.cap
		b.ring[tail] = ev
		b.count++
	}
	b.mu.Unlock()

	select {
	case b.notifyCh <- struct{}{}:
	default:
	}
}

// DrainBatch pops up to max events (or all available when max <= 0) in FIFO order.
func (b *EventBus) DrainBatch(max int) []proxy.TrafficEvent {
	if b == nil {
		return nil
	}
	b.mu.Lock()
	defer b.mu.Unlock()

	if b.count == 0 {
		return nil
	}
	n := b.count
	if max > 0 && max < n {
		n = max
	}
	out := make([]proxy.TrafficEvent, 0, n)
	for i := 0; i < n; i++ {
		idx := (b.head + i) % b.cap
		out = append(out, b.ring[idx])
		b.ring[idx] = proxy.TrafficEvent{}
	}
	b.head = (b.head + n) % b.cap
	b.count -= n
	return out
}

// Notify returns a wake-up channel signaled non-blockingly whenever new events arrive.
func (b *EventBus) Notify() <-chan struct{} {
	if b == nil {
		return nil
	}
	return b.notifyCh
}

// EmittedCount returns the total number of events submitted to the bus.
func (b *EventBus) EmittedCount() uint64 {
	if b == nil {
		return 0
	}
	return b.emitted.Load()
}

// DroppedCount returns the number of oldest unconsumed events overwritten due to UI backpressure.
func (b *EventBus) DroppedCount() uint64 {
	if b == nil {
		return 0
	}
	return b.dropped.Load()
}

// Len returns the current number of buffered unconsumed events.
func (b *EventBus) Len() int {
	if b == nil {
		return 0
	}
	b.mu.Lock()
	n := b.count
	b.mu.Unlock()
	return n
}

// LogBuffer captures wrapped child stdout/stderr lines in a bounded ring buffer for the App Logs tab.
type LogBuffer struct {
	mu       sync.Mutex
	lines    []string
	cap      int
	partial  bytes.Buffer
	notifyCh chan struct{}
}

// NewLogBuffer creates a bounded line buffer (default 512 lines) implementing io.Writer.
func NewLogBuffer(capacity int) *LogBuffer {
	if capacity <= 0 {
		capacity = DefaultEventBusCapacity
	}
	return &LogBuffer{
		cap:      capacity,
		notifyCh: make(chan struct{}, 1),
	}
}

// Write appends child output bytes and splits complete lines into the ring buffer.
func (lb *LogBuffer) Write(p []byte) (int, error) {
	if lb == nil {
		return len(p), nil
	}
	lb.mu.Lock()
	_, _ = lb.partial.Write(p)
	for {
		line, err := lb.partial.ReadString('\n')
		if err != nil {
			// Put incomplete trailing fragment back until newline arrives.
			lb.partial.WriteString(line)
			break
		}
		trimmed := strings.TrimRight(line, "\r\n")
		lb.appendLineLocked(trimmed)
	}
	lb.mu.Unlock()

	select {
	case lb.notifyCh <- struct{}{}:
	default:
	}
	return len(p), nil
}

func (lb *LogBuffer) appendLineLocked(line string) {
	if len(lb.lines) >= lb.cap {
		copy(lb.lines, lb.lines[1:])
		lb.lines[len(lb.lines)-1] = line
		return
	}
	lb.lines = append(lb.lines, line)
}

// Lines returns a snapshot copy of captured log lines (oldest to newest), including any flushed partial.
func (lb *LogBuffer) Lines() []string {
	if lb == nil {
		return nil
	}
	lb.mu.Lock()
	defer lb.mu.Unlock()

	out := make([]string, len(lb.lines), len(lb.lines)+1)
	copy(out, lb.lines)
	if lb.partial.Len() > 0 {
		out = append(out, lb.partial.String())
	}
	return out
}

// Notify returns a wake-up channel signaled whenever new log output is captured.
func (lb *LogBuffer) Notify() <-chan struct{} {
	if lb == nil {
		return nil
	}
	return lb.notifyCh
}

// IsInteractiveTTY reports whether w (and stdin) are interactive terminals suitable for Bubble Tea TUI.
func IsInteractiveTTY(w io.Writer) bool {
	f, ok := w.(*os.File)
	if !ok {
		return false
	}
	return isatty.IsTerminal(f.Fd()) || isatty.IsCygwinTerminal(f.Fd())
}
