package tui

import (
	"bytes"
	"encoding/json"
	"fmt"
	"sort"
	"strings"

	"github.com/Rahul-8283/mockforge/chaos"
	"github.com/Rahul-8283/mockforge/proxy"
	"github.com/Rahul-8283/mockforge/state"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
)

// Tab identifies the active view in the TUI dashboard.
type Tab int

const (
	TabTraffic Tab = iota
	TabChaos
	TabLogs
)

const maxFeedEntries = 512

// Options configures the Bubble Tea TUI dashboard model and runtime hooks.
type Options struct {
	Mode       string
	ListenAddr string
	EventBus   *EventBus
	LogBuffer  *LogBuffer
	Chaos      *chaos.Engine
	State      *state.Registry
	ReRecord   *proxy.ReRecordController
}

type eventsUpdatedMsg struct{}
type logsUpdatedMsg struct{}

// Model implements tea.Model for MockForge's live traffic, chaos, re-record, and log dashboard.
type Model struct {
	opts Options

	activeTab    Tab
	events       []proxy.TrafficEvent
	selectedIdx  int
	chaosIdx     int
	filterMode   bool
	filterText   string
	statusNotice string
	counts       map[proxy.Disposition]int64
	width        int
	height       int
	quitting     bool
}

// NewModel creates an initialized Bubble Tea Model.
func NewModel(opts Options) Model {
	return Model{
		opts:   opts,
		counts: make(map[proxy.Disposition]int64),
		width:  100,
		height: 30,
	}
}

// Init schedules initial non-blocking subscriptions for EventBus and LogBuffer.
func (m Model) Init() tea.Cmd {
	var cmds []tea.Cmd
	if m.opts.EventBus != nil {
		cmds = append(cmds, waitEventBusCmd(m.opts.EventBus))
	}
	if m.opts.LogBuffer != nil {
		cmds = append(cmds, waitLogBufferCmd(m.opts.LogBuffer))
	}
	return tea.Batch(cmds...)
}

func waitEventBusCmd(bus *EventBus) tea.Cmd {
	return func() tea.Msg {
		<-bus.Notify()
		return eventsUpdatedMsg{}
	}
}

func waitLogBufferCmd(lb *LogBuffer) tea.Cmd {
	return func() tea.Msg {
		<-lb.Notify()
		return logsUpdatedMsg{}
	}
}

// Update handles terminal resize, telemetry batches, log wakeups, and keyboard controls.
func (m Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width = msg.Width
		m.height = msg.Height
		return m, nil

	case eventsUpdatedMsg:
		m.drainEvents()
		return m, waitEventBusCmd(m.opts.EventBus)

	case logsUpdatedMsg:
		return m, waitLogBufferCmd(m.opts.LogBuffer)

	case tea.KeyMsg:
		if m.filterMode {
			return m.handleFilterKey(msg), nil
		}
		return m.handleNormalKey(msg)
	}
	return m, nil
}

func (m *Model) drainEvents() {
	if m.opts.EventBus == nil {
		return
	}
	batch := m.opts.EventBus.DrainBatch(128)
	if len(batch) == 0 {
		return
	}
	for _, ev := range batch {
		m.counts[ev.Disposition]++
		m.events = append(m.events, ev)
	}
	if len(m.events) > maxFeedEntries {
		m.events = m.events[len(m.events)-maxFeedEntries:]
	}
	filtered := m.filteredEvents()
	if m.selectedIdx >= len(filtered) {
		m.selectedIdx = max(0, len(filtered)-1)
	}
}

func (m Model) handleFilterKey(msg tea.KeyMsg) Model {
	switch msg.Type {
	case tea.KeyEnter, tea.KeyEsc:
		m.filterMode = false
		if msg.Type == tea.KeyEsc {
			m.filterText = ""
		}
		m.selectedIdx = 0
	case tea.KeyBackspace:
		if len(m.filterText) > 0 {
			m.filterText = m.filterText[:len(m.filterText)-1]
			m.selectedIdx = 0
		}
	case tea.KeyRunes:
		m.filterText += string(msg.Runes)
		m.selectedIdx = 0
	}
	return m
}

