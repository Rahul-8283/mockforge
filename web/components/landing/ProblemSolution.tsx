import { ArrowUpRight, Plus } from "lucide-react";
import { LINKS } from "@/lib/landing-data";
import styles from "./ProblemSolution.module.css";

const questions = [
  {
    question: "Do I need to change my app?",
    answer: "For clients that respect the HTTPS proxy and certificate settings, you can keep your existing SDK calls and URLs. MockForge sets the proxy and trust bundle for the command you wrap. Traffic to hosts outside your allowlist passes straight through.",
  },
  {
    question: "What happens if I haven’t recorded a request?",
    answer: "In auto mode, MockForge calls the live API and records the response. In replay mode, an unmatched request to an allowlisted host returns a 502 with details about the mismatch. You can opt into AI synthesis if you want a generated response instead.",
  },
  {
    question: "Can my team use the same recordings?",
    answer: "Yes. Review the scrubbed YAML files for private data, then share the cassettes with your team through version control. MockForge rebuilds its local SQLite index from those files on a fresh checkout.",
  },
  {
    question: "How does this compare with hand-written mocks?",
    answer: "A cassette captures the status, headers, body, and streaming timing of a real exchange. You can inspect the file, record it again when the API changes, and use mockforge verify to catch schema changes in CI.",
  },
  {
    question: "Does replay cost anything?",
    answer: "MockForge is open source under the MIT license. Local replays use the response on disk. Providers can still charge for the original recording, live verification, unmatched calls in auto mode, and optional AI synthesis.",
  },
];

export function ProblemSolution() {
  return (
    <section id="why" className="section" aria-labelledby="faq-title">
      <div className={`container-wrap ${styles.layout}`}>
        <div>
          <p className="eyebrow">FAQ</p>
          <h2 id="faq-title">Common questions.</h2>
          <a className="text-link" href={LINKS.docs.troubleshooting} target="_blank" rel="noreferrer">
            Troubleshooting guide <ArrowUpRight size={17} />
          </a>
        </div>
        <div className={styles.questions}>
          {questions.map(({question, answer}) => (
            <details key={question}>
              <summary>{question} <Plus size={20} /></summary>
              <p>{answer}</p>
            </details>
          ))}
        </div>
      </div>
    </section>
  );
}
