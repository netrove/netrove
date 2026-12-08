// The visual template editor's model. A template document is split into
// nodes, one per piece of template syntax (the login prompt, each command,
// each cleaning filter, each error rule, ...), joined by edges into three
// chains hanging off the Template node:
//
//   Template ─session→ Login → [Enable] → Setup* → Command+ → [Exit]
//      │                                          │
//      │                                       filters → Filter → Filter ...
//      └─safeguards→ Error rule / Output check → ...
//
// compile() walks the chains to produce the document, remembering which
// node produced each field path so validation problems can be shown on the
// node that caused them; decompile() does the reverse with a tidy layout.
// Nothing here touches the DOM, so it is unit tested directly.

import type { S } from "../api/client";
import type { IconName } from "../components/icons";

export type Doc = S["TemplateDocument"];
type Spec = Doc["spec"];
type Filter = S["TemplateFilter"];

export const API_VERSION = "netrove.io/v1alpha1";

/* ------------------------------------------------------------------ */
/* Node kinds                                                          */
/* ------------------------------------------------------------------ */

export type NodeData = {
  template: { name: string; description: string; vendor: string; platforms: string; commentPrefix: string };
  login: { prompt: string };
  enable: { when: string; send: string; expect: string };
  setup: { run: string };
  command: { run: string; comment: boolean };
  exit: { run: string };
  dropLines: { patterns: string };
  dropUntil: { pattern: string };
  dropAfter: { pattern: string };
  replace: { pattern: string; with: string };
  maskSecrets: { preset: string; patterns: string };
  error: { match: string; class: string };
  check: { minBytes: string; mustMatch: string };
};
export type Kind = keyof NodeData;
export type GNode<K extends Kind = Kind> = { id: string; kind: K; x: number; y: number; data: NodeData[K] };
/** A node of any kind, narrowable by `kind`. */
export type AnyNode = { [K in Kind]: GNode<K> }[Kind];

/** Output ports. Every node has at most one edge per output and per input. */
export type Port = "next" | "filters" | "safeguards";
export type Edge = { from: string; port: Port; to: string };
export type Graph = { nodes: AnyNode[]; edges: Edge[] };

type Family = "root" | "session" | "filter" | "guard";
export type Side = "left" | "right" | "top" | "bottom";

export type KindInfo = {
  label: string;
  icon: IconName;
  family: Family;
  /** What the node does, shown in the palette and the properties panel. */
  help: string;
  /** Output ports and the side of the node they sit on. */
  outputs: { port: Port; side: Side; label: string }[];
  /** Side of the input port; none for the Template node. */
  input?: Side;
  /** Whether the template may contain more than one. */
  many: boolean;
};

export const KINDS: Record<Kind, KindInfo> = {
  template: {
    label: "Template",
    icon: "template",
    family: "root",
    help: "Names the template and the devices it is for. Everything else hangs off it: the session (how to log in and what to run) and the safeguards.",
    outputs: [
      { port: "next", side: "right", label: "Session" },
      { port: "safeguards", side: "bottom", label: "Safeguards" },
    ],
    many: false,
  },
  login: {
    label: "Login",
    icon: "terminal",
    family: "session",
    help: "Recognizes the device's command prompt. Netrove waits for it after logging in and after every command, so it must match the end of the output and nothing earlier.",
    outputs: [{ port: "next", side: "right", label: "Next" }],
    input: "left",
    many: false,
  },
  enable: {
    label: "Enable mode",
    icon: "shield",
    family: "session",
    help: "Enters privileged mode when the prompt shows it is needed, for example '>' on Cisco. The credential's enable password is sent when the password prompt appears.",
    outputs: [{ port: "next", side: "right", label: "Next" }],
    input: "left",
    many: false,
  },
  setup: {
    label: "Setup command",
    icon: "settings",
    family: "session",
    help: "Runs before the backup and its output is thrown away, typically to turn off paging (terminal length 0) so long output is not cut off.",
    outputs: [{ port: "next", side: "right", label: "Next" }],
    input: "left",
    many: true,
  },
  command: {
    label: "Backup command",
    icon: "play",
    family: "session",
    help: "Runs a command whose output becomes part of the saved configuration, in order. Connect cleaning filters below it to remove noise such as uptime counters.",
    outputs: [
      { port: "next", side: "right", label: "Next" },
      { port: "filters", side: "bottom", label: "Filters" },
    ],
    input: "left",
    many: true,
  },
  exit: {
    label: "Exit",
    icon: "logout",
    family: "session",
    help: "Sent at the end to close the session politely. Optional: the connection is closed either way.",
    outputs: [],
    input: "left",
    many: false,
  },
  dropLines: {
    label: "Drop lines",
    icon: "scissors",
    family: "filter",
    help: "Removes every line matching any of the patterns, such as timestamps or counters that change on every backup and would show up as false changes.",
    outputs: [{ port: "next", side: "bottom", label: "Next" }],
    input: "top",
    many: true,
  },
  dropUntil: {
    label: "Drop until",
    icon: "arrowDown",
    family: "filter",
    help: "Removes the lines before the first line that matches, such as a banner printed ahead of the configuration.",
    outputs: [{ port: "next", side: "bottom", label: "Next" }],
    input: "top",
    many: true,
  },
  dropAfter: {
    label: "Drop after",
    icon: "arrowUp",
    family: "filter",
    help: "Removes the lines after the first line that matches.",
    outputs: [{ port: "next", side: "bottom", label: "Next" }],
    input: "top",
    many: true,
  },
  replace: {
    label: "Replace",
    icon: "refresh",
    family: "filter",
    help: "Rewrites text matching a pattern. In the replacement, $1 inserts the first group of the match.",
    outputs: [{ port: "next", side: "bottom", label: "Next" }],
    input: "top",
    many: true,
  },
  maskSecrets: {
    label: "Mask secrets",
    icon: "eyeOff",
    family: "filter",
    help: "Replaces passwords, keys and SNMP communities with <redacted> so they never reach the backup repository. Use a preset, your own patterns, or both.",
    outputs: [{ port: "next", side: "bottom", label: "Next" }],
    input: "top",
    many: true,
  },
  error: {
    label: "Error rule",
    icon: "alert",
    family: "guard",
    help: "Fails the backup when any command output matches, for example '% Invalid input'. The failure class decides whether the run is retried.",
    outputs: [{ port: "next", side: "right", label: "Next" }],
    input: "left",
    many: true,
  },
  check: {
    label: "Output check",
    icon: "check",
    family: "guard",
    help: "Refuses to save a configuration that looks empty or cut short, so a bad backup never replaces a good one.",
    outputs: [{ port: "next", side: "right", label: "Next" }],
    input: "left",
    many: false,
  },
};

