import { CassetteTape, Cloud, HardDrive, WifiOff } from "lucide-react";
import styles from "./ArchitectureFlow.module.css";

const cassette = `host: api.razorpay.com
source: recorded
scrubbed: true
request:
  method: POST
  path: /v1/orders
  headers:
    Authorization: "{{REDACTED_BEARER}}"`;

const order = {
  id: "order_9812",
  entity: "order",
  amount: 50000,
  currency: "INR",
  receipt: "rcpt_demo_01",
  status: "created",
};

export function HeroTerminal({ step }: { step: number }) {
  const replay = step === 2;
  const fault = step === 3;
  const saved = step === 1;
  return (
    <>
      <div className={styles.head}>
        <span><CassetteTape size={20} /> Interactive demo</span>
        <span>0{step + 1} / 04</span>
      </div>
      <div aria-live="polite" aria-atomic="true" className={styles.output}>
        <div key={step} className={styles.frame}>
          {fault ? (
            <>
              <p><b>POST</b> api.razorpay.com/v1/orders</p>
              <pre>{'HTTP 429 Too Many Requests\nRetry-After: 1\n\n{\n  "error": "Rate limit exceeded"\n}'}</pre>
              <span>Injected fault <strong>Retry in 1 s</strong></span>
            </>
          ) : saved ? (
            <>
              <p><b>YAML</b> post_v1_orders_3b8a10f2.yaml</p>
              <pre>{cassette}</pre>
              <span><HardDrive size={16} /> Saved to .mockforge/cassettes</span>
            </>
          ) : (
            <>
              <p><b>POST</b> api.razorpay.com/v1/orders</p>
              <pre>{"{\n"}
                {Object.entries(order).map(([key, value], i) => (
                  <span key={key}>{"  "}&quot;{key}&quot;: <em>{JSON.stringify(value)}</em>{i < Object.keys(order).length - 1 && ","}{"\n"}</span>
                ))}
                {"}"}
              </pre>
              <span>
                {replay ? <WifiOff size={16} /> : <Cloud size={16} />}
                {replay ? "Local replay" : "Live API"}
                <strong>200 OK</strong> {replay ? "1 ms" : "412 ms"}
              </span>
            </>
          )}
        </div>
      </div>
    </>
  );
}
