import {
  createContext,
  useCallback,
  useContext,
  useId,
  useMemo,
  useRef,
  useState,
  type FormEvent,
  type ReactNode,
} from "react";
import { ApiError, errorText } from "../api/client";
import { Icon, type IconName } from "./icons";
import { durationSeconds, labelErrors, type LabelRow } from "../lib/validate";

/* ------------------------------------------------------------------ */
/* Form state and validation                                           */
/* ------------------------------------------------------------------ */

type Errors<V> = Partial<Record<keyof V & string, string | undefined>>;

/**
 * Form values with validation. Errors show once a field has been left or
 * after the first submit; server field errors are mapped back onto fields.
 */
export function useForm<V extends Record<string, unknown>>(initial: () => V, rules: (v: V) => Errors<V>) {
  const [values, setValues] = useState<V>(initial);
  const [touched, setTouched] = useState<Set<string>>(new Set());
  const [submitted, setSubmitted] = useState(false);
  const [server, setServer] = useState<{ fields: Errors<V>; other: string[] }>({ fields: {}, other: [] });
  const errors = useMemo(() => rules(values), [values, rules]);
  const formRef = useRef<HTMLFormElement>(null);

  const set = useCallback(
    <K extends keyof V & string>(k: K, v: V[K]) => {
      setValues((x) => ({ ...x, [k]: v }));
      setServer((s) => (s.fields[k] ? { ...s, fields: { ...s.fields, [k]: undefined } } : s));
    },
    [],
  );
  const patch = useCallback((p: Partial<V>) => setValues((x) => ({ ...x, ...p })), []);
  const blur = useCallback((k: keyof V & string) => setTouched((t) => (t.has(k) ? t : new Set(t).add(k))), []);
  const err = (k: keyof V & string): string | undefined =>
    server.fields[k] ?? (touched.has(k) || submitted ? errors[k] : undefined);
  const valid = Object.values(errors).every((e) => !e);

  const reset = useCallback((v: V) => {
    setValues(v);
    setTouched(new Set());
    setSubmitted(false);
    setServer({ fields: {}, other: [] });
  }, []);

  /** Maps an API error's field paths (e.g. spec.retry.attempts) to form fields. */
  const serverError = useCallback((e: unknown, map: Record<string, keyof V & string>) => {
    const fields: Errors<V> = {};
    const other: string[] = [];
    if (e instanceof ApiError && e.errors?.length) {
      const keys = Object.keys(map).sort((a, b) => b.length - a.length);
      for (const fe of e.errors) {
        const path = fe.field ?? "";
        const hit = keys.find((k) => path === k || path.startsWith(k + ".") || path.startsWith(k + "["));
        if (hit) fields[map[hit]] = fields[map[hit]] ?? fe.message;
        else other.push(path ? `${path}: ${fe.message}` : (fe.message ?? ""));
      }
      if (other.length === 0 && Object.keys(fields).length === 0) other.push(errorText(e));
    } else {
      other.push(errorText(e));
    }
    setServer({ fields, other });
    window.setTimeout(() => formRef.current?.querySelector<HTMLElement>("[aria-invalid=true]")?.focus(), 0);
  }, []);

  /** Wraps a submit handler: validates first and focuses the first problem. */
  const onSubmit = (fn: (v: V) => void) => (e: FormEvent) => {
    e.preventDefault();
    setSubmitted(true);
    setServer({ fields: {}, other: [] });
    if (!valid) {
      window.setTimeout(() => formRef.current?.querySelector<HTMLElement>("[aria-invalid=true]")?.focus(), 0);
      return;
    }
    fn(values);
  };

  /** Props for a simple text-like control bound to field k. */
  const bind = <K extends keyof V & string>(k: K) => ({
    value: values[k] as unknown as string,
    onChange: (v: string) => set(k, v as V[K]),
    onBlur: () => blur(k),
    invalid: !!err(k),
  });

  const problems = Object.values(errors).filter(Boolean).length;
  return { values, set, patch, blur, err, bind, valid, problems, submitted, reset, serverError, serverOther: server.other, onSubmit, formRef };
}