/** Palette sections, in order. The Template node is not in the palette. */
export const PALETTE: { title: string; kinds: Kind[] }[] = [
  { title: "Session", kinds: ["login", "enable", "setup", "command", "exit"] },
  { title: "Cleaning", kinds: ["dropLines", "dropUntil", "dropAfter", "replace", "maskSecrets"] },
  { title: "Safeguards", kinds: ["error", "check"] },
];

export function defaults<K extends Kind>(kind: K): NodeData[K] {
  const d: { [K in Kind]: NodeData[K] } = {
    template: { name: "", description: "", vendor: "", platforms: "", commentPrefix: "" },
    login: { prompt: "[>#$]\\s?$" },
    enable: { when: ">\\s?$", send: "enable", expect: "[Pp]assword:\\s?$" },
    setup: { run: "terminal length 0" },
    command: { run: "", comment: false },
    exit: { run: "exit" },
    dropLines: { patterns: "" },
    dropUntil: { pattern: "" },
    dropAfter: { pattern: "" },
    replace: { pattern: "", with: "" },
    maskSecrets: { preset: "", patterns: "" },
    error: { match: "", class: "COMMAND_REJECTED" },
    check: { minBytes: "", mustMatch: "" },
  };
  return { ...d[kind] };
}

/** One line describing a node's settings, for its card on the canvas. */
export function summary(n: AnyNode): string {
  switch (n.kind) {
    case "template":
      return [n.data.vendor, n.data.platforms].filter(Boolean).join(" · ");
    case "login":
      return n.data.prompt;
    case "enable":
      return n.data.send ? `send ${n.data.send}` : "";
    case "setup":
    case "command":
    case "exit":
      return n.data.run;
    case "dropLines": {
      const p = lines(n.data.patterns);
      return p.length > 1 ? `${p[0]} (+${p.length - 1} more)` : (p[0] ?? "");
    }
    case "dropUntil":
    case "dropAfter":
      return n.data.pattern;
    case "replace":
      return n.data.pattern ? `${n.data.pattern} → ${n.data.with || "(nothing)"}` : "";
    case "maskSecrets": {
      const p = lines(n.data.patterns);
      return [n.data.preset && `preset ${n.data.preset}`, p.length && `${p.length} pattern${p.length === 1 ? "" : "s"}`].filter(Boolean).join(", ");
    }
    case "error":
      return n.data.match ? `${n.data.match} → ${n.data.class}` : "";
    case "check":
      return [n.data.minBytes && `≥ ${n.data.minBytes} bytes`, n.data.mustMatch && `must match ${n.data.mustMatch}`].filter(Boolean).join(", ");
  }
}

/* ------------------------------------------------------------------ */
/* Connections                                                         */
/* ------------------------------------------------------------------ */

/** What may follow each session step, in the order a session runs. */
const SESSION_NEXT: Partial<Record<Kind, Kind[]>> = {
  login: ["enable", "setup", "command", "exit"],
  enable: ["setup", "command", "exit"],
  setup: ["setup", "command", "exit"],
  command: ["command", "exit"],
};

