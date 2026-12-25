import { ArrowRight, Download } from "lucide-react";
import Link from "next/link";
import { HeroTerminal } from "@/components/landing/HeroTerminal";
import { CopyCommand } from "@/components/ui/CopyCommand";
import { DispositionBadge } from "@/components/ui/DispositionBadge";
import { INSTALL_QUICK_CMD, LINKS } from "@/lib/landing-data";

export function HeroSection() {
  return (
    <section className="relative overflow-hidden border-b border-border">
      <div
        aria-hidden="true"
        className="bg-dot-grid pointer-events-none absolute inset-0"
      />

      <div className="relative mx-auto grid max-w-6xl gap-12 px-4 py-16 sm:px-6 md:py-24 lg:grid-cols-12 lg:items-center lg:gap-10 lg:px-8">
        <div className="lg:col-span-6">
          <div className="mb-5 flex flex-wrap items-center gap-2">
            <DispositionBadge kind="REPLAYED" label={`${LINKS.version} released`} />
            <span className="font-mono text-xs text-muted-dim">
              macOS &amp; Windows · Single Static Binary
            </span>
          </div>

          <h1 className="text-4xl font-bold tracking-tight text-foreground sm:text-5xl lg:text-[3.25rem] lg:leading-[1.08]">
            Record HTTPS APIs once.{" "}
            <span className="text-replayed">Replay offline in &lt; 2 ms.</span>
          </h1>

          <p className="mt-5 max-w-xl text-base leading-7 text-muted sm:text-lg">
            A local TLS-terminating MITM proxy, deterministic record-replay
            engine, signed webhook &amp; chaos lab, and cache-once AI API
            virtualizer—with{" "}
            <span className="text-foreground font-medium">
              zero changes to your application code
            </span>
            .
          </p>

          <div className="mt-7 flex flex-wrap items-center gap-3">
            <Link
              href="/setup"
              className="inline-flex h-11 items-center gap-2 rounded-lg bg-replayed px-5 text-sm font-semibold text-background transition-opacity hover:opacity-90"
            >
              Get Started (FastAPI)
              <ArrowRight className="h-4 w-4" />
            </Link>
            <a
              href={LINKS.release}
              target="_blank"
              rel="noreferrer"
              className="inline-flex h-11 items-center gap-2 rounded-lg border border-border bg-surface px-5 text-sm font-medium text-foreground transition-colors hover:border-border-strong hover:bg-surface-elevated"
            >
              <Download className="h-4 w-4 text-muted" />
              Download {LINKS.version}
            </a>
          </div>

          <div className="mt-6 max-w-xl">
            <CopyCommand command={INSTALL_QUICK_CMD} />
          </div>

          <div className="mt-5 flex flex-wrap items-center gap-x-5 gap-y-2 font-mono text-xs text-muted-dim">
            <span className="tabular-nums">60 µs HTTP/2 P95</span>
            <span>·</span>
            <span>CGO_ENABLED=0</span>
            <span>·</span>
            <span>MIT Licensed</span>
          </div>
        </div>

        <div className="lg:col-span-6">
          <HeroTerminal />
        </div>
      </div>
    </section>
  );
}
