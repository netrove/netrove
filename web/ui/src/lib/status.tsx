import type { Device, Run } from "../api/client";
import { Pill, type Tone } from "../components/ui";

export type DeviceState = "ok" | "failing" | "breaker" | "overdue" | "new" | "notready" | "disabled";

export const deviceStates: { key: DeviceState; label: string; tone: Tone }[] = [
  { key: "ok", label: "Ready", tone: "ok" },
  { key: "failing", label: "Failing", tone: "bad" },
  { key: "breaker", label: "Breaker open", tone: "bad" },
  { key: "overdue", label: "Overdue", tone: "warn" },
  { key: "new", label: "Not backed up yet", tone: "info" },
  { key: "notready", label: "Not ready", tone: "warn" },
  { key: "disabled", label: "Disabled", tone: "mute" },
];

const OVERDUE_MS = 15 * 60_000;

/** One summary state per device, for pills and filters. */
export function deviceState(d: Device, now = Date.now()): DeviceState {
  const s = d.status;
  if (d.spec.enabled === false) return "disabled";
  if (!s?.ready) return "notready";
  if (s.breakerOpenUntil && Date.parse(s.breakerOpenUntil) > now) return "breaker";
  if (s.lastFailureAt && (!s.lastSuccessAt || s.lastFailureAt > s.lastSuccessAt)) return "failing";
  if (!s.lastSuccessAt) return "new";
  if (s.nextRunAt && now - Date.parse(s.nextRunAt) > OVERDUE_MS) return "overdue";
  return "ok";
}

export function DeviceStatePill({ d }: { d: Device }) {
  const st = deviceStates.find((x) => x.key === deviceState(d))!;
  return <Pill tone={st.tone}>{st.label}</Pill>;
}

const runTones: Record<Run["state"], Tone> = {
  queued: "mute",
  running: "info",
  succeeded: "ok",
  failed: "bad",
  skipped: "warn",
};

export function RunStatePill({ r }: { r: Pick<Run, "state" | "notBefore"> }) {
  let label: string = r.state;
  if (r.state === "queued" && r.notBefore && Date.parse(r.notBefore) > Date.now()) label = "waiting to retry";
  return (
    <Pill tone={label === "waiting to retry" ? "warn" : runTones[r.state]}>
      {label}
    </Pill>
  );
}

export function isLive(r?: Pick<Run, "state">) {
  return r?.state === "queued" || r?.state === "running";
}
