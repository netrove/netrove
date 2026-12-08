import { describe, expect, it } from "vitest";
import {
  arrange,
  canConnect,
  compile,
  connect,
  decompile,
  follow,
  insertNode,
  locate,
  removeNode,
  renameYAML,
  starter,
  toYAML,
  yamlString,
  type AnyNode,
  type Doc,
  type Graph,
} from "./templateGraph";

// The built-in cisco-ios template as the API returns its definition.
const ciscoIOS: Doc = {
  apiVersion: "netrove.io/v1alpha1",
  kind: "Template",
  metadata: { name: "cisco-ios", description: "Cisco IOS and IOS-XE routers and switches" },
  spec: {
    vendor: "Cisco",
    platforms: ["IOS", "IOS-XE"],
    prompt: "(?m)^[\\w.@()/:+-]+[#>]\\s?$",
    enable: { when: ">\\s?$", send: "enable", expect: "[Pp]assword:\\s?$" },
    setup: ["terminal length 0", "terminal width 0"],
    commands: [
      {
        run: "show version",
        comment: true,
        filters: [{ dropAfter: "^Configuration register" }, { dropLines: ["uptime is", "^System returned to ROM", "^# Exported by "] }],
      },
      { run: "show inventory", comment: true },
      {
        run: "show running-config",
        filters: [{ dropUntil: "^(version |!|Current configuration)" }, { dropLines: ["^Building configuration"] }, { maskSecrets: { preset: "cisco" } }],
      },
    ],
    errors: [
      { match: "% Invalid input detected", class: "COMMAND_REJECTED" },
      { match: "(?i)% ?Authorization failed|Command authorization failed", class: "AUTHZ_DENIED" },
    ],
    exit: "exit",
    checks: { minBytes: 100, mustMatch: "^end$" },
  },
};

const byKind = (g: Graph, kind: AnyNode["kind"]) => g.nodes.filter((n) => n.kind === kind);

describe("template graph", () => {
  it("round-trips a document through the graph", () => {
    const g = decompile(ciscoIOS);
    expect(byKind(g, "command")).toHaveLength(3);
    expect(byKind(g, "dropLines")).toHaveLength(2);
    const { doc, issues } = compile(g);
    expect(issues).toEqual([]);
    expect(doc).toEqual(ciscoIOS);
  });

  it("lays chains out without overlapping nodes", () => {
    const g = decompile(ciscoIOS);
    const seen = new Set(g.nodes.map((n) => `${n.x},${n.y}`));
    expect(seen.size).toBe(g.nodes.length);
    const root = byKind(g, "template")[0];
    const login = follow(g, root.id, "next")!;
    expect(login.kind).toBe("login");
    expect(login.y).toBe(root.y);
    const cmd = byKind(g, "command")[0];
    expect(follow(g, cmd.id, "filters")!.x).toBe(cmd.x);
  });

  it("only allows connections in session order", () => {
    const g = decompile(ciscoIOS);
    const [cmd] = byKind(g, "command");
    const [setup] = byKind(g, "setup");
    const [login] = byKind(g, "login");
    const [mask] = byKind(g, "maskSecrets");
    const [err] = byKind(g, "error");
    expect(canConnect(g, cmd.id, "next", setup.id)).toMatch(/Setup commands run before/);
    expect(canConnect(g, cmd.id, "next", login.id)).toMatch(/Login comes first/);
    expect(canConnect(g, cmd.id, "next", mask.id)).toMatch(/Filters/);
    expect(canConnect(g, cmd.id, "filters", err.id)).toMatch(/Only cleaning filters/);
    expect(canConnect(g, cmd.id, "next", cmd.id)).toMatch(/itself/);
    const [s1, s2] = byKind(g, "setup");
    expect(canConnect(g, s2.id, "next", s1.id)).toMatch(/loop/);
  });

  it("reports nodes that are not connected and a missing login", () => {
    let g = starter();
    const [login] = byKind(g, "login");
    const root = byKind(g, "template")[0];
    g = { ...g, edges: g.edges.filter((e) => e.from !== root.id) };
    const { issues } = compile(g);
    expect(issues.map((i) => i.message).join("\n")).toMatch(/Connect a Login node/);
    expect(issues.some((i) => i.node === login.id && /Not connected/.test(i.message))).toBe(true);
  });

  it("removing a node joins its neighbours", () => {
    const g = decompile(ciscoIOS);
    const [, setup2] = byKind(g, "setup");
    const g2 = removeNode(g, setup2.id);
    const [setup1] = byKind(g2, "setup");
    expect(follow(g2, setup1.id, "next")!.kind).toBe("command");
    expect(compile(g2).doc.spec.setup).toEqual(["terminal length 0"]);
  });

  it("inserts clicked palette nodes where they belong", () => {
    let g = starter();
    const root = byKind(g, "template")[0];
    // Enable goes right after Login, whatever is selected.
    const cmd = byKind(g, "command")[0];
    ({ graph: g } = insertNode(g, "enable", cmd.id));
    expect(follow(g, follow(g, root.id, "next")!.id, "next")!.kind).toBe("enable");
    // A filter with a command selected goes under that command.
    const r = insertNode(g, "dropLines", cmd.id);
    g = r.graph;
    expect(follow(g, cmd.id, "filters")!.id).toBe(r.id);
    // Another command goes after the last command, before Exit.
    ({ graph: g } = insertNode(g, "command"));
    const runs = compile(g).doc.spec;
    expect(runs.commands).toHaveLength(2);
    expect(runs.exit).toBe("exit");
    expect(compile(g).issues.filter((i) => /Not connected/.test(i.message))).toEqual([]);
  });

  it("re-arranges after edits", () => {
    let g = decompile(ciscoIOS);
    g = { ...g, nodes: g.nodes.map((n) => ({ ...n, x: 5, y: 5 })) };
    g = arrange(g);
    expect(new Set(g.nodes.map((n) => `${n.x},${n.y}`)).size).toBe(g.nodes.length);
  });

  it("maps problem paths to the node and field that caused them", () => {
    const g = decompile(ciscoIOS);
    const { paths } = compile(g);
    const third = byKind(g, "command")[2];
    const mask = byKind(g, "maskSecrets")[0];
    expect(locate(paths, "spec.commands[2].run")).toMatchObject({ node: third.id, field: "run" });
    expect(locate(paths, "spec.commands[2].filters[2].maskSecrets.patterns[0]")).toMatchObject({ node: mask.id, field: "patterns" });
    expect(locate(paths, "spec.prompt")?.field).toBe("prompt");
  });

  it("connect replaces the edges already on both ends", () => {
    const g = starter();
    const [login] = byKind(g, "login");
    const [cmd] = byKind(g, "command");
    const g2 = connect(g, login.id, "next", cmd.id);
    expect(g2.edges.filter((e) => e.to === cmd.id)).toHaveLength(1);
    expect(follow(g2, login.id, "next")!.id).toBe(cmd.id);
  });
});