func (m Model) handleNormalKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch msg.String() {
	case "q", "ctrl+c":
		m.quitting = true
		return m, tea.Quit

	case "tab":
		m.activeTab = (m.activeTab + 1) % 3
	case "1":
		m.activeTab = TabTraffic
	case "2":
		m.activeTab = TabChaos
	case "3", "l":
		m.activeTab = TabLogs

	case "/":
		m.activeTab = TabTraffic
		m.filterMode = true

	case "up", "k":
		if m.activeTab == TabChaos {
			if m.chaosIdx > 0 {
				m.chaosIdx--
			}
		} else if m.selectedIdx > 0 {
			m.selectedIdx--
		}

	case "down", "j":
		if m.activeTab == TabChaos {
			if m.opts.Chaos != nil {
				if m.chaosIdx < len(m.opts.Chaos.Rules())-1 {
					m.chaosIdx++
				}
			}
		} else {
			filtered := m.filteredEvents()
			if m.selectedIdx < len(filtered)-1 {
				m.selectedIdx++
			}
		}

	case " ", "enter", "t":
		if m.activeTab == TabChaos && m.opts.Chaos != nil {
			if updated, ok := m.opts.Chaos.ToggleRule(m.chaosIdx); ok {
				stateLabel := "OFF"
				if updated.Enabled {
					stateLabel = "ON"
				}
				m.statusNotice = fmt.Sprintf("Chaos rule %q -> %s", updated.Name, stateLabel)
			}
		}

	case "r":
		filtered := m.filteredEvents()
		if len(filtered) == 0 || m.selectedIdx < 0 || m.selectedIdx >= len(filtered) {
			m.statusNotice = "No traffic entry selected for re-record"
			return m, nil
		}
		ev := filtered[m.selectedIdx]
		fp := ev.Fingerprint
		if fp == "" {
			for i := len(m.events) - 1; i >= 0; i-- {
				cand := m.events[i]
				if cand.Fingerprint != "" && cand.Host == ev.Host && cand.Method == ev.Method && cand.Path == ev.Path {
					fp = cand.Fingerprint
					break
				}
			}
		}
		if fp == "" {
			m.statusNotice = fmt.Sprintf("Cannot re-record %s %s %s (no cassette fingerprint)", ev.Disposition, ev.Method, ev.Path)
			return m, nil
		}
		if m.opts.ReRecord == nil {
			m.statusNotice = "Re-record controller unavailable in current mode"
			return m, nil
		}
		m.opts.ReRecord.MarkNext(fp)
		m.statusNotice = fmt.Sprintf("Armed one-shot re-record for %s %s (%s)", ev.Method, ev.Path, shortFP(fp))

	case "c":
		if m.opts.Chaos != nil {
			m.opts.Chaos.ResetCounters()
		}
		if m.opts.State != nil {
			m.opts.State.Reset()
		}
		m.statusNotice = "Reset chaos retry counters & in-memory state"
	}
	return m, nil
}

func (m Model) filteredEvents() []proxy.TrafficEvent {
	if m.filterText == "" {
		return m.events
	}
	q := strings.ToLower(m.filterText)
	out := make([]proxy.TrafficEvent, 0, len(m.events))
	for _, ev := range m.events {
		if strings.Contains(strings.ToLower(ev.Host), q) ||
			strings.Contains(strings.ToLower(ev.Path), q) ||
			strings.Contains(strings.ToLower(string(ev.Disposition)), q) ||
			strings.Contains(strings.ToLower(ev.Method), q) {
			out = append(out, ev)
		}
	}
	return out
}

// View renders the header, tabs, active pane, inspector, and keybinding bar using Lip Gloss.
func (m Model) View() string {
	if m.quitting {
		return ""
	}

	var b strings.Builder
	b.WriteString(m.renderHeader())
	b.WriteByte('\n')
	b.WriteString(m.renderTabs())
	b.WriteByte('\n')

	switch m.activeTab {
	case TabTraffic:
		b.WriteString(m.renderTrafficAndInspector())
	case TabChaos:
		b.WriteString(m.renderChaosPanel())
	case TabLogs:
		b.WriteString(m.renderLogsPanel())
	}

	b.WriteByte('\n')
	b.WriteString(m.renderFooter())
	return b.String()
}

var (
	headerStyle = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("230")).Background(lipgloss.Color("24")).Padding(0, 1)
	panelStyle  = lipgloss.NewStyle().Border(lipgloss.RoundedBorder()).BorderForeground(lipgloss.Color("240")).Padding(0, 1)
	activeTabSt = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("229")).Background(lipgloss.Color("57")).Padding(0, 1)
	mutedTabSt  = lipgloss.NewStyle().Foreground(lipgloss.Color("245")).Padding(0, 1)
	selectedSt  = lipgloss.NewStyle().Bold(true).Background(lipgloss.Color("236"))
	footerStyle = lipgloss.NewStyle().Foreground(lipgloss.Color("245"))
)

