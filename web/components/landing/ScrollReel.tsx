"use client";

import { useEffect, useRef } from "react";

export function ScrollReel() {
  const ref = useRef<HTMLDivElement>(null);
  useEffect(() => {
    const host = ref.current!;
    const motion = matchMedia("(prefers-reduced-motion: no-preference)");
    let dispose: (() => void) | undefined;
    let version = 0;
    function update() {
      const current = ++version;
      dispose?.();
      dispose = undefined;
      if (motion.matches) {
        import("./reel").then(({ mountReel }) => {
          if (version === current) dispose = mountReel(host);
        });
      }
    }
    update();
    motion.addEventListener("change", update);
    return () => {
      version++;
      motion.removeEventListener("change", update);
      dispose?.();
    };
  }, []);
  return <div ref={ref} aria-hidden="true" style={{
    position: "fixed", inset: "0 auto auto 0", pointerEvents: "none",
    zIndex: 5, width: 200, height: 200, opacity: 0,
    filter: "drop-shadow(0 9px 7px #39160038)",
  }} />;
}
