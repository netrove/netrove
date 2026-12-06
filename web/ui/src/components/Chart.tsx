import { useEffect, useRef, useState } from "react";

export type Series = { name: string; color: string; data: number[]; unit?: string; value?: number };

/** Stacked area chart in plain SVG, sized to its box. */
export function StackChart(props: { series: Series[]; span: string; label: string; digits?: number }) {
  const ref = useRef<HTMLDivElement>(null);
  const [size, setSize] = useState({ w: 0, h: 0 });
  useEffect(() => {
    const el = ref.current;
    if (!el) return;
    const ro = new ResizeObserver(() => setSize({ w: el.clientWidth, h: el.clientHeight }));
    ro.observe(el);
    return () => ro.disconnect();
  }, []);

  const { w: W, h: H } = size;
  const n = Math.max(2, ...props.series.map((s) => s.data.length));
  const m = { l: 38, r: 8, t: 10, b: 22 };
  let base = new Array<number>(n).fill(0);
  const layers = props.series.map((s) => {
    const top = base.map((v, i) => v + (s.data[i] ?? 0));
    const layer = { s, base, top };
    base = top;
    return layer;
  });
  let max = Math.max(...base, 1);
  const p = 10 ** Math.floor(Math.log10(max));
  max = Math.ceil(max / p) * p;
  const x = (i: number) => m.l + (i * (W - m.l - m.r)) / (n - 1);
  const y = (v: number) => H - m.b - (v * (H - m.t - m.b)) / max;
  const xlabels: [number, string][] =
    W < 420 ? [[0, `-${props.span}`], [n - 1, "now"]] : [[0, `-${props.span}`], [Math.round((n - 1) / 2), ""], [n - 1, "now"]];

  return (
    <div className="chartbox">
      <div className="fig" ref={ref} role="img" aria-label={props.label}>
        {W > 0 && (
          <svg viewBox={`0 0 ${W} ${H}`}>
            {[0, 0.5, 1].map((f) => (
              <g key={f}>
                <line x1={m.l} x2={W - m.r} y1={y(max * f)} y2={y(max * f)} stroke="var(--line)" />
                <text x={m.l - 6} y={y(max * f) + 4} textAnchor="end" fontSize="12" fill="var(--muted)">
                  {Math.round(max * f * 10) / 10}
                </text>
              </g>
            ))}
            {layers.map(({ s, base, top }) => {
              const up = top.map((v, i) => `${x(i)},${y(v)}`).join(" ");
              const dn = base
                .map((v, i) => `${x(i)},${y(v)}`)
                .reverse()
                .join(" ");
              return (
                <g key={s.name}>
                  <polygon points={`${up} ${dn}`} fill={s.color} fillOpacity=".28" />
                  <polyline points={up} fill="none" stroke={s.color} strokeWidth="1.6" />
                </g>
              );
            })}
            {xlabels.map(([i, t]) =>
              t ? (
                <text
                  key={i}
                  x={x(i)}
                  y={H - 5}
                  fontSize="12"
                  fill="var(--muted)"
                  textAnchor={i === 0 ? "start" : i === n - 1 ? "end" : "middle"}
                >
                  {t}
                </text>
              ) : null,
            )}
          </svg>
        )}
      </div>
      <div className="legend">
        {props.series.map((s) => (
          <div key={s.name}>
            <i style={{ background: s.color }} />
            <span>{s.name}</span>
            <b>
              {(s.value ?? s.data[s.data.length - 1] ?? 0).toFixed(props.digits ?? 0)}
              {s.unit ?? ""}
            </b>
          </div>
        ))}
      </div>
    </div>
  );
}