function allowed(from: AnyNode, port: Port, to: AnyNode): string | null {
  const f = KINDS[from.kind];
  const t = KINDS[to.kind];
  if (!t.input) return "The Template node cannot be connected to; it is where everything starts.";
  if (port === "safeguards") return t.family === "guard" ? null : "Only error rules and output checks go under Safeguards.";
  if (port === "filters") return t.family === "filter" ? null : "Only cleaning filters can be connected below a backup command.";
  if (f.family === "filter") return t.family === "filter" ? null : "A filter can only be followed by another filter.";
  if (f.family === "guard") return t.family === "guard" ? null : "A safeguard can only be followed by another safeguard.";
  if (from.kind === "template") return to.kind === "login" ? null : "The session starts with a Login node.";
  if (t.family !== "session") {
    return t.family === "filter"
      ? "Connect filters to a backup command's bottom (Filters) port."
      : "Connect safeguards to the Template node's bottom (Safeguards) port.";
  }
  const next = SESSION_NEXT[from.kind] ?? [];
  if (next.includes(to.kind)) return null;
  if (from.kind === "exit") return "Exit ends the session; nothing can follow it.";
  if (to.kind === "login") return "Login comes first, right after the Template node.";
  if (to.kind === "enable") return "Enable mode comes right after Login, before setup and backup commands.";
  if (to.kind === "setup") return "Setup commands run before the backup commands, so they cannot follow one.";
  return `${t.label} cannot follow ${f.label}.`;
}

/** The node that follows `id` through `port`, if any. */
export function follow(g: Graph, id: string, port: Port): AnyNode | undefined {
  const e = g.edges.find((x) => x.from === id && x.port === port);
  return e && g.nodes.find((n) => n.id === e.to);
}

/**
 * Checks a connection. Returns why it is not allowed, or null when it is.
 * Connecting replaces the edge already leaving the port and the one already
 * entering the target, so chains stay chains.
 */
export function canConnect(g: Graph, from: string, port: Port, to: string): string | null {
  const a = g.nodes.find((n) => n.id === from);
  const b = g.nodes.find((n) => n.id === to);
  if (!a || !b) return "That node no longer exists.";
  if (a.id === b.id) return "A node cannot be connected to itself.";
  const why = allowed(a, port, b);
  if (why) return why;
  // Following the chain from the target must not lead back (a loop).
  const seen = new Set<string>();
  for (let n: AnyNode | undefined = b; n && !seen.has(n.id); n = follow(g, n.id, "next")) {
    if (n.id === a.id) return "That would make a loop.";
    seen.add(n.id);
  }
  return null;
}

export function connect(g: Graph, from: string, port: Port, to: string): Graph {
  const edges = g.edges.filter((e) => !(e.from === from && e.port === port) && e.to !== to);
  return { ...g, edges: [...edges, { from, port, to }] };
}

export function disconnect(g: Graph, e: Edge): Graph {
  return { ...g, edges: g.edges.filter((x) => !(x.from === e.from && x.port === e.port && x.to === e.to)) };
}

/** Removes a node, joining its neighbours when the result is allowed. */
export function removeNode(g: Graph, id: string): Graph {
  const into = g.edges.find((e) => e.to === id);
  const out = g.edges.find((e) => e.from === id && e.port === "next");
  let next: Graph = { nodes: g.nodes.filter((n) => n.id !== id), edges: g.edges.filter((e) => e.from !== id && e.to !== id) };
  if (into && out && canConnect(next, into.from, into.port, out.to) === null) next = connect(next, into.from, into.port, out.to);
  return next;
}

let seq = 0;
export function newId(kind: Kind): string {
  seq += 1;
  return `${kind}-${Date.now().toString(36)}-${seq}`;
}

/**
 * Adds a node of `kind` after the selected node when it fits there, or else
 * where it belongs in its chain (Enable right after Login, a setup command
 * after the other setup commands, and so on). Used when a palette item is
 * clicked rather than dragged. Existing connections are never cut.
 */
