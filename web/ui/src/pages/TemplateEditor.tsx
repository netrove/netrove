import { useCallback, useEffect, useMemo, useRef, useState, type RefObject } from "react";
import { Link, useNavigate, useParams, useSearchParams } from "react-router";
import { api, call, errorText, type S } from "../api/client";
import { useAction, useTemplate, useTemplateCheck, useTemplates } from "../lib/queries";
import { isAdmin, useSession } from "../lib/session";
import { compile, decompile, locate, renameYAML, starter, toYAML, type Graph } from "../lib/templateGraph";
import { TemplateDesigner, type NodeProblem } from "../components/TemplateDesigner";
import { Cli, ErrorBox, Loading, Notice, PageHeader, useConfirm } from "../components/ui";
import { Icon } from "../components/icons";

type Mode = "visual" | "yaml";
type Problem = S["FieldError"];

/* ------------------------------------------------------------------ */
/* Undo history                                                        */
/* ------------------------------------------------------------------ */

type Hist<T> = { past: T[]; present: T; future: T[]; key?: string; at: number };

/**
 * A value with undo and redo. Changes that share a key within a moment
 * (typing into one field, dragging one node) become a single step.
 */
function useHistory<T>(initial: () => T) {
  const [h, setH] = useState<Hist<T>>(() => ({ past: [], present: initial(), future: [], at: 0 }));
  const set = useCallback(
    (v: T, key?: string) =>
      setH((s) => {
        const now = Date.now();
        if (key && key === s.key && now - s.at < 1500) return { ...s, present: v, at: now };
        return { past: [...s.past.slice(-99), s.present], present: v, future: [], key, at: now };
      }),
    [],
  );
  const undo = useCallback(() => setH((s) => (s.past.length ? { past: s.past.slice(0, -1), present: s.past[s.past.length - 1], future: [s.present, ...s.future], at: 0 } : s)), []);
  const redo = useCallback(() => setH((s) => (s.future.length ? { past: [...s.past, s.present], present: s.future[0], future: s.future.slice(1), at: 0 } : s)), []);
  const reset = useCallback((v: T) => setH({ past: [], present: v, future: [], at: 0 }), []);
  return { value: h.present, set, undo, redo, reset, canUndo: h.past.length > 0, canRedo: h.future.length > 0 };
}

/* ------------------------------------------------------------------ */
/* Page                                                                */
/* ------------------------------------------------------------------ */

/**
 * Creates (/templates/new, optionally ?from=NAME to start from a copy) or
 * edits (/templates/NAME/edit) a custom template, visually or as YAML.
 */
export function TemplateEditor() {
  const { name = "" } = useParams();
  const [params] = useSearchParams();
  const from = name ? "" : (params.get("from") ?? "");
  const { user } = useSession();
  const src = useTemplate(name || from, !!(name || from));
  const list = useTemplates();

  if (!isAdmin(user)) {
    return (
      <>
        <PageHeader icon="template" crumbs={[["/templates", "Templates"]]} title={name ? `Edit ${name}` : "New template"} />
        <Notice tone="warn" icon="lock">
          Only admins can create and change templates, because templates decide which commands run on devices.
        </Notice>
      </>
    );
  }
  if ((name || from) && src.isPending) return <Loading what="the template" />;
  if (src.error) return <ErrorBox error={src.error} title={`Cannot load template ${name || from}`} />;
  if (name && src.data?.source === "builtin") {
    return (
      <>
        <PageHeader icon="template" crumbs={[["/templates", "Templates"]]} title={`Edit ${name}`} />
        <Notice tone="info" icon="info">
          {name} is built in and cannot be changed. <Link to={`/templates/new?from=${encodeURIComponent(name)}`}>Duplicate it</Link> to make your own version.
        </Notice>
      </>
    );
  }
  if (from && list.isPending) return <Loading what="templates" />;

  // Work out what the editor starts from.
  let yaml: string;
  let graph: Graph | null;
  let initialMode: Mode = params.get("mode") === "yaml" ? "yaml" : "visual";
  if (src.data) {
    const t = src.data;
    let def = t.definition;
    yaml = t.yaml;
    if (from) {
      const taken = new Set((list.data?.items ?? []).map((x) => x.name));
      let copy = `${from}-custom`;
      for (let i = 2; taken.has(copy); i++) copy = `${from}-custom-${i}`;
      yaml = renameYAML(yaml, from, copy);
      if (def) def = { ...def, metadata: { ...def.metadata, name: copy } };
    }
    graph = def ? decompile(def) : null;
    if (!graph) initialMode = "yaml";
  } else {
    graph = starter();
    yaml = toYAML(compile(graph).doc);
  }

  return <Editor key={name || `new:${from}`} editing={name ? src.data : undefined} initialYaml={yaml} initialGraph={graph} initialMode={initialMode} />;
}

