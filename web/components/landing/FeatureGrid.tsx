import {
  Activity,
  Lock,
  ShieldCheck,
  Sparkles,
  Terminal,
  Webhook,
} from "lucide-react";
import { DispositionBadge } from "@/components/ui/DispositionBadge";
import { Reveal } from "@/components/ui/Reveal";
import { FEATURE_CARDS, type FeatureCard } from "@/lib/landing-data";

const ICONS: Record<FeatureCard["iconName"], typeof ShieldCheck> = {
  shield: ShieldCheck,
  lock: Lock,
  webhook: Webhook,
  sparkles: Sparkles,
  activity: Activity,
  terminal: Terminal,
};

export function FeatureGrid() {
  return (
    <section id="features" className="border-b border-border py-20 sm:py-24">
      <div className="mx-auto max-w-6xl px-4 sm:px-6 lg:px-8">
        <Reveal>
          <p className="font-mono text-xs uppercase tracking-wider text-webhook">
            Core Subsystems
          </p>
          <h2 className="mt-2 max-w-2xl text-3xl font-bold tracking-tight text-foreground sm:text-4xl">
            Engineered for local speed, safety, and determinism.
          </h2>
          <p className="mt-3 max-w-2xl text-base text-muted">
            Every subsystem compiles cleanly into a single zero-CGO Go binary
            verified under <code className="text-foreground">go test -race</code>.
          </p>
        </Reveal>

        <div className="mt-12 grid gap-4 sm:grid-cols-2 lg:grid-cols-3">
          {FEATURE_CARDS.map((card, idx) => {
            const Icon = ICONS[card.iconName];
            return (
              <Reveal key={card.title} delay={idx * 0.05}>
                <article className="flex h-full flex-col rounded-[var(--radius-card)] border border-border bg-surface p-6 transition-colors hover:border-border-strong">
                  <div className="mb-4 flex items-center justify-between gap-2">
                    <span className="inline-flex h-9 w-9 items-center justify-center rounded-lg border border-border bg-background text-foreground">
                      <Icon className="h-4 w-4" />
                    </span>
                    <DispositionBadge kind={card.badge} />
                  </div>
                  <h3 className="text-base font-semibold text-foreground">
                    {card.title}
                  </h3>
                  <p className="mt-2 flex-1 text-sm leading-6 text-muted">
                    {card.description}
                  </p>
                  <p className="mt-4 border-t border-border-subtle pt-3 font-mono text-[11px] text-muted-dim">
                    {card.pkg}
                  </p>
                </article>
              </Reveal>
            );
          })}
        </div>
      </div>
    </section>
  );
}