export function insertNode(g: Graph, kind: Kind, after?: string): { graph: Graph; id: string } {
  const node = { id: newId(kind), kind, x: 0, y: 0, data: defaults(kind) } as AnyNode;
  let graph: Graph = { ...g, nodes: [...g.nodes, node] };
  const fits = (from: AnyNode, port: Port): boolean => {
    if (canConnect(graph, from.id, port, node.id) !== null) return false;
    const old = follow(graph, from.id, port);
    return !old || canConnect(graph, node.id, "next", old.id) === null;
  };
  const place = (from: AnyNode, port: Port) => {
    const old = follow(graph, from.id, port);
    graph = connect(graph, from.id, port, node.id);
    if (old) graph = connect(graph, node.id, "next", old.id);
    const side = outputSide(from.kind, port);
    node.x = from.x + (side === "right" ? COL : 0);
    node.y = from.y + (side === "bottom" ? ROW : 0);
    return { graph: shiftFollowers(graph, node.id), id: node.id };
  };
  /** The last place in a chain where the node fits. */
  const lastFit = (start: AnyNode, port: Port) => {
    let best: { from: AnyNode; port: Port } | undefined = fits(start, port) ? { from: start, port } : undefined;
    const seen = new Set<string>([node.id]);
    for (let n = follow(graph, start.id, port); n && !seen.has(n.id); n = follow(graph, n.id, "next")) {
      seen.add(n.id);
      if (fits(n, "next")) best = { from: n, port: "next" };
    }
    return best;
  };

  const root = g.nodes.find((n) => n.kind === "template");
  const sel = after ? g.nodes.find((n) => n.id === after) : undefined;
  const fam = KINDS[kind].family;
  let spot: { from: AnyNode; port: Port } | undefined;
  if (fam === "filter") {
    // A filter goes at the end of the selected command's filters, or right
    // after the selected filter.
    if (sel?.kind === "command") spot = lastFit(sel, "filters");
    else if (sel && KINDS[sel.kind].family === "filter" && fits(sel, "next")) spot = { from: sel, port: "next" };
  } else {
    if (sel && fits(sel, "next")) spot = { from: sel, port: "next" };
    else if (root && fam === "session") spot = lastFit(root, "next");
    else if (root && fam === "guard") spot = lastFit(root, "safeguards");
  }
  if (spot) return place(spot.from, spot.port);
  // Nowhere it fits: leave it unconnected below everything else.
  node.x = 0;
  node.y = Math.max(0, ...g.nodes.map((n) => n.y)) + ROW + 40;
  return { graph, id: node.id };
}

/** After an insert, pushes the rest of the chain along so nothing overlaps. */
function shiftFollowers(g: Graph, inserted: string): Graph {
  const ins = g.nodes.find((n) => n.id === inserted)!;
  const vertical = outputSide(ins.kind, "next") === "bottom";
  const moves = new Map<string, Pt>();
  let prev: Pt = { x: ins.x, y: ins.y };
  const seen = new Set<string>([inserted]);
  for (let n = follow(g, inserted, "next"); n && !seen.has(n.id); n = follow(g, n.id, "next")) {
    seen.add(n.id);
    const want = vertical ? { x: prev.x, y: Math.max(n.y, prev.y + ROW) } : { x: Math.max(n.x, prev.x + COL), y: prev.y };
    if (want.x === n.x && want.y === n.y) break;
    moves.set(n.id, { x: want.x - n.x, y: want.y - n.y });
    // A command's filters hang below it and move with it.
    const fseen = new Set<string>();
    for (let f = follow(g, n.id, "filters"); f && !fseen.has(f.id); f = follow(g, f.id, "next")) {
      fseen.add(f.id);
      moves.set(f.id, { x: want.x - n.x, y: want.y - n.y });
    }
    prev = want;
  }
  if (!moves.size) return g;
  return { ...g, nodes: g.nodes.map((n) => (moves.has(n.id) ? { ...n, x: n.x + moves.get(n.id)!.x, y: n.y + moves.get(n.id)!.y } : n)) };
}

/* ------------------------------------------------------------------ */
/* Graph → document                                                    */
/* ------------------------------------------------------------------ */

/** A field path in the document and the node (and field) that set it. */
export type PathRef = { path: string; node: string; field?: string };
/** A structural problem found before the document is checked. */
export type Issue = { node?: string; field?: string; message: string };

export type Compiled = { doc: Doc; paths: PathRef[]; issues: Issue[] };

/**
 * Splits one-per-line patterns. Whitespace inside and around a pattern is
 * kept, because it is part of the regular expression; only empty lines go.
 */
export function lines(s: string): string[] {
  return s
    .split("\n")
    .map((x) => x.replace(/\r$/, ""))
    .filter((x) => x !== "");
}

function chain(g: Graph, from: string, port: Port, seen: Set<string>): AnyNode[] {
  const out: AnyNode[] = [];
  for (let n = follow(g, from, port); n && !seen.has(n.id); n = follow(g, n.id, "next")) {
    seen.add(n.id);
    out.push(n);
  }
  return out;
}