function Editor(props: { editing?: S["TemplateDetail"]; initialYaml: string; initialGraph: Graph | null; initialMode: Mode }) {
  const navigate = useNavigate();
  const confirm = useConfirm();
  const { run, busy } = useAction();
  const hist = useHistory<Graph>(() => props.initialGraph ?? starter());
  const graph = hist.value;
  const [mode, setMode] = useState<Mode>(props.initialMode);
  const [yamlText, setYamlText] = useState(props.initialYaml);
  const [fitKey, setFitKey] = useState(0);
  const [switching, setSwitching] = useState(false);
  const [notice, setNotice] = useState<string | null>(null);
  const [saveError, setSaveError] = useState<unknown>(null);
  const [showIssues, setShowIssues] = useState(false);
  const [dirty, setDirty] = useState(false);
  const yamlRef = useRef<HTMLTextAreaElement>(null);
  // The YAML and graph last known to describe the same template, so that
  // switching modes without changes keeps the YAML as written (comments,
  // layout) and the diagram as arranged.
  const synced = useRef<{ yaml: string; graph: Graph }>({ yaml: props.initialYaml, graph });

  const compiled = useMemo(() => compile(graph), [graph]);
  const yamlOut = useMemo(() => (graph === synced.current.graph ? synced.current.yaml : toYAML(compiled.doc)), [compiled, graph]);
  const current = mode === "visual" ? yamlOut : yamlText;
  const check = useTemplateCheck(current);
  const checking = check.isFetching || (check.data && check.isPlaceholderData);
  const serverProblems: Problem[] = check.data?.problems ?? [];
  const docName = (mode === "visual" ? compiled.doc.metadata.name : check.data?.definition?.metadata.name) || props.editing?.name || "template";

  useEffect(() => {
    if (!dirty) return;
    const warn = (e: BeforeUnloadEvent) => e.preventDefault();
    window.addEventListener("beforeunload", warn);
    return () => window.removeEventListener("beforeunload", warn);
  }, [dirty]);

  const rootId = graph.nodes.find((n) => n.kind === "template")?.id;
  const nodeProblems = useMemo<NodeProblem[]>(() => {
    const out: NodeProblem[] = [...compiled.issues];
    const hasLogin = graph.nodes.some((n) => n.kind === "login") && compiled.doc.spec.prompt !== undefined;
    for (const p of serverProblems) {
      // Covered by a clearer structural problem already.
      if (p.field === "spec.commands" && !compiled.doc.spec.commands.length) continue;
      if (p.field === "spec.prompt" && (!hasLogin || compiled.issues.some((i) => /Login/.test(i.message)))) continue;
      const loc = locate(compiled.paths, p.field);
      if (loc?.field && compiled.issues.some((i) => i.node === loc.node && i.field === loc.field)) continue;
      out.push({ node: loc?.node ?? rootId, field: loc?.field, message: friendly(p, loc?.path) });
    }
    return out;
  }, [compiled, serverProblems, graph.nodes, rootId]);

  const onGraph = useCallback(
    (g: Graph, key?: string) => {
      hist.set(g, key);
      setDirty(true);
      setShowIssues(false);
    },
    [hist.set], // eslint-disable-line react-hooks/exhaustive-deps
  );

  const switchMode = async (m: Mode) => {
    if (m === mode || switching) return;
    setNotice(null);
    if (m === "yaml") {
      if (graph !== synced.current.graph) synced.current = { yaml: yamlOut, graph };
      setYamlText(synced.current.yaml);
      setMode("yaml");
      return;
    }
    if (yamlText === synced.current.yaml && props.initialGraph !== null) {
      setMode("visual");
      return;
    }
    setSwitching(true);
    try {
      const r = await call(api.POST("/template-check", { body: { yaml: yamlText } }));
      if (!r.definition) {
        setNotice("The visual editor needs YAML it can read. Fix the problems listed first, then switch again.");
        return;
      }
      const g = decompile(r.definition);
      synced.current = { yaml: yamlText, graph: g };
      hist.reset(g);
      setFitKey((k) => k + 1);
      setMode("visual");
    } catch (e) {
      setNotice(errorText(e));
    } finally {
      setSwitching(false);
    }
  };

  const save = async () => {
    setSaveError(null);
    if (mode === "visual" && compiled.issues.length) {
      setShowIssues(true);
      return;
    }
    const body = { yaml: current, resourceVersion: props.editing?.resourceVersion };
    const t = await run(
      () => (props.editing ? call(api.PUT("/templates/{name}", { params: { path: { name: props.editing.name } }, body })) : call(api.POST("/templates", { body }))),
      (t) => `Saved template ${t.name}`,
      `netrove apply -f ${docName}.yaml`,
      setSaveError,
    );
    if (t) {
      setDirty(false);
      navigate(`/templates/${encodeURIComponent(t.name)}`);
    }
  };

  const cancel = async () => {
    if (dirty && !(await confirm({ title: "Discard your changes?", message: "The template has unsaved changes.", confirmLabel: "Discard", danger: true }))) return;
    setDirty(false);
    navigate(props.editing ? `/templates/${encodeURIComponent(props.editing.name)}` : "/templates");
  };

  const download = () => {
    const a = document.createElement("a");
    a.href = URL.createObjectURL(new Blob([current], { type: "application/yaml" }));
    a.download = `${docName}.yaml`;
    a.click();
    URL.revokeObjectURL(a.href);
  };

  const jumpToLine = (line?: number) => {
    const ta = yamlRef.current;
    if (!ta || !line) return;
    const lines = ta.value.split("\n");
    const start = lines.slice(0, line - 1).reduce((n, l) => n + l.length + 1, 0);
    ta.focus();
    ta.setSelectionRange(start, start + (lines[line - 1]?.length ?? 0));
    ta.scrollTop = Math.max(0, (line - 4) * 20);
  };

  const yamlHadComments = /(^|\s)#/m.test(synced.current.yaml);
  const problemCount = mode === "visual" ? nodeProblems.length : serverProblems.length;

  return (
    <div className="tpl-editor">
      <PageHeader
        icon="template"
        crumbs={props.editing ? [["/templates", "Templates"], [`/templates/${encodeURIComponent(props.editing.name)}`, props.editing.name]] : [["/templates", "Templates"]]}
        title={props.editing ? `Edit ${props.editing.name}` : "New template"}
        description={
          mode === "visual"
            ? "Build the template from blocks: drag them from the left, connect them, and set each one's properties on the right."
            : "Write the template document directly. It is checked as you type."
        }
        actions={
          <>
            <div className="seg" role="radiogroup" aria-label="Editor">
              {(
                [
                  ["visual", "Visual", "workflow"],
                  ["yaml", "YAML", "code"],
                ] as const
              ).map(([m, label, icon]) => (
                <button key={m} type="button" role="radio" aria-checked={mode === m} className={mode === m ? "on" : undefined} onClick={() => void switchMode(m)} disabled={switching}>
                  {switching && m === "visual" ? <span className="spin" /> : <Icon name={icon} />} {label}
                </button>
              ))}
            </div>
            <button type="button" className="btn icon" onClick={download} title="Download the YAML" aria-label="Download the YAML">
              <Icon name="download" />
            </button>
            <button type="button" className="btn" onClick={() => void cancel()}>
              Cancel
            </button>
            <button type="button" className="btn primary" onClick={() => void save()} disabled={busy}>
              {busy && <span className="spin" />}
              {props.editing ? "Save changes" : "Create template"}
            </button>
          </>
        }
      />

      <div className="tpl-status" role="status">
        {checking ? (
          <span className="mute">
            <span className="spin" /> Checking…
          </span>
        ) : problemCount === 0 && check.data?.valid ? (
          <span className="ok">
            <Icon name="check" size={14} /> Valid template
          </span>
        ) : problemCount > 0 ? (
          <span className="bad">
            <Icon name="alert" size={14} /> {problemCount === 1 ? "1 problem" : `${problemCount} problems`}
          </span>
        ) : null}
        {dirty && <span className="mute">· Unsaved changes</span>}
        {props.editing?.devices ? <span className="mute">· Used by {props.editing.devices} device{props.editing.devices === 1 ? "" : "s"}; their next backups use the saved version.</span> : null}
      </div>

      {notice && (
        <Notice tone="warn" icon="alert">
          {notice}
        </Notice>
      )}
      {showIssues && (
        <Notice tone="bad" icon="alert">
          Fix the {compiled.issues.length === 1 ? "problem" : `${compiled.issues.length} problems`} listed under the diagram before saving: nodes that are not connected would be left out of the template.
        </Notice>
      )}
      {mode === "visual" && yamlHadComments && graph !== synced.current.graph && (
        <Notice tone="info" icon="info">
          The YAML had comments. Saving from the visual editor writes the YAML afresh, without them; switch to YAML and undo your changes to keep them.
        </Notice>
      )}
      <ErrorBox error={saveError} title="The template was not saved" />

      {mode === "visual" ? (
        <TemplateDesigner
          graph={graph}
          onChange={onGraph}
          problems={nodeProblems}
          fitKey={fitKey}
          lockName={!!props.editing}
          onUndo={hist.undo}
          onRedo={hist.redo}
          canUndo={hist.canUndo}
          canRedo={hist.canRedo}
        />
      ) : (
        <div className="tpl-yaml">
          <YamlEditor
            value={yamlText}
            onChange={(v) => {
              setYamlText(v);
              setDirty(true);
            }}
            problemLines={new Set(serverProblems.map((p) => p.line ?? 0))}
            taRef={yamlRef}
          />
          <aside className="tpl-yaml-side">
            <section className="card">
              <h3>
                <Icon name="alert" size={15} /> Problems
              </h3>
              {serverProblems.length === 0 ? (
                <p className="mute">{checking ? "Checking…" : "None. The template is valid."}</p>
              ) : (
                <ul className="tpl-problem-list">
                  {serverProblems.map((p, i) => (
                    <li key={i}>
                      <button type="button" onClick={() => jumpToLine(p.line)} disabled={!p.line}>
                        {p.line ? <span className="code-chip">line {p.line}</span> : null}
                        <span>
                          <code>{p.field}</code> {p.message}
                        </span>
                      </button>
                    </li>
                  ))}
                </ul>
              )}
            </section>
            <section className="card">
              <h3>
                <Icon name="file" size={15} /> Reference
              </h3>
              <dl className="tpl-ref">
                <dt>metadata.name</dt>
                <dd>Lowercase letters, digits and '-'; devices refer to it.</dd>
                <dt>spec.prompt</dt>
                <dd>Regular expression matching the device's prompt.</dd>
                <dt>spec.enable</dt>
                <dd>when, send, expect: how to enter privileged mode.</dd>
                <dt>spec.setup</dt>
                <dd>Commands whose output is discarded, e.g. terminal length 0.</dd>
                <dt>spec.commands</dt>
                <dd>run, comment, filters: dropLines, dropUntil, dropAfter, replace, maskSecrets.</dd>
                <dt>spec.errors</dt>
                <dd>match and class: fail the run when output matches.</dd>
                <dt>spec.checks</dt>
                <dd>minBytes and mustMatch guard against empty backups.</dd>
              </dl>
              <p className="mute">The built-in templates are good examples; open one and duplicate it.</p>
            </section>
          </aside>
        </div>
      )}
      <Cli cmd={`netrove apply -f ${docName}.yaml`} />
    </div>
  );
}

