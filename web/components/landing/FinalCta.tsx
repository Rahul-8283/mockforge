import { ArrowUpRight, Download } from "lucide-react";
import { CopyCommand } from "@/components/ui/CopyCommand";
import { INSTALL_QUICK_CMD, LINKS } from "@/lib/landing-data";
import styles from "./FinalCta.module.css";

const request = "curl -sS https://jsonplaceholder.typicode.com/todos/1";

export function FinalCta() {
  return (
    <section id="setup" className={`section ${styles.setup}`} aria-labelledby="setup-title">
      <div className={`container-wrap ${styles.layout}`}>
        <div>
          <p className="eyebrow">Quickstart</p>
          <h2 id="setup-title">Run your first replay.</h2>
          <p className="section-lead">
            Try a sample request with curl in an empty directory.
            Install with Go or download a binary for macOS or Windows.
          </p>
          <div className={styles.links}>
            <a className="button button-ink" href={LINKS.release} target="_blank" rel="noreferrer">
              <Download size={17} /> Download {LINKS.version}
            </a>
            <a className="text-link" href={LINKS.repo + "#readme"} target="_blank" rel="noreferrer">
              Read the docs <ArrowUpRight size={16} />
            </a>
          </div>
        </div>
        <ol className={styles.instructions}>
          <li>
            <h3>Install with Go</h3>
            <CopyCommand command={INSTALL_QUICK_CMD} label="install command" />
          </li>
          <li>
            <h3>Initialize the project</h3>
            <p>This creates a local certificate authority and a starter configuration.</p>
            <CopyCommand command="mockforge init" label="initialization command" />
          </li>
          <li>
            <h3>Choose the API host</h3>
            <p>Replace the <code>proxy</code> block in <code>mockforge.yaml</code> with the following.</p>
            <CopyCommand yaml label="proxy configuration" command={`proxy:
  listen: 127.0.0.1:8899
  allowlist: [jsonplaceholder.typicode.com]`} />
          </li>
          <li>
            <h3>Record online, then replay offline</h3>
            <p>The first command contacts the API. The second reads the saved response from disk.</p>
            <CopyCommand command={`mockforge --mode record wrap --no-tui -- ${request}`} label="record command" />
            <CopyCommand command={`mockforge --mode replay wrap --no-tui -- ${request}`} label="replay command" />
          </li>
        </ol>
      </div>
    </section>
  );
}