export function compile(g: Graph): Compiled {
  const paths: PathRef[] = [];
  const issues: Issue[] = [];
  const root = g.nodes.find((n): n is GNode<"template"> => n.kind === "template");
  const spec: Spec = { vendor: "", prompt: "", commands: [] };
  const doc: Doc = { apiVersion: API_VERSION, kind: "Template", metadata: { name: "" }, spec };
  if (!root) return { doc, paths, issues: [{ message: "The Template node is missing; start a new template." }] };

  const r = root.data;
  doc.metadata.name = r.name.trim();
  if (r.description.trim()) doc.metadata.description = r.description.trim();
  spec.vendor = r.vendor.trim();
  const platforms = r.platforms
    .split(",")
    .map((x) => x.trim())
    .filter(Boolean);
  if (platforms.length) spec.platforms = platforms;
  paths.push(
    { path: "metadata.name", node: root.id, field: "name" },
    { path: "metadata.description", node: root.id, field: "description" },
    { path: "metadata", node: root.id },
    { path: "apiVersion", node: root.id },
    { path: "kind", node: root.id },
    { path: "spec.vendor", node: root.id, field: "vendor" },
    { path: "spec.platforms", node: root.id, field: "platforms" },
    { path: "spec.commentPrefix", node: root.id, field: "commentPrefix" },
  );

  const seen = new Set<string>([root.id]);
  const session = chain(g, root.id, "next", seen);
  let hasLogin = false;
  for (const n of session) {
    switch (n.kind) {
      case "login":
        hasLogin = true;
        spec.prompt = n.data.prompt;
        paths.push({ path: "spec.prompt", node: n.id, field: "prompt" });
        break;
      case "enable":
        spec.enable = { when: n.data.when, send: n.data.send.trim() };
        if (n.data.expect) spec.enable.expect = n.data.expect;
        paths.push(
          { path: "spec.enable.when", node: n.id, field: "when" },
          { path: "spec.enable.send", node: n.id, field: "send" },
          { path: "spec.enable.expect", node: n.id, field: "expect" },
          { path: "spec.enable", node: n.id },
        );
        break;
      case "setup":
        spec.setup = [...(spec.setup ?? []), n.data.run.trim()];
        paths.push({ path: `spec.setup[${spec.setup.length - 1}]`, node: n.id, field: "run" });
        if (!n.data.run.trim()) issues.push({ node: n.id, field: "run", message: "Enter the command to run, or delete this node." });
        break;
      case "command": {
        const i = spec.commands.length;
        const base = `spec.commands[${i}]`;
        const cmd: S["TemplateCommand"] = { run: n.data.run.trim() };
        if (n.data.comment) cmd.comment = true;
        paths.push({ path: `${base}.run`, node: n.id, field: "run" }, { path: `${base}.comment`, node: n.id, field: "comment" }, { path: base, node: n.id });
        const filters: Filter[] = [];
        for (const f of chain(g, n.id, "filters", seen)) {
          const fp = `${base}.filters[${filters.length}]`;
          filters.push(compileFilter(f, fp, paths, issues));
        }
        if (filters.length) cmd.filters = filters;
        spec.commands.push(cmd);
        break;
      }
      case "exit":
        spec.exit = n.data.run.trim();
        paths.push({ path: "spec.exit", node: n.id, field: "run" });
        break;
    }
  }
  if (!hasLogin) issues.push({ node: root.id, message: "Connect a Login node to the Template's Session port (right side); it says how to recognize the device's prompt." });
  if (!spec.commands.length) {
    const last = session[session.length - 1] ?? root;
    issues.push({ node: last.id, message: "Add at least one Backup command after Login, such as show running-config." });
  }
  if (r.commentPrefix) spec.commentPrefix = r.commentPrefix;

  const checks: AnyNode[] = [];
  for (const n of chain(g, root.id, "safeguards", seen)) {
    if (n.kind === "error") {
      spec.errors = [...(spec.errors ?? []), { match: n.data.match, class: n.data.class }];
      const p = `spec.errors[${spec.errors.length - 1}]`;
      paths.push({ path: `${p}.match`, node: n.id, field: "match" }, { path: `${p}.class`, node: n.id, field: "class" }, { path: p, node: n.id });
    } else if (n.kind === "check") {
      checks.push(n);
      if (checks.length > 1) {
        issues.push({ node: n.id, message: "Only one Output check is allowed; merge its settings into the first one." });
        continue;
      }
      const c: NonNullable<Spec["checks"]> = {};
      const min = n.data.minBytes.trim();
      if (min !== "") {
        if (/^\d+$/.test(min)) c.minBytes = Number(min);
        else issues.push({ node: n.id, field: "minBytes", message: "Enter a whole number of bytes." });
      }
      if (n.data.mustMatch) c.mustMatch = n.data.mustMatch;
      if (c.minBytes != null || c.mustMatch) spec.checks = c;
      paths.push({ path: "spec.checks.minBytes", node: n.id, field: "minBytes" }, { path: "spec.checks.mustMatch", node: n.id, field: "mustMatch" }, { path: "spec.checks", node: n.id });
    }
  }

  for (const n of g.nodes) {
    if (!seen.has(n.id)) issues.push({ node: n.id, message: "Not connected, so it is not part of the template. Connect it or delete it." });
  }
  return { doc, paths, issues };
}