/** Turns a server field error into a sentence for the field it is shown under. */
function friendly(p: Problem, base?: string): string {
  let m = p.message.replace(/^is /, "");
  m = m.charAt(0).toUpperCase() + m.slice(1);
  const rest = base ? p.field.slice(base.length) : "";
  const idx = /^\[(\d+)\]$/.exec(rest);
  if (idx) m = `Line ${Number(idx[1]) + 1}: ${m}`;
  return m;
}

/** A plain-text YAML editor with line numbers; lines with problems are marked. */
function YamlEditor(props: { value: string; onChange: (v: string) => void; problemLines: Set<number>; taRef: RefObject<HTMLTextAreaElement | null> }) {
  const gutter = useRef<HTMLDivElement>(null);
  const count = props.value.split("\n").length;
  return (
    <div className="yaml-editor card">
      <div className="yaml-gutter" ref={gutter} aria-hidden="true">
        {Array.from({ length: count }, (_, i) => (
          <div key={i} className={props.problemLines.has(i + 1) ? "bad" : undefined}>
            {i + 1}
          </div>
        ))}
      </div>
      <textarea
        ref={props.taRef}
        value={props.value}
        onChange={(e) => props.onChange(e.target.value)}
        onScroll={(e) => {
          if (gutter.current) gutter.current.scrollTop = e.currentTarget.scrollTop;
        }}
        onKeyDown={(e) => {
          // YAML is indented with spaces; Tab inserts two.
          if (e.key === "Tab" && !e.shiftKey && !e.ctrlKey && !e.metaKey) {
            e.preventDefault();
            const ta = e.currentTarget;
            const s = ta.selectionStart;
            props.onChange(ta.value.slice(0, s) + "  " + ta.value.slice(ta.selectionEnd));
            window.requestAnimationFrame(() => ta.setSelectionRange(s + 2, s + 2));
          }
        }}
        spellCheck={false}
        autoCapitalize="off"
        autoComplete="off"
        wrap="off"
        aria-label="Template YAML"
      />
    </div>
  );
}
