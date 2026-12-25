import { Terminal } from "lucide-react";
import Link from "next/link";
import { LINKS } from "@/lib/landing-data";

export function Footer() {
  return (
    <footer className="border-t border-border bg-background">
      <div className="mx-auto flex max-w-6xl flex-col gap-6 px-4 py-10 sm:px-6 md:flex-row md:items-center md:justify-between lg:px-8">
        <div className="flex flex-col gap-1.5">
          <Link
            href="/"
            className="inline-flex w-fit items-center gap-2 text-sm font-semibold text-foreground"
          >
            <span className="inline-flex h-6 w-6 items-center justify-center rounded-md border border-replayed-border bg-replayed-muted text-replayed">
              <Terminal className="h-3.5 w-3.5" />
            </span>
            MockForge
          </Link>
          <p className="text-xs text-muted-dim">
            Local TLS-terminating MITM proxy, deterministic replay &amp; AI API
            virtualizer. MIT License.
          </p>
        </div>

        <nav
          aria-label="Footer"
          className="flex flex-wrap items-center gap-x-6 gap-y-2 text-xs text-muted"
        >
          <Link href="/setup" className="transition-colors hover:text-foreground">
            Setup Guide
          </Link>
          <a
            href={LINKS.docs.architecture}
            target="_blank"
            rel="noreferrer"
            className="transition-colors hover:text-foreground"
          >
            Architecture
          </a>
          <a
            href={LINKS.docs.cassettes}
            target="_blank"
            rel="noreferrer"
            className="transition-colors hover:text-foreground"
          >
            Cassette Format
          </a>
          <a
            href={LINKS.docs.troubleshooting}
            target="_blank"
            rel="noreferrer"
            className="transition-colors hover:text-foreground"
          >
            Troubleshooting
          </a>
          <a
            href={LINKS.release}
            target="_blank"
            rel="noreferrer"
            className="transition-colors hover:text-foreground"
          >
            Releases ({LINKS.version})
          </a>
          <a
            href={LINKS.repo}
            target="_blank"
            rel="noreferrer"
            className="transition-colors hover:text-foreground"
          >
            GitHub
          </a>
        </nav>
      </div>
    </footer>
  );
}