function compileFilter(f: AnyNode, fp: string, paths: PathRef[], issues: Issue[]): Filter {
  paths.push({ path: fp, node: f.id });
  switch (f.kind) {
    case "dropLines": {
      const p = lines(f.data.patterns);
      paths.push({ path: `${fp}.dropLines`, node: f.id, field: "patterns" });
      if (!p.length) issues.push({ node: f.id, field: "patterns", message: "Enter at least one pattern, one per line." });
      return { dropLines: p };
    }
    case "dropUntil":
      paths.push({ path: `${fp}.dropUntil`, node: f.id, field: "pattern" });
      if (!f.data.pattern) issues.push({ node: f.id, field: "pattern", message: "Enter the pattern of the first line to keep." });
      return { dropUntil: f.data.pattern };
    case "dropAfter":
      paths.push({ path: `${fp}.dropAfter`, node: f.id, field: "pattern" });
      if (!f.data.pattern) issues.push({ node: f.id, field: "pattern", message: "Enter the pattern of the last line to keep." });
      return { dropAfter: f.data.pattern };
    case "replace":
      paths.push({ path: `${fp}.replace.pattern`, node: f.id, field: "pattern" }, { path: `${fp}.replace.with`, node: f.id, field: "with" });
      return { replace: { pattern: f.data.pattern, with: f.data.with } };
    case "maskSecrets": {
      const m: NonNullable<Filter["maskSecrets"]> = {};
      if (f.data.preset) m.preset = f.data.preset;
      const p = lines(f.data.patterns);
      if (p.length) m.patterns = p;
      paths.push({ path: `${fp}.maskSecrets.preset`, node: f.id, field: "preset" }, { path: `${fp}.maskSecrets.patterns`, node: f.id, field: "patterns" }, { path: `${fp}.maskSecrets`, node: f.id });
      return { maskSecrets: m };
    }
    default:
      return {};
  }
}

/**
 * Finds the node (and field) responsible for a document path from a
 * validation problem, using the longest matching path.
 */
export function locate(paths: PathRef[], path: string): PathRef | undefined {
  let best: PathRef | undefined;
  for (const p of paths) {
    const hit = path === p.path || path.startsWith(p.path + ".") || path.startsWith(p.path + "[");
    if (hit && (!best || p.path.length > best.path.length)) best = p;
  }
  return best;
}

/* ------------------------------------------------------------------ */
/* Document → graph                                                    */
/* ------------------------------------------------------------------ */

export const NODE_W = 216;
export const NODE_H = 66;
export const COL = 268;
export const ROW = 104;

export function decompile(doc: Doc): Graph {
  const nodes: AnyNode[] = [];
  const edges: Edge[] = [];
  const s = doc.spec ?? ({} as Spec);
  const add = <K extends Kind>(kind: K, data: NodeData[K]): string => {
    const id = newId(kind);
    nodes.push({ id, kind, x: 0, y: 0, data } as AnyNode);
    return id;
  };
  const root = add(
    "template",
    {
      name: doc.metadata?.name ?? "",
      description: doc.metadata?.description ?? "",
      vendor: s.vendor ?? "",
      platforms: (s.platforms ?? []).join(", "),
      commentPrefix: s.commentPrefix ?? "",
    },
  );

  let prev = root;
  const step = <K extends Kind>(kind: K, data: NodeData[K]): string => {
    const id = add(kind, data);
    edges.push({ from: prev, port: "next", to: id });
    prev = id;
    return id;
  };
  step("login", { prompt: s.prompt ?? "" });
  if (s.enable) step("enable", { when: s.enable.when ?? "", send: s.enable.send ?? "", expect: s.enable.expect ?? "" });
  for (const run of s.setup ?? []) step("setup", { run });
  for (const c of s.commands ?? []) {
    const id = step("command", { run: c.run ?? "", comment: !!c.comment });
    let fprev = id;
    let port: Port = "filters";
    for (const f of c.filters ?? []) {
      const fid = decompileFilter(f, add);
      edges.push({ from: fprev, port, to: fid });
      fprev = fid;
      port = "next";
    }
  }
  if (s.exit) step("exit", { run: s.exit });

  let gprev = root;
  let gport: Port = "safeguards";
  const guard = <K extends Kind>(kind: K, data: NodeData[K]) => {
    const id = add(kind, data);
    edges.push({ from: gprev, port: gport, to: id });
    gprev = id;
    gport = "next";
  };
  for (const e of s.errors ?? []) guard("error", { match: e.match ?? "", class: e.class ?? "" });
  if (s.checks && (s.checks.minBytes != null || s.checks.mustMatch)) guard("check", { minBytes: s.checks.minBytes != null ? String(s.checks.minBytes) : "", mustMatch: s.checks.mustMatch ?? "" });
  return arrange({ nodes, edges });
}

