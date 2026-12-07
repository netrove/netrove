import {
  createContext,
  useCallback,
  useContext,
  useEffect,
  useId,
  useRef,
  useState,
  type FormEvent,
  type ReactNode,
  type RefObject,
} from "react";
import { Link } from "react-router";
import { errorText } from "../api/client";
import { Icon, type IconName } from "./icons";

/* ------------------------------------------------------------------ */
/* Page structure                                                      */
/* ------------------------------------------------------------------ */

/** The page title row: icon, title, what the page is for, and actions. */
export function PageHeader(props: {
  icon: IconName;
  title: ReactNode;
  description?: ReactNode;
  actions?: ReactNode;
  crumbs?: [string, string][];
  badge?: ReactNode;
}) {
  return (
    <header className="page-head">
      <div className="page-icon" aria-hidden="true">
        <Icon name={props.icon} size={30} />
      </div>
      <div className="page-title">
        {props.crumbs && (
          <nav className="crumbs" aria-label="Breadcrumb">
            {props.crumbs.map(([to, label]) => (
              <span key={to}>
                <Link to={to}>{label}</Link>
                <Icon name="chevronRight" size={12} />
              </span>
            ))}
          </nav>
        )}
        <h1>
          {props.title}
          {props.badge}
        </h1>
        {props.description && <p>{props.description}</p>}
      </div>
      {props.actions && <div className="page-actions">{props.actions}</div>}
    </header>
  );
}

/** A card with a collapsible header, as used for detail sections. */
export function Section(props: {
  title: ReactNode;
  icon?: IconName;
  extra?: ReactNode;
  cli?: string;
  open?: boolean;
  actions?: ReactNode;
  children: ReactNode;
}) {
  return (
    <details className="card sec" open={props.open ?? true}>
      <summary>
        <Icon name="chevronRight" className="sec-chev" />
        {props.icon && <Icon name={props.icon} className="sec-ico" />}
        <span className="sec-title">{props.title}</span>
        {props.extra != null && <small>{props.extra}</small>}
        {props.actions && (
          <span className="sec-actions" onClick={(e) => e.preventDefault()}>
            {props.actions}
          </span>
        )}
      </summary>
      <div className="body">
        {props.children}
        {props.cli && <Cli cmd={props.cli} />}
      </div>
    </details>
  );
}

/**
 * A form in a collapsible card, with Cancel and a primary button in its
 * footer. The form does its own validation (noValidate).
 */
export function FormCard(props: {
  id?: string;
  title: ReactNode;
  icon?: IconName;
  description?: ReactNode;
  open: boolean;
  onToggle?: (open: boolean) => void;
  onSubmit: (e: FormEvent) => void;
  onCancel?: () => void;
  submitLabel: string;
  busy?: boolean;
  formRef?: RefObject<HTMLFormElement | null>;
  problems?: number;
  showProblems?: boolean;
  cli?: string;
  children: ReactNode;
}) {
  const head = (
    <>
      <Icon name={props.open ? "chevronDown" : "chevronRight"} className="sec-chev" />
      {props.icon && <Icon name={props.icon} className="sec-ico" />}
      <span className="sec-title">{props.title}</span>
      {props.description && <small>{props.description}</small>}
    </>
  );
  return (
    <section className="card form-card" id={props.id}>
      {props.onToggle ? (
        <button type="button" className="card-head" aria-expanded={props.open} onClick={() => props.onToggle!(!props.open)}>
          {head}
        </button>
      ) : (
        <div className="card-head">{head}</div>
      )}
      {props.open && (
        <form ref={props.formRef} onSubmit={props.onSubmit} noValidate>
          <div className="form-grid">{props.children}</div>
          <footer className="form-foot">
            {props.cli && <Cli cmd={props.cli} inline />}
            {props.showProblems && !!props.problems && (
              <span className="foot-problems" role="status">
                <Icon name="alert" size={14} /> {props.problems === 1 ? "1 field needs attention" : `${props.problems} fields need attention`}
              </span>
            )}
            {props.onCancel && (
              <button type="button" className="btn" onClick={props.onCancel}>
                Cancel
              </button>
            )}
            <button type="submit" className="btn primary" disabled={props.busy}>
              {props.busy && <span className="spin" />}
              {props.submitLabel}
            </button>
          </footer>
        </form>
      )}
    </section>
  );
}

