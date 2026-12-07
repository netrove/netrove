import { useEffect, useMemo, useRef, useState, type ReactNode } from "react";
import { Icon } from "./icons";

export type Column<T> = {
  key: string;
  label: string;
  /** Cell content; defaults to the value. */
  render?: (row: T) => ReactNode;
  /** Value used to sort and search. */
  value: (row: T) => string | number | boolean | undefined | null;
  numeric?: boolean;
  /** Hidden until the user picks it. */
  hidden?: boolean;
  wrap?: boolean;
};

type Saved = { sort?: string; desc?: boolean; hidden?: string[]; size?: number };

function load(id: string): Saved {
  try {
    return JSON.parse(localStorage.getItem(`netrove.table.${id}`) ?? "{}") as Saved;
  } catch {
    return {};
  }
}

/**
 * A sortable, searchable table with a column picker, paging, optional row
 * selection and a per-row actions column. Sort, columns and page size are
 * remembered per table in this browser.
 */
export function DataTable<T>(props: {
  id: string;
  rows: T[];
  columns: Column<T>[];
  rowKey: (row: T) => string;
  /** Rendered after the search box, e.g. state filters. */
  filters?: ReactNode;
  /** Actions for the selected rows; enables the checkboxes. */
  bulk?: (selected: T[], clear: () => void) => ReactNode;
  /** Buttons at the end of each row. */
  actions?: (row: T) => ReactNode;
  /** Shows a refresh button. */
  onRefresh?: () => void;
  refreshing?: boolean;
  noun?: string;
  empty?: ReactNode;
  search?: boolean;
  initialQuery?: string;
  /** Highlights the row with this key, e.g. the one being edited. */
  activeKey?: string;
}) {
  const saved = useMemo(() => load(props.id), [props.id]);
  const [sort, setSort] = useState<string | undefined>(saved.sort ?? props.columns[0]?.key);
  const [desc, setDesc] = useState(saved.desc ?? false);
  const [hidden, setHidden] = useState<Set<string>>(new Set(saved.hidden ?? props.columns.filter((c) => c.hidden).map((c) => c.key)));
  const [size, setSize] = useState(saved.size ?? 50);
  const [page, setPage] = useState(0);
  const [q, setQ] = useState(props.initialQuery ?? "");
  const [sel, setSel] = useState<Set<string>>(new Set());

  useEffect(() => {
    localStorage.setItem(`netrove.table.${props.id}`, JSON.stringify({ sort, desc, hidden: [...hidden], size } satisfies Saved));
  }, [props.id, sort, desc, hidden, size]);

  const cols = props.columns.filter((c) => !hidden.has(c.key));
  const filtered = useMemo(() => {
    const needle = q.trim().toLowerCase();
    let rows = props.rows;
    if (needle) {
      const terms = needle.split(/\s+/);
      rows = rows.filter((r) => {
        const hay = props.columns
          .map((c) => String(c.value(r) ?? ""))
          .join(" ")
          .toLowerCase();
        return terms.every((t) => hay.includes(t));
      });
    }
    const col = props.columns.find((c) => c.key === sort);
    if (col) {
      rows = [...rows].sort((a, b) => {
        const x = col.value(a) ?? "";
        const y = col.value(b) ?? "";
        const r = typeof x === "number" && typeof y === "number" ? x - y : String(x).localeCompare(String(y), undefined, { numeric: true });
        return desc ? -r : r;
      });
    }
    return rows;
  }, [props.rows, props.columns, q, sort, desc]);

  const pages = Math.max(1, Math.ceil(filtered.length / size));
  const p = Math.min(page, pages - 1);
  const shown = filtered.slice(p * size, p * size + size);
  const selected = props.rows.filter((r) => sel.has(props.rowKey(r)));
  const allShownPicked = shown.length > 0 && shown.every((r) => sel.has(props.rowKey(r)));
  const noun = props.noun ?? "item";
  const nouns = `${noun}s`;
  const extraCols = (props.bulk ? 1 : 0) + (props.actions ? 1 : 0);

  const toggle = (k: string) =>
    setSel((s) => {
      const n = new Set(s);
      if (n.has(k)) n.delete(k);
      else n.add(k);
      return n;
    });

  return (
    <div className="table-wrap">
      <div className="table-tools">
        {props.search !== false && (
          <div className="control search">
            <Icon name="search" className="lead" />
            <input
              type="search"
              value={q}
              onChange={(e) => {
                setQ(e.target.value);
                setPage(0);
              }}
              placeholder={`Search ${nouns}…`}
              aria-label={`Search ${nouns}`}
            />
          </div>
        )}
        {props.filters}
        <span className="count">
          {filtered.length === props.rows.length ? props.rows.length : `${filtered.length} of ${props.rows.length}`} {props.rows.length === 1 ? noun : nouns}
        </span>
        <ColumnPicker
          columns={props.columns}
          hidden={hidden}
          onToggle={(k) =>
            setHidden((h) => {
              const n = new Set(h);
              if (n.has(k)) n.delete(k);
              else n.add(k);
              return n;
            })
          }
        />
        {props.onRefresh && (
          <button type="button" className="btn icon" onClick={props.onRefresh} title="Refresh" aria-label="Refresh">
            <Icon name="refresh" className={props.refreshing ? "spinning" : undefined} />
          </button>
        )}
      </div>
      {props.bulk && selected.length > 0 && (
        <div className="bulk">
          <b>{selected.length} selected</b>
          {props.bulk(selected, () => setSel(new Set()))}
          <button type="button" className="btn ghost sm" onClick={() => setSel(new Set())}>
            Clear selection
          </button>
        </div>
      )}
      <div className="scroll">
        <table className="grid-table">
          <thead>
            <tr>
              {props.bulk && (
                <th className="ck">
                  <input
                    type="checkbox"
                    aria-label="Select all shown"
                    checked={allShownPicked}
                    onChange={() =>
                      setSel((s) => {
                        const n = new Set(s);
                        for (const r of shown) {
                          if (allShownPicked) n.delete(props.rowKey(r));
                          else n.add(props.rowKey(r));
                        }
                        return n;
                      })
                    }
                  />
                </th>
              )}
              {cols.map((c) => (
                <th
                  key={c.key}
                  className={`sort${c.numeric ? " n" : ""}${sort === c.key ? " sorted" : ""}`}
                  aria-sort={sort === c.key ? (desc ? "descending" : "ascending") : undefined}
                  onClick={() => {
                    if (sort === c.key) setDesc(!desc);
                    else {
                      setSort(c.key);
                      setDesc(false);
                    }
                  }}
                >
                  {c.label}
                  {sort === c.key && <Icon name={desc ? "arrowDown" : "arrowUp"} size={13} className="ar" />}
                </th>
              ))}
              {props.actions && <th className="actions">Actions</th>}
            </tr>
          </thead>
          <tbody>
            {shown.map((r) => {
              const k = props.rowKey(r);
              return (
                <tr key={k} className={sel.has(k) || props.activeKey === k ? "picked" : undefined}>
                  {props.bulk && (
                    <td className="ck">
                      <input type="checkbox" aria-label={`Select ${k}`} checked={sel.has(k)} onChange={() => toggle(k)} />
                    </td>
                  )}
                  {cols.map((c) => (
                    <td key={c.key} className={c.numeric ? "n" : c.wrap ? "wrap" : undefined}>
                      {c.render ? c.render(r) : String(c.value(r) ?? "—")}
                    </td>
                  ))}
                  {props.actions && (
                    <td className="actions">
                      <div className="row-actions">{props.actions(r)}</div>
                    </td>
                  )}
                </tr>
              );
            })}
            {shown.length === 0 && (
              <tr>
                <td colSpan={cols.length + extraCols} className="empty-cell">
                  {props.rows.length === 0 ? (props.empty ?? `No ${nouns} yet.`) : `No ${nouns} match the search.`}
                </td>
              </tr>
            )}
          </tbody>
        </table>
      </div>
      {filtered.length > 20 && (
        <div className="pager">
          <label>
            Rows per page
            <select
              value={size}
              onChange={(e) => {
                setSize(Number(e.target.value));
                setPage(0);
              }}
            >
              {[20, 50, 100, 500].map((n) => (
                <option key={n}>{n}</option>
              ))}
            </select>
          </label>
          <span>
            Page {p + 1} of {pages}
          </span>
          <button type="button" className="btn icon sm" disabled={p === 0} onClick={() => setPage(p - 1)} aria-label="Previous page">
            <Icon name="chevronRight" className="flip" />
          </button>
          <button type="button" className="btn icon sm" disabled={p >= pages - 1} onClick={() => setPage(p + 1)} aria-label="Next page">
            <Icon name="chevronRight" />
          </button>
        </div>
      )}
    </div>
  );
}

