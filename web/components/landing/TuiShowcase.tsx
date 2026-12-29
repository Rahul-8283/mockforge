"use client";

import { Activity, RotateCcw, Search, Terminal, Zap } from "lucide-react";
import { useState } from "react";
import { DispositionBadge } from "@/components/ui/DispositionBadge";
import {
  APP_LOG_LINES,
  INITIAL_CHAOS_RULES,
  TUI_SAMPLE_EVENTS,
  type TuiSampleEvent,
} from "@/lib/landing-data";
import styles from "./TuiShowcase.module.css";

const views = [
  { label: "Traffic", icon: Activity },
  { label: "Chaos rules", icon: Zap },
  { label: "App logs", icon: Terminal },
] as const;

export function TuiShowcase() {
  const [view, setView] = useState<string>("Traffic");
  const [rules, setRules] = useState(INITIAL_CHAOS_RULES);
  const [filter, setFilter] = useState("");
  const [selectedId, setSelectedId] = useState(TUI_SAMPLE_EVENTS[0].id);
  const [armed, setArmed] = useState<string | null>(null);

  const query = filter.trim().toLowerCase();
  const events = TUI_SAMPLE_EVENTS.filter((event) =>
    [event.host, event.path, event.method, event.disposition, event.status.toString()]
      .some((field) => field.toLowerCase().includes(query))
  );
  const active = events.find((event) => event.id === selectedId) ?? events[0];
  const activeRules = rules.filter((rule) => rule.enabled).length;

  return (
    <section id="tui" className="section" aria-labelledby="dashboard-title">
      <div className="container-wrap">
        <p className="eyebrow">Terminal dashboard</p>
        <h2 id="dashboard-title">See what your app sees.</h2>
        <p className="section-lead">
          Explore the terminal dashboard with sample traffic. Inspect a response,
          toggle failure rules, or read the app logs alongside your requests.
        </p>

        <div className={styles.console}>
          <div className={styles.toolbar}>
            <div className={styles.views} role="group" aria-label="Dashboard view">
              {views.map(({ label, icon: Icon }) => (
                <button key={label} type="button" aria-pressed={view === label} onClick={() => setView(label)}>
                  <Icon size={16} /> {label}
                </button>
              ))}
            </div>
            <span>127.0.0.1:8899 &nbsp; / &nbsp; {activeRules} {activeRules === 1 ? "rule" : "rules"} active</span>
          </div>
          {view === "Traffic" && (
            <div className={styles.traffic}>
              <div className={styles.feed}>
                <label>
                  <Search size={16} />
                  <input
                    aria-label="Filter traffic events"
                    type="search"
                    value={filter}
                    placeholder="Filter by host, path, method, or status"
                    onChange={(event) => setFilter(event.target.value)}
                  />
                </label>
                {events.length === 0 && <p role="status">No matching requests. Try another filter.</p>}
                {events.map((event) => (
                  <button
                    key={event.id}
                    type="button"
                    aria-pressed={event.id === active.id}
                    aria-controls="inspector"
                    onClick={() => setSelectedId(event.id)}
                  >
                    <DispositionBadge kind={event.disposition} />
                    <strong>{event.status}</strong>
                    <span className={styles.endpoint}>{event.method} {event.path}</span>
                    <span>{event.latency}</span>
                  </button>
                ))}
              </div>
              <div id="inspector" className={styles.inspector} aria-live="polite">
                {active ? (
                  <Inspector
                    event={active}
                    armed={armed === active.fp}
                    onArm={() => setArmed(armed === active.fp ? null : active.fp)}
                  />
                ) : <p>No request selected</p>}
              </div>
            </div>
          )}
          {view === "Chaos rules" && (
            <div className={styles.rules}>
              <p>Choose which faults the proxy would inject into matching requests.</p>
              {rules.map((rule) => (
                <button
                  key={rule.name}
                  type="button"
                  role="switch"
                  aria-checked={rule.enabled}
                  onClick={() => setRules(rules.map((r) => r === rule ? { ...r, enabled: !r.enabled } : r))}
                >
                  <span>{rule.name}<small>{rule.match}</small></span>
                  <span>{rule.fault}</span>
                  <i aria-hidden="true" />
                </button>
              ))}
            </div>
          )}
          {view === "App logs" && (
            <div className={styles.logs}>
              {APP_LOG_LINES.map((line) => <p key={line}>{line}</p>)}
            </div>
          )}
        </div>
      </div>
    </section>
  );
}

function Inspector({event, armed, onArm}: {event: TuiSampleEvent; armed: boolean; onArm: () => void}) {
  return (
    <>
      <div className={styles.inspectorBar}>
        <span>Inspector</span>
        <button type="button" onClick={onArm} aria-pressed={armed}>
          <RotateCcw size={13} /> {armed ? "Re-record armed" : "Re-record"}
        </button>
      </div>
      <p><b>{event.method}</b> {event.host}{event.path}</p>
      {armed && <p className={styles.hint}>The next matching call would replace this recording.</p>}
      <details>
        <summary>Headers and fingerprint</summary>
        <p>Request · {event.reqHeaders}</p>
        <p>Response · {event.respHeaders}</p>
        <p>Fingerprint · {event.fp}</p>
      </details>
      {event.sse ? event.sse.map((chunk) => (
        <p key={chunk.data}><b>{chunk.delta}</b> {chunk.data}</p>
      )) : <pre>{event.body}</pre>}
    </>
  );
}
