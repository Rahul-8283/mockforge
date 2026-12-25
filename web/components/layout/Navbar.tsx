"use client";

import { ArrowUpRight, Download, Menu, X } from "lucide-react";
import { useRef, useState } from "react";
import { Brand, GitHubMark } from "@/components/ui/Brand";
import { LINKS } from "@/lib/landing-data";

const sections = [
  { href: "#architecture", label: "How it works" },
  { href: "#features", label: "Features" },
  { href: "#benchmarks", label: "Benchmarks" },
];

export function Navbar() {
  const [open, setOpen] = useState(false);
  const menuToggle = useRef<HTMLButtonElement>(null);

  return (
    <header
      className="masthead"
      onKeyDown={(event) => {
        if (open && event.key === "Escape") {
          setOpen(false);
          menuToggle.current?.focus();
        }
      }}
      onBlur={(event) => {
        if (!event.currentTarget.contains(event.relatedTarget)) setOpen(false);
      }}
      onClick={(event) => {
        if ((event.target as Element).closest("a")) setOpen(false);
      }}
    >
      <div className="container-wrap nav-inner">
        <Brand />
        <nav aria-label="Primary" className="nav-links" id="primary-nav" data-open={open}>
          {sections.map(({ href, label }) => <a key={href} href={href}>{label}</a>)}
          <a href={LINKS.repo + "#readme"} target="_blank" rel="noreferrer">
            Docs <ArrowUpRight size={14} />
          </a>
          <a className="mobile-get-started" href="#setup">Get started</a>
        </nav>
        <div className="nav-actions">
          <a className="repo-link" href={LINKS.repo} aria-label="GitHub repository" target="_blank" rel="noreferrer">
            <GitHubMark /> <span>GitHub</span>
          </a>
          <a className="button button-ink" href={LINKS.release} target="_blank" rel="noreferrer">
            <Download size={16} strokeWidth={2.1} /> Download
          </a>
          <button
            className="menu-toggle"
            type="button"
            ref={menuToggle}
            aria-label={open ? "Close navigation" : "Open navigation"}
            aria-expanded={open}
            aria-controls="primary-nav"
            onClick={() => setOpen(!open)}
          >
            {open ? <X /> : <Menu />}
          </button>
        </div>
      </div>
    </header>
  );
}