export type Form<V extends Record<string, unknown>> = ReturnType<typeof useForm<V>>;

/* ------------------------------------------------------------------ */
/* Field shell                                                         */
/* ------------------------------------------------------------------ */

type FieldCtx = { id: string; describedBy?: string; invalid: boolean };
const FieldContext = createContext<FieldCtx | null>(null);

function useField(invalid?: boolean): FieldCtx {
  const c = useContext(FieldContext);
  const fallback = useId();
  return c ? { ...c, invalid: invalid ?? c.invalid } : { id: fallback, invalid: !!invalid };
}

/** An explanation behind an (i) icon, shown on hover and keyboard focus. */
export function Info({ text }: { text: ReactNode }) {
  return (
    <span className="info-tip" tabIndex={0} role="note" aria-label={typeof text === "string" ? text : undefined}>
      <Icon name="info" size={15} />
      <span className="tip" role="tooltip">
        {text}
      </span>
    </span>
  );
}

/**
 * A labelled form field: label with required marker and explanation, the
 * control, then either its error or a short hint underneath.
 */
export function Field(props: {
  label: ReactNode;
  required?: boolean;
  info?: ReactNode;
  hint?: ReactNode;
  error?: string;
  /** Columns of the 12-column form grid; defaults to 3. */
  span?: number;
  children: ReactNode;
}) {
  const id = useId();
  const msgId = `${id}-msg`;
  const msg = props.error ?? props.hint;
  return (
    <FieldContext.Provider value={{ id, describedBy: msg ? msgId : undefined, invalid: !!props.error }}>
      <div className={`field${props.error ? " has-error" : ""}`} style={{ gridColumn: `span ${props.span ?? 3}` }}>
        <div className="field-label">
          <label htmlFor={id}>{props.label}</label>
          {props.required && (
            <span className="req" aria-hidden="true">
              *
            </span>
          )}
          {props.info && <Info text={props.info} />}
        </div>
        {props.children}
        {msg && (
          <div id={msgId} className={props.error ? "field-error" : "field-hint"} role={props.error ? "alert" : undefined}>
            {props.error && <Icon name="alert" size={13} />}
            {msg}
          </div>
        )}
      </div>
    </FieldContext.Provider>
  );
}

/** A heading that splits a long form into parts. */
export function FormGroup({ title, description }: { title: string; description?: ReactNode }) {
  return (
    <div className="form-group" style={{ gridColumn: "1 / -1" }}>
      <h4>{title}</h4>
      {description && <p>{description}</p>}
    </div>
  );
}

/* ------------------------------------------------------------------ */
/* Controls                                                            */
/* ------------------------------------------------------------------ */

type Common = { onBlur?: () => void; invalid?: boolean; disabled?: boolean; icon?: IconName };

function Box(props: { icon?: IconName; invalid?: boolean; disabled?: boolean; children: ReactNode; className?: string }) {
  return (
    <div className={`control${props.invalid ? " invalid" : ""}${props.disabled ? " disabled" : ""}${props.className ? " " + props.className : ""}`}>
      {props.icon && <Icon name={props.icon} className="lead" />}
      {props.children}
    </div>
  );
}

export function TextInput(
  props: Common & {
    value: string;
    onChange: (v: string) => void;
    placeholder?: string;
    type?: "text" | "email" | "url";
    mono?: boolean;
    autoComplete?: string;
    autoFocus?: boolean;
    suffix?: ReactNode;
    maxLength?: number;
    list?: string;
  },
) {
  const f = useField(props.invalid);
  return (
    <Box icon={props.icon} invalid={f.invalid} disabled={props.disabled}>
      <input
        id={f.id}
        type={props.type ?? "text"}
        value={props.value}
        onChange={(e) => props.onChange(e.target.value)}
        onBlur={props.onBlur}
        placeholder={props.placeholder}
        aria-invalid={f.invalid}
        aria-describedby={f.describedBy}
        disabled={props.disabled}
        autoComplete={props.autoComplete ?? "off"}
        autoFocus={props.autoFocus}
        spellCheck={false}
        maxLength={props.maxLength}
        list={props.list}
        className={props.mono ? "mono" : undefined}
      />
      {props.suffix && <span className="suffix">{props.suffix}</span>}
    </Box>
  );
}

