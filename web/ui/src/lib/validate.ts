// Field validation that mirrors the server's rules (internal/inventory,
// internal/auth), so forms flag problems as they are typed. The server
// still validates everything; these only save a round trip.

/** A rule returns an error message, or undefined when the value is fine. */
export type Rule<V = string> = (v: V) => string | undefined;

const NAME_RE = /^[a-z0-9]([a-z0-9._-]{0,61}[a-z0-9])?$/;
const USERNAME_RE = /^[a-z0-9][a-z0-9._@-]{0,63}$/;
const HOSTNAME_RE = /^[A-Za-z0-9]([A-Za-z0-9.-]{0,252}[A-Za-z0-9])?$/;
const IPV4_RE = /^(25[0-5]|2[0-4]\d|1\d\d|[1-9]?\d)(\.(25[0-5]|2[0-4]\d|1\d\d|[1-9]?\d)){3}$/;
const GROUP_RE = /^[A-Za-z0-9][A-Za-z0-9._-]{0,62}$/;
const LABEL_KEY_RE = /^[A-Za-z0-9]([A-Za-z0-9._/-]{0,61}[A-Za-z0-9])?$/;
const EMAIL_RE = /^[^\s@]+@[^\s@]+$/;
const GO_DURATION_RE = /^(\d+(\.\d+)?(h|m|s|ms))+$/;

export const MIN_PASSWORD = 12;

/** Runs rules in order and returns the first error. */
export function check<V>(v: V, ...rules: (Rule<V> | false | undefined)[]): string | undefined {
  for (const r of rules) {
    if (!r) continue;
    const e = r(v);
    if (e) return e;
  }
  return undefined;
}

export const required =
  (what = "This field"): Rule =>
  (v) =>
    v.trim() === "" ? `${what} is required.` : undefined;

/** Object names: lowercase, digits, '.', '_' and '-', 1 to 63 characters. */
export const name: Rule = (v) => {
  if (v === "") return "Enter a name.";
  if (v.length > 63) return "Use at most 63 characters.";
  if (/[A-Z]/.test(v)) return "Use lowercase letters only.";
  if (!NAME_RE.test(v)) return "Use lowercase letters, digits, '.', '_' or '-', starting and ending with a letter or digit.";
  return undefined;
};

export const username: Rule = (v) => {
  if (v === "") return "Enter a username.";
  if (/[A-Z]/.test(v)) return "Use lowercase letters only.";
  if (!USERNAME_RE.test(v)) return "Use up to 64 lowercase letters, digits, '.', '_', '@' or '-', starting with a letter or digit.";
  return undefined;
};

export const password: Rule = (v) => (v.length < MIN_PASSWORD ? `Use at least ${MIN_PASSWORD} characters (${v.length} so far).` : undefined);

export const matches =
  (other: string, what = "The passwords"): Rule =>
  (v) =>
    v !== other ? `${what} do not match.` : undefined;

export const maxLen =
  (n: number): Rule =>
  (v) =>
    v.length > n ? `Use at most ${n} characters (${v.length} now).` : undefined;

/** A hostname or an IP address, without a port. */
export const host: Rule = (v) => {
  const s = v.trim();
  if (s === "") return "Enter a hostname or IP address.";
  if (s.includes(":") && !s.includes("::") && s.split(":").length === 2) return "Leave the port out; set it in the Port field.";
  if (s.includes(":")) return isIPv6(s) ? undefined : "This is not a valid IPv6 address.";
  if (/^[\d.]+$/.test(s)) return IPV4_RE.test(s) ? undefined : "This is not a valid IPv4 address.";
  if (!HOSTNAME_RE.test(s)) return "Use a hostname (letters, digits, '.' and '-') or an IP address.";
  return undefined;
};

function isIPv6(s: string): boolean {
  const parts = s.split("::");
  if (parts.length > 2) return false;
  const groups = parts.flatMap((p) => (p ? p.split(":") : []));
  if (groups.some((g) => !/^[0-9a-fA-F]{1,4}$/.test(g))) return false;
  return parts.length === 2 ? groups.length < 8 : groups.length === 8;
}

/** An integer within [min, max]; empty is allowed unless required. */
export const int =
  (min: number, max: number, opts?: { required?: boolean; unit?: string }): Rule =>
  (v) => {
    const s = v.trim();
    if (s === "") return opts?.required ? "Enter a number." : undefined;
    if (!/^-?\d+$/.test(s)) return "Enter a whole number.";
    const n = Number(s);
    const u = opts?.unit ? ` ${opts.unit}` : "";
    if (n < min || n > max) return `Use ${min} to ${max}${u}.`;
    return undefined;
  };

export const port = int(1, 65535);

/** Device groups as Oxidized uses them. */
export const group: Rule = (v) => (v !== "" && !GROUP_RE.test(v) ? "Use up to 63 letters, digits, '.', '_' or '-', starting with a letter or digit." : undefined);

