// Inline SVG sparkline. Tiny, zero-dep, designed to sit inside a KPI card.
// Renders an area fill + line over a fixed viewBox so it scales with its
// parent (set width via container). Values are normalised; an empty / flat
// series renders as a single baseline.

type SparklineProps = {
  values: number[];
  className?: string;
  strokeClassName?: string;
  fillClassName?: string;
  height?: number;
};

export function Sparkline({
  values,
  className,
  strokeClassName = "stroke-primary",
  fillClassName = "fill-primary/10",
  height = 36,
}: SparklineProps) {
  const data = values.length > 0 ? values : [0];
  const max = Math.max(...data, 1);
  const min = Math.min(...data, 0);
  const range = max - min || 1;

  const W = 120;
  const H = height;
  const step = data.length > 1 ? W / (data.length - 1) : W;

  const points = data.map((v, i) => {
    const x = i * step;
    const y = H - ((v - min) / range) * (H - 2) - 1;
    return [x, y] as const;
  });

  const path = points
    .map(([x, y], i) => `${i === 0 ? "M" : "L"}${x.toFixed(2)},${y.toFixed(2)}`)
    .join(" ");

  const area = `${path} L${W},${H} L0,${H} Z`;

  return (
    <svg
      viewBox={`0 0 ${W} ${H}`}
      preserveAspectRatio="none"
      className={className}
      aria-hidden="true"
    >
      <path d={area} className={fillClassName} stroke="none" />
      <path
        d={path}
        className={strokeClassName}
        strokeWidth={1.5}
        fill="none"
        vectorEffect="non-scaling-stroke"
      />
    </svg>
  );
}
