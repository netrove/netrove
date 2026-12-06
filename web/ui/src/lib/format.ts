// Small, dependency-free formatting helpers.

const MIN = 60_000;

function span(ms: number): string {
  const m = ms / MIN;
  if (m < 1) return `${Math.max(1, Math.round(ms / 1000))}s`;
  if (m < 60) return `${Math.round(m)}m`;
  if (m < 1440) return `${Math.floor(m / 60)}h ${Math.floor(m % 60)}m`;
  return `${Math.floor(m / 1440)}d ${Math.floor((m % 1440) / 60)}h`;
}

/** "3m ago" for a past time; "—" when unset. */
export function ago(t?: string | null, now = Date.now()): string {
  if (!t) return "—";
  const d = now - Date.parse(t);
  if (d < 5000) return "just now";
  return `${span(d)} ago`;
}

/** "in 12m" for a future time; "now" when it has passed; "—" when unset. */
export function until(t?: string | null, now = Date.now()): string {
  if (!t) return "—";
  const d = Date.parse(t) - now;
  if (d <= 0) return "now";
  return `in ${span(d)}`;
}

/** Milliseconds as "850 ms", "4.2 s" or "3m 10s". */
export function duration(ms?: number | null): string {
  if (ms == null) return "—";
  if (ms < 1000) return `${ms} ms`;
  if (ms < 60_000) return `${(ms / 1000).toFixed(1)} s`;
  const s = Math.round(ms / 1000);
  return `${Math.floor(s / 60)}m ${s % 60}s`;
}

export function bytes(n?: number | null): string {
  if (n == null) return "—";
  if (n < 1024) return `${n} B`;
  if (n < 1024 * 1024) return `${(n / 1024).toFixed(1)} KB`;
  return `${(n / 1024 / 1024).toFixed(1)} MB`;
}

/** Local date and time, for tooltips and detail pages. */
export function stamp(t?: string | null): string {
  if (!t) return "—";
  return new Date(t).toLocaleString();
}

/** Sort key for a timestamp: missing values sort first. */
export function ts(t?: string | null): number {
  return t ? Date.parse(t) : 0;
}

export function plural(n: number, word: string, many = `${word}s`): string {
  return `${n} ${n === 1 ? word : many}`;
}

/** "site=chi role=core" from a labels map. */
export function labelText(l?: Record<string, string>): string {
  return Object.entries(l ?? {})
    .map(([k, v]) => `${k}=${v}`)
    .join(" ");
}

/** Parses "site=chi, role=core" or "site=chi role=core" into a labels map. */
export function parseLabels(s: string): Record<string, string> {
  const out: Record<string, string> = {};
  for (const part of s.split(/[\s,]+/)) {
    if (!part) continue;
    const i = part.indexOf("=");
    if (i <= 0) throw new Error(`label "${part}" must look like key=value`);
    out[part.slice(0, i)] = part.slice(i + 1);
  }
  return out;
}

/** Run IDs start with a timestamp; their random tail tells runs apart. */
export function shortId(id: string): string {
  return id.length > 12 ? id.slice(-8) : id;
}

// isLocalURL reports whether a URL names the local host, which a collector
// on another host cannot use.
export function isLocalURL(u: string): boolean {
  let host: string;
  try {
    host = new URL(u).hostname.toLowerCase();
  } catch {
    return false;
  }
  host = host.replace(/^\[|\]$/g, "");
  return host === "localhost" || host.endsWith(".localhost") || /^127\./.test(host) || host === "::1" || host === "0.0.0.0" || host === "::";
}