export function PasswordInput(
  props: Common & { value: string; onChange: (v: string) => void; placeholder?: string; autoComplete?: string; autoFocus?: boolean },
) {
  const f = useField(props.invalid);
  const [show, setShow] = useState(false);
  return (
    <Box icon={props.icon ?? "lock"} invalid={f.invalid} disabled={props.disabled}>
      <input
        id={f.id}
        type={show ? "text" : "password"}
        value={props.value}
        onChange={(e) => props.onChange(e.target.value)}
        onBlur={props.onBlur}
        placeholder={props.placeholder}
        aria-invalid={f.invalid}
        aria-describedby={f.describedBy}
        autoComplete={props.autoComplete ?? "new-password"}
        autoFocus={props.autoFocus}
        disabled={props.disabled}
      />
      <button type="button" className="inline-btn" onClick={() => setShow(!show)} aria-label={show ? "Hide password" : "Show password"} title={show ? "Hide" : "Show"}>
        <Icon name={show ? "eyeOff" : "eye"} />
      </button>
    </Box>
  );
}

export function TextArea(
  props: Common & { value: string; onChange: (v: string) => void; placeholder?: string; rows?: number; mono?: boolean; maxLength?: number },
) {
  const f = useField(props.invalid);
  return (
    <Box icon={props.icon} invalid={f.invalid} disabled={props.disabled} className="area">
      <textarea
        id={f.id}
        value={props.value}
        onChange={(e) => props.onChange(e.target.value)}
        onBlur={props.onBlur}
        placeholder={props.placeholder}
        rows={props.rows ?? 2}
        aria-invalid={f.invalid}
        aria-describedby={f.describedBy}
        spellCheck={false}
        maxLength={props.maxLength}
        className={props.mono ? "mono" : undefined}
      />
    </Box>
  );
}

/** A whole number with up/down steppers. Holds a string so it can be empty. */
export function NumberInput(
  props: Common & { value: string; onChange: (v: string) => void; min?: number; max?: number; step?: number; placeholder?: string; suffix?: string },
) {
  const f = useField(props.invalid);
  const step = props.step ?? 1;
  const bump = (d: number) => {
    const cur = props.value.trim() === "" ? Number(props.placeholder ?? props.min ?? 0) : Number(props.value);
    let n = (Number.isFinite(cur) ? cur : 0) + d * step;
    if (props.min != null) n = Math.max(props.min, n);
    if (props.max != null) n = Math.min(props.max, n);
    props.onChange(String(n));
  };
  return (
    <Box icon={props.icon} invalid={f.invalid} disabled={props.disabled}>
      <input
        id={f.id}
        inputMode="numeric"
        value={props.value}
        onChange={(e) => props.onChange(e.target.value.replace(/[^\d-]/g, ""))}
        onBlur={props.onBlur}
        onKeyDown={(e) => {
          if (e.key === "ArrowUp") (e.preventDefault(), bump(1));
          if (e.key === "ArrowDown") (e.preventDefault(), bump(-1));
        }}
        placeholder={props.placeholder}
        aria-invalid={f.invalid}
        aria-describedby={f.describedBy}
        disabled={props.disabled}
        role="spinbutton"
        aria-valuemin={props.min}
        aria-valuemax={props.max}
        aria-valuenow={props.value === "" ? undefined : Number(props.value)}
      />
      {props.suffix && <span className="suffix">{props.suffix}</span>}
      <Stepper onUp={() => bump(1)} onDown={() => bump(-1)} disabled={props.disabled} />
    </Box>
  );
}

