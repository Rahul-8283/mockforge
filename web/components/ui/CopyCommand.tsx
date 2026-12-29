"use client";

import { Check, Copy } from "lucide-react";
import { useEffect, useRef, useState } from "react";
import styles from "./CopyCommand.module.css";

export function CopyCommand({ command, label, yaml = false }: { command: string; label: string; yaml?: boolean }) {
  const [result, setResult] = useState("");
  const code = useRef<HTMLElement>(null);
  useEffect(() => {
    if (!result) return;
    const timer = window.setTimeout(() => setResult(""), 2200);
    return () => window.clearTimeout(timer);
  }, [result]);

  async function handleCopy() {
    try {
      await navigator.clipboard.writeText(command);
      setResult("Copied");
    } catch {
      const range = document.createRange();
      range.selectNodeContents(code.current!);
      const selection = window.getSelection();
      selection?.removeAllRanges();
      selection?.addRange(range);
      setResult("Select and copy manually");
    }
  }

  return (
    <div className={styles.code}>
      {!yaml && <span aria-hidden="true">$</span>}
      <code ref={code}>{command}</code>
      <button type="button" onClick={handleCopy} aria-label={`Copy ${label}`}>
        {result === "Copied" ? <Check size={16} /> : <Copy size={16} />}
      </button>
      <span role="status" className={styles.status}>{result}</span>
    </div>
  );
}