function decompileFilter(f: Filter, add: <K extends Kind>(kind: K, data: NodeData[K]) => string): string {
  if (f.dropLines) return add("dropLines", { patterns: f.dropLines.join("\n") });
  if (f.dropUntil) return add("dropUntil", { pattern: f.dropUntil });
  if (f.dropAfter) return add("dropAfter", { pattern: f.dropAfter });
  if (f.replace) return add("replace", { pattern: f.replace.pattern ?? "", with: f.replace.with ?? "" });
  if (f.maskSecrets) return add("maskSecrets", { preset: f.maskSecrets.preset ?? "", patterns: (f.maskSecrets.patterns ?? []).join("\n") });
  return add("dropLines", { patterns: "" });
}

/**
 * Lays the graph out from its connections: the session left to right, each
 * command's filters below it, the safeguards in a row underneath, and
 * unconnected nodes at the bottom.
 */
export function arrange(g: Graph): Graph {
  const pos = new Map<string, Pt>();
  const root = g.nodes.find((n) => n.kind === "template");
  let depth = 0;
  if (root) {
    pos.set(root.id, { x: 0, y: 0 });
    let col = 1;
    const seen = new Set<string>([root.id]);
    for (let n = follow(g, root.id, "next"); n && !seen.has(n.id); n = follow(g, n.id, "next")) {
      seen.add(n.id);
      pos.set(n.id, { x: col * COL, y: 0 });
      let row = 1;
      for (let f = follow(g, n.id, "filters"); f && !seen.has(f.id); f = follow(g, f.id, "next")) {
        seen.add(f.id);
        pos.set(f.id, { x: col * COL, y: row * ROW });
        depth = Math.max(depth, row);
        row += 1;
      }
      col += 1;
    }
    col = 1;
    const gy = (depth + 1) * ROW + 24;
    for (let n = follow(g, root.id, "safeguards"); n && !seen.has(n.id); n = follow(g, n.id, "next")) {
      seen.add(n.id);
      pos.set(n.id, { x: col * COL, y: gy });
      col += 1;
    }
  }
  const bottom = Math.max(0, ...[...pos.values()].map((p) => p.y));
  let loose = 0;
  return {
    ...g,
    nodes: g.nodes.map((n) => {
      const p = pos.get(n.id) ?? { x: (loose++ % 6) * COL, y: bottom + ROW + 40 + Math.floor((loose - 1) / 6) * ROW };
      return { ...n, ...p };
    }),
  };
}

/** The graph for a brand-new template: Template → Login → one command. */
export function starter(): Graph {
  return decompile({
    apiVersion: API_VERSION,
    kind: "Template",
    metadata: { name: "" },
    spec: { vendor: "", prompt: defaults("login").prompt, setup: ["terminal length 0"], commands: [{ run: "show running-config" }], exit: "exit" },
  });
}

/* ------------------------------------------------------------------ */
/* Document → YAML                                                     */
/* ------------------------------------------------------------------ */

const PLAIN = /^[A-Za-z_/][\w .,/()+@=-]*$/;
const RESERVED = /^(true|false|yes|no|on|off|y|n|null|~)$/i;

/** Quotes a string for YAML only when it needs it. */
export function yamlString(s: string): string {
  if (s === "") return "''";
  // Control characters and line breaks need escapes, which only
  // double-quoted YAML has; JSON strings are valid double-quoted YAML.
  // eslint-disable-next-line no-control-regex
  if (/[\u0000-\u001f\u007f]/.test(s)) return JSON.stringify(s);
  if (PLAIN.test(s) && !RESERVED.test(s) && !s.endsWith(" ") && !s.includes(" #") && !s.includes(": ")) return s;
  return `'${s.replace(/'/g, "''")}'`;
}

function list(out: string[], indent: string, items: string[]) {
  for (const it of items) out.push(`${indent}- ${yamlString(it)}`);
}

