"use client";

import { useCallback, useEffect, useRef, useState } from "react";
import { ArrowRight, CassetteTape, CircleDot, CodeXml, Pause, Play, RotateCcw } from "lucide-react";
import { HeroTerminal } from "./HeroTerminal";
import styles from "./ArchitectureFlow.module.css";

const steps = [
  {
    title: "Record a request", label: "Record", icon: CircleDot,
    detail: "In this demo, checkout creates an order. MockForge records the request and the API’s 200 OK response.",
    action: "Inspect cassette",
  },
  {
    title: "Save a cassette", label: "Save", icon: CassetteTape,
    detail: "MockForge masks credentials and saves the exchange as a local YAML file. That recording is your cassette.",
    action: "Replay offline",
  },
  {
    title: "Replay offline", label: "Replay", icon: Play,
    detail: "Run checkout again. MockForge returns the same order from disk in 1 ms. The provider sees no second order.",
    action: "Test a failure",
  },
  {
    title: "Simulate a rate limit", label: "Test", icon: Pause,
    detail: "Inject a 429 on the next replay. Check that checkout waits a second before retrying, without hitting the live API.",
    action: "Start over",
  },
];

type Deck = NonNullable<ReturnType<typeof import("./deck").mountDeck>>;

function track(section: HTMLElement) {
  const stage = section.firstElementChild as HTMLElement;
  const distance = section.clientHeight - stage.offsetHeight;
  const offset = parseFloat(getComputedStyle(stage).top) || 0;
  return { distance, elapsed: offset - section.getBoundingClientRect().top };
}

export function ArchitectureFlow() {
  const section = useRef<HTMLElement>(null);
  const canvas = useRef<HTMLCanvasElement>(null);
  const deck = useRef<Deck | undefined>(undefined);
  const selected = useRef(0);
  const [step, setStep] = useState(0);
  const [ready, setReady] = useState(false);
  const [data, setData] = useState(false);

  const choose = useCallback((index: number) => {
    const { distance, elapsed } = track(section.current!);
    if (distance > 1) {
      window.scrollTo({ top: scrollY - elapsed + distance * index / 3, behavior: "instant" });
    }
    selected.current = index;
    setStep(index);
    deck.current?.update(index, index, matchMedia("(prefers-reduced-motion: reduce)").matches);
  }, []);

  const showData = !ready || data;
  useEffect(() => {
    const root = section.current!;
    const surface = canvas.current!;
    const motion = matchMedia("(prefers-reduced-motion: reduce)");
    let cancelled = false;
    function sync() {
      const { distance, elapsed } = track(root);
      const pinned = distance > 1 && !motion.matches;
      const position = pinned
        ? Math.max(-1, Math.min(3, elapsed / distance * 3))
        : selected.current;
      const index = Math.max(0, Math.round(position));
      if (selected.current !== index) {
        selected.current = index;
        setStep(index);
      }
      deck.current?.update(index, position, motion.matches);
    }
    const observer = new IntersectionObserver(([entry]) => {
      if (!entry.isIntersecting) return;
      observer.disconnect();
      import("./deck").then(({ mountDeck }) => {
        if (cancelled) return;
        deck.current = mountDeck(surface, choose);
        sync();
        setReady(!!deck.current);
      }).catch(() => setReady(false));
    }, { rootMargin: "600px" });
    observer.observe(root);
    const resize = new ResizeObserver(sync);
    resize.observe(root);
    window.addEventListener("scroll", sync, { passive: true });
    motion.addEventListener("change", sync);
    return () => {
      cancelled = true;
      observer.disconnect();
      resize.disconnect();
      motion.removeEventListener("change", sync);
      window.removeEventListener("scroll", sync);
      deck.current?.dispose();
      deck.current = undefined;
    };
  }, [choose]);

  return (
    <section id="architecture" ref={section} className={styles.track} aria-labelledby="flow-title">
      <div className={styles.stage}>
        <div className={styles.layout}>
          <div className={styles.intro}>
            <p className="eyebrow">How it works</p>
            <h2 id="flow-title">One API call.<br />Unlimited replays.</h2>
          </div>
          <div className={styles.story}>
            <div className={styles.steps}>
              {steps.map(({ title, label, icon: Icon, detail }, index) => (
                <button key={title} type="button" aria-pressed={index === step}
                  aria-controls="request-demo" onClick={() => choose(index)}>
                  <Icon size={19} />
                  <span className={styles.full}>{title}</span>
                  <span className={styles.short}>{label}</span>
                  <small>0{index + 1}</small>
                  {index === step && <span className={styles.detail}>{detail}</span>}
                </button>
              ))}
            </div>
            <p className={styles.mobileDetail}>{steps[step].detail}</p>
          </div>
          <div className={styles.demo} id="request-demo">
            <div className={styles.visual}>
              <canvas ref={canvas} aria-hidden="true" hidden={ready && data} />
              {showData && <div className={styles.player}><HeroTerminal step={step} /></div>}
            </div>
            <div className={styles.controls}>
              {ready && <button type="button" onClick={() => setData(!data)}>
                {data ? <CassetteTape size={17} /> : <CodeXml size={17} />}
                {data ? "View deck" : "View data"}
              </button>}
              <button type="button" className={styles.next} onClick={() => choose((step + 1) % steps.length)}>
                {steps[step].action}
                {step === steps.length - 1 ? <RotateCcw size={15} /> : <ArrowRight size={15} />}
              </button>
            </div>
          </div>
        </div>
      </div>
    </section>
  );
}