function ColumnPicker<T>(props: { columns: Column<T>[]; hidden: Set<string>; onToggle: (k: string) => void }) {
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
      <button type="button" className="btn" aria-expanded={open} onClick={() => setOpen(!open)}>
        <Icon name="columns" /> Columns
      </button>
      {open && (
        <div className="menu-list checks">
          <div className="menu-title">Show columns</div>
          {props.columns.map((c) => (
            <label key={c.key}>
              <input type="checkbox" checked={!props.hidden.has(c.key)} onChange={() => props.onToggle(c.key)} /> {c.label}
            </label>
          ))}
        </div>
      )}
    </div>
  );
}

/** A small table for detail pages. */
export function SimpleTable(props: { heads: string[]; rows: ReactNode[][]; empty?: ReactNode; numeric?: number[] }) {
  const num = new Set(props.numeric ?? []);
  return (
    <div className="scroll">
      <table className="grid-table simple">
        <thead>
          <tr>
            {props.heads.map((h, i) => (
              <th key={i} className={num.has(i) ? "n" : undefined}>
                {h}
              </th>
            ))}
          </tr>
        </thead>
        <tbody>
          {props.rows.map((r, i) => (
            <tr key={i}>
              {r.map((c, j) => (
                <td key={j} className={num.has(j) ? "n" : undefined}>
                  {c}
                </td>
              ))}
            </tr>
          ))}
          {props.rows.length === 0 && (
            <tr>
              <td colSpan={props.heads.length} className="empty-cell">
                {props.empty ?? "Nothing here."}
              </td>
            </tr>
          )}
        </tbody>
      </table>
    </div>
  );
}
