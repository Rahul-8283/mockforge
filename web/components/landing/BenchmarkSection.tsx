import { ArrowUpRight } from "lucide-react";
import { BENCHMARK_METRICS, LINKS } from "@/lib/landing-data";
import styles from "./BenchmarkSection.module.css";

export function BenchmarkSection() {
  return (
    <section id="benchmarks" className={`section ${styles.bench}`} aria-labelledby="perf-title">
      <div className={`container-wrap ${styles.layout}`}>
        <div>
          <p className="eyebrow">Benchmarks</p>
          <h2 id="perf-title">Local replay in microseconds.</h2>
          <p className="section-lead">
            The project’s replay benchmark measures 1,000 cached requests
            on a local connection. At the 95th percentile, both HTTP versions
            came in under the 2 ms target.
          </p>
          <a href={LINKS.repo + "/blob/main/test/e2e/perf_cross_runtime_test.go"} target="_blank" rel="noreferrer" className="text-link">
            View benchmark code <ArrowUpRight size={17} />
          </a>
        </div>
        <div>
          <dl className={styles.numbers}>
            {BENCHMARK_METRICS.map(({label, observed}) => (
              <div key={label}>
                <dt>{label}</dt>
                <dd>{observed}</dd>
              </div>
            ))}
          </dl>
          <p className={styles.platform}>Apple M5 &nbsp; / &nbsp; darwin-arm64</p>
        </div>
      </div>
    </section>
  );
}