/** The equivalent CLI command, with a copy button. */
export function Cli({ cmd, inline }: { cmd: string; inline?: boolean }) {
  const toast = useToast();
  return (
    <div className={inline ? "cli inline" : "cli"}>
      <Icon name="terminal" size={14} />
      <code>{cmd}</code>
      <button
        type="button"
        className="btn icon ghost sm"
        title="Copy command"
        aria-label="Copy command"
        onClick={() => {
          void navigator.clipboard?.writeText(cmd);
          toast("Copied to the clipboard");
        }}
      >
        <Icon name="copy" size={14} />
      </button>
    </div>
  );
}

export function KV({ items }: { items: [string, ReactNode][] }) {
  return (
    <dl className="kv">
      {items.map(([k, v]) => (
        <div key={k}>
          <dt>{k}</dt>
          <dd>{v ?? "—"}</dd>
        </div>
      ))}
    </dl>
  );
}

/** A big number with a label, for overview rows. */
export function Stat(props: { label: string; value: ReactNode; icon: IconName; tone?: Tone; to?: string; sub?: ReactNode }) {
  const inner = (
    <>
      <span className={`stat-ico ${props.tone ?? "info"}`}>
        <Icon name={props.icon} size={18} />
      </span>
      <span className="stat-text">
        <b className={props.tone === "bad" || props.tone === "warn" ? props.tone : undefined}>{props.value}</b>
        <span>{props.label}</span>
        {props.sub && <small>{props.sub}</small>}
      </span>
    </>
  );
  return props.to ? (
    <Link to={props.to} className="stat">
      {inner}
    </Link>
  ) : (
    <div className="stat">{inner}</div>
  );
}

export type Tone = "ok" | "bad" | "warn" | "mute" | "info";

const toneIcon: Record<Tone, IconName | null> = { ok: null, bad: null, warn: null, mute: null, info: null };

export function Pill({ tone, children, icon }: { tone: Tone; children: ReactNode; icon?: IconName }) {
  const i = icon ?? toneIcon[tone];
  return (
    <span className={`pill ${tone}${i ? " has-ico" : ""}`}>
      {i && <Icon name={i} size={12} />}
      {children}
    </span>
  );
}

export function ErrorBox({ error, title }: { error: unknown; title?: string }) {
  if (!error) return null;
  return (
    <div className="alert bad" role="alert">
      <Icon name="alert" />
      <div>
        <b>{title ?? "Something went wrong"}</b>
        <div>{errorText(error)}</div>
      </div>
    </div>
  );
}

export function Notice({ tone = "info", icon, children }: { tone?: Tone; icon?: IconName; children: ReactNode }) {
  return (
    <div className={`alert ${tone}`}>
      <Icon name={icon ?? (tone === "bad" || tone === "warn" ? "alert" : "info")} />
      <div>{children}</div>
    </div>
  );
}

export function Loading({ what }: { what?: string }) {
  return (
    <div className="loading" role="status">
      <span className="spin" /> Loading{what ? ` ${what}` : ""}…
    </div>
  );
}

export function Empty({ icon, title, children }: { icon: IconName; title: string; children?: ReactNode }) {
  return (
    <div className="empty-state">
      <Icon name={icon} size={28} />
      <b>{title}</b>
      {children && <div>{children}</div>}
    </div>
  );
}

/* ------------------------------------------------------------------ */
/* Dialogs and menus                                                   */
/* ------------------------------------------------------------------ */

