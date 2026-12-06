import { createContext, useCallback, useContext, useRef, useState, type ReactNode } from "react";
import { errorText } from "../api/client";

/** A collapsible panel, as in RabbitMQ Management. */
export function Section(props: {
  title: ReactNode;
  extra?: ReactNode;
  cli?: string;
  open?: boolean;
  children: ReactNode;
}) {
  return (
    <details className="sec" open={props.open ?? true}>
      <summary>
        {props.title}
        {props.extra != null && <small>{props.extra}</small>}
      </summary>
      <div className="body">
        {props.children}
        {props.cli && <Cli cmd={props.cli} />}
      </div>
    </details>
  );
}

/** The equivalent CLI command, with a copy button. */
export function Cli({ cmd }: { cmd: string }) {
  const toast = useToast();
  return (
    <div className="cli">
      <code>$ {cmd}</code>
      <button
        type="button"
        onClick={() => {
          void navigator.clipboard?.writeText(cmd);
          toast("Copied to the clipboard");
        }}
      >
        Copy
      </button>
    </div>
  );
}

export function KV({ items }: { items: [string, ReactNode][] }) {
  return (
    <div className="kv">
      {items.map(([k, v]) => (
        <div key={k}>
          <span>{k}</span>
          <b>{v ?? "—"}</b>
        </div>
      ))}
    </div>
  );
}

export type Tone = "ok" | "bad" | "warn" | "mute" | "info";

export function Pill({ tone, children }: { tone: Tone; children: ReactNode }) {
  return <span className={`pill ${tone}`}>{children}</span>;
}

export function ErrorBox({ error, title }: { error: unknown; title?: string }) {
  if (!error) return null;
  return (
    <div className="error" role="alert">
      <b>{title ?? "Something went wrong"}:</b> {errorText(error)}
    </div>
  );
}

export function Loading() {
  return (
    <p className="mute">
      <span className="spin" /> Loading…
    </p>
  );
}

/** Deleting asks for the object's name, so nothing goes by mistake. */
export function ConfirmDelete(props: { name: string; label: string; onDelete: () => void; busy?: boolean }) {
  const [typed, setTyped] = useState("");
  return (
    <div className="toolbar">
      <input
        value={typed}
        onChange={(e) => setTyped(e.target.value)}
        placeholder={`Type ${props.name} to confirm`}
        aria-label="Confirm name"
      />
      <button className="danger" disabled={typed !== props.name || props.busy} onClick={props.onDelete}>
        {props.label}
      </button>
    </div>
  );
}

type ToastFn = (msg: string, opts?: { cli?: string; bad?: boolean }) => void;
const ToastCtx = createContext<ToastFn>(() => {});
export const useToast = () => useContext(ToastCtx);

export function ToastProvider({ children }: { children: ReactNode }) {
  const [t, setT] = useState<{ msg: string; cli?: string; bad?: boolean } | null>(null);
  const timer = useRef<number | undefined>(undefined);
  const show = useCallback<ToastFn>((msg, opts) => {
    setT({ msg, ...opts });
    window.clearTimeout(timer.current);
    timer.current = window.setTimeout(() => setT(null), opts?.bad ? 7000 : 3800);
  }, []);
  return (
    <ToastCtx.Provider value={show}>
      {children}
      {t && (
        <div className={`toast${t.bad ? " bad" : ""}`} role="status" onClick={() => setT(null)}>
          {t.msg}
          {t.cli && <code>$ {t.cli}</code>}
        </div>
      )}
    </ToastCtx.Provider>
  );
}

/** Shows a failed action in a toast. */
export function useFail() {
  const toast = useToast();
  return useCallback((e: unknown) => toast(errorText(e), { bad: true }), [toast]);
}
