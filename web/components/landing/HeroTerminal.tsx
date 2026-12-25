"use client";

import { AnimatePresence, motion } from "framer-motion";
import { RotateCcw } from "lucide-react";
import { useCallback, useEffect, useRef, useState } from "react";
import { DispositionBadge } from "@/components/ui/DispositionBadge";

type Stage = "online" | "scrubbed" | "offline";

export function HeroTerminal() {
  const [stage, setStage] = useState<Stage>("online");
  const timersRef = useRef<number[]>([]);

  const clearTimers = useCallback(() => {
    for (const id of timersRef.current) {
      window.clearTimeout(id);
    }
    timersRef.current = [];
  }, []);

  const scheduleSequence = useCallback(
    (scrubDelayMs: number, offlineDelayMs: number) => {
      clearTimers();
      timersRef.current = [
        window.setTimeout(() => setStage("scrubbed"), scrubDelayMs),
        window.setTimeout(() => setStage("offline"), offlineDelayMs),
      ];
    },
    [clearTimers]
  );

  // Brief automatic progression once on mount so visitors see the real record -> scrub -> replay cycle.
  useEffect(() => {
    scheduleSequence(1600, 3400);
    return clearTimers;
  }, [clearTimers, scheduleSequence]);

  function handleSelectStage(next: Stage) {
    clearTimers();
    setStage(next);
  }

  function handleReplaySequence() {
    setStage("online");
    scheduleSequence(1200, 2600);
  }

  return (
    <div className="overflow-hidden rounded-[var(--radius-card)] border border-border bg-surface shadow-2xl shadow-black/50">
      {/* Window chrome */}
      <div className="flex items-center justify-between border-b border-border bg-surface-elevated px-4 py-2.5">
        <div className="flex items-center gap-2">
          <span className="h-2.5 w-2.5 rounded-full bg-border-strong" />
          <span className="h-2.5 w-2.5 rounded-full bg-border-strong" />
          <span className="h-2.5 w-2.5 rounded-full bg-border-strong" />
          <span className="ml-2 font-mono text-[11px] text-muted-dim">
            mockforge — HTTP/2.0 · 127.0.0.1:8899
          </span>
        </div>
        <button
          type="button"
          onClick={handleReplaySequence}
          aria-label="Replay terminal demo"
          className="inline-flex items-center gap-1 rounded border border-border bg-background px-2 py-0.5 font-mono text-[10px] text-muted transition-colors hover:border-border-strong hover:text-foreground cursor-pointer"
        >
          <RotateCcw className="h-2.5 w-2.5" />
          Replay
        </button>
      </div>

      {/* Mode tabs */}
      <div className="grid grid-cols-3 border-b border-border text-xs font-mono">
        {(
          [
            { id: "online", label: "1. Record Online" },
            { id: "scrubbed", label: "2. Scrub & Infer" },
            { id: "offline", label: "3. Offline Replay" },
          ] as const
        ).map((tab) => {
          const active = stage === tab.id;
          return (
            <button
              key={tab.id}
              type="button"
              onClick={() => handleSelectStage(tab.id)}
              className={`border-b-2 px-3 py-2 text-center transition-colors cursor-pointer ${
                active
                  ? "border-replayed bg-background text-foreground"
                  : "border-transparent text-muted-dim hover:text-muted"
              }`}
            >
              {tab.label}
            </button>
          );
        })}
      </div>

      {/* Terminal output */}
      <div className="min-h-[268px] p-4 font-mono text-xs leading-6 sm:p-5">
        <AnimatePresence mode="wait">
          {stage === "online" && (
            <motion.div
              key="online"
              initial={{ opacity: 0, y: 6 }}
              animate={{ opacity: 1, y: 0 }}
              exit={{ opacity: 0, y: -6 }}
              transition={{ duration: 0.22 }}
              className="space-y-2.5"
            >
              <p className="text-muted">
                <span className="text-replayed">$</span> mockforge wrap -- curl
                -sS https://jsonplaceholder.typicode.com/todos/1
              </p>
              <div className="flex flex-wrap items-center gap-2 pt-1">
                <DispositionBadge kind="RECORDED" />
                <span className="text-muted-dim">HTTP/2.0</span>
                <span className="text-foreground">GET /todos/1</span>
                <span className="text-recorded tabular-nums">200</span>
                <span className="ml-auto text-chaos tabular-nums">
                  1042 ms
                </span>
              </div>
              <pre className="overflow-x-auto rounded-lg border border-border-subtle bg-background p-3 text-[11px] leading-5 text-muted">
{`{
  "userId": 1,
  "id": 1,
  "title": "delectus aut autem",
  "completed": false
}`}
              </pre>
              <p className="text-[11px] text-muted-dim">
                Live HTTPS call intercepted via scoped ECDSA P-256 leaf cert.
                Zero app code changes.
              </p>
            </motion.div>
          )}

          {stage === "scrubbed" && (
            <motion.div
              key="scrubbed"
              initial={{ opacity: 0, y: 6 }}
              animate={{ opacity: 1, y: 0 }}
              exit={{ opacity: 0, y: -6 }}
              transition={{ duration: 0.22 }}
              className="space-y-2.5"
            >
              <p className="text-muted">
                <span className="text-recorded">→</span> Wrote YAML cassette +
                Draft 2020-12 JSON Schema
              </p>
              <pre className="overflow-x-auto rounded-lg border border-border-subtle bg-background p-3 text-[11px] leading-5">
                <span className="text-muted-dim">source:</span>{" "}
                <span className="text-foreground">recorded</span>
                {"\n"}
                <span className="text-muted-dim">scrubbed:</span>{" "}
                <span className="text-replayed">true</span>
                {"\n"}
                <span className="text-muted-dim">Report-To:</span>{" "}
                <span className="text-muted">
                  &apos;...report/v4?s=
                  <span className="text-webhook">
                    &#123;&#123;REDACTED_HIGH_ENTROPY&#125;&#125;
                  </span>
                  &apos;
                </span>
                {"\n"}
                <span className="text-muted-dim">schema:</span>{" "}
                <span className="text-recorded">
                  &#123; completed: bool, id: int, title: str, userId: int &#125;
                </span>
              </pre>
              <p className="text-[11px] text-muted-dim">
                4-pass scrubber replaced tokens before disk write. Safe to
                commit straight to Git.
              </p>
            </motion.div>
          )}

          {stage === "offline" && (
            <motion.div
              key="offline"
              initial={{ opacity: 0, y: 6 }}
              animate={{ opacity: 1, y: 0 }}
              exit={{ opacity: 0, y: -6 }}
              transition={{ duration: 0.22 }}
              className="space-y-2.5"
            >
              <p className="text-muted">
                <span className="text-replayed">$</span> mockforge --mode replay
                wrap -- curl -sS https://jsonplaceholder.typicode.com/todos/1
              </p>
              <div className="flex flex-wrap items-center gap-2 pt-1">
                <DispositionBadge kind="REPLAYED" />
                <span className="text-muted-dim">HTTP/2.0</span>
                <span className="text-foreground">GET /todos/1</span>
                <span className="text-replayed tabular-nums">200</span>
                <span className="ml-auto font-semibold text-replayed tabular-nums">
                  0 ms
                </span>
              </div>
              <pre className="overflow-x-auto rounded-lg border border-replayed-border bg-replayed-muted/40 p-3 text-[11px] leading-5 text-foreground">
{`{"completed":false,"id":1,"title":"delectus aut autem","userId":1}`}
              </pre>
              <div className="flex items-center justify-between rounded-lg border border-border-subtle bg-background px-3 py-2 text-[11px]">
                <span className="text-muted-dim">Latency drop (live → replay)</span>
                <span className="font-semibold tabular-nums">
                  <span className="text-chaos line-through decoration-chaos/60">
                    1042 ms
                  </span>
                  <span className="mx-1.5 text-muted-dim">→</span>
                  <span className="text-replayed">0 ms · $0 cost</span>
                </span>
              </div>
            </motion.div>
          )}
        </AnimatePresence>
      </div>
    </div>
  );
}
