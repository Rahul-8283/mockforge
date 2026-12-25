import { ArrowRight, ArrowUpRight, Braces, FileCheck2, KeyRound, ShieldCheck, Webhook } from "lucide-react";
import { LINKS } from "@/lib/landing-data";
import { Waveform } from "@/components/ui/Waveform";
import styles from "./FeatureGrid.module.css";

const tools = [
  {
    icon: KeyRound,
    title: "Secret redaction",
    description: "Mask credentials, known provider keys, and sensitive JSON fields before writing a recording to disk.",
  },
  {
    icon: Braces,
    title: "Optional AI responses",
    description: "Fill a missing response with Gemini, Claude, or OpenAI. MockForge validates the result against a schema and saves it for reuse.",
  },
  {
    icon: FileCheck2,
    title: "Schema checks in CI",
    description: "Compare recordings with live responses. Fail a build when an API removes a field or changes its type.",
  },
];

export function FeatureGrid() {
  return (
    <section id="features" aria-labelledby="feature-title" className={`section ${styles.section}`}>
      <div className="container-wrap">
        <p className="eyebrow">Features</p>
        <div className={styles.head}>
          <h2 id="feature-title">Test the tricky cases.</h2>
          <a className="text-link" href={LINKS.docs.architecture} target="_blank" rel="noreferrer">
            Explore the architecture <ArrowUpRight size={17} />
          </a>
        </div>
        <div className={styles.features}>
          <article>
            <div className={`${styles.diagram} ${styles.stream}`} aria-hidden="true">
              <Waveform /><i />
            </div>
            <h3>Streaming responses</h3>
            <p>Replay a chat response with the original pause between tokens. Drop the stream mid-sentence to test how your UI recovers.</p>
          </article>
          <article>
            <div className={`${styles.diagram} ${styles.retry}`} aria-hidden="true">
              <span>429</span><ArrowRight /><span>429</span><ArrowRight /><span>200</span>
            </div>
            <h3>Repeatable failures</h3>
            <p>Return a rate limit twice and let the third attempt succeed. Add latency or malformed JSON to exercise other error paths.</p>
          </article>
          <article>
            <div className={`${styles.diagram} ${styles.delivery}`} aria-hidden="true">
              <span><Webhook /></span><i /><span><ShieldCheck /></span>
            </div>
            <h3>Signed webhooks</h3>
            <p>Send Stripe, Razorpay, or Twilio callbacks to localhost. Deliver the same event twice to check that your app handles it only once.</p>
          </article>
          {tools.map(({icon: Icon, title, description}) => (
            <article className={styles.tool} key={title}>
              <Icon size={25} strokeWidth={1.7} />
              <h3>{title}</h3>
              <p>{description}</p>
            </article>
          ))}
        </div>
      </div>
    </section>
  );
}
