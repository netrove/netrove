// The visual template editor: a palette of template building blocks on the
// left, a canvas where they are placed and wired together, and the
// selected block's properties on the right. The model lives in
// lib/templateGraph; this file is only interaction and drawing.

import { useCallback, useEffect, useLayoutEffect, useMemo, useRef, useState, type DragEvent, type KeyboardEvent, type PointerEvent as RPointerEvent, type ReactNode } from "react";
import {
  KINDS,
  NODE_H,
  NODE_W,
  PALETTE,
  arrange,
  canConnect,
  connect,
  defaults,
  disconnect,
  edgeCurve,
  insertNode,
  newId,
  outputSide,
  portPoint,
  removeNode,
  summary,
  type AnyNode,
  type Edge,
  type GNode,
  type Graph,
  type Kind,
  type NodeData,
  type Port,
  type Pt,
} from "../lib/templateGraph";
import { useFailureClasses, useTemplates } from "../lib/queries";
import { Icon } from "./icons";
import { Field, NumberInput, SelectInput, TextArea, TextInput, Toggle } from "./forms";
import { Notice } from "./ui";

/** A problem shown on a node, optionally on one of its fields. */
export type NodeProblem = { node?: string; field?: string; message: string };

type Selection = { node: string } | { edge: Edge } | null;
type View = { x: number; y: number; k: number };
type Drag =
  | { type: "node"; id: string; sx: number; sy: number; ox: number; oy: number; moved: boolean; key: string }
  | { type: "pan"; sx: number; sy: number; ox: number; oy: number }
  | { type: "wire"; from: string; port: Port; at: Pt };

const DND_TYPE = "application/x-netrove-node";
const MIN_K = 0.3;
const MAX_K = 1.6;

