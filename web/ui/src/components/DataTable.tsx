import { useEffect, useMemo, useState, type ReactNode } from "react";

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
 * A dense, sortable, searchable table with a column picker, paging and
 * optional row selection. Sort, columns and page size are remembered per
 * table in this browser.
 */
export function DataTable<T>(props: {
  id: string;
  rows: T[];
  columns: Column<T>[];
  rowKey: (row: T) => string;
  /** Rendered left of the search box, e.g. state filters. */
  filters?: ReactNode;
  /** Actions for the selected rows; enables the checkboxes. */
  bulk?: (selected: T[], clear: () => void) => ReactNode;
  noun?: string;
  empty?: ReactNode;
  search?: boolean;
  initialQuery?: string;
}) {
  const saved = useMemo(() => load(props.id), [props.id]);
  const [sort, setSort] = useState<string | undefined>(saved.sort ?? props.columns[0]?.key);
  const [desc, setDesc] = useState(saved.desc ?? false);
  const [hidden, setHidden] = useState<Set<string>>(
    new Set(saved.hidden ?? props.columns.filter((c) => c.hidden).map((c) => c.key)),
  );
  const [size, setSize] = useState(saved.size ?? 50);
  const [page, setPage] = useState(0);
  const [q, setQ] = useState(props.initialQuery ?? "");
  const [sel, setSel] = useState<Set<string>>(new Set());

  useEffect(() => {
    localStorage.setItem(
      `netrove.table.${props.id}`,
      JSON.stringify({ sort, desc, hidden: [...hidden], size } satisfies Saved),
    );
  }, [props.id, sort, desc, hidden, size]);

  const cols = props.columns.filter((c) => !hidden.has(c.key));
  const filtered = useMemo(() => {
    const needle = q.trim().toLowerCase();
    let rows = props.rows;
    if (needle) {
      const terms = needle.split(/\s+/);
      rows = rows.filter((r) => {
        const hay = props.columns.map((c) => String(c.value(r) ?? "")).join(" ").toLowerCase();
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

  const toggle = (k: string) =>
    setSel((s) => {
      const n = new Set(s);
      if (n.has(k)) n.delete(k);
      else n.add(k);
      return n;
    });

  return (
    <>
      <div className="toolbar">
        {props.filters}
        {props.search !== false && (
          <input
            type="search"
            value={q}
            onChange={(e) => {
              setQ(e.target.value);
              setPage(0);
            }}
            placeholder={`Filter ${noun}s…`}
            aria-label={`Filter ${noun}s`}
          />
        )}
        <span className="count">
          {filtered.length === props.rows.length ? props.rows.length : `${filtered.length} of ${props.rows.length}`}{" "}
          {props.rows.length === 1 ? noun : `${noun}s`}
        </span>
        <details className="colpick">
          <summary>Columns</summary>
          <div>
            {props.columns.map((c) => (
              <label key={c.key}>
                <input
                  type="checkbox"
                  checked={!hidden.has(c.key)}
                  onChange={() =>
                    setHidden((h) => {
                      const n = new Set(h);
                      if (n.has(c.key)) n.delete(c.key);
                      else n.add(c.key);
                      return n;
                    })
                  }
                />{" "}
                {c.label}
              </label>
            ))}
          </div>
        </details>
      </div>
      {props.bulk && selected.length > 0 && (
        <div className="bulk">
          <b>{selected.length} selected</b>
          {props.bulk(selected, () => setSel(new Set()))}
          <button onClick={() => setSel(new Set())}>Clear</button>
        </div>
      )}
      <div className="scroll">
        <table>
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
                  className={`sort${c.numeric ? " n" : ""}`}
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
                  {sort === c.key && <span className="ar">{desc ? "▼" : "▲"}</span>}
                </th>
              ))}
            </tr>
          </thead>
          <tbody>
            {shown.map((r) => {
              const k = props.rowKey(r);
              return (
                <tr key={k} className={sel.has(k) ? "picked" : undefined}>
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
                </tr>
              );
            })}
            {shown.length === 0 && (
              <tr>
                <td colSpan={cols.length + (props.bulk ? 1 : 0)} className="mute">
                  {props.rows.length === 0 ? (props.empty ?? "Nothing here yet.") : "Nothing matches the filter."}
                </td>
              </tr>
            )}
          </tbody>
        </table>
      </div>
      {filtered.length > 20 && (
        <div className="pager">
          <label>
            Rows{" "}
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
          <button disabled={p === 0} onClick={() => setPage(p - 1)}>
            ‹ Prev
          </button>
          <span>
            Page {p + 1} of {pages}
          </span>
          <button disabled={p >= pages - 1} onClick={() => setPage(p + 1)}>
            Next ›
          </button>
        </div>
      )}
    </>
  );
}

/** A tiny table for detail pages. */
export function SimpleTable(props: { heads: string[]; rows: ReactNode[][]; empty?: ReactNode; numeric?: number[] }) {
  const num = new Set(props.numeric ?? []);
  return (
    <div className="scroll">
      <table>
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
              <td colSpan={props.heads.length} className="mute">
                {props.empty ?? "Nothing here."}
              </td>
            </tr>
          )}
        </tbody>
      </table>
    </div>
  );
}
