import { ArrowRight, ArrowUpRight, Play } from "lucide-react";
import Image from "next/image";
import { LINKS } from "@/lib/landing-data";
import { Waveform } from "@/components/ui/Waveform";
import styles from "./HeroSection.module.css";

export function HeroSection() {
  return (
    <section className={styles.hero} aria-labelledby="hero-title">
      <div className={`container-wrap ${styles.inner}`}>
        <div className={styles.copy}>
          <a className={styles.release} href={LINKS.release} target="_blank" rel="noreferrer">
            <span>{LINKS.version}</span> Open source <ArrowUpRight size={14} />
          </a>
          <h1 id="hero-title">Record once.<br /><em>Replay offline.</em></h1>
          <p>
            MockForge is a local proxy that records real API traffic and
            replays it in milliseconds. Test offline without extra API costs
            or code changes.
          </p>
          <div className={styles.actions}>
            <a href="#setup" className="button button-orange">
              Get started <ArrowRight size={19} />
            </a>
            <a href="#architecture" className="button button-outline">
              <Play size={16} fill="currentColor" /> Try the demo
            </a>
          </div>
        </div>
        <div className={styles.art} aria-hidden="true">
          <div className={styles.grid} />
          <div className={styles.signal}><Waveform /></div>
          <div className={styles.marks}><i /><i /><i /><i /></div>
          <Image
            className={styles.cassette}
            data-cassette=""
            src="/mockforge-cassette-v2.png"
            alt=""
            width={1254}
            height={1254}
            sizes="(max-width: 760px) 125vw, (max-width: 1400px) 57vw, 780px"
            preload
          />
        </div>
      </div>
    </section>
  );
}