export function TemplateDesigner(props: {
  graph: Graph;
  /** key groups rapid edits (typing, dragging) into one undo step. */
  onChange?: (g: Graph, key?: string) => void;
  problems: NodeProblem[];
  readOnly?: boolean;
  /** Changing it fits the view to the graph, e.g. after loading. */
  fitKey?: string | number;
  lockName?: boolean;
  onUndo?: () => void;
  onRedo?: () => void;
  canUndo?: boolean;
  canRedo?: boolean;
  height?: number | string;
}) {
  const { graph, readOnly } = props;
  const [sel, setSel] = useState<Selection>(null);
  const [view, setView] = useState<View>({ x: 40, y: 40, k: 1 });
  const [drag, setDrag] = useState<Drag | null>(null);
  const [hint, setHint] = useState<{ text: string; tone: "bad" | "info" } | null>(null);
  const canvasRef = useRef<HTMLDivElement>(null);
  const viewRef = useRef(view);
  viewRef.current = view;
  const graphRef = useRef(graph);
  graphRef.current = graph;

  const change = useCallback((g: Graph, key?: string) => props.onChange?.(g, key), [props.onChange]); // eslint-disable-line react-hooks/exhaustive-deps

  const byNode = useMemo(() => {
    const m = new Map<string, NodeProblem[]>();
    for (const p of props.problems) if (p.node) m.set(p.node, [...(m.get(p.node) ?? []), p]);
    return m;
  }, [props.problems]);

  const selectedNode = sel && "node" in sel ? graph.nodes.find((n) => n.id === sel.node) : undefined;
  useEffect(() => {
    if (sel && "node" in sel && !graph.nodes.some((n) => n.id === sel.node)) setSel(null);
  }, [graph, sel]);

  useEffect(() => {
    if (!hint) return;
    const t = window.setTimeout(() => setHint(null), 4500);
    return () => window.clearTimeout(t);
  }, [hint]);

  /* ---------------- view ---------------- */

  const fit = useCallback(() => {
    const el = canvasRef.current;
    const g = graphRef.current;
    if (!el || !g.nodes.length) return;
    const xs = g.nodes.map((n) => n.x);
    const ys = g.nodes.map((n) => n.y);
    const minX = Math.min(...xs) - 30;
    const minY = Math.min(...ys) - 40;
    const w = Math.max(...xs) + NODE_W + 30 - minX;
    const h = Math.max(...ys) + NODE_H + 40 - minY;
    const k = Math.max(MIN_K, Math.min(1.1, el.clientWidth / w, el.clientHeight / h));
    setView({ k, x: (el.clientWidth - w * k) / 2 - minX * k, y: Math.max(10, (el.clientHeight - h * k) / 2) - minY * k });
  }, []);
  useLayoutEffect(fit, [props.fitKey, fit]);

  const zoomAt = useCallback((factor: number, cx?: number, cy?: number) => {
    const el = canvasRef.current;
    if (!el) return;
    const v = viewRef.current;
    const k = Math.max(MIN_K, Math.min(MAX_K, v.k * factor));
    const px = cx ?? el.clientWidth / 2;
    const py = cy ?? el.clientHeight / 2;
    setView({ k, x: px - ((px - v.x) * k) / v.k, y: py - ((py - v.y) * k) / v.k });
  }, []);

  // Wheel zooms around the pointer; it needs a non-passive listener.
  useEffect(() => {
    const el = canvasRef.current;
    if (!el) return;
    const onWheel = (e: WheelEvent) => {
      e.preventDefault();
      const r = el.getBoundingClientRect();
      zoomAt(Math.exp(-e.deltaY * 0.0015), e.clientX - r.left, e.clientY - r.top);
    };
    el.addEventListener("wheel", onWheel, { passive: false });
    return () => el.removeEventListener("wheel", onWheel);
  }, [zoomAt]);

  const toWorld = (clientX: number, clientY: number): Pt => {
    const r = canvasRef.current!.getBoundingClientRect();
    const v = viewRef.current;
    return { x: (clientX - r.left - v.x) / v.k, y: (clientY - r.top - v.y) / v.k };
  };

  const center = (id: string) => {
    const n = graphRef.current.nodes.find((x) => x.id === id);
    const el = canvasRef.current;
    if (!n || !el) return;
    const v = viewRef.current;
    setView({ ...v, x: el.clientWidth / 2 - (n.x + NODE_W / 2) * v.k, y: el.clientHeight / 2 - (n.y + NODE_H / 2) * v.k });
  };

  /* ---------------- pointer interaction ---------------- */

  useEffect(() => {
    if (!drag) return;
    const move = (e: PointerEvent) => {
      if (drag.type === "pan") {
        setView((v) => ({ ...v, x: drag.ox + e.clientX - drag.sx, y: drag.oy + e.clientY - drag.sy }));
      } else if (drag.type === "node") {
        const k = viewRef.current.k;
        const dx = (e.clientX - drag.sx) / k;
        const dy = (e.clientY - drag.sy) / k;
        if (!drag.moved && Math.hypot(dx, dy) < 3) return;
        drag.moved = true;
        const g = graphRef.current;
        const x = Math.round((drag.ox + dx) / 4) * 4;
        const y = Math.round((drag.oy + dy) / 4) * 4;
        change({ ...g, nodes: g.nodes.map((n) => (n.id === drag.id ? { ...n, x, y } : n)) }, drag.key);
      } else {
        setDrag({ ...drag, at: toWorld(e.clientX, e.clientY) });
      }
    };
    const up = (e: PointerEvent) => {
      if (drag.type === "wire") {
        const target = (document.elementFromPoint(e.clientX, e.clientY) as HTMLElement | null)?.closest<HTMLElement>("[data-node]")?.dataset.node;
        if (target && target !== drag.from) {
          const why = canConnect(graphRef.current, drag.from, drag.port, target);
          if (why) setHint({ text: why, tone: "bad" });
          else {
            change(connect(graphRef.current, drag.from, drag.port, target));
            setSel({ node: target }); // the node just connected is usually the one to edit next
          }
        }
      }
      setDrag(null);
    };
    window.addEventListener("pointermove", move);
    window.addEventListener("pointerup", up);
    return () => {
      window.removeEventListener("pointermove", move);
      window.removeEventListener("pointerup", up);
    };
  }, [drag, change]); // eslint-disable-line react-hooks/exhaustive-deps

  const onCanvasDown = (e: RPointerEvent) => {
    if (e.button !== 0 || (e.target as HTMLElement).closest("[data-node],[data-edge],.tg-toolbar,.tg-hint")) return;
    setSel(null);
    canvasRef.current?.focus();
    setDrag({ type: "pan", sx: e.clientX, sy: e.clientY, ox: view.x, oy: view.y });
  };

  const onNodeDown = (e: RPointerEvent, n: AnyNode) => {
    if (e.button !== 0) return;
    e.stopPropagation();
    setSel({ node: n.id });
    canvasRef.current?.focus();
    setDrag({ type: "node", id: n.id, sx: e.clientX, sy: e.clientY, ox: n.x, oy: n.y, moved: false, key: `move:${n.id}:${Date.now()}` });
  };

  const onPortDown = (e: RPointerEvent, n: AnyNode, port: Port) => {
    if (e.button !== 0 || readOnly) return;
    e.stopPropagation();
    setSel({ node: n.id });
    setDrag({ type: "wire", from: n.id, port, at: toWorld(e.clientX, e.clientY) });
  };

  /* ---------------- palette ---------------- */

  const add = (kind: Kind) => {
    const r = insertNode(graph, kind, selectedNode?.id);
    change(r.graph);
    setSel({ node: r.id });
    window.setTimeout(() => center(r.id), 0);
  };

  const onDrop = (e: DragEvent) => {
    const kind = e.dataTransfer.getData(DND_TYPE) as Kind;
    if (!kind || !(kind in KINDS) || readOnly) return;
    e.preventDefault();
    const p = toWorld(e.clientX, e.clientY);
    const node = { id: newId(kind), kind, x: Math.round((p.x - NODE_W / 2) / 4) * 4, y: Math.round((p.y - NODE_H / 2) / 4) * 4, data: defaults(kind) } as AnyNode;
    change({ ...graph, nodes: [...graph.nodes, node] });
    setSel({ node: node.id });
    canvasRef.current?.focus();
    setHint({ text: "Now connect it: drag from a port (●) on the node before it onto this node.", tone: "info" });
  };

  /* ---------------- keyboard ---------------- */

  const deleteSelection = () => {
    if (readOnly || !sel) return;
    if ("edge" in sel) {
      change(disconnect(graph, sel.edge));
      setSel(null);
    } else if (selectedNode && selectedNode.kind !== "template") {
      change(removeNode(graph, selectedNode.id));
      setSel(null);
    }
  };

  const onKey = (e: KeyboardEvent) => {
    if ((e.target as HTMLElement) !== canvasRef.current) return;
    const mod = e.ctrlKey || e.metaKey;
    if (e.key === "Delete" || e.key === "Backspace") {
      e.preventDefault();
      deleteSelection();
    } else if (mod && e.key.toLowerCase() === "z") {
      e.preventDefault();
      if (e.shiftKey) props.onRedo?.();
      else props.onUndo?.();
    } else if (mod && e.key.toLowerCase() === "y") {
      e.preventDefault();
      props.onRedo?.();
    } else if (e.key === "Escape") {
      setSel(null);
    } else if (selectedNode && e.key.startsWith("Arrow")) {
      e.preventDefault();
      const d = e.shiftKey ? 40 : 8;
      const dx = e.key === "ArrowLeft" ? -d : e.key === "ArrowRight" ? d : 0;
      const dy = e.key === "ArrowUp" ? -d : e.key === "ArrowDown" ? d : 0;
      change({ ...graph, nodes: graph.nodes.map((n) => (n.id === selectedNode.id ? { ...n, x: n.x + dx, y: n.y + dy } : n)) }, `nudge:${selectedNode.id}`);
    }
  };

  /* ---------------- drawing ---------------- */

  const wireTargets = useMemo(() => {
    if (drag?.type !== "wire") return null;
    const ok = new Set<string>();
    for (const n of graph.nodes) if (n.id !== drag.from && canConnect(graph, drag.from, drag.port, n.id) === null) ok.add(n.id);
    return ok;
  }, [drag?.type, drag && "from" in drag ? drag.from : "", drag && "port" in drag ? drag.port : "", graph]); // eslint-disable-line react-hooks/exhaustive-deps

  const nodeById = useMemo(() => new Map(graph.nodes.map((n) => [n.id, n])), [graph.nodes]);
  const isSelEdge = (e: Edge) => !!sel && "edge" in sel && sel.edge.from === e.from && sel.edge.port === e.port && sel.edge.to === e.to;

  const edges = graph.edges.flatMap((e) => {
    const a = nodeById.get(e.from);
    const b = nodeById.get(e.to);
    if (!a || !b) return [];
    const as = outputSide(a.kind, e.port);
    const bs = KINDS[b.kind].input ?? "left";
    return [{ e, ...edgeCurve(portPoint(a, as), as, portPoint(b, bs), bs), family: KINDS[b.kind].family }];
  });

  let wire: string | null = null;
  if (drag?.type === "wire") {
    const a = nodeById.get(drag.from);
    if (a) {
      const as = outputSide(a.kind, drag.port);
      const back = { left: "right", right: "left", top: "bottom", bottom: "top" } as const;
      wire = edgeCurve(portPoint(a, as), as, drag.at, back[as]).d;
    }
  }

  const total = props.problems.length;

  return (
    <div className={`tg${readOnly ? " read-only" : ""}`} style={{ height: props.height ?? "calc(100vh - 250px)" }}>
      {!readOnly && <Palette onAdd={add} hasSelection={!!selectedNode} />}

      <div className="tg-center">
        <div
          ref={canvasRef}
          className={`tg-canvas${drag?.type === "pan" ? " panning" : ""}${drag?.type === "wire" ? " wiring" : ""}`}
          tabIndex={0}
          role="application"
          aria-label="Template diagram. Select a node to edit it; Delete removes it; arrow keys move it."
          onPointerDown={onCanvasDown}
          onKeyDown={onKey}
          onDragOver={(e) => {
            if (!readOnly && e.dataTransfer.types.includes(DND_TYPE)) {
              e.preventDefault();
              e.dataTransfer.dropEffect = "copy";
            }
          }}
          onDrop={onDrop}
          style={{ backgroundSize: `${22 * view.k}px ${22 * view.k}px`, backgroundPosition: `${view.x}px ${view.y}px` }}
        >
          <div className="tg-world" style={{ transform: `translate(${view.x}px, ${view.y}px) scale(${view.k})` }}>
            <svg className="tg-edges" width="1" height="1" aria-hidden="true">
              {edges.map(({ e, d, family }) => (
                <g key={`${e.from}:${e.port}:${e.to}`} className={`tg-edge fam-${family}${isSelEdge(e) ? " selected" : ""}`}>
                  <path d={d} className="line" />
                  {!readOnly && (
                    <path
                      d={d}
                      className="hit"
                      data-edge
                      onPointerDown={(ev) => {
                        ev.stopPropagation();
                        setSel({ edge: e });
                        canvasRef.current?.focus();
                      }}
                    />
                  )}
                </g>
              ))}
              {wire && <path d={wire} className="tg-wire" />}
            </svg>
            {!readOnly &&
              edges
                .filter(({ e }) => isSelEdge(e))
                .map(({ e, mid }) => (
                  <button
                    key="x"
                    type="button"
                    className="tg-edge-x"
                    style={{ left: mid.x, top: mid.y }}
                    data-edge
                    title="Remove this connection (Delete)"
                    aria-label="Remove this connection"
                    onPointerDown={(ev) => ev.stopPropagation()}
                    onClick={() => {
                      change(disconnect(graph, e));
                      setSel(null);
                    }}
                  >
                    <Icon name="x" size={12} />
                  </button>
                ))}
            {graph.nodes.map((n) => (
              <NodeCard
                key={n.id}
                n={n}
                selected={!!sel && "node" in sel && sel.node === n.id}
                problems={byNode.get(n.id)?.length ?? 0}
                target={wireTargets ? (wireTargets.has(n.id) ? "ok" : n.id === (drag as { from: string }).from ? undefined : "no") : undefined}
                readOnly={readOnly}
                connected={(port) => graph.edges.some((e) => e.from === n.id && e.port === port)}
                onDown={(e) => onNodeDown(e, n)}
                onPortDown={(e, port) => onPortDown(e, n, port)}
              />
            ))}
          </div>

          <div className="tg-toolbar" role="toolbar" aria-label="Diagram">
            {!readOnly && (
              <>
                <button type="button" className="btn icon sm ghost" onClick={props.onUndo} disabled={!props.canUndo} title="Undo (Ctrl+Z)" aria-label="Undo">
                  <Icon name="retry" className="flip-x" />
                </button>
                <button type="button" className="btn icon sm ghost" onClick={props.onRedo} disabled={!props.canRedo} title="Redo (Ctrl+Shift+Z)" aria-label="Redo">
                  <Icon name="retry" />
                </button>
                <span className="tg-sep" />
              </>
            )}
            <button type="button" className="btn icon sm ghost" onClick={() => zoomAt(1 / 1.2)} title="Zoom out" aria-label="Zoom out">
              <Icon name="minus" />
            </button>
            <span className="tg-zoom">{Math.round(view.k * 100)}%</span>
            <button type="button" className="btn icon sm ghost" onClick={() => zoomAt(1.2)} title="Zoom in" aria-label="Zoom in">
              <Icon name="plus" />
            </button>
            <button type="button" className="btn icon sm ghost" onClick={fit} title="Fit to view" aria-label="Fit to view">
              <Icon name="maximize" />
            </button>
            {!readOnly && (
              <button
                type="button"
                className="btn sm ghost"
                onClick={() => {
                  change(arrange(graph));
                  window.setTimeout(fit, 0);
                }}
                title="Lay the diagram out again from its connections"
              >
                <Icon name="grid" /> Arrange
              </button>
            )}
          </div>

          {hint && (
            <div className={`tg-hint ${hint.tone}`} role="status">
              <Icon name={hint.tone === "bad" ? "alert" : "info"} size={14} />
              {hint.text}
            </div>
          )}
        </div>

        {total > 0 && (
          <div className="tg-problems" role="region" aria-label="Problems">
            <div className="tg-problems-head">
              <Icon name="alert" size={14} /> {total === 1 ? "1 problem" : `${total} problems`}
              {!readOnly && <small>The template can be saved once these are fixed.</small>}
            </div>
            <ul>
              {props.problems.map((p, i) => {
                const n = p.node ? nodeById.get(p.node) : undefined;
                return (
                  <li key={i}>
                    <button
                      type="button"
                      disabled={!n}
                      onClick={() => {
                        if (!n) return;
                        setSel({ node: n.id });
                        center(n.id);
                      }}
                    >
                      {n && (
                        <span className="tg-problem-node">
                          <Icon name={KINDS[n.kind].icon} size={13} />
                          {nodeTitle(n)}
                        </span>
                      )}
                      <span>{p.message}</span>
                    </button>
                  </li>
                );
              })}
            </ul>
          </div>
        )}
      </div>

      <aside className="tg-props" aria-label="Properties">
        {selectedNode ? (
          <NodeProps
            key={selectedNode.id}
            n={selectedNode}
            problems={byNode.get(selectedNode.id) ?? []}
            readOnly={readOnly}
            lockName={props.lockName}
            onData={(data) => change({ ...graph, nodes: graph.nodes.map((x) => (x.id === selectedNode.id ? ({ ...x, data } as AnyNode) : x)) }, `edit:${selectedNode.id}`)}
            onDelete={() => deleteSelection()}
          />
        ) : sel && "edge" in sel ? (
          <EdgeProps e={sel.edge} graph={graph} readOnly={readOnly} onDelete={deleteSelection} />
        ) : (
          <Overview readOnly={readOnly} graph={graph} />
        )}
      </aside>
    </div>
  );
}

