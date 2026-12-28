import Image from "next/image";
import styles from "./EcosystemBar.module.css";

// Wordmarks from github.com/gilbarbara/logos (CC0) and python.org/community/logos.
// Gemini wordmark from @lobehub/icons-static-svg (MIT).
const brands = [
  { name: "Gemini", file: "gemini", width: 112, height: 28 },
  { name: "Stripe", file: "stripe", width: 70, height: 29 },
  { name: "Twilio", file: "twilio", width: 91, height: 28 },
  { name: "Node.js", file: "nodejs", width: 74, height: 45 },
  { name: "Python", file: "python", width: 122, height: 36 },
  { name: "Go", file: "go", width: 68, height: 26 },
];

export function EcosystemBar() {
  return (
    <section aria-label="Supported APIs and runtimes" className={styles.strip}>
      <div className={`container-wrap ${styles.row}`}>
        <p className={styles.label}>Works with</p>
        {brands.map(({ name, file, width, height }) => (
          <Image
            key={file}
            src={`/brands/${file}.svg`}
            alt={name}
            width={width}
            height={height}
            className={styles.brand}
          />
        ))}
      </div>
    </section>
  );
}