function Stepper(props: { onUp: () => void; onDown: () => void; disabled?: boolean }) {
  return (
    <span className="stepper">
      <button type="button" tabIndex={-1} onClick={props.onUp} disabled={props.disabled} aria-label="Increase">
        <Icon name="chevronUp" size={12} />
      </button>
      <button type="button" tabIndex={-1} onClick={props.onDown} disabled={props.disabled} aria-label="Decrease">
        <Icon name="chevronDown" size={12} />
      </button>
    </span>
  );
}

export type Unit = "s" | "m" | "h" | "d";
const UNIT_SEC: Record<Unit, number> = { s: 1, m: 60, h: 3600, d: 86400 };
const UNIT_LABEL: Record<Unit, string> = { s: "seconds", m: "minutes", h: "hours", d: "days" };

/** Splits a Go duration into the largest unit that divides it evenly. */
export function splitDuration(v: string, units: Unit[]): { n: string; unit: Unit } {
  const sec = durationSeconds(v);
  const sorted = [...units].sort((a, b) => UNIT_SEC[b] - UNIT_SEC[a]);
  if (!Number.isFinite(sec) || sec <= 0) {
    const m = /^(\d*)([smh]?)$/.exec(v);
    return { n: m?.[1] ?? "", unit: (m?.[2] as Unit) || sorted[sorted.length - 1] };
  }
  const u = sorted.find((x) => sec % UNIT_SEC[x] === 0) ?? sorted[sorted.length - 1];
  return { n: String(Math.round(sec / UNIT_SEC[u])), unit: u };
}

/** Joins a number and unit into a Go duration ("d" becomes hours, which Go understands). */
export function joinDuration(n: string, unit: Unit): string {
  if (n === "") return "";
  return unit === "d" ? `${Number(n) * 24}h` : `${Number(n)}${unit}`;
}

/** A duration picked as a number and a unit; the value is a Go duration such as 30s or 4h. */
export function DurationInput(props: Common & { value: string; onChange: (v: string) => void; units?: Unit[] }) {
  const f = useField(props.invalid);
  const units = props.units ?? ["s", "m", "h"];
  const [st, setSt] = useState(() => splitDuration(props.value, units));
  // Follow changes made outside, such as a form reset, but keep the unit the user picked.
  if (joinDuration(st.n, st.unit) !== props.value) setSt(splitDuration(props.value, units));
  const emit = (n: string, unit: Unit) => {
    setSt({ n, unit });
    props.onChange(joinDuration(n, unit));
  };
  const step = (d: number) => emit(String(Math.max(1, (Number(st.n) || 0) + d)), st.unit);
  return (
    <Box icon={props.icon ?? "clock"} invalid={f.invalid} disabled={props.disabled}>
      <input
        id={f.id}
        inputMode="numeric"
        value={st.n}
        onChange={(e) => emit(e.target.value.replace(/\D/g, ""), st.unit)}
        onBlur={props.onBlur}
        onKeyDown={(e) => {
          if (e.key === "ArrowUp") (e.preventDefault(), step(1));
          if (e.key === "ArrowDown") (e.preventDefault(), step(-1));
        }}
        aria-invalid={f.invalid}
        aria-describedby={f.describedBy}
        disabled={props.disabled}
        className="num-short"
      />
      <select className="unit" value={st.unit} aria-label="Unit" disabled={props.disabled} onChange={(e) => emit(st.n, e.target.value as Unit)} onBlur={props.onBlur}>
        {units.map((u) => (
          <option key={u} value={u}>
            {UNIT_LABEL[u]}
          </option>
        ))}
      </select>
      <Stepper onUp={() => step(1)} onDown={() => step(-1)} disabled={props.disabled} />
    </Box>
  );
}

export type Option = { value: string; label: string; disabled?: boolean };
export type OptionGroup = { label: string; options: Option[] };