/** A modal dialog on the native <dialog> element (focus trap, Escape). */
export function Dialog(props: {
  open: boolean;
  onClose: () => void;
  title: ReactNode;
  icon?: IconName;
  tone?: "danger";
  description?: ReactNode;
  children?: ReactNode;
  footer?: ReactNode;
  wide?: boolean;
}) {
  const ref = useRef<HTMLDialogElement>(null);
  const titleId = useId();
  useEffect(() => {
    const d = ref.current;
    if (!d) return;
    if (props.open && !d.open) d.showModal?.();
    if (!props.open && d.open) d.close();
  }, [props.open]);
  if (!props.open) return null;
  return (
    <dialog
      ref={ref}
      className={`dialog${props.wide ? " wide" : ""}${props.tone === "danger" ? " danger" : ""}`}
      aria-labelledby={titleId}
      onCancel={(e) => {
        e.preventDefault();
        props.onClose();
      }}
      onClick={(e) => e.target === ref.current && props.onClose()}
    >
      <div className="dialog-head">
        {props.icon && (
          <span className="dialog-ico">
            <Icon name={props.icon} size={20} />
          </span>
        )}
        <div>
          <h2 id={titleId}>{props.title}</h2>
          {props.description && <p>{props.description}</p>}
        </div>
        <button type="button" className="btn icon ghost" onClick={props.onClose} aria-label="Close">
          <Icon name="x" />
        </button>
      </div>
      {props.children && <div className="dialog-body">{props.children}</div>}
      {props.footer && <div className="dialog-foot">{props.footer}</div>}
    </dialog>
  );
}

type ConfirmOpts = { title: string; message: ReactNode; confirmLabel: string; danger?: boolean; icon?: IconName };
type ConfirmFn = (o: ConfirmOpts) => Promise<boolean>;
const ConfirmCtx = createContext<ConfirmFn>(async () => false);

/** Asks a yes/no question in a dialog instead of window.confirm. */
export const useConfirm = () => useContext(ConfirmCtx);

export function ConfirmProvider({ children }: { children: ReactNode }) {
  const [q, setQ] = useState<(ConfirmOpts & { resolve: (v: boolean) => void }) | null>(null);
  const ask = useCallback<ConfirmFn>((o) => new Promise((resolve) => setQ({ ...o, resolve })), []);
  const done = (v: boolean) => {
    q?.resolve(v);
    setQ(null);
  };
  return (
    <ConfirmCtx.Provider value={ask}>
      {children}
      {q && (
        <Dialog
          open
          onClose={() => done(false)}
          title={q.title}
          icon={q.icon ?? (q.danger ? "alert" : "help")}
          tone={q.danger ? "danger" : undefined}
          footer={
            <>
              <button type="button" className="btn" onClick={() => done(false)}>
                Cancel
              </button>
              <button type="button" className={`btn ${q.danger ? "danger-solid" : "primary"}`} onClick={() => done(true)} autoFocus>
                {q.confirmLabel}
              </button>
            </>
          }
        >
          <div className="dialog-text">{q.message}</div>
        </Dialog>
      )}
    </ConfirmCtx.Provider>
  );
}

/**
 * A delete button that asks for the object's name in a dialog, so nothing
 * is deleted by a slip of the mouse.
 */
