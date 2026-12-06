import type { ReactNode } from "react";

/** A select of object names, with an optional empty choice. */
export function NameSelect(props: {
  label: string;
  value: string;
  onChange: (v: string) => void;
  names: string[];
  empty?: string;
  required?: boolean;
}) {
  const names = props.names.includes(props.value) || !props.value ? props.names : [props.value, ...props.names];
  return (
    <label>
      {props.label}
      <select value={props.value} onChange={(e) => props.onChange(e.target.value)} required={props.required}>
        {props.empty != null && <option value="">{props.empty}</option>}
        {names.map((n) => (
          <option key={n} value={n}>
            {n}
          </option>
        ))}
      </select>
    </label>
  );
}

export function Field(props: { label: string; children: ReactNode; hint?: string; wide?: boolean }) {
  return (
    <label className={props.wide ? "wide" : undefined} title={props.hint}>
      {props.label}
      {props.children}
    </label>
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