export const labelKey: Rule = (v) => {
  if (v === "") return "Enter a key.";
  if (!LABEL_KEY_RE.test(v)) return "Use letters, digits, '.', '_', '/' or '-', starting and ending with a letter or digit.";
  return undefined;
};

export const labelValue: Rule = (v) => (v.length > 255 ? "Use at most 255 characters." : undefined);

export const email: Rule = (v) => (v !== "" && !EMAIL_RE.test(v) ? "Enter an email address such as netrove@example.com." : undefined);

/** Seconds in a Go duration string such as "1h30m" or "90s"; NaN when invalid. */
export function durationSeconds(s: string): number {
  if (!GO_DURATION_RE.test(s)) return NaN;
  const mult: Record<string, number> = { h: 3600, m: 60, s: 1, ms: 0.001 };
  let total = 0;
  for (const m of s.matchAll(/(\d+(?:\.\d+)?)(ms|h|m|s)/g)) total += Number(m[1]) * mult[m[2]];
  return total;
}

/** "45s", "10 min", "1h 30m", "2 days" for a number of seconds. */
export function durationText(sec: number): string {
  if (!Number.isFinite(sec)) return "—";
  if (sec % 86400 === 0 && sec >= 86400) return `${sec / 86400} day${sec === 86400 ? "" : "s"}`;
  if (sec % 3600 === 0 && sec >= 3600) return `${sec / 3600} h`;
  if (sec >= 3600) return `${Math.floor(sec / 3600)}h ${Math.round((sec % 3600) / 60)}m`;
  if (sec % 60 === 0 && sec >= 60) return `${sec / 60} min`;
  return `${sec} s`;
}

/** A duration within [min, max] seconds. */
export const duration =
  (min: number, max: number): Rule =>
  (v) => {
    if (v === "") return "Enter a duration.";
    const s = durationSeconds(v);
    if (Number.isNaN(s)) return "Enter a whole number.";
    if (s < min || s > max) return `Use ${durationText(min)} to ${durationText(max)}.`;
    return undefined;
  };

/** A git remote: https://, ssh://, git:// or file:// URL, or user@host:path. */
export const gitRemote: Rule = (v) => {
  const s = v.trim();
  if (s === "") return undefined;
  if (/^(https?|ssh|git|file):\/\/\S+$/.test(s)) return undefined;
  if (/^[\w.-]+@[\w.-]+:\S+$/.test(s)) return undefined;
  return "Use a URL such as https://git.example.com/netops/configs.git or git@git.example.com:netops/configs.git.";
};

/** A git branch name. */
export const branch: Rule = (v) => {
  if (v === "") return undefined;
  if (/\s|\.\.|[~^:?*[\\]|^\/|\/$|\.lock$|^-|@\{/.test(v)) return "This is not a valid branch name.";
  return undefined;
};

/** A cron expression or descriptor; the server checks the details. */
export const cron: Rule = (v) => {
  const s = v.trim();
  if (s === "") return "Enter a cron expression.";
  if (s.startsWith("@")) return ["@yearly", "@annually", "@monthly", "@weekly", "@daily", "@midnight", "@hourly"].includes(s) ? undefined : "Use @hourly, @daily, @weekly, @monthly or @yearly.";
  if (s.split(/\s+/).length !== 5) return "Use five fields: minute hour day-of-month month day-of-week.";
  if (!/^[\d*,/\-A-Za-z\s]+$/.test(s)) return "Use digits, '*', ',', '-' and '/' only.";
  return undefined;
};

/** A PEM or OpenSSH private key. */
export const privateKey: Rule = (v) => {
  const s = v.trim();
  if (s === "") return undefined;
  if (!/^-----BEGIN [A-Z0-9 ]*PRIVATE KEY-----[\s\S]+-----END [A-Z0-9 ]*PRIVATE KEY-----$/.test(s))
    return "Paste the whole key, from -----BEGIN ... PRIVATE KEY----- to -----END ... PRIVATE KEY-----.";
  return undefined;
};

/** Labels as editable rows; returns per-row errors and the map. */
export type LabelRow = { key: string; value: string };

export function labelErrors(rows: LabelRow[]): { key?: string; value?: string }[] {
  const seen = new Set<string>();
  return rows.map((r) => {
    if (r.key === "" && r.value === "") return {};
    const e: { key?: string; value?: string } = { key: labelKey(r.key), value: labelValue(r.value) };
    if (!e.key && seen.has(r.key)) e.key = "This key is used twice.";
    seen.add(r.key);
    return e;
  });
}

export function labelsToMap(rows: LabelRow[]): Record<string, string> {
  return Object.fromEntries(rows.filter((r) => r.key !== "").map((r) => [r.key, r.value]));
}

export function mapToLabels(m?: Record<string, string>): LabelRow[] {
  return Object.entries(m ?? {}).map(([key, value]) => ({ key, value }));
}
