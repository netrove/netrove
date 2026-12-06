import { useState } from "react";
import { runRates } from "../lib/rates";
import { useRecentRuns, type RunFilter } from "../lib/queries";
import { useQueueSamples } from "../lib/queue";
import { StackChart } from "./Chart";
import { ErrorBox } from "./ui";

const WINDOWS: [number, string][] = [
  [10, "10m"],
  [60, "1h"],
  [360, "6h"],
];

/** Backup runs finished per minute, from the run history. */
export function RunRateChart({ filter }: { filter: RunFilter }) {
  const [minutes, setMinutes] = useState(60);
  const runs = useRecentRuns(filter, minutes);
  const buckets = minutes <= 60 ? minutes : minutes / 5;
  const per = minutes / buckets;
  const r = runRates(runs.data?.items ?? [], minutes);
  const squash = (a: number[]) =>
    per === 1 ? a : Array.from({ length: buckets }, (_, i) => a.slice(i * per, i * per + per).reduce((x, y) => x + y, 0) / per);
  const total = (a: number[]) => a.reduce((x, y) => x + y, 0);
  return (
    <>
      <ErrorBox error={runs.error} />
      <StackChart
        label="Backup runs per minute"
        span={WINDOWS.find(([m]) => m === minutes)![1]}
        digits={0}
        series={[
          { name: "Succeeded", color: "var(--green)", data: squash(r.succeeded), value: total(r.succeeded) },
          { name: "Failed", color: "var(--red)", data: squash(r.failed), value: total(r.failed) },
          { name: "Skipped", color: "var(--amber)", data: squash(r.skipped), value: total(r.skipped) },
        ]}
      />
      <div className="toolbar" style={{ marginTop: 8, marginBottom: 0 }}>
        <span className="mute">Runs per minute; totals for the last</span>
        {WINDOWS.map(([m, l]) => (
          <button key={m} className={m === minutes ? "pri" : undefined} onClick={() => setMinutes(m)}>
            {l}
          </button>
        ))}
        {runs.data?.truncated && <span className="warn">Showing the newest 5,000 runs only.</span>}
      </div>
    </>
  );
}

/** Running, queued and waiting runs, sampled on each refresh. */
export function QueueChart({ backupGroup }: { backupGroup?: string }) {
  const s = useQueueSamples(backupGroup);
  const pad = <T,>(a: T[], fill: T) => (a.length >= 2 ? a : [fill, ...a, ...(a.length ? [] : [fill])]);
  const first = s[0]?.at;
  const spanMin = first ? Math.max(1, Math.round((Date.now() - first) / 60_000)) : 0;
  return (
    <StackChart
      label="Run queue depth"
      span={spanMin ? `${spanMin}m` : "now"}
      series={[
        { name: "Running", color: "var(--blue)", data: pad(s.map((x) => x.running), 0) },
        { name: "Queued", color: "var(--muted)", data: pad(s.map((x) => x.queued), 0) },
        { name: "Waiting to retry", color: "var(--amber)", data: pad(s.map((x) => x.waiting), 0) },
      ]}
    />
  );
}
