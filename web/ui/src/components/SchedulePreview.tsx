import { useEffect, useState } from "react";
import { api, ApiError, call, errorText, type S } from "../api/client";
import { Icon } from "./icons";

/** Formats a UTC time in an IANA time zone; falls back to the browser's zone. */
export function inZone(t: string, tz?: string): string {
  const opts: Intl.DateTimeFormatOptions = { weekday: "short", month: "short", day: "numeric", hour: "2-digit", minute: "2-digit", hour12: false };
  try {
    return new Date(t).toLocaleString(undefined, { ...opts, timeZone: tz || "UTC" });
  } catch {
    return new Date(t).toLocaleString(undefined, opts);
  }
}

function spreadText(sec: number): string {
  if (sec < 120) return `${sec} s`;
  if (sec < 7200) return `${Math.round(sec / 60)} min`;
  return `${Math.round(sec / 3600)} h`;
}

/**
 * Validates a schedule with the server as it is typed and lists its next
 * scheduled times in the schedule's own time zone.
 */
export function SchedulePreview({ schedule, count = 5 }: { schedule: S["Schedule"]; count?: number }) {
  const key = JSON.stringify(schedule);
  const [res, setRes] = useState<{ ok: S["SchedulePreview"] } | { err: unknown } | null>(null);
  useEffect(() => {
    let stop = false;
    const t = window.setTimeout(() => {
      call(api.POST("/schedule-preview", { params: { query: { count } }, body: JSON.parse(key) as S["Schedule"] }))
        .then((ok) => !stop && setRes({ ok }))
        .catch((err) => !stop && setRes({ err }));
    }, 350);
    return () => {
      stop = true;
      window.clearTimeout(t);
    };
  }, [key, count]);

  if (!res)
    return (
      <div className="preview" role="status">
        <span className="spin" /> Checking the schedule…
      </div>
    );
  if ("err" in res) {
    const e = res.err;
    const msgs = e instanceof ApiError && e.errors?.length ? e.errors.map((x) => x.message) : [errorText(e)];
    return (
      <div className="preview bad" role="alert">
        <Icon name="alert" />
        <span>This schedule is not valid: {msgs.join(" · ")}</span>
      </div>
    );
  }
  const p = res.ok;
  const tz = p.schedule.timezone ?? "UTC";
  if (p.nextRuns.length === 0)
    return (
      <div className="preview" aria-label="Schedule">
        <Icon name="calendar" />
        <span>
          Each device is backed up every <b>{p.schedule.every ?? schedule.every}</b>, at its own fixed offset spread across the interval, so the devices do not all start at once.
        </span>
      </div>
    );
  return (
    <div className="preview" aria-label="Next scheduled times">
      <Icon name="calendar" />
      <span>
        Next runs ({tz}):{" "}
        {p.nextRuns.map((t, i) => (
          <span key={t} title={new Date(t).toLocaleString()}>
            {i > 0 && <span className="sep">·</span>}
            <b>{inZone(t, tz)}</b>
          </span>
        ))}
        {p.spreadSeconds > 0 && <> — devices start within {spreadText(p.spreadSeconds)} after each</>}
      </span>
    </div>
  );
}