func badgeForDisposition(d proxy.Disposition) string {
	var fg string
	switch d {
	case proxy.DispositionReplayed:
		fg = "42" // green
	case proxy.DispositionRecorded:
		fg = "39" // blue
	case proxy.DispositionAISynth:
		fg = "213" // magenta
	case proxy.DispositionChaos, proxy.DispositionError:
		fg = "196" // red
	case proxy.DispositionWebhookSent, proxy.DispositionWebhookDuplicate, proxy.DispositionWebhookFailed:
		fg = "220" // yellow
	default:
		fg = "245" // gray
	}
	return lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color(fg)).Render(fmt.Sprintf("%-11s", string(d)))
}

func (m Model) renderHeader() string {
	mode := strings.ToUpper(m.opts.Mode)
	if mode == "" {
		mode = "AUTO"
	}
	activeChaos := 0
	if m.opts.Chaos != nil {
		activeChaos = m.opts.Chaos.ActiveCount()
	}
	whCount := m.counts[proxy.DispositionWebhookSent] + m.counts[proxy.DispositionWebhookDuplicate] + m.counts[proxy.DispositionWebhookFailed]
	dropped := uint64(0)
	if m.opts.EventBus != nil {
		dropped = m.opts.EventBus.DroppedCount()
	}

	summary := fmt.Sprintf(
		"MockForge | MODE:%s | PROXY:%s | CHAOS:%d active | REPLAY:%d RECORD:%d AI:%d CHAOS:%d PASS:%d WH:%d ERR:%d",
		mode,
		m.opts.ListenAddr,
		activeChaos,
		m.counts[proxy.DispositionReplayed],
		m.counts[proxy.DispositionRecorded],
		m.counts[proxy.DispositionAISynth],
		m.counts[proxy.DispositionChaos],
		m.counts[proxy.DispositionPassthrough],
		whCount,
		m.counts[proxy.DispositionError],
	)
	if dropped > 0 {
		summary += fmt.Sprintf(" | dropped:%d", dropped)
	}
	return headerStyle.Render(summary)
}

func (m Model) renderTabs() string {
	tabs := []struct {
		tab   Tab
		label string
	}{
		{TabTraffic, "1: Traffic & Inspector"},
		{TabChaos, "2: Chaos Rules"},
		{TabLogs, "3: App Logs"},
	}
	parts := make([]string, 0, len(tabs)+1)
	for _, t := range tabs {
		if t.tab == m.activeTab {
			parts = append(parts, activeTabSt.Render(t.label))
		} else {
			parts = append(parts, mutedTabSt.Render(t.label))
		}
	}
	if m.filterMode || m.filterText != "" {
		parts = append(parts, fmt.Sprintf("  filter: /%s", m.filterText))
	}
	if m.statusNotice != "" {
		parts = append(parts, "  ["+m.statusNotice+"]")
	}
	return strings.Join(parts, " ")
}

func (m Model) renderTrafficAndInspector() string {
	filtered := m.filteredEvents()
	feedLines := make([]string, 0, 14)
	if len(filtered) == 0 {
		feedLines = append(feedLines, "Waiting for intercepted traffic...")
	} else {
		maxRows := max(6, (m.height-12)/2)
		start := 0
		if m.selectedIdx >= maxRows {
			start = m.selectedIdx - maxRows + 1
		}
		end := min(len(filtered), start+maxRows)
		for i := start; i < end; i++ {
			ev := filtered[i]
			row := fmt.Sprintf("%s %3d %4dms %-6s %s%s",
				badgeForDisposition(ev.Disposition),
				ev.Status,
				ev.LatencyMS,
				ev.Method,
				ev.Host,
				ev.Path,
			)
			if i == m.selectedIdx {
				row = selectedSt.Render("> " + row)
			} else {
				row = "  " + row
			}
			feedLines = append(feedLines, row)
		}
	}

	feedBox := panelStyle.Width(max(60, m.width-2)).Render(strings.Join(feedLines, "\n"))
	inspBox := panelStyle.Width(max(60, m.width-2)).Render(m.renderInspector(filtered))
	return feedBox + "\n" + inspBox
}

