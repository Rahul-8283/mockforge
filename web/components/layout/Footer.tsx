import { ArrowUp, ArrowUpRight } from "lucide-react";
import { Brand } from "@/components/ui/Brand";
import { LINKS } from "@/lib/landing-data";

export function Footer() {
  return (
    <footer className="container-wrap site-footer">
      <div>
        <Brand />
        <p>Open source under the <a href={LINKS.repo + "/blob/main/LICENSE"}>MIT license</a>.</p>
      </div>
      <nav aria-label="Footer">
        <a href="#setup">Quickstart</a>
        <a href={LINKS.docs.architecture}>Architecture</a>
        <a href={LINKS.docs.cassettes}>Cassette format</a>
        <a href={LINKS.docs.troubleshooting}>Troubleshooting</a>
        <a href={LINKS.github} target="_blank" rel="noreferrer">GitHub <ArrowUpRight size={14} /></a>
        <a href={LINKS.linkedin} target="_blank" rel="noreferrer">LinkedIn <ArrowUpRight size={14} /></a>
      </nav>
      <a className="back-to-top" href="#top" aria-label="Back to top"><ArrowUp size={20} /></a>
    </footer>
  );
}
