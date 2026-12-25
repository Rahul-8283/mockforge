"use client";

import { useState } from "react";
import { ArrowRight, CassetteTape, CircleDot, Play, RotateCcw } from "lucide-react";
import { HeroTerminal } from "./HeroTerminal";
import styles from "./ArchitectureFlow.module.css";

const steps = [
  {
    title: "Record a request",
    icon: CircleDot,
    detail: "Run your app through MockForge. When checkout creates an order, the proxy captures the request and the real API response.",
    action: "Inspect cassette",
  },
  {
    title: "Save a cassette",
    icon: CassetteTape,
    detail: "MockForge masks credentials and saves the exchange as a readable YAML file, called a cassette. Review it before sharing it with your team.",
    action: "Replay offline",
  },
  {
    title: "Replay offline",
    icon: Play,
    detail: "Run the same checkout again. MockForge matches the request and returns the saved response locally, without creating another order.",
    action: "Start over",
  },
];

export function ArchitectureFlow() {
  const [step, setStep] = useState(0);
  return (
    <section id="architecture" className="section" aria-labelledby="flow-title">
      <div className={`container-wrap ${styles.layout}`}>
        <div>
          <p className="eyebrow">How it works</p>
          <h2 id="flow-title">One API call. <br />Unlimited replays.</h2>
          <div className={styles.steps}>
            {steps.map(({ title, icon: Icon, detail }, index) => (
              <button
                key={title}
                type="button"
                aria-pressed={index === step}
                aria-controls="request-demo"
                onClick={() => setStep(index)}
              >
                <Icon size={20} />
                <span>{title}</span>
                <small>0{index + 1}</small>
                {index === step && <span className={styles.detail}>{detail}</span>}
              </button>
            ))}
          </div>
        </div>
        <div className={styles.player} id="request-demo">
          <HeroTerminal step={step} />
          <div className={styles.controls}>
            <div className={styles.position}>
              {steps.map(({title}, index) => (
                <span key={title} data-filled={index <= step} />
              ))}
            </div>
            <button type="button" onClick={() => setStep((step + 1) % steps.length)}>
              {steps[step].action}
              {step === steps.length - 1 ? <RotateCcw size={16} /> : <ArrowRight size={16} />}
            </button>
          </div>
        </div>
      </div>
    </section>
  );
}
