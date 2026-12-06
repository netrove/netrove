import type { Run } from "../api/client";

export type RateSeries = { succeeded: number[]; failed: number[]; skipped: number[] };

/**
 * Counts finished runs per minute over the last `minutes` minutes, oldest
 * bucket first; the last bucket is the current, partial minute.
 */
export function runRates(runs: Run[], minutes: number, now = Date.now()): RateSeries {
  const out: RateSeries = {
    succeeded: new Array(minutes).fill(0),
    failed: new Array(minutes).fill(0),
    skipped: new Array(minutes).fill(0),
  };
  const end = Math.floor(now / 60_000) + 1; // exclusive, in minutes
  for (const r of runs) {
    if (!r.finishedAt) continue;
    const m = Math.floor(Date.parse(r.finishedAt) / 60_000);
    const i = minutes - (end - m);
    if (i < 0 || i >= minutes) continue;
    if (r.state === "succeeded") out.succeeded[i]++;
    else if (r.state === "failed") out.failed[i]++;
    else if (r.state === "skipped") out.skipped[i]++;
  }
  return out;
}

export type FailureSummary = { failureClass: string; runs: number; devices: string[]; latest: string };

/** Groups failed runs by failure class, most runs first. */
export function failureSummary(runs: Run[]): FailureSummary[] {
  const by = new Map<string, { runs: number; devices: Set<string>; latest: string }>();
  for (const r of runs) {
    if (r.state !== "failed") continue;
    const k = r.failureClass ?? "INTERNAL";
    const e = by.get(k) ?? { runs: 0, devices: new Set<string>(), latest: "" };
    e.runs++;
    e.devices.add(r.device);
    const t = r.finishedAt ?? r.queuedAt;
    if (t > e.latest) e.latest = t;
    by.set(k, e);
  }
  return [...by.entries()]
    .map(([failureClass, e]) => ({ failureClass, runs: e.runs, devices: [...e.devices].sort(), latest: e.latest }))
    .sort((a, b) => b.runs - a.runs || a.failureClass.localeCompare(b.failureClass));
}

/** Splits a unified diff into lines tagged for display. */
export function diffLines(unified: string): { t: "a" | "d" | "h" | ""; s: string }[] {
  if (!unified) return [];
  return unified
    .replace(/\n$/, "")
    .split("\n")
    .map((s) => {
      if (s.startsWith("+++") || s.startsWith("---") || s.startsWith("@@")) return { t: "h" as const, s };
      if (s.startsWith("+")) return { t: "a" as const, s };
      if (s.startsWith("-")) return { t: "d" as const, s };
      return { t: "" as const, s };
    });
}