export function ConfirmDelete(props: {
  name: string;
  label: string;
  onDelete: () => void;
  busy?: boolean;
  what?: string;
  consequence?: ReactNode;
  open?: boolean;
  onOpenChange?: (open: boolean) => void;
  hideButton?: boolean;
}) {
  const [openState, setOpenState] = useState(false);
  const open = props.open ?? openState;
  const setOpen = (v: boolean) => (props.onOpenChange ? props.onOpenChange(v) : setOpenState(v));
  const [typed, setTyped] = useState("");
  const inputId = useId();
  const ok = typed === props.name;
  return (
    <>
      {!props.hideButton && (
        <button type="button" className="btn danger" onClick={() => setOpen(true)} disabled={props.busy}>
          <Icon name="trash" /> {props.label}
        </button>
      )}
      <Dialog
        open={open}
        onClose={() => {
          setOpen(false);
          setTyped("");
        }}
        tone="danger"
        icon="trash"
        title={props.label}
        description={props.consequence ?? "This cannot be undone."}
        footer={
          <>
            <button
              type="button"
              className="btn"
              onClick={() => {
                setOpen(false);
                setTyped("");
              }}
            >
              Cancel
            </button>
            <button
              type="button"
              className="btn danger-solid"
              disabled={!ok || props.busy}
              onClick={() => {
                props.onDelete();
                setOpen(false);
                setTyped("");
              }}
            >
              {props.busy && <span className="spin" />}
              {props.label}
            </button>
          </>
        }
      >
        <div className="field" style={{ gridColumn: "auto" }}>
          <div className="field-label">
            <label htmlFor={inputId}>
              Type <code className="code-chip">{props.name}</code> to confirm
            </label>
          </div>
          <div className={`control${typed && !ok ? " invalid" : ""}`}>
            <Icon name="alert" className="lead" />
            <input
              id={inputId}
              value={typed}
              onChange={(e) => setTyped(e.target.value)}
              placeholder={props.name}
              autoFocus
              autoComplete="off"
              spellCheck={false}
              onKeyDown={(e) => {
                if (e.key === "Enter" && ok && !props.busy) {
                  props.onDelete();
                  setOpen(false);
                  setTyped("");
                }
              }}
            />
          </div>
          {typed && !ok && <div className="field-error">The name does not match yet.</div>}
        </div>
      </Dialog>
    </>
  );
}

export type MenuItem = { label: string; icon?: IconName; onClick?: () => void; to?: string; danger?: boolean; disabled?: boolean; divider?: boolean };

/** A "more actions" button with a drop-down list. */
export function Menu({ items, label = "More actions" }: { items: MenuItem[]; label?: string }) {
  const [open, setOpen] = useState(false);
  const ref = useRef<HTMLDivElement>(null);
  useEffect(() => {
    if (!open) return;
    const close = (e: MouseEvent | KeyboardEvent) => {
      if (e instanceof KeyboardEvent ? e.key === "Escape" : !ref.current?.contains(e.target as Node)) setOpen(false);
    };
    document.addEventListener("mousedown", close);
    document.addEventListener("keydown", close);
    return () => {
      document.removeEventListener("mousedown", close);
      document.removeEventListener("keydown", close);
    };
  }, [open]);
  return (
    <div className="menu" ref={ref}>
      <button type="button" className="btn icon" aria-haspopup="menu" aria-expanded={open} aria-label={label} title={label} onClick={() => setOpen(!open)}>
        <Icon name="more" />
      </button>
      {open && (
        <div className="menu-list" role="menu">
          {items.map((it, i) =>
            it.divider ? (
              <hr key={i} />
            ) : it.to ? (
              <Link key={i} to={it.to} role="menuitem" className={it.danger ? "danger" : undefined} onClick={() => setOpen(false)}>
                {it.icon && <Icon name={it.icon} />} {it.label}
              </Link>
            ) : (
              <button
                key={i}
                type="button"
                role="menuitem"
                className={it.danger ? "danger" : undefined}
                disabled={it.disabled}
                onClick={() => {
                  setOpen(false);
                  it.onClick?.();
                }}
              >
                {it.icon && <Icon name={it.icon} />} {it.label}
              </button>
            ),
          )}
        </div>
      )}
    </div>
  );
}

/** A one-time secret with a copy button. */
export function Secret({ value, label }: { value: string; label?: string }) {
  const toast = useToast();
  return (
    <div className="secret">
      <code>{value}</code>
      <button
        type="button"
        className="btn sm"
        onClick={() => {
          void navigator.clipboard?.writeText(value);
          toast(`${label ?? "Secret"} copied to the clipboard`);
        }}
      >
        <Icon name="copy" size={14} /> Copy
      </button>
    </div>
  );
}

/* ------------------------------------------------------------------ */
/* Toasts                                                              */
/* ------------------------------------------------------------------ */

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
      <ConfirmProvider>{children}</ConfirmProvider>
      {t && (
        <div className={`toast${t.bad ? " bad" : ""}`} role="status" onClick={() => setT(null)}>
          <Icon name={t.bad ? "alert" : "check"} />
          <div>
            {t.msg}
            {t.cli && <code>$ {t.cli}</code>}
          </div>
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