function nodeTitle(n: AnyNode): string {
  if (n.kind === "template") return n.data.name || "Template";
  return KINDS[n.kind].label;
}

/* ------------------------------------------------------------------ */
/* Palette                                                             */
/* ------------------------------------------------------------------ */

function Palette({ onAdd, hasSelection }: { onAdd: (k: Kind) => void; hasSelection: boolean }) {
  return (
    <nav className="tg-palette" aria-label="Building blocks">
      <p className="tg-palette-tip">Drag a block onto the canvas, or click it to add it {hasSelection ? "after the selected node" : "where it belongs"}.</p>
      {PALETTE.map((sec) => (
        <div key={sec.title} className="tg-palette-sec">
          <h4>{sec.title}</h4>
          {sec.kinds.map((k) => (
            <button
              key={k}
              type="button"
              className={`tg-block fam-${KINDS[k].family}`}
              draggable
              onDragStart={(e) => {
                e.dataTransfer.setData(DND_TYPE, k);
                e.dataTransfer.effectAllowed = "copy";
              }}
              onClick={() => onAdd(k)}
              title={KINDS[k].help}
            >
              <Icon name={KINDS[k].icon} size={15} />
              <span>{KINDS[k].label}</span>
              <Icon name="plus" size={13} className="tg-block-add" />
            </button>
          ))}
        </div>
      ))}
    </nav>
  );
}