/** A styled native select. */
export function SelectInput(
  props: Common & { value: string; onChange: (v: string) => void; options?: Option[]; groups?: OptionGroup[]; placeholder?: string },
) {
  const f = useField(props.invalid);
  const known = [...(props.options ?? []), ...(props.groups ?? []).flatMap((g) => g.options)].some((o) => o.value === props.value);
  return (
    <Box icon={props.icon} invalid={f.invalid} disabled={props.disabled} className="select">
      <select
        id={f.id}
        value={props.value}
        onChange={(e) => props.onChange(e.target.value)}
        onBlur={props.onBlur}
        aria-invalid={f.invalid}
        aria-describedby={f.describedBy}
        disabled={props.disabled}
        className={props.value === "" ? "placeholder" : undefined}
      >
        {props.placeholder != null && (
          <option value="" disabled={false}>
            {props.placeholder}
          </option>
        )}
        {!known && props.value !== "" && <option value={props.value}>{props.value}</option>}
        {props.options?.map((o) => (
          <option key={o.value} value={o.value} disabled={o.disabled}>
            {o.label}
          </option>
        ))}
        {props.groups?.map((g) => (
          <optgroup key={g.label} label={g.label}>
            {g.options.map((o) => (
              <option key={o.value} value={o.value} disabled={o.disabled}>
                {o.label}
              </option>
            ))}
          </optgroup>
        ))}
      </select>
      <Icon name="chevronDown" className="chev" />
    </Box>
  );
}

const NEW = "\u0000new";

/**
 * Pick an existing value, or choose "New…" to type one. Used where the
 * set of values is open (node pools, device groups) but usually reused.
 */
export function CreatableSelect(
  props: Common & { value: string; onChange: (v: string) => void; options: string[]; placeholder?: string; newLabel?: string; newPlaceholder?: string },
) {
  const f = useField(props.invalid);
  const [typing, setTyping] = useState(() => props.value !== "" && !props.options.includes(props.value));
  if (typing)
    return (
      <Box icon={props.icon} invalid={f.invalid} disabled={props.disabled}>
        <input
          id={f.id}
          value={props.value}
          onChange={(e) => props.onChange(e.target.value)}
          onBlur={props.onBlur}
          placeholder={props.newPlaceholder}
          aria-invalid={f.invalid}
          aria-describedby={f.describedBy}
          spellCheck={false}
          autoComplete="off"
          autoFocus
        />
        {props.options.length > 0 && (
          <button
            type="button"
            className="inline-btn text"
            onClick={() => {
              setTyping(false);
              props.onChange(props.options.includes(props.value) ? props.value : "");
            }}
          >
            Pick existing
          </button>
        )}
      </Box>
    );
  return (
    <Box icon={props.icon} invalid={f.invalid} disabled={props.disabled} className="select">
      <select
        id={f.id}
        value={props.value}
        onChange={(e) => {
          if (e.target.value === NEW) {
            setTyping(true);
            props.onChange("");
          } else props.onChange(e.target.value);
        }}
        onBlur={props.onBlur}
        aria-invalid={f.invalid}
        aria-describedby={f.describedBy}
        disabled={props.disabled}
        className={props.value === "" ? "placeholder" : undefined}
      >
        {props.placeholder != null && <option value="">{props.placeholder}</option>}
        {props.options.map((o) => (
          <option key={o} value={o}>
            {o}
          </option>
        ))}
        <option value={NEW}>{props.newLabel ?? "＋ New…"}</option>
      </select>
      <Icon name="chevronDown" className="chev" />
    </Box>
  );
}

const pad2 = (n: number) => String(n).padStart(2, "0");
const HOURS = Array.from({ length: 24 }, (_, i) => pad2(i));
const MINUTES = Array.from({ length: 60 }, (_, i) => pad2(i));

