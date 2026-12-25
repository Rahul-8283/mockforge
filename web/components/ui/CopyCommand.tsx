"use client";

import { Check, Copy } from "lucide-react";
import { useState } from "react";

interface CopyCommandProps {
  command: string;
  className?: string;
}

export function CopyCommand({ command, className = "" }: CopyCommandProps) {
  const [copied, setCopied] = useState(false);

  async function handleCopy() {
    try {
      await navigator.clipboard.writeText(command);
      setCopied(true);
      window.setTimeout(() => setCopied(false), 1800);
    } catch {
      setCopied(false);
    }
  }

  return (
    <div
      className={`group flex items-center gap-3 rounded-lg border border-border bg-surface px-3.5 py-2.5 font-mono text-xs text-muted transition-colors hover:border-border-strong ${className}`}
    >
      <span className="select-none text-replayed">$</span>
      <code className="min-w-0 flex-1 overflow-x-auto whitespace-nowrap text-foreground">
        {command}
      </code>
      <button
        type="button"
        onClick={handleCopy}
        aria-label={copied ? "Command copied" : "Copy command"}
        className="inline-flex h-7 w-7 shrink-0 items-center justify-center rounded-md border border-transparent text-muted transition-colors hover:border-border hover:bg-surface-elevated hover:text-foreground cursor-pointer"
      >
        {copied ? (
          <Check className="h-3.5 w-3.5 text-replayed" />
        ) : (
          <Copy className="h-3.5 w-3.5" />
        )}
      </button>
    </div>
  );
}
