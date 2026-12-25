"use client";

import { AnimatePresence, motion } from "framer-motion";
import { Check } from "lucide-react";
import { useState } from "react";
import { CopyCommand } from "@/components/ui/CopyCommand";
import { DispositionBadge } from "@/components/ui/DispositionBadge";
import { Reveal } from "@/components/ui/Reveal";
import { PIPELINE_STAGES } from "@/lib/landing-data";

export function ArchitectureFlow() {
  const [activeId, setActiveId] = useState(PIPELINE_STAGES[0].id);
  const current =
    PIPELINE_STAGES.find((stage) => stage.id === activeId) ??
    PIPELINE_STAGES[0];

  return (
    <section
      id="architecture"
      className="relative border-b border-border py-20 sm:py-24"
    >
      <div
        aria-hidden="true"
        className="bg-dot-grid-subtle pointer-events-none absolute inset-0"
      />
      <div className="relative mx-auto max-w-6xl px-4 sm:px-6 lg:px-8">
        <Reveal>
          <p className="font-mono text-xs uppercase tracking-wider text-recorded">
            End-to-End Architecture
          </p>
          <h2 className="mt-2 max-w-2xl text-3xl font-bold tracking-tight text-foreground sm:text-4xl">
            One deterministic pipeline from TLS handshake to CI drift check.
          </h2>
          <p className="mt-3 max-w-2xl text-base text-muted">
            Click any stage to inspect the Go packages, behavior, and CLI
            command powering it.
          </p>
        </Reveal>

        {/* Stage selector strip */}
        <div
          role="tablist"
          aria-label="MockForge pipeline stages"
          className="mt-10 grid gap-2 sm:grid-cols-2 lg:grid-cols-5"
        >
          {PIPELINE_STAGES.map((stage) => {
            const active = stage.id === current.id;
            return (
              <button
                key={stage.id}
                role="tab"
                type="button"
                aria-selected={active}
                onClick={() => setActiveId(stage.id)}
                className={`flex flex-col items-start rounded-xl border p-4 text-left transition-colors cursor-pointer ${
                  active
                    ? "border-replayed-border bg-surface-elevated"
                    : "border-border bg-surface hover:border-border-strong"
                }`}
              >
                <div className="flex w-full items-center justify-between gap-2">
                  <span className="font-mono text-[11px] text-muted-dim tabular-nums">
                    {stage.step}
                  </span>
                  <DispositionBadge kind={stage.badge} />
                </div>
                <span className="mt-3 text-sm font-semibold text-foreground">
                  {stage.title}
                </span>
                <span className="mt-1 font-mono text-[11px] text-muted-dim">
                  {stage.pkg}
                </span>
              </button>
            );
          })}
        </div>

        {/* Detail card */}
        <div className="mt-4 overflow-hidden rounded-[var(--radius-card)] border border-border bg-surface p-6 sm:p-8">
          <AnimatePresence mode="wait">
            <motion.div
              key={current.id}
              initial={{ opacity: 0, y: 8 }}
              animate={{ opacity: 1, y: 0 }}
              exit={{ opacity: 0, y: -8 }}
              transition={{ duration: 0.22 }}
              className="grid gap-8 lg:grid-cols-12 lg:items-center"
            >
              <div className="lg:col-span-6">
                <div className="flex items-center gap-2.5">
                  <span className="font-mono text-xs text-muted-dim tabular-nums">
                    STAGE {current.step}
                  </span>
                  <DispositionBadge kind={current.badge} />
                  <span className="font-mono text-xs text-muted-dim">
                    {current.pkg}
                  </span>
                </div>
                <h3 className="mt-3 text-2xl font-bold tracking-tight text-foreground">
                  {current.title}
                </h3>
                <p className="mt-3 text-sm leading-6 text-muted">
                  {current.summary}
                </p>
                <div className="mt-5">
                  <CopyCommand command={current.command} />
                </div>
              </div>

              <ul className="space-y-3 rounded-xl border border-border-subtle bg-background p-5 lg:col-span-6">
                {current.highlights.map((point) => (
                  <li
                    key={point}
                    className="flex items-start gap-2.5 text-sm leading-6 text-muted"
                  >
                    <Check className="mt-1 h-4 w-4 shrink-0 text-replayed" />
                    <span>{point}</span>
                  </li>
                ))}
              </ul>
            </motion.div>
          </AnimatePresence>
        </div>
      </div>
    </section>
  );
}