/** A 24-hour time of day picked from hour and minute lists. */
export function TimeOfDay(props: Common & { value: string; onChange: (v: string) => void }) {
  const f = useField(props.invalid);
  const [h = "02", m = "00"] = props.value.split(":");
  return (
    <Box icon={props.icon ?? "clock"} invalid={f.invalid} disabled={props.disabled} className="time">
      <select id={f.id} value={h} onChange={(e) => props.onChange(`${e.target.value}:${m}`)} onBlur={props.onBlur} aria-label="Hour" aria-describedby={f.describedBy}>
        {HOURS.map((x) => (
          <option key={x}>{x}</option>
        ))}
      </select>
      <span className="colon">:</span>
      <select value={m} onChange={(e) => props.onChange(`${h}:${e.target.value}`)} onBlur={props.onBlur} aria-label="Minute">
        {MINUTES.map((x) => (
          <option key={x}>{x}</option>
        ))}
      </select>
      <span className="suffix">24-hour</span>
    </Box>
  );
}

let zoneGroups: OptionGroup[] | null = null;
/** IANA time zones grouped by region, UTC first. */
export function timezoneGroups(): OptionGroup[] {
  if (zoneGroups) return zoneGroups;
  const zones = typeof Intl.supportedValuesOf === "function" ? Intl.supportedValuesOf("timeZone") : ["UTC"];
  const by = new Map<string, Option[]>();
  for (const z of zones) {
    const region = z.includes("/") ? z.split("/")[0] : "Other";
    if (!by.has(region)) by.set(region, []);
    by.get(region)!.push({ value: z, label: z.replace(/_/g, " ") });
  }
  zoneGroups = [{ label: "Universal", options: [{ value: "UTC", label: "UTC" }] }, ...[...by.entries()].sort(([a], [b]) => a.localeCompare(b)).map(([label, options]) => ({ label, options: options.filter((o) => o.value !== "UTC") }))];
  return zoneGroups;
}

export function TimezoneSelect(props: Common & { value: string; onChange: (v: string) => void }) {
  return <SelectInput {...props} icon={props.icon ?? "globe"} groups={timezoneGroups()} />;
}

/** An on/off switch with a label and an optional line of explanation. */
export function Toggle(props: { checked: boolean; onChange: (v: boolean) => void; label: ReactNode; description?: ReactNode; disabled?: boolean }) {
  const id = useId();
  return (
    <label className="toggle" htmlFor={id}>
      <input id={id} type="checkbox" role="switch" checked={props.checked} onChange={(e) => props.onChange(e.target.checked)} disabled={props.disabled} />
      <span className="track" aria-hidden="true">
        <span className="thumb" />
      </span>
      <span className="toggle-text">
        <b>{props.label}</b>
        {props.description && <small>{props.description}</small>}
      </span>
    </label>
  );
}

/** Mutually exclusive choices shown as cards, each with an explanation. */
export function RadioCards<T extends string>(props: {
  value: T;
  onChange: (v: T) => void;
  options: { value: T; label: string; description?: ReactNode; icon?: IconName; tone?: "warn" }[];
  name?: string;
  columns?: number;
}) {
  const auto = useId();
  const f = useContext(FieldContext);
  return (
    <div className="radio-cards" role="radiogroup" style={{ gridTemplateColumns: `repeat(${props.columns ?? props.options.length}, minmax(0, 1fr))` }}>
      {props.options.map((o, i) => (
        <label key={o.value} className={`radio-card${props.value === o.value ? " on" : ""}${o.tone ? " " + o.tone : ""}`}>
          <input
            type="radio"
            id={i === 0 ? f?.id : undefined}
            name={props.name ?? auto}
            checked={props.value === o.value}
            onChange={() => props.onChange(o.value)}
          />
          {o.icon && <Icon name={o.icon} size={18} />}
          <span>
            <b>{o.label}</b>
            {o.description && <small>{o.description}</small>}
          </span>
        </label>
      ))}
    </div>
  );
}