/* ------------------------------------------------------------------ */
/* Nodes                                                               */
/* ------------------------------------------------------------------ */

function NodeCard(props: {
  n: AnyNode;
  selected: boolean;
  problems: number;
  target?: "ok" | "no";
  readOnly?: boolean;
  connected: (port: Port) => boolean;
  onDown: (e: RPointerEvent) => void;
  onPortDown: (e: RPointerEvent, port: Port) => void;
}) {
  const { n } = props;
  const info = KINDS[n.kind];
  const text = summary(n);
  return (
    <div
      className={`tg-node fam-${info.family}${props.selected ? " selected" : ""}${props.problems ? " invalid" : ""}${props.target ? ` target-${props.target}` : ""}`}
      style={{ transform: `translate(${n.x}px, ${n.y}px)`, width: NODE_W, height: NODE_H }}
      data-node={n.id}
      onPointerDown={props.onDown}
    >
      <div className="tg-node-head">
        <span className="tg-node-ico">
          <Icon name={info.icon} size={14} />
        </span>
        <b>{nodeTitle(n)}</b>
        {n.kind === "command" && n.data.comment && <span className="tg-tag">comment</span>}
        {props.problems > 0 && (
          <span className="tg-badge" title={`${props.problems} problem${props.problems === 1 ? "" : "s"}`}>
            {props.problems}
          </span>
        )}
      </div>
      <div className={`tg-node-sum${text ? "" : " empty"}`}>{text || "Not set yet"}</div>
      {info.input && <span className={`tg-port in side-${info.input}`} aria-hidden="true" />}
      {info.outputs.map((o) => (
        <span
          key={o.port}
          className={`tg-port out side-${o.side}${props.connected(o.port) ? " linked" : ""}`}
          title={props.readOnly ? o.label : `${o.label}: drag onto another node to connect`}
          onPointerDown={(e) => props.onPortDown(e, o.port)}
        >
          {(info.outputs.length > 1 || o.port !== "next") && <span className="tg-port-label">{o.label}</span>}
        </span>
      ))}
    </div>
  );
}

