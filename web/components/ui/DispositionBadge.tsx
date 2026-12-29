import type { DispositionKind } from "@/lib/landing-data";

const colors: Record<DispositionKind, string> = {
  "REPLAYED": "#217153",
  "RECORDED": "#225ca7",
  "AI-SYNTH": "#7351a0",
  "CHAOS": "#ae390b",
  "WEBHOOK": "#8b5b07",
  "PASSTHROUGH": "#60605b",
  "ERR": "#af1c1c",
};

export function DispositionBadge({ kind }: { kind: DispositionKind }) {
  return (
    <span
      className="rounded px-1.5 py-1 text-center text-[11px] font-medium tracking-tight"
      style={{ color: colors[kind], backgroundColor: `${colors[kind]}12` }}
    >
      {kind}
    </span>
  );
}
