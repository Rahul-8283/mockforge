// Fixed samples keep the shape of the waveform consistent on every render.
const amplitudes = [
  2, 4, 8, 5, 14, 22, 9, 17, 7, 3, 6, 21, 36, 17, 28, 12, 6, 15, 9, 17, 25, 40, 55,
  38, 24, 14, 28, 16, 8, 4, 13, 5, 2, 8, 13, 25, 14, 18, 38, 64, 45, 58, 31, 20, 41,
  21, 12, 18, 8, 9, 2, 8, 18, 14, 32, 40, 18, 23, 12, 11, 6, 2, 6, 14, 9, 7, 11, 3,
];

export function Waveform() {
  return (
    <svg aria-hidden="true" viewBox="0 -66 816 132" preserveAspectRatio="none" fill="currentColor">
      {Array.from({ length: 136 }, (_, i) => {
        const h = amplitudes[i % amplitudes.length];
        return <rect key={i} x={i * 6} y={-h} width="2" height={h * 2} rx="1" />;
      })}
    </svg>
  );
}
