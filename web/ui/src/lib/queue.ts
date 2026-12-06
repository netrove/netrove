import { useEffect, useState } from "react";
import { api, call } from "../api/client";
import { useSession } from "./session";

export type QueueSample = { at: number; running: number; queued: number; waiting: number };

// Samples survive navigation between pages, like RabbitMQ's charts.
const samples = new Map<string, QueueSample[]>();
const MAX = 120;

/**
 * Samples the run queue (running, queued, waiting to retry) on every refresh
 * and keeps the recent history in memory for the queue chart.
 */
export function useQueueSamples(backupGroup?: string): QueueSample[] {
  const { refresh } = useSession();
  const key = backupGroup ?? "";
  const [data, setData] = useState<QueueSample[]>(() => samples.get(key) ?? []);
  useEffect(() => {
    let stop = false;
    const tick = async () => {
      try {
        const [run, q] = await Promise.all([
          call(api.GET("/runs", { params: { query: { state: "running", backupGroup, limit: 1000 } } })),
          call(api.GET("/runs", { params: { query: { state: "queued", backupGroup, limit: 1000 } } })),
        ]);
        const now = Date.now();
        const waiting = q.items.filter((r) => r.notBefore && Date.parse(r.notBefore) > now).length;
        const s: QueueSample = { at: now, running: run.items.length, queued: q.items.length - waiting, waiting };
        const list = [...(samples.get(key) ?? []), s].slice(-MAX);
        samples.set(key, list);
        if (!stop) setData(list);
      } catch {
        // The page shows API errors elsewhere; a missed sample is fine.
      }
    };
    void tick();
    const id = refresh ? window.setInterval(tick, refresh) : undefined;
    return () => {
      stop = true;
      window.clearInterval(id);
    };
  }, [key, backupGroup, refresh]);
  return data;
}
