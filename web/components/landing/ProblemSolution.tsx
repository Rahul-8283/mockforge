import { Check, Minus, X } from "lucide-react";
import { DispositionBadge } from "@/components/ui/DispositionBadge";
import { Reveal } from "@/components/ui/Reveal";
import { COMPARISON_ROWS, PROBLEM_ITEMS } from "@/lib/landing-data";

function CellValue({ value, highlight }: { value: string; highlight?: boolean }) {
  if (value === "Yes") {
    return (
      <span
        className={`inline-flex items-center gap-1 font-mono text-xs ${
          highlight ? "font-semibold text-replayed" : "text-muted"
        }`}
      >
        <Check className="h-3.5 w-3.5" />
        Yes
      </span>
    );
  }
  if (value === "No") {
    return (
      <span className="inline-flex items-center gap-1 font-mono text-xs text-muted-dim">
        <X className="h-3.5 w-3.5" />
        No
      </span>
    );
  }
  return (
    <span className="inline-flex items-center gap-1 font-mono text-xs text-muted-dim">
      <Minus className="h-3.5 w-3.5" />
      {value}
    </span>
  );
}

export function ProblemSolution() {
  return (
    <section id="why" className="border-b border-border py-20 sm:py-24">
      <div className="mx-auto max-w-6xl px-4 sm:px-6 lg:px-8">
        <Reveal>
          <p className="font-mono text-xs uppercase tracking-wider text-replayed">
            The Problem
          </p>
          <h2 className="mt-2 max-w-2xl text-3xl font-bold tracking-tight text-foreground sm:text-4xl">
            Stop burning API credits and fighting flaky sandboxes.
          </h2>
          <p className="mt-3 max-w-2xl text-base text-muted">
            MockForge sits transparently at the network layer—no SDK base URL
            rewrites, no <code className="text-foreground">if (MOCK_MODE)</code>{" "}
            branches, and no stale hand-written fixtures.
          </p>
        </Reveal>

        <div className="mt-12 grid gap-4 sm:grid-cols-2">
          {PROBLEM_ITEMS.map((item, idx) => (
            <Reveal key={item.id} delay={idx * 0.06}>
              <article className="flex h-full flex-col rounded-[var(--radius-card)] border border-border bg-surface p-6 transition-colors hover:border-border-strong">
                <div className="mb-3 flex items-center justify-between gap-2">
                  <h3 className="text-base font-semibold text-foreground">
                    {item.problem}
                  </h3>
                  <DispositionBadge kind={item.badge} />
                </div>
                <p className="text-sm leading-6 text-muted-dim">{item.pain}</p>
                <p className="mt-3 border-t border-border-subtle pt-3 text-sm leading-6 text-muted">
                  {item.solution}
                </p>
              </article>
            </Reveal>
          ))}
        </div>

        <Reveal delay={0.12} className="mt-10">
          <div className="overflow-x-auto rounded-[var(--radius-card)] border border-border bg-surface">
            <table className="w-full min-w-[560px] text-left text-sm">
              <thead className="border-b border-border bg-surface-elevated font-mono text-[11px] uppercase tracking-wider text-muted-dim">
                <tr>
                  <th className="px-5 py-3.5">Capability</th>
                  <th className="px-5 py-3.5">Live Sandboxes</th>
                  <th className="px-5 py-3.5">Hand-Written Mocks</th>
                  <th className="px-5 py-3.5 text-replayed">MockForge</th>
                </tr>
              </thead>
              <tbody className="divide-y divide-border-subtle">
                {COMPARISON_ROWS.map((row) => (
                  <tr key={row.capability}>
                    <td className="px-5 py-3.5 text-foreground">
                      {row.capability}
                    </td>
                    <td className="px-5 py-3.5">
                      <CellValue value={row.sandboxes} />
                    </td>
                    <td className="px-5 py-3.5">
                      <CellValue value={row.handMocks} />
                    </td>
                    <td className="px-5 py-3.5 bg-replayed-muted/30">
                      <CellValue value={row.mockforge} highlight />
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        </Reveal>
      </div>
    </section>
  );
}