/** Toggleable chips for picking several names. */
export function ChipPicker(props: { options: string[]; value: string[]; onChange: (v: string[]) => void; empty?: ReactNode; invalid?: boolean }) {
  const f = useField(props.invalid);
  if (props.options.length === 0) return <div className="chips-empty">{props.empty ?? "Nothing to choose from yet."}</div>;
  return (
    <div className={`chips${f.invalid ? " invalid" : ""}`} id={f.id} role="group" aria-describedby={f.describedBy}>
      {props.options.map((o) => {
        const on = props.value.includes(o);
        return (
          <button
            key={o}
            type="button"
            className={`chip${on ? " on" : ""}`}
            aria-pressed={on}
            onClick={() => props.onChange(on ? props.value.filter((x) => x !== o) : [...props.value, o])}
          >
            {on ? <Icon name="check" size={13} /> : <Icon name="plus" size={13} />}
            {o}
          </button>
        );
      })}
    </div>
  );
}

/** Labels as key = value rows, each validated. */
export function LabelsEditor(props: { rows: LabelRow[]; onChange: (rows: LabelRow[]) => void; showErrors: boolean; keys?: string[] }) {
  const errs = labelErrors(props.rows);
  const upd = (i: number, r: Partial<LabelRow>) => props.onChange(props.rows.map((x, j) => (j === i ? { ...x, ...r } : x)));
  const listId = useId();
  return (
    <div className="labels-editor">
      {props.rows.length === 0 && <div className="chips-empty">No labels. Labels such as site=chicago let scopes and searches select devices.</div>}
      {props.rows.map((r, i) => (
        <div className="label-row" key={i}>
          <div>
            <Box icon="tag" invalid={props.showErrors && !!errs[i]?.key}>
              <input value={r.key} onChange={(e) => upd(i, { key: e.target.value })} placeholder="key, e.g. site" aria-label={`Label ${i + 1} key`} aria-invalid={props.showErrors && !!errs[i]?.key} list={listId} spellCheck={false} />
            </Box>
            {props.showErrors && errs[i]?.key && <div className="field-error">{errs[i].key}</div>}
          </div>
          <span className="eq">=</span>
          <div>
            <Box invalid={props.showErrors && !!errs[i]?.value}>
              <input value={r.value} onChange={(e) => upd(i, { value: e.target.value })} placeholder="value, e.g. chicago" aria-label={`Label ${i + 1} value`} aria-invalid={props.showErrors && !!errs[i]?.value} spellCheck={false} />
            </Box>
            {props.showErrors && errs[i]?.value && <div className="field-error">{errs[i].value}</div>}
          </div>
          <button type="button" className="btn icon ghost" onClick={() => props.onChange(props.rows.filter((_, j) => j !== i))} aria-label={`Remove label ${i + 1}`} title="Remove">
            <Icon name="trash" />
          </button>
        </div>
      ))}
      <datalist id={listId}>{props.keys?.map((k) => <option key={k} value={k} />)}</datalist>
      <button type="button" className="btn ghost sm" onClick={() => props.onChange([...props.rows, { key: "", value: "" }])}>
        <Icon name="plus" /> Add label
      </button>
    </div>
  );
}

/** Problems the form could not attach to a field. */
export function FormErrors({ items }: { items: string[] }) {
  if (!items.length) return null;
  return (
    <div className="alert bad" role="alert" style={{ gridColumn: "1 / -1" }}>
      <Icon name="alert" />
      <div>
        <b>The server did not accept this:</b>
        <ul>
          {items.map((x, i) => (
            <li key={i}>{x}</li>
          ))}
        </ul>
      </div>
    </div>
  );
}

/** "" for an unset number input, else the number. */
export function num(v: string): number | undefined {
  return v.trim() === "" ? undefined : Number(v);
}

/** Drops undefined and empty-string values, so defaults apply server-side. */
export function compact<T extends object>(o: T): T {
  return Object.fromEntries(Object.entries(o).filter(([, v]) => v !== undefined && v !== "")) as T;
}