/** Writes a template document in the layout the built-in templates use. */
export function toYAML(doc: Doc): string {
  const o: string[] = [];
  const s = doc.spec;
  o.push(`apiVersion: ${yamlString(doc.apiVersion || API_VERSION)}`);
  o.push(`kind: ${yamlString(doc.kind || "Template")}`);
  o.push("metadata:");
  o.push(`  name: ${yamlString(doc.metadata.name)}`);
  if (doc.metadata.description) o.push(`  description: ${yamlString(doc.metadata.description)}`);
  o.push("spec:");
  o.push(`  vendor: ${yamlString(s.vendor)}`);
  if (s.platforms?.length) {
    o.push(s.platforms.every((p) => PLAIN.test(p) && !p.includes(",") && !RESERVED.test(p)) ? `  platforms: [${s.platforms.join(", ")}]` : "  platforms:");
    if (!o[o.length - 1].includes("[")) list(o, "    ", s.platforms);
  }
  o.push(`  prompt: ${yamlString(s.prompt)}`);
  if (s.enable) {
    o.push("  enable:");
    o.push(`    when: ${yamlString(s.enable.when)}`);
    o.push(`    send: ${yamlString(s.enable.send)}`);
    if (s.enable.expect) o.push(`    expect: ${yamlString(s.enable.expect)}`);
  }
  if (s.setup?.length) {
    o.push("  setup:");
    list(o, "    ", s.setup);
  }
  o.push(s.commands.length ? "  commands:" : "  commands: []");
  for (const c of s.commands) {
    o.push(`    - run: ${yamlString(c.run)}`);
    if (c.comment) o.push("      comment: true");
    if (c.filters?.length) {
      o.push("      filters:");
      for (const f of c.filters) {
        if (f.dropLines) {
          o.push(f.dropLines.length ? "        - dropLines:" : "        - dropLines: []");
          list(o, "            ", f.dropLines);
        } else if (f.dropUntil != null) o.push(`        - dropUntil: ${yamlString(f.dropUntil)}`);
        else if (f.dropAfter != null) o.push(`        - dropAfter: ${yamlString(f.dropAfter)}`);
        else if (f.replace) {
          o.push("        - replace:");
          o.push(`            pattern: ${yamlString(f.replace.pattern)}`);
          o.push(`            with: ${yamlString(f.replace.with)}`);
        } else if (f.maskSecrets) {
          const m = f.maskSecrets;
          if (!m.preset && !m.patterns?.length) o.push("        - maskSecrets: {}");
          else o.push("        - maskSecrets:");
          if (m.preset) o.push(`            preset: ${yamlString(m.preset)}`);
          if (m.patterns?.length) {
            o.push("            patterns:");
            list(o, "              ", m.patterns);
          }
        } else o.push("        - {}");
      }
    }
  }
  if (s.errors?.length) {
    o.push("  errors:");
    for (const e of s.errors) {
      o.push(`    - match: ${yamlString(e.match)}`);
      o.push(`      class: ${yamlString(e.class)}`);
    }
  }
  if (s.exit) o.push(`  exit: ${yamlString(s.exit)}`);
  if (s.commentPrefix) o.push(`  commentPrefix: ${yamlString(s.commentPrefix)}`);
  if (s.checks && (s.checks.minBytes != null || s.checks.mustMatch)) {
    o.push("  checks:");
    if (s.checks.minBytes != null) o.push(`    minBytes: ${s.checks.minBytes}`);
    if (s.checks.mustMatch) o.push(`    mustMatch: ${yamlString(s.checks.mustMatch)}`);
  }
  return o.join("\n") + "\n";
}

/** Renames a template in YAML text, keeping everything else as written. */
export function renameYAML(yaml: string, from: string, to: string): string {
  const re = new RegExp(`^(\\s+name:\\s*)(['"]?)${from.replace(/[.*+?^${}()|[\]\\]/g, "\\$&")}\\2(\\s*(#.*)?)$`, "m");
  return yaml.replace(re, (_m, pre: string, _q: string, post: string) => `${pre}${yamlString(to)}${post}`);
}

/* ------------------------------------------------------------------ */
/* Edge geometry                                                       */
/* ------------------------------------------------------------------ */

export type Pt = { x: number; y: number };

export function portPoint(n: AnyNode, side: Side): Pt {
  switch (side) {
    case "left":
      return { x: n.x, y: n.y + NODE_H / 2 };
    case "right":
      return { x: n.x + NODE_W, y: n.y + NODE_H / 2 };
    case "top":
      return { x: n.x + NODE_W / 2, y: n.y };
    case "bottom":
      return { x: n.x + NODE_W / 2, y: n.y + NODE_H };
  }
}

const DIR: Record<Side, Pt> = { left: { x: -1, y: 0 }, right: { x: 1, y: 0 }, top: { x: 0, y: -1 }, bottom: { x: 0, y: 1 } };

/**
 * The curve of an edge leaving through side a and entering through side b:
 * an SVG path and its midpoint (for the edge's delete button).
 */
export function edgeCurve(p1: Pt, a: Side, p2: Pt, b: Side): { d: string; mid: Pt } {
  const k = Math.max(36, Math.hypot(p2.x - p1.x, p2.y - p1.y) / 2.4);
  const c1 = { x: p1.x + DIR[a].x * k, y: p1.y + DIR[a].y * k };
  const c2 = { x: p2.x + DIR[b].x * k, y: p2.y + DIR[b].y * k };
  return {
    d: `M${p1.x},${p1.y} C${c1.x},${c1.y} ${c2.x},${c2.y} ${p2.x},${p2.y}`,
    mid: { x: (p1.x + 3 * c1.x + 3 * c2.x + p2.x) / 8, y: (p1.y + 3 * c1.y + 3 * c2.y + p2.y) / 8 },
  };
}

export function outputSide(kind: Kind, port: Port): Side {
  return KINDS[kind].outputs.find((o) => o.port === port)?.side ?? "right";
}