/* ------------------------------------------------------------------ */
/* Properties                                                          */
/* ------------------------------------------------------------------ */

const REGEX_INFO = "A regular expression in Go (RE2) syntax. (?m) makes ^ and $ match at each line; (?i) ignores case.";

function NodeProps(props: {
  n: AnyNode;
  problems: { field?: string; message: string }[];
  readOnly?: boolean;
  lockName?: boolean;
  onData: (d: NodeData[Kind]) => void;
  onDelete: () => void;
}) {
  const { n, readOnly } = props;
  const info = KINDS[n.kind];
  const err = (field: string) => props.problems.find((p) => p.field === field)?.message;
  const nodeLevel = props.problems.filter((p) => !p.field || !(p.field in n.data));
  const classes = useFailureClasses();
  const presets = useTemplates().data?.maskPresets ?? [];

  // Each kind edits its own data; `set` merges one field.
  function form<K extends Kind>(node: GNode<K>, body: (d: NodeData[K], set: (p: Partial<NodeData[K]>) => void) => ReactNode) {
    return body(node.data, (p) => props.onData({ ...node.data, ...p }));
  }
  const text = (label: string, field: string, value: string, onChange: (v: string) => void, o: { info?: ReactNode; hint?: ReactNode; placeholder?: string; mono?: boolean; required?: boolean; disabled?: boolean } = {}) => (
    <Field label={label} span={12} info={o.info} hint={o.hint} error={err(field)} required={o.required}>
      <TextInput value={value} onChange={onChange} placeholder={o.placeholder} mono={o.mono} disabled={readOnly || o.disabled} invalid={!!err(field)} />
    </Field>
  );
  const patterns = (label: string, field: string, value: string, onChange: (v: string) => void, hint: ReactNode, placeholder: string) => (
    <Field label={label} span={12} hint={hint} info={REGEX_INFO} error={err(field)}>
      <TextArea value={value} onChange={onChange} rows={5} mono placeholder={placeholder} disabled={readOnly} invalid={!!err(field)} />
    </Field>
  );

  let body: ReactNode = null;
  switch (n.kind) {
    case "template":
      body = form(n, (d, set) => (
        <>
          {text("Name", "name", d.name, (v) => set({ name: v }), {
            required: true,
            mono: true,
            placeholder: "acme-switch",
            disabled: props.lockName,
            hint: props.lockName ? "Templates cannot be renamed; duplicate it to use another name." : "Lowercase letters, digits and '-'. Devices refer to the template by this name.",
          })}
          {text("Description", "description", d.description, (v) => set({ description: v }), { placeholder: "Acme switches running AcmeOS 5 and later" })}
          {text("Vendor", "vendor", d.vendor, (v) => set({ vendor: v }), { required: true, placeholder: "Acme" })}
          {text("Platforms", "platforms", d.platforms, (v) => set({ platforms: v }), { placeholder: "AcmeOS 5, AcmeOS 6", hint: "Optional, separated by commas." })}
          {text("Comment prefix", "commentPrefix", d.commentPrefix, (v) => set({ commentPrefix: v }), {
            mono: true,
            placeholder: "! ",
            info: "Starts each line of output saved as a comment (backup commands with 'Save as comment' on). Defaults to '! '.",
          })}
        </>
      ));
      break;
    case "login":
      body = form(n, (d, set) => text("Prompt pattern", "prompt", d.prompt, (v) => set({ prompt: v }), { required: true, mono: true, info: REGEX_INFO, placeholder: "[>#]\\s?$", hint: "Must match the prompt at the very end of the output, e.g. switch01# or switch01>." }));
      break;
    case "enable":
      body = form(n, (d, set) => (
        <>
          {text("When the prompt matches", "when", d.when, (v) => set({ when: v }), { required: true, mono: true, info: REGEX_INFO, placeholder: ">\\s?$", hint: "Enable mode is entered only when the prompt matches this." })}
          {text("Send", "send", d.send, (v) => set({ send: v }), { required: true, mono: true, placeholder: "enable" })}
          {text("Password prompt", "expect", d.expect, (v) => set({ expect: v }), { mono: true, info: REGEX_INFO, placeholder: "[Pp]assword:\\s?$", hint: "When it appears, the credential's enable password is sent." })}
        </>
      ));
      break;
    case "setup":
    case "exit":
      body = form(n as GNode<"setup">, (d, set) => text("Command", "run", d.run, (v) => set({ run: v }), { required: true, mono: true, placeholder: n.kind === "exit" ? "exit" : "terminal length 0" }));
      break;
    case "command":
      body = form(n, (d, set) => (
        <>
          {text("Command", "run", d.run, (v) => set({ run: v }), { required: true, mono: true, placeholder: "show running-config" })}
          <div className="field" style={{ gridColumn: "span 12" }}>
            <Toggle
              checked={d.comment}
              onChange={(v) => set({ comment: v })}
              disabled={readOnly}
              label="Save as comment"
              description="For context such as 'show version': each line is saved behind the comment prefix so it is not mistaken for configuration."
            />
          </div>
        </>
      ));
      break;
    case "dropLines":
      body = form(n, (d, set) => patterns("Patterns", "patterns", d.patterns, (v) => set({ patterns: v }), "One per line. A line is dropped if any pattern matches it.", "uptime is\n^ntp clock-period"));
      break;
    case "dropUntil":
    case "dropAfter":
      body = form(n as GNode<"dropUntil">, (d, set) =>
        text(n.kind === "dropUntil" ? "First line to keep" : "Last line to keep", "pattern", d.pattern, (v) => set({ pattern: v }), { required: true, mono: true, info: REGEX_INFO, placeholder: n.kind === "dropUntil" ? "^version " : "^end$" }),
      );
      break;
    case "replace":
      body = form(n, (d, set) => (
        <>
          {text("Pattern", "pattern", d.pattern, (v) => set({ pattern: v }), { required: true, mono: true, info: REGEX_INFO, placeholder: "(Last change:).*" })}
          {text("Replace with", "with", d.with, (v) => set({ with: v }), { mono: true, placeholder: "$1 <removed>", hint: "Empty removes the match. $1, $2 insert the pattern's groups." })}
        </>
      ));
      break;
    case "maskSecrets":
      body = form(n, (d, set) => (
        <>
          <Field label="Preset" span={12} error={err("preset")} hint="Built-in patterns for a vendor's passwords, keys and communities.">
            <SelectInput value={d.preset} onChange={(v) => set({ preset: v })} placeholder="No preset" options={presets.map((p) => ({ value: p, label: p }))} disabled={readOnly} invalid={!!err("preset")} />
          </Field>
          {patterns("Extra patterns", "patterns", d.patterns, (v) => set({ patterns: v }), <>One per line. Each needs a group named secret; only that part is replaced.</>, "snmp-server community (?P<secret>\\S+)")}
        </>
      ));
      break;
    case "error":
      body = form(n, (d, set) => (
        <>
          {text("Output matches", "match", d.match, (v) => set({ match: v }), { required: true, mono: true, info: REGEX_INFO, placeholder: "% Invalid input" })}
          <Field label="Failure class" span={12} required error={err("class")} hint={classes.data?.items.find((c) => c.name === d.class)?.advice}>
            <SelectInput
              value={d.class}
              onChange={(v) => set({ class: v })}
              options={(classes.data?.items ?? []).map((c) => ({ value: c.name, label: `${c.name}${c.retryable ? " (retried)" : ""}` }))}
              disabled={readOnly}
              invalid={!!err("class")}
            />
          </Field>
        </>
      ));
      break;
    case "check":
      body = form(n, (d, set) => (
        <>
          <Field label="Smallest size" span={12} error={err("minBytes")} hint="A configuration smaller than this is refused as empty or cut short.">
            <NumberInput value={d.minBytes} onChange={(v) => set({ minBytes: v })} min={0} suffix="bytes" placeholder="100" disabled={readOnly} invalid={!!err("minBytes")} />
          </Field>
          {text("Must contain", "mustMatch", d.mustMatch, (v) => set({ mustMatch: v }), { mono: true, info: REGEX_INFO, placeholder: "^end$", hint: "Proves the output is complete, e.g. the final 'end' line." })}
        </>
      ));
      break;
  }

  return (
    <div className="tg-props-inner">
      <header className="tg-props-head">
        <span className={`tg-node-ico fam-${info.family}`}>
          <Icon name={info.icon} size={16} />
        </span>
        <div>
          <h3>{info.label}</h3>
          <p>{info.help}</p>
        </div>
      </header>
      {nodeLevel.map((p, i) => (
        <Notice key={i} tone="bad" icon="alert">
          {p.message}
        </Notice>
      ))}
      <div className="form-grid tg-props-grid">{body}</div>
      {!readOnly && n.kind !== "template" && (
        <footer className="tg-props-foot">
          <button type="button" className="btn danger sm" onClick={props.onDelete}>
            <Icon name="trash" /> Delete node
          </button>
          <small>or press Delete</small>
        </footer>
      )}
    </div>
  );
}

