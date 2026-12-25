"use client";

import { RotateCcw, Search } from "lucide-react";
import { useMemo, useState } from "react";
import { DispositionBadge } from "@/components/ui/DispositionBadge";
import { Reveal } from "@/components/ui/Reveal";
import {
  APP_LOG_LINES,
  INITIAL_CHAOS_RULES,
  TUI_SAMPLE_EVENTS,
  type ChaosSampleRule,
} from "@/lib/landing-data";

type TuiTab = "traffic" | "chaos" | "logs";

export function TuiShowcase() {
  const [tab, setTab] = useState<TuiTab>("traffic");
  const [filter, setFilter] = useState("");
  const [selectedId, setSelectedId] = useState(TUI_SAMPLE_EVENTS[0].id);
  const [rules, setRules] = useState<ChaosSampleRule[]>(INITIAL_CHAOS_RULES);
  const [notice, setNotice] = useState("");

  const filteredEvents = useMemo(() => {
    const q = filter.trim().toLowerCase();
    if (!q) return TUI_SAMPLE_EVENTS;
    return TUI_SAMPLE_EVENTS.filter(
      (ev) =>
        ev.host.toLowerCase().includes(q) ||
        ev.path.toLowerCase().includes(q) ||
        ev.method.toLowerCase().includes(q) ||
        ev.disposition.toLowerCase().includes(q)
    );
  }, [filter]);

  const activeEvent =
    filteredEvents.find((ev) => ev.id === selectedId) ?? filteredEvents[0];

  const activeChaosCount = rules.filter((r) => r.enabled).length;

  function toggleRule(idx: number) {
    setRules((prev) =>
      prev.map((rule, i) =>
        i === idx ? { ...rule, enabled: !rule.enabled } : rule
      )
    );
    const target = rules[idx];
    setNotice(
      `Chaos rule "${target.name}" → ${target.enabled ? "OFF" : "ON"} (atomic swap)`
    );
  }

  function armReRecord() {
    if (!activeEvent) return;
    setNotice(
      `Armed one-shot re-record for ${activeEvent.method} ${activeEvent.path} (${activeEvent.fp})`
    );
  }

  return (
    <section id="tui" className="border-b border-border py-20 sm:py-24">
      <div className="mx-auto max-w-6xl px-4 sm:px-6 lg:px-8">
        <Reveal>
          <p className="font-mono text-xs uppercase tracking-wider text-aisynth">
            Interactive Terminal Dashboard
          </p>
          <h2 className="mt-2 max-w-2xl text-3xl font-bold tracking-tight text-foreground sm:text-4xl">
            Inspect every request, toggle chaos live, re-record with one key.
          </h2>
          <p className="mt-3 max-w-2xl text-base text-muted">
            Built with Bubble Tea &amp; Lip Gloss over a non-blocking
            ring-buffered <code className="text-foreground">EventBus</code> (
            <code className="text-foreground">cap=512</code>) so UI rendering
            never slows proxy latency. Try clicking the tabs, rows, and chaos
            switches below.
          </p>
        </Reveal>

        <Reveal delay={0.08} className="mt-10">
          <div className="overflow-hidden rounded-[var(--radius-card)] border border-border bg-surface shadow-2xl shadow-black/50">
            {/* Status header mimicking tui/model.go */}
            <div className="flex flex-wrap items-center justify-between gap-2 border-b border-border bg-[#162a3d] px-4 py-2 font-mono text-[11px] font-semibold text-foreground tabular-nums">
              <div className="flex flex-wrap items-center gap-x-3 gap-y-1">
                <span>MockForge</span>
                <span className="text-recorded">MODE:REPLAY</span>
                <span className="text-muted">PROXY:127.0.0.1:8899</span>
                <span className="text-chaos">CHAOS:{activeChaosCount} active</span>
              </div>
              <div className="flex flex-wrap items-center gap-x-3 gap-y-1 text-[10px]">
                <span className="text-replayed">REPLAY:51</span>
                <span className="text-recorded">RECORD:1</span>
                <span className="text-aisynth">AI:1</span>
                <span className="text-chaos">CHAOS:1</span>
                <span className="text-webhook">WH:1</span>
                <span className="text-err">ERR:0</span>
              </div>
            </div>

            {/* Tabs & filter */}
            <div className="flex flex-wrap items-center justify-between gap-3 border-b border-border bg-surface-elevated px-4 py-2">
              <div className="flex flex-wrap items-center gap-1.5 font-mono text-xs">
                {(
                  [
                    { id: "traffic", label: "1: Traffic & Inspector" },
                    { id: "chaos", label: "2: Chaos Rules" },
                    { id: "logs", label: "3: App Logs" },
                  ] as const
                ).map((item) => (
                  <button
                    key={item.id}
                    type="button"
                    onClick={() => setTab(item.id)}
                    className={`rounded-md px-2.5 py-1 transition-colors cursor-pointer ${
                      tab === item.id
                        ? "bg-[#5b21b6] font-semibold text-foreground"
                        : "text-muted hover:bg-surface-hover hover:text-foreground"
                    }`}
                  >
                    {item.label}
                  </button>
                ))}
              </div>

              <div className="flex items-center gap-2">
                {notice && (
                  <span className="hidden rounded border border-replayed-border bg-replayed-muted px-2 py-0.5 font-mono text-[10px] text-replayed lg:inline">
                    {notice}
                  </span>
                )}
                {tab === "traffic" && (
                  <label className="relative flex items-center">
                    <Search className="pointer-events-none absolute left-2 h-3 w-3 text-muted-dim" />
                    <input
                      type="text"
                      value={filter}
                      onChange={(e) => setFilter(e.target.value)}
                      placeholder="/ filter..."
                      aria-label="Filter traffic events"
                      className="h-7 w-40 rounded-md border border-border bg-background pl-7 pr-2 font-mono text-[11px] text-foreground placeholder:text-muted-dim focus:border-replayed-border focus:outline-none"
                    />
                  </label>
                )}
              </div>
            </div>

            {/* Active view */}
            <div className="p-4 font-mono text-xs">
              {tab === "traffic" && (
                <div className="space-y-4">
                  {/* Feed */}
                  <div className="overflow-x-auto rounded-lg border border-border-subtle bg-background">
                    {filteredEvents.length === 0 ? (
                      <p className="p-4 text-muted-dim">
                        No matching traffic events for &quot;{filter}&quot;.
                      </p>
                    ) : (
                      filteredEvents.map((ev) => {
                        const selected = ev.id === activeEvent?.id;
                        return (
                          <button
                            key={ev.id}
                            type="button"
                            onClick={() => setSelectedId(ev.id)}
                            className={`flex w-full min-w-[540px] items-center gap-3 border-b border-border-subtle px-3 py-2 text-left transition-colors last:border-b-0 cursor-pointer ${
                              selected
                                ? "bg-surface-elevated text-foreground"
                                : "text-muted hover:bg-surface/70"
                            }`}
                          >
                            <span className="w-2 text-replayed">
                              {selected ? ">" : " "}
                            </span>
                            <DispositionBadge
                              kind={ev.disposition}
                              className="w-[86px]"
                            />
                            <span className="w-8 tabular-nums text-foreground">
                              {ev.status}
                            </span>
                            <span className="w-14 text-right tabular-nums text-muted-dim">
                              {ev.latency}
                            </span>
                            <span className="w-10 text-muted">{ev.method}</span>
                            <span className="truncate text-foreground">
                              {ev.host}
                              <span className="text-muted">{ev.path}</span>
                            </span>
                          </button>
                        );
                      })
                    )}
                  </div>

                  {/* Inspector */}
                  {activeEvent && (
                    <div className="rounded-lg border border-border-subtle bg-background p-4">
                      <div className="flex flex-wrap items-center justify-between gap-2 border-b border-border-subtle pb-3">
                        <div className="flex flex-wrap items-center gap-2 text-[11px]">
                          <span className="text-muted-dim">Inspector:</span>
                          <span className="font-semibold text-foreground">
                            {activeEvent.method} {activeEvent.host}
                            {activeEvent.path}
                          </span>
                          <DispositionBadge kind={activeEvent.disposition} />
                          <span className="text-muted-dim tabular-nums">
                            fp={activeEvent.fp}
                          </span>
                        </div>
                        <button
                          type="button"
                          onClick={armReRecord}
                          className="inline-flex items-center gap-1 rounded border border-border bg-surface px-2 py-1 text-[10px] text-muted transition-colors hover:border-recorded-border hover:text-recorded cursor-pointer"
                        >
                          <RotateCcw className="h-3 w-3" />
                          r · Re-Record
                        </button>
                      </div>

                      <div className="mt-3 space-y-2 text-[11px] leading-5">
                        <p className="break-words text-muted-dim">
                          <span className="text-muted">Req Headers:</span>{" "}
                          {activeEvent.reqHeaders}
                        </p>
                        <p className="break-words text-muted-dim">
                          <span className="text-muted">Resp Headers:</span>{" "}
                          {activeEvent.respHeaders}
                        </p>
                        {activeEvent.sse ? (
                          <div className="pt-1">
                            <p className="text-muted">
                              SSE Chunks ({activeEvent.sse.length}):
                            </p>
                            <div className="mt-1.5 space-y-1 rounded border border-border-subtle bg-surface p-2.5">
                              {activeEvent.sse.map((chunk, i) => (
                                <p
                                  key={chunk.data}
                                  className="overflow-x-auto whitespace-nowrap text-muted"
                                >
                                  <span className="text-replayed tabular-nums">
                                    #{i + 1} ({chunk.delta})
                                  </span>{" "}
                                  {chunk.data}
                                </p>
                              ))}
                            </div>
                          </div>
                        ) : (
                          <div className="pt-1">
                            <p className="text-muted">Resp Body:</p>
                            <pre className="mt-1.5 overflow-x-auto rounded border border-border-subtle bg-surface p-3 text-foreground">
                              {activeEvent.body}
                            </pre>
                          </div>
                        )}
                      </div>
                    </div>
                  )}
                </div>
              )}

              {tab === "chaos" && (
                <div className="space-y-2 rounded-lg border border-border-subtle bg-background p-3">
                  <p className="px-2 pb-1 text-[11px] text-muted-dim">
                    Toggle rules live via atomic.Pointer snapshot swap—zero app
                    restart required.
                  </p>
                  {rules.map((rule, idx) => (
                    <button
                      key={rule.name}
                      type="button"
                      onClick={() => toggleRule(idx)}
                      className="flex w-full flex-wrap items-center justify-between gap-3 rounded-md border border-border-subtle bg-surface px-3 py-2.5 text-left transition-colors hover:border-border-strong cursor-pointer"
                    >
                      <div className="flex flex-wrap items-center gap-3">
                        <span
                          className={`rounded border px-1.5 py-0.5 text-[10px] font-semibold ${
                            rule.enabled
                              ? "border-replayed-border bg-replayed-muted text-replayed"
                              : "border-border bg-background text-muted-dim"
                          }`}
                        >
                          {rule.enabled ? "ON" : "OFF"}
                        </span>
                        <span className="font-semibold text-foreground">
                          {rule.name}
                        </span>
                        <span className="text-muted">{rule.match}</span>
                      </div>
                      <span className="text-[11px] text-chaos">
                        {rule.fault}
                      </span>
                    </button>
                  ))}
                </div>
              )}

              {tab === "logs" && (
                <div className="space-y-1.5 rounded-lg border border-border-subtle bg-background p-4 text-[11px] leading-6 text-muted">
                  <p className="mb-2 text-muted-dim">
                    Child stdout/stderr multiplexed safely inside App Logs so
                    dev server output never corrupts terminal framing.
                  </p>
                  {APP_LOG_LINES.map((line) => (
                    <p key={line} className="overflow-x-auto whitespace-nowrap">
                      {line}
                    </p>
                  ))}
                </div>
              )}
            </div>

            {/* Keybinding footer */}
            <div className="flex flex-wrap items-center justify-between gap-2 border-t border-border bg-surface-elevated px-4 py-2 font-mono text-[10px] text-muted-dim">
              <span>
                Keys: [j/k] Select · [Tab/1-3] Views · [Space] Toggle Chaos ·
                [r] One-Shot Re-Record · [/] Filter · [c] Reset · [q] Quit
              </span>
              {notice && (
                <span className="text-replayed lg:hidden">{notice}</span>
              )}
            </div>
          </div>
        </Reveal>
      </div>
    </section>
  );
}