func (m Model) renderInspector(filtered []proxy.TrafficEvent) string {
	if len(filtered) == 0 || m.selectedIdx < 0 || m.selectedIdx >= len(filtered) {
		return "Inspector: select a request to view scrubbed headers, JSON payload, or SSE chunks"
	}
	ev := filtered[m.selectedIdx]
	var b strings.Builder
	fmt.Fprintf(&b, "Inspector: %s %s%s  [%s | %d | %dms]", ev.Method, ev.Host, ev.Path, ev.Disposition, ev.Status, ev.LatencyMS)
	if ev.Fingerprint != "" {
		fmt.Fprintf(&b, "  fp=%s", shortFP(ev.Fingerprint))
	}
	if ev.ErrorSummary != "" {
		fmt.Fprintf(&b, "\nInfo: %s", ev.ErrorSummary)
	}
	if len(ev.ReqHeaders) > 0 {
		fmt.Fprintf(&b, "\nReq Headers: %s", formatHeadersCompact(ev.ReqHeaders))
	}
	if ev.ReqBodyPreview != "" {
		fmt.Fprintf(&b, "\nReq Body:\n%s", formatJSONOrRaw(ev.ReqBodyPreview, 8))
	}
	if len(ev.RespHeaders) > 0 {
		fmt.Fprintf(&b, "\nResp Headers: %s", formatHeadersCompact(ev.RespHeaders))
	}
	if len(ev.SSEChunks) > 0 {
		fmt.Fprintf(&b, "\nSSE Chunks (%d):", len(ev.SSEChunks))
		limit := min(len(ev.SSEChunks), 6)
		for i := 0; i < limit; i++ {
			ch := ev.SSEChunks[i]
			fmt.Fprintf(&b, "\n  #%d (+%dms) %s", i+1, ch.DeltaMS, strings.TrimSpace(ch.Data))
		}
		if len(ev.SSEChunks) > limit {
			fmt.Fprintf(&b, "\n  ... (%d more chunks)", len(ev.SSEChunks)-limit)
		}
	} else if ev.RespBodyPreview != "" {
		fmt.Fprintf(&b, "\nResp Body:\n%s", formatJSONOrRaw(ev.RespBodyPreview, 10))
	}
	return b.String()
}

func (m Model) renderChaosPanel() string {
	if m.opts.Chaos == nil {
		return panelStyle.Width(max(60, m.width-2)).Render("Chaos engine unavailable")
	}
	rules := m.opts.Chaos.Rules()
	if len(rules) == 0 {
		return panelStyle.Width(max(60, m.width-2)).Render("No chaos rules configured in mockforge.yaml")
	}
	var lines []string
	for i, r := range rules {
		status := "[OFF]"
		if r.Enabled {
			status = "[ON] "
		}
		line := fmt.Sprintf("%s %-24s match=%q status=%d attempts=%d latency=%dms",
			status, r.Name, r.Match, r.FailStatus, r.FailAttempts, r.LatencyMS)
		if i == m.chaosIdx {
			line = selectedSt.Render("> " + line)
		} else {
			line = "  " + line
		}
		lines = append(lines, line)
	}
	return panelStyle.Width(max(60, m.width-2)).Render(strings.Join(lines, "\n"))
}

func (m Model) renderLogsPanel() string {
	if m.opts.LogBuffer == nil {
		return panelStyle.Width(max(60, m.width-2)).Render("App Logs: no wrapped subprocess attached")
	}
	lines := m.opts.LogBuffer.Lines()
	if len(lines) == 0 {
		return panelStyle.Width(max(60, m.width-2)).Render("App Logs: waiting for child stdout/stderr...")
	}
	maxLines := max(10, m.height-8)
	if len(lines) > maxLines {
		lines = lines[len(lines)-maxLines:]
	}
	return panelStyle.Width(max(60, m.width-2)).Render(strings.Join(lines, "\n"))
}

func (m Model) renderFooter() string {
	return footerStyle.Render("Keys: [j/k] Select  [Tab/1-3] Views  [Space] Toggle Chaos  [r] One-Shot Re-Record  [/] Filter  [c] Reset Counters  [q] Quit")
}

func shortFP(fp string) string {
	if len(fp) <= 12 {
		return fp
	}
	return fp[:12]
}

func formatHeadersCompact(h map[string]string) string {
	keys := make([]string, 0, len(h))
	for k := range h {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	parts := make([]string, 0, len(keys))
	for _, k := range keys {
		parts = append(parts, fmt.Sprintf("%s=%q", k, h[k]))
	}
	return strings.Join(parts, " ")
}

func formatJSONOrRaw(raw string, maxLines int) string {
	trimmed := strings.TrimSpace(raw)
	if strings.HasPrefix(trimmed, "{") || strings.HasPrefix(trimmed, "[") {
		var pretty bytes.Buffer
		if err := json.Indent(&pretty, []byte(trimmed), "  ", "  "); err == nil {
			trimmed = pretty.String()
		}
	}
	lines := strings.Split(trimmed, "\n")
	if len(lines) > maxLines {
		lines = append(lines[:maxLines], "  ...")
	}
	return "  " + strings.Join(lines, "\n  ")
}