function EdgeProps({ e, graph, readOnly, onDelete }: { e: Edge; graph: Graph; readOnly?: boolean; onDelete: () => void }) {
  const a = graph.nodes.find((n) => n.id === e.from);
  const b = graph.nodes.find((n) => n.id === e.to);
  if (!a || !b) return null;
  return (
    <div className="tg-props-inner">
      <header className="tg-props-head">
        <span className="tg-node-ico">
          <Icon name="link" size={16} />
        </span>
        <div>
          <h3>Connection</h3>
          <p>
            <b>{nodeTitle(a)}</b> → <b>{nodeTitle(b)}</b>
            {e.port !== "next" && <> through the {KINDS[a.kind].outputs.find((o) => o.port === e.port)?.label} port</>}.
          </p>
        </div>
      </header>
      {!readOnly && (
        <footer className="tg-props-foot">
          <button type="button" className="btn danger sm" onClick={onDelete}>
            <Icon name="x" /> Remove connection
          </button>
          <small>or press Delete</small>
        </footer>
      )}
    </div>
  );
}

function Overview({ readOnly, graph }: { readOnly?: boolean; graph: Graph }) {
  const count = (k: Kind) => graph.nodes.filter((n) => n.kind === k).length;
  return (
    <div className="tg-props-inner">
      <header className="tg-props-head">
        <span className="tg-node-ico">
          <Icon name="workflow" size={16} />
        </span>
        <div>
          <h3>{readOnly ? "How this template works" : "Build the template"}</h3>
          <p>
            {readOnly
              ? "Select a node to see its settings."
              : "Each node is one part of the template. Select a node to edit it."}
          </p>
        </div>
      </header>
      <ol className="tg-steps">
        <li>
          <b>Session</b>, left to right: log in, optionally enter enable mode, run setup commands, then the backup commands whose output is saved.
        </li>
        <li>
          <b>Cleaning</b>, below a backup command: filters that remove noise and mask secrets, applied top to bottom.
        </li>
        <li>
          <b>Safeguards</b>, below the Template node: error rules that fail the backup and a check that refuses empty output.
        </li>
      </ol>
      {!readOnly && (
        <p className="tg-muted">
          Connect nodes by dragging from a port <span className="tg-port-demo" /> onto another node. Click a connection to remove it. Ctrl+Z undoes.
        </p>
      )}
      <p className="tg-muted">
        {count("command")} backup command{count("command") === 1 ? "" : "s"}, {graph.nodes.filter((n) => KINDS[n.kind].family === "filter").length} filters,{" "}
        {count("error")} error rule{count("error") === 1 ? "" : "s"}.
      </p>
    </div>
  );
}
