import { ArrowRight, Download } from "lucide-react";
import Link from "next/link";
import { Reveal } from "@/components/ui/Reveal";
import { LINKS } from "@/lib/landing-data";

export function FinalCta() {
  return (
    <section className="relative overflow-hidden py-20 sm:py-24">
      <div
        aria-hidden="true"
        className="bg-dot-grid pointer-events-none absolute inset-0"
      />
      <div className="relative mx-auto max-w-4xl px-4 text-center sm:px-6 lg:px-8">
        <Reveal>
          <div className="rounded-2xl border border-border bg-surface/90 p-8 backdrop-blur sm:p-12">
            <p className="font-mono text-xs uppercase tracking-wider text-replayed">
              Ready in under 2 minutes
            </p>
            <h2 className="mt-3 text-3xl font-bold tracking-tight text-foreground sm:text-4xl">
              Ship faster without touching a single SDK client.
            </h2>
            <p className="mx-auto mt-3 max-w-xl text-sm leading-6 text-muted sm:text-base">
              Download the single static binary for macOS or Windows, run{" "}
              <code className="text-foreground">mockforge init</code>, and wrap
              your FastAPI, Node.js, or Go app immediately.
            </p>

            <div className="mt-8 flex flex-wrap items-center justify-center gap-3">
              <Link
                href="/setup"
                className="inline-flex h-11 items-center gap-2 rounded-lg bg-replayed px-5 text-sm font-semibold text-background transition-opacity hover:opacity-90"
              >
                Open Setup &amp; FastAPI Guide
                <ArrowRight className="h-4 w-4" />
              </Link>
              <a
                href={LINKS.release}
                target="_blank"
                rel="noreferrer"
                className="inline-flex h-11 items-center gap-2 rounded-lg border border-border bg-background px-5 text-sm font-medium text-foreground transition-colors hover:border-border-strong"
              >
                <Download className="h-4 w-4 text-muted" />
                Release {LINKS.version}
              </a>
            </div>
          </div>
        </Reveal>
      </div>
    </section>
  );
}
