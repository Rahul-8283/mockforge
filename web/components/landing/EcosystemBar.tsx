import { RUNTIMES } from "@/lib/landing-data";

export function EcosystemBar() {
  return (
    <section
      aria-label="Supported runtimes and API ecosystems"
      className="border-b border-border bg-surface/50"
    >
      <div className="mx-auto flex max-w-6xl flex-col gap-4 px-4 py-6 sm:px-6 md:flex-row md:items-center md:justify-between lg:px-8">
        <p className="shrink-0 font-mono text-[11px] uppercase tracking-wider text-muted-dim">
          Works unmodified with
        </p>
        <div className="flex flex-wrap items-center gap-2">
          {RUNTIMES.map((name) => (
            <span
              key={name}
              className="rounded-md border border-border bg-background px-2.5 py-1 font-mono text-[11px] text-muted"
            >
              {name}
            </span>
          ))}
        </div>
      </div>
    </section>
  );
}
