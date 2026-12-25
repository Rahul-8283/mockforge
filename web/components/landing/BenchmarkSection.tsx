import { Reveal } from "@/components/ui/Reveal";
import { BENCHMARK_METRICS } from "@/lib/landing-data";

export function BenchmarkSection() {
  return (
    <section
      id="benchmarks"
      className="border-b border-border bg-surface/40 py-20 sm:py-24"
    >
      <div className="mx-auto max-w-6xl px-4 sm:px-6 lg:px-8">
        <Reveal>
          <p className="font-mono text-xs uppercase tracking-wider text-replayed">
            Verified Performance
          </p>
          <h2 className="mt-2 max-w-2xl text-3xl font-bold tracking-tight text-foreground sm:text-4xl">
            Measured well below every SLA target.
          </h2>
          <p className="mt-3 max-w-2xl text-base text-muted">
            Actual benchmarks recorded on{" "}
            <code className="text-foreground">darwin/arm64</code> (Apple M5)
            using <code className="text-foreground">go test -bench</code>. Bars
            show percentage of SLA budget consumed.
          </p>
        </Reveal>

        <div className="mt-10 grid gap-4 md:grid-cols-2">
          {BENCHMARK_METRICS.map((metric, idx) => (
            <Reveal key={metric.label} delay={idx * 0.05}>
              <div className="rounded-[var(--radius-card)] border border-border bg-background p-5">
                <div className="flex items-start justify-between gap-4">
                  <div>
                    <h3 className="text-sm font-semibold text-foreground">
                      {metric.label}
                    </h3>
                    <p className="mt-0.5 text-xs text-muted-dim">
                      {metric.sublabel}
                    </p>
                  </div>
                  <div className="text-right font-mono tabular-nums">
                    <p className="text-lg font-bold text-replayed">
                      {metric.observed}
                    </p>
                    <p className="text-[11px] text-muted-dim">
                      SLA {metric.target}
                    </p>
                  </div>
                </div>

                <div
                  className="mt-4 h-2 w-full overflow-hidden rounded-full bg-surface-elevated"
                  role="progressbar"
                  aria-label={`${metric.label} SLA budget used`}
                  aria-valuenow={metric.usedPercent}
                  aria-valuemin={0}
                  aria-valuemax={100}
                >
                  <div
                    className="h-full rounded-full bg-replayed"
                    style={{ width: `${metric.usedPercent}%` }}
                  />
                </div>

                <div className="mt-2 flex items-center justify-between font-mono text-[11px] text-muted-dim tabular-nums">
                  <span>{metric.usedPercent}% of SLA budget</span>
                  <span className="text-foreground">{metric.speedupLabel}</span>
                </div>
              </div>
            </Reveal>
          ))}
        </div>
      </div>
    </section>
  );
}