describe("YAML output", () => {
  it("quotes only what needs quoting", () => {
    expect(yamlString("show running-config")).toBe("show running-config");
    expect(yamlString("terminal length 0")).toBe("terminal length 0");
    expect(yamlString("^end$")).toBe("'^end$'");
    expect(yamlString("it's")).toBe("'it''s'");
    expect(yamlString("yes")).toBe("'yes'");
    expect(yamlString("100")).toBe("'100'");
    expect(yamlString("a: b")).toBe("'a: b'");
    expect(yamlString("!")).toBe("'!'");
    expect(yamlString("")).toBe("''");
    expect(yamlString("a\tb")).toBe('"a\\tb"');
  });

  it("writes the document in the built-in layout", () => {
    expect(toYAML(ciscoIOS)).toBe(`apiVersion: netrove.io/v1alpha1
kind: Template
metadata:
  name: cisco-ios
  description: Cisco IOS and IOS-XE routers and switches
spec:
  vendor: Cisco
  platforms: [IOS, IOS-XE]
  prompt: '(?m)^[\\w.@()/:+-]+[#>]\\s?$'
  enable:
    when: '>\\s?$'
    send: enable
    expect: '[Pp]assword:\\s?$'
  setup:
    - terminal length 0
    - terminal width 0
  commands:
    - run: show version
      comment: true
      filters:
        - dropAfter: '^Configuration register'
        - dropLines:
            - uptime is
            - '^System returned to ROM'
            - '^# Exported by '
    - run: show inventory
      comment: true
    - run: show running-config
      filters:
        - dropUntil: '^(version |!|Current configuration)'
        - dropLines:
            - '^Building configuration'
        - maskSecrets:
            preset: cisco
  errors:
    - match: '% Invalid input detected'
      class: COMMAND_REJECTED
    - match: '(?i)% ?Authorization failed|Command authorization failed'
      class: AUTHZ_DENIED
  exit: exit
  checks:
    minBytes: 100
    mustMatch: '^end$'
`);
  });

  it("renames a template without touching the rest", () => {
    const src = "metadata:\n  name: cisco-ios # base\nspec:\n  vendor: Cisco # keep\n";
    expect(renameYAML(src, "cisco-ios", "cisco-ios-custom")).toBe("metadata:\n  name: cisco-ios-custom # base\nspec:\n  vendor: Cisco # keep\n");
  });
});
