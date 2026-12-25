import type { DispositionKind } from "@/lib/landing-data";

const BADGE_CLASSES: Record<DispositionKind, string> = {
  REPLAYED: "text-replayed bg-replayed-muted border-replayed-border",
  RECORDED: "text-recorded bg-recorded-muted border-recorded-border",
  "AI-SYNTH": "text-aisynth bg-aisynth-muted border-aisynth-border",
  CHAOS: "text-chaos bg-chaos-muted border-chaos-border",
  WEBHOOK: "text-webhook bg-webhook-muted border-webhook-border",
  PASSTHROUGH:
    "text-passthrough bg-passthrough-muted border-passthrough-border",
  ERR: "text-err bg-err-muted border-err-border",
};

interface DispositionBadgeProps {
  kind: DispositionKind;
  label?: string;
  className?: string;
}

export function DispositionBadge({
  kind,
  label,
  className = "",
}: DispositionBadgeProps) {
  return (
    <span
      className={`inline-flex items-center justify-center rounded border px-1.5 py-0.5 font-mono text-[10px] font-semibold tracking-wider uppercase leading-none whitespace-nowrap ${BADGE_CLASSES[kind]} ${className}`}
    >
      {label ?? kind}
    </span>
  );
}
