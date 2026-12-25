"use client";

import { ArrowUpRight, Menu, Terminal, X } from "lucide-react";
import Link from "next/link";
import { useState } from "react";
import { LINKS } from "@/lib/landing-data";

const NAV_LINKS = [
  { href: "/#architecture", label: "Architecture" },
  { href: "/#tui", label: "Dashboard" },
  { href: "/#features", label: "Capabilities" },
  { href: "/#benchmarks", label: "Benchmarks" },
  { href: "/setup", label: "Setup Guide" },
];

export function Navbar() {
  const [open, setOpen] = useState(false);

  return (
    <header className="sticky top-0 z-50 border-b border-border/80 bg-background/80 backdrop-blur-md">
      <div className="mx-auto flex h-16 max-w-6xl items-center justify-between px-4 sm:px-6 lg:px-8">
        <Link
          href="/"
          className="inline-flex items-center gap-2.5 text-foreground transition-opacity hover:opacity-90"
        >
          <span className="inline-flex h-8 w-8 items-center justify-center rounded-lg border border-replayed-border bg-replayed-muted text-replayed">
            <Terminal className="h-4 w-4" />
          </span>
          <span className="text-sm font-semibold tracking-tight">MockForge</span>
          <span className="rounded border border-border bg-surface px-1.5 py-0.5 font-mono text-[10px] text-muted">
            {LINKS.version}
          </span>
        </Link>

        <nav
          aria-label="Primary"
          className="hidden items-center gap-6 md:flex"
        >
          {NAV_LINKS.map((item) => (
            <Link
              key={item.href}
              href={item.href}
              className="text-sm text-muted transition-colors hover:text-foreground"
            >
              {item.label}
            </Link>
          ))}
        </nav>

        <div className="hidden items-center gap-2.5 md:flex">
          <a
            href={LINKS.repo}
            target="_blank"
            rel="noreferrer"
            className="inline-flex h-9 items-center gap-1 rounded-lg border border-border bg-surface px-3 text-xs font-medium text-muted transition-colors hover:border-border-strong hover:text-foreground"
          >
            GitHub
            <ArrowUpRight className="h-3.5 w-3.5" />
          </a>
          <a
            href={LINKS.release}
            target="_blank"
            rel="noreferrer"
            className="inline-flex h-9 items-center rounded-lg bg-replayed px-3.5 text-xs font-semibold text-background transition-opacity hover:opacity-90"
          >
            Download {LINKS.version}
          </a>
        </div>

        <button
          type="button"
          onClick={() => setOpen((prev) => !prev)}
          aria-label={open ? "Close menu" : "Open menu"}
          aria-expanded={open}
          className="inline-flex h-9 w-9 items-center justify-center rounded-lg border border-border bg-surface text-foreground md:hidden cursor-pointer"
        >
          {open ? <X className="h-4 w-4" /> : <Menu className="h-4 w-4" />}
        </button>
      </div>

      {open && (
        <div className="border-t border-border bg-surface px-4 py-4 md:hidden">
          <nav aria-label="Mobile" className="flex flex-col gap-3">
            {NAV_LINKS.map((item) => (
              <Link
                key={item.href}
                href={item.href}
                onClick={() => setOpen(false)}
                className="text-sm text-muted transition-colors hover:text-foreground"
              >
                {item.label}
              </Link>
            ))}
            <div className="mt-2 flex flex-col gap-2 border-t border-border pt-3">
              <a
                href={LINKS.repo}
                target="_blank"
                rel="noreferrer"
                className="inline-flex h-9 items-center justify-center gap-1 rounded-lg border border-border bg-background text-xs font-medium text-foreground"
              >
                GitHub
                <ArrowUpRight className="h-3.5 w-3.5" />
              </a>
              <a
                href={LINKS.release}
                target="_blank"
                rel="noreferrer"
                className="inline-flex h-9 items-center justify-center rounded-lg bg-replayed text-xs font-semibold text-background"
              >
                Download {LINKS.version}
              </a>
            </div>
          </nav>
        </div>
      )}
    </header>
  );
}
