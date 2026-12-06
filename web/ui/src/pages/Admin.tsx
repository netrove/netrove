import { useState, type FormEvent, type ReactNode } from "react";
import { NavLink, useParams } from "react-router";
import { api, call, type Role, type S, type User } from "../api/client";
import { useAction, useCredentials, useDevices, useOutputGroups, useScopes, useTokens, useUsers, useVersion } from "../lib/queries";
import { isAdmin, useSession } from "../lib/session";
import { loadTheme, saveTheme, type Theme } from "../lib/theme";
import { ago, labelText, parseLabels, stamp } from "../lib/format";
import { SimpleTable } from "../components/DataTable";
import { ConfirmDelete, ErrorBox, KV, Loading, Pill, Section, useFail } from "../components/ui";
import { compact, Field } from "../components/forms";

const ADMIN_PAGES: [string, string][] = [
  ["users", "Users"],
  ["scopes", "Scopes"],
  ["credentials", "Credentials"],
];
const USER_PAGES: [string, string][] = [
  ["account", "My account"],
  ["tokens", "API tokens"],
  ["appearance", "Appearance"],
  ["system", "System"],
];

export function Admin() {
  const { sub = "account" } = useParams();
  const { user } = useSession();
  const admin = isAdmin(user);
  const pages: Record<string, ReactNode> = {
    users: admin ? <Users /> : null,
    scopes: admin ? <Scopes /> : null,
    credentials: admin ? <Credentials /> : null,
    account: <Account />,
    tokens: <Tokens />,
    appearance: <Appearance />,
    system: <System />,
  };
  return (
    <>
      <h1>Admin</h1>
      <div className="adminwrap">
        <div>{pages[sub] ?? <p>This page does not exist.</p>}</div>
        <nav className="subnav" aria-label="Admin pages">
          {admin &&
            ADMIN_PAGES.map(([k, l]) => (
              <NavLink key={k} to={`/admin/${k}`}>
                {l}
              </NavLink>
            ))}
          {admin && <hr />}
          {USER_PAGES.map(([k, l]) => (
            <NavLink key={k} to={`/admin/${k}`}>
              {l}
            </NavLink>
          ))}
        </nav>
      </div>
    </>
  );
}

const ROLES: Role[] = ["viewer", "operator", "admin"];

function access(u: User): ReactNode {
  if (u.role === "admin" || u.allDevices) return "all devices";
  if (!u.scopes?.length) return <span className="warn">no devices</span>;
  return u.scopes.join(", ");
}

function Users() {
  const users = useUsers();
  const scopes = useScopes();
  const { user: me } = useSession();
  const { run, busy } = useAction();
  const [edit, setEdit] = useState<string | null>(null);
  const [n, setN] = useState({ username: "", password: "", role: "viewer" as Role, access: "none", scopes: [] as string[] });
  const scopeNames = (scopes.data?.items ?? []).map((s) => s.metadata.name);

  const create = (e: FormEvent) => {
    e.preventDefault();
    const body: S["UserCreate"] = { username: n.username, password: n.password, role: n.role };
    if (n.role !== "admin") {
      if (n.access === "all") body.allDevices = true;
      else if (n.access === "scopes") body.scopes = n.scopes;
    }
    void run(() => call(api.POST("/users", { body })), `Added ${n.username}`, `netrove create user ${n.username} --role ${n.role}`).then(
      (u) => u && setN({ ...n, username: "", password: "" }),
    );
  };
  const update = (username: string, body: S["UserUpdate"], msg: string) =>
    run(() => call(api.PATCH("/users/{username}", { params: { path: { username } }, body })), msg);

  return (
    <>
      <Section title="Users" cli="netrove get users">
        <ErrorBox error={users.error} />
        {users.isPending ? (
          <Loading />
        ) : (
          <SimpleTable
            heads={["User", "Role", "Sees", "State", "Last login", "Created", ""]}
            rows={(users.data?.items ?? []).map((u) => [
              <b>{u.username}</b>,
              u.role,
              access(u),
              u.disabled ? <Pill tone="mute">Disabled</Pill> : <Pill tone="ok">Active</Pill>,
              ago(u.lastLoginAt),
              ago(u.createdAt),
              u.username === me.username ? (
                <span className="mute">you</span>
              ) : (
                <button className="link" onClick={() => setEdit(edit === u.username ? null : u.username)}>
                  {edit === u.username ? "Close" : "Edit"}
                </button>
              ),
            ])}
          />
        )}
        {edit && users.data && (
          <EditUser key={edit} u={users.data.items.find((x) => x.username === edit)!} scopes={scopeNames} busy={busy} update={update} onDeleted={() => setEdit(null)} />
        )}
      </Section>
      <Section title="Add a user" open={false}>
        <form className="grid" onSubmit={create}>
          <Field label="Username">
            <input value={n.username} onChange={(e) => setN({ ...n, username: e.target.value })} required autoComplete="off" />
          </Field>
          <Field label="Password (at least 12 characters)">
            <input type="password" value={n.password} onChange={(e) => setN({ ...n, password: e.target.value })} required minLength={12} autoComplete="new-password" />
          </Field>
          <label>
            Role
            <select value={n.role} onChange={(e) => setN({ ...n, role: e.target.value as Role })}>
              {ROLES.map((r) => (
                <option key={r}>{r}</option>
              ))}
            </select>
          </label>
          {n.role !== "admin" && (
            <label>
              Sees
              <select value={n.access} onChange={(e) => setN({ ...n, access: e.target.value })}>
                <option value="none">No devices yet</option>
                <option value="all">All devices</option>
                <option value="scopes">Devices of scopes…</option>
              </select>
            </label>
          )}
          {n.role !== "admin" && n.access === "scopes" && (
            <ScopePicker all={scopeNames} value={n.scopes} onChange={(scopes) => setN({ ...n, scopes })} />
          )}
          <div>
            <button className="pri" disabled={busy}>
              Add user
            </button>
          </div>
        </form>
        <p className="mute">
          Viewers read configurations and status. Operators can also run backups and manage devices. Admins can also manage credentials, settings and
          users, and always see every device.
        </p>
      </Section>
    </>
  );
}

function ScopePicker(props: { all: string[]; value: string[]; onChange: (v: string[]) => void }) {
  return (
    <div className="field wide">
      Scopes
      <div className="toolbar" style={{ marginBottom: 0 }}>
        {props.all.length === 0 && <span>No scopes yet. Create one under Scopes.</span>}
        {props.all.map((s) => (
          <label key={s} style={{ color: "var(--ink)" }}>
            <input
              type="checkbox"
              checked={props.value.includes(s)}
              onChange={(e) => props.onChange(e.target.checked ? [...props.value, s] : props.value.filter((x) => x !== s))}
            />
            {s}
          </label>
        ))}
      </div>
    </div>
  );
}

function EditUser(props: {
  u: User;
  scopes: string[];
  busy: boolean;
  update: (u: string, b: S["UserUpdate"], msg: string) => Promise<unknown>;
  onDeleted: () => void;
}) {
  const { u } = props;
  const { run, busy } = useAction();
  const [role, setRole] = useState<Role>(u.role);
  const [acc, setAcc] = useState(u.allDevices ? "all" : "scopes");
  const [scopes, setScopes] = useState<string[]>(u.scopes ?? []);
  const [pw, setPw] = useState("");
  const save = (e: FormEvent) => {
    e.preventDefault();
    const b: S["UserUpdate"] = { role };
    if (role !== "admin") {
      if (acc === "all") b.allDevices = true;
      else b.scopes = scopes;
    }
    void props.update(u.username, b, `Saved ${u.username}`);
  };
  return (
    <div style={{ borderTop: "1px solid var(--line)", marginTop: 12, paddingTop: 12 }}>
      <h3 style={{ margin: "0 0 8px" }}>{u.username}</h3>
      <form className="grid" onSubmit={save}>
        <label>
          Role
          <select value={role} onChange={(e) => setRole(e.target.value as Role)}>
            {ROLES.map((r) => (
              <option key={r}>{r}</option>
            ))}
          </select>
        </label>
        {role !== "admin" && (
          <label>
            Sees
            <select value={acc} onChange={(e) => setAcc(e.target.value)}>
              <option value="all">All devices</option>
              <option value="scopes">Devices of scopes</option>
            </select>
          </label>
        )}
        {role !== "admin" && acc === "scopes" && <ScopePicker all={props.scopes} value={scopes} onChange={setScopes} />}
        <div>
          <button className="pri" disabled={props.busy}>
            Save
          </button>
        </div>
      </form>
      <div className="toolbar" style={{ marginTop: 12 }}>
        <input type="password" placeholder="New password" value={pw} onChange={(e) => setPw(e.target.value)} minLength={12} autoComplete="new-password" />
        <button disabled={props.busy || pw.length < 12} onClick={() => void props.update(u.username, { password: pw }, "Password changed").then(() => setPw(""))}>
          Set password
        </button>
        <button disabled={props.busy} onClick={() => void props.update(u.username, { disabled: !u.disabled }, u.disabled ? "Enabled" : "Disabled")}>
          {u.disabled ? "Enable user" : "Disable user"}
        </button>
      </div>
      <ConfirmDelete
        name={u.username}
        label="Delete user"
        busy={busy}
        onDelete={() =>
          void run(() => call(api.DELETE("/users/{username}", { params: { path: { username: u.username } } })), `Deleted ${u.username}`).then(
            (ok) => ok && props.onDeleted(),
          )
        }
      />
    </div>
  );
}

function Scopes() {
  const scopes = useScopes();
  const outputs = useOutputGroups();
  const devices = useDevices();
  const { run, busy } = useAction();
  const fail = useFail();
  const [edit, setEdit] = useState<S["Scope"] | null>(null);
  const blank = { name: "", description: "", deviceGroups: "", labels: "", outputGroups: [] as string[] };
  const [f, setF] = useState(blank);
  const groups = [...new Set((devices.data?.items ?? []).map((d) => d.spec.group).filter((g): g is string => !!g))].sort();

  const startEdit = (s: S["Scope"] | null) => {
    setEdit(s);
    setF(
      s
        ? {
            name: s.metadata.name,
            description: s.metadata.description ?? "",
            deviceGroups: (s.spec.deviceGroups ?? []).join(", "),
            labels: labelText(s.spec.labels),
            outputGroups: s.spec.outputGroups ?? [],
          }
        : blank,
    );
  };
  const submit = (e: FormEvent) => {
    e.preventDefault();
    let labels: Record<string, string>;
    try {
      labels = parseLabels(f.labels);
    } catch (x) {
      fail(x);
      return;
    }
    const body: S["Scope"] = {
      metadata: compact({ name: f.name, description: f.description, resourceVersion: edit?.metadata.resourceVersion }),
      spec: compact({
        deviceGroups: f.deviceGroups.split(/[\s,]+/).filter(Boolean),
        labels: Object.keys(labels).length ? labels : undefined,
        outputGroups: f.outputGroups,
      }),
    };
    const p = edit
      ? run(() => call(api.PUT("/scopes/{name}", { params: { path: { name: f.name } }, body })), `Saved ${f.name}`)
      : run(() => call(api.POST("/scopes", { body })), `Added ${f.name}`);
    void p.then((ok) => ok && startEdit(null));
  };

  return (
    <>
      <Section title="Scopes" cli="netrove get scopes">
        <p className="mute">
          A scope is a slice of the devices, by device group and labels. Viewers and operators see only the devices of their scopes; devices outside
          them do not appear anywhere.
        </p>
        <ErrorBox error={scopes.error} />
        <SimpleTable
          heads={["Scope", "Device groups", "Labels", "Output groups", "Devices", "Users", ""]}
          numeric={[4]}
          empty="No scopes yet."
          rows={(scopes.data?.items ?? []).map((s) => [
            <b>{s.metadata.name}</b>,
            (s.spec.deviceGroups ?? []).join(", ") || "any",
            labelText(s.spec.labels) || "any",
            (s.spec.outputGroups ?? []).join(", ") || "any",
            s.status?.devices ?? 0,
            (s.status?.users ?? []).join(", ") || "—",
            <button className="link" onClick={() => startEdit(s)}>
              Edit
            </button>,
          ])}
        />
      </Section>
      <Section title={edit ? `Edit scope ${edit.metadata.name}` : "Add a scope"} open={!!edit} key={edit?.metadata.name ?? "new"}>
        <form className="grid" onSubmit={submit}>
          {!edit && (
            <Field label="Name">
              <input value={f.name} onChange={(e) => setF({ ...f, name: e.target.value })} required placeholder="network" />
            </Field>
          )}
          <Field label="Device groups" hint={groups.length ? `Known groups: ${groups.join(", ")}` : undefined}>
            <input value={f.deviceGroups} onChange={(e) => setF({ ...f, deviceGroups: e.target.value })} placeholder="dc-east, dc-west" />
          </Field>
          <Field label="Labels (all must match)">
            <input value={f.labels} onChange={(e) => setF({ ...f, labels: e.target.value })} placeholder="site=chicago" />
          </Field>
          <Field label="Description">
            <input value={f.description} onChange={(e) => setF({ ...f, description: e.target.value })} />
          </Field>
          <div className="field wide">
            Output groups the scope's devices may use (none checked allows any)
            <div className="toolbar" style={{ marginBottom: 0 }}>
              {(outputs.data?.items ?? []).map((o) => (
                <label key={o.metadata.name} style={{ color: "var(--ink)" }}>
                  <input
                    type="checkbox"
                    checked={f.outputGroups.includes(o.metadata.name)}
                    onChange={(e) =>
                      setF({
                        ...f,
                        outputGroups: e.target.checked ? [...f.outputGroups, o.metadata.name] : f.outputGroups.filter((x) => x !== o.metadata.name),
                      })
                    }
                  />
                  {o.metadata.name}
                </label>
              ))}
            </div>
          </div>
          <div className="toolbar">
            <button className="pri" disabled={busy}>
              {edit ? "Save" : "Add scope"}
            </button>
            {edit && (
              <button type="button" onClick={() => startEdit(null)}>
                Cancel
              </button>
            )}
          </div>
        </form>
        {edit && (
          <ConfirmDelete
            name={edit.metadata.name}
            label="Delete scope"
            busy={busy}
            onDelete={() =>
              void run(() => call(api.DELETE("/scopes/{name}", { params: { path: { name: edit.metadata.name } } })), `Deleted ${edit.metadata.name}`).then(
                (ok) => ok && startEdit(null),
              )
            }
          />
        )}
      </Section>
    </>
  );
}

function Credentials() {
  const creds = useCredentials();
  const { run, busy } = useAction();
  const [edit, setEdit] = useState<S["Credential"] | null>(null);
  const blank = { name: "", description: "", username: "", password: "", privateKey: "", privateKeyPassphrase: "", enablePassword: "" };
  const [f, setF] = useState(blank);
  const set = (k: keyof typeof f) => (e: { target: { value: string } }) => setF({ ...f, [k]: e.target.value });
  const startEdit = (c: S["Credential"] | null) => {
    setEdit(c);
    setF(c ? { ...blank, name: c.metadata.name, description: c.metadata.description ?? "", username: c.spec.username ?? "" } : blank);
  };
  const submit = (e: FormEvent) => {
    e.preventDefault();
    // Omitted secrets are kept when replacing a credential.
    const spec = compact({
      username: f.username,
      password: f.password,
      privateKey: f.privateKey,
      privateKeyPassphrase: f.privateKeyPassphrase,
      enablePassword: f.enablePassword,
    });
    const body: S["Credential"] = { metadata: compact({ name: f.name, description: f.description, resourceVersion: edit?.metadata.resourceVersion }), spec };
    const p = edit
      ? run(() => call(api.PUT("/credentials/{name}", { params: { path: { name: f.name } }, body })), `Saved ${f.name}`)
      : run(() => call(api.POST("/credentials", { body })), `Added ${f.name}`);
    void p.then((ok) => ok && startEdit(null));
  };
  const yes = (b: boolean) => (b ? <span className="ok">✓</span> : <span className="mute">—</span>);
  return (
    <>
      <Section title="Credentials" cli="netrove get credentials">
        <p className="mute">Login details for devices, encrypted at rest. Secrets are write-only: Netrove never shows them again.</p>
        <ErrorBox error={creds.error} />
        <SimpleTable
          heads={["Credential", "Username", "Password", "SSH key", "Enable", "Used by", ""]}
          empty="No credentials yet."
          rows={(creds.data?.items ?? []).map((c) => [
            <b>{c.metadata.name}</b>,
            c.spec.username ?? "—",
            yes(!!c.status?.hasPassword),
            yes(!!c.status?.hasPrivateKey),
            yes(!!c.status?.hasEnablePassword),
            (c.status?.usedBy ?? []).join(", ") || "—",
            <button className="link" onClick={() => startEdit(c)}>
              Edit
            </button>,
          ])}
        />
      </Section>
      <Section title={edit ? `Edit credential ${edit.metadata.name}` : "Add a credential"} open={!!edit} key={edit?.metadata.name ?? "new"}>
        <form className="grid" onSubmit={submit} autoComplete="off">
          {!edit && (
            <Field label="Name">
              <input value={f.name} onChange={set("name")} required placeholder="tacacs" />
            </Field>
          )}
          <Field label="Username">
            <input value={f.username} onChange={set("username")} autoComplete="off" />
          </Field>
          <Field label={edit ? "Password (blank keeps it)" : "Password"}>
            <input type="password" value={f.password} onChange={set("password")} autoComplete="new-password" />
          </Field>
          <Field label={edit ? "Enable password (blank keeps it)" : "Enable password"}>
            <input type="password" value={f.enablePassword} onChange={set("enablePassword")} autoComplete="new-password" />
          </Field>
          <Field label="Key passphrase">
            <input type="password" value={f.privateKeyPassphrase} onChange={set("privateKeyPassphrase")} autoComplete="new-password" />
          </Field>
          <Field label="Description">
            <input value={f.description} onChange={set("description")} />
          </Field>
          <Field label={edit ? "SSH private key (blank keeps it)" : "SSH private key"} wide>
            <textarea value={f.privateKey} onChange={set("privateKey")} placeholder="-----BEGIN OPENSSH PRIVATE KEY-----" spellCheck={false} />
          </Field>
          <div className="toolbar">
            <button className="pri" disabled={busy}>
              {edit ? "Save" : "Add credential"}
            </button>
            {edit && (
              <button type="button" onClick={() => startEdit(null)}>
                Cancel
              </button>
            )}
          </div>
        </form>
        {edit && (
          <ConfirmDelete
            name={edit.metadata.name}
            label="Delete credential"
            busy={busy}
            onDelete={() =>
              void run(() => call(api.DELETE("/credentials/{name}", { params: { path: { name: edit.metadata.name } } })), `Deleted ${edit.metadata.name}`).then(
                (ok) => ok && startEdit(null),
              )
            }
          />
        )}
      </Section>
    </>
  );
}

function Account() {
  const { user } = useSession();
  const { run, busy } = useAction();
  const [cur, setCur] = useState("");
  const [pw, setPw] = useState("");
  const [again, setAgain] = useState("");
  const fail = useFail();
  const submit = (e: FormEvent) => {
    e.preventDefault();
    if (pw !== again) {
      fail(new Error("The new passwords do not match."));
      return;
    }
    void run(
      () => call(api.PATCH("/users/{username}", { params: { path: { username: user.username } }, body: { password: pw, currentPassword: cur } })),
      "Password changed",
    ).then((ok) => {
      if (ok) {
        setCur("");
        setPw("");
        setAgain("");
      }
    });
  };
  return (
    <>
      <Section title="My account" cli="netrove whoami">
        <KV
          items={[
            ["User", user.username],
            ["Role", user.role],
            ["Sees", access(user)],
            ["Last login", stamp(user.lastLoginAt)],
            ["Created", stamp(user.createdAt)],
          ]}
        />
      </Section>
      <Section title="Change password">
        <form className="grid" onSubmit={submit}>
          <Field label="Current password">
            <input type="password" value={cur} onChange={(e) => setCur(e.target.value)} required autoComplete="current-password" />
          </Field>
          <Field label="New password (at least 12 characters)">
            <input type="password" value={pw} onChange={(e) => setPw(e.target.value)} required minLength={12} autoComplete="new-password" />
          </Field>
          <Field label="New password again">
            <input type="password" value={again} onChange={(e) => setAgain(e.target.value)} required autoComplete="new-password" />
          </Field>
          <div>
            <button className="pri" disabled={busy}>
              Change password
            </button>
          </div>
        </form>
      </Section>
    </>
  );
}

function Tokens() {
  const tokens = useTokens();
  const { run, busy } = useAction();
  const [name, setName] = useState("");
  const [days, setDays] = useState("90");
  const [created, setCreated] = useState<S["TokenCreated"] | null>(null);
  return (
    <>
      <Section title="API tokens" cli="netrove get tokens">
        <p className="mute">Tokens let scripts, CI and monitoring use the API as you, with your role and devices.</p>
        <ErrorBox error={tokens.error} />
        <SimpleTable
          heads={["Name", "Token", "Created", "Last used", "Expires", ""]}
          empty="No tokens."
          rows={(tokens.data?.items ?? []).map((t) => [
            <b>{t.name}</b>,
            <code>{t.prefix}…</code>,
            ago(t.createdAt),
            ago(t.lastUsedAt),
            t.expiresAt ? stamp(t.expiresAt) : "never",
            <button
              className="danger"
              disabled={busy}
              onClick={() => {
                if (window.confirm(`Revoke token ${t.name}? Anything using it stops working.`))
                  void run(() => call(api.DELETE("/tokens/{id}", { params: { path: { id: t.id } } })), `Revoked ${t.name}`);
              }}
            >
              Revoke
            </button>,
          ])}
        />
      </Section>
      <Section title="Create a token">
        <form
          className="grid"
          onSubmit={(e) => {
            e.preventDefault();
            void run(
              () => call(api.POST("/tokens", { body: compact({ name, expiresInDays: days ? Number(days) : undefined }) })),
              "Token created",
            ).then((t) => {
              if (t) {
                setCreated(t);
                setName("");
              }
            });
          }}
        >
          <Field label="Name">
            <input value={name} onChange={(e) => setName(e.target.value)} required placeholder="prometheus" />
          </Field>
          <Field label="Expires after (days, blank for never)">
            <input value={days} onChange={(e) => setDays(e.target.value)} inputMode="numeric" />
          </Field>
          <div>
            <button className="pri" disabled={busy}>
              Create token
            </button>
          </div>
        </form>
        {created && (
          <>
            <p>Copy the token now. It is not shown again.</p>
            <div className="secret">{created.token}</div>
          </>
        )}
      </Section>
    </>
  );
}

function Appearance() {
  const { user } = useSession();
  const [t, setT] = useState<Theme>(() => loadTheme(user.username));
  const opts: [Theme, string, string, string][] = [
    ["system", "System", "follows your computer", "linear-gradient(90deg,#d9dfe4 50%,#121518 50%)"],
    ["light", "Light", "steel and white", "#d9dfe4"],
    ["dark", "Dark", "for the NOC at night", "#121518"],
  ];
  return (
    <Section title="Theme">
      <div className="themes" role="radiogroup" aria-label="Theme">
        {opts.map(([k, l, d, bg]) => (
          <label key={k}>
            <i style={{ background: bg }} />
            <span>
              <input
                type="radio"
                name="theme"
                checked={t === k}
                onChange={() => {
                  setT(k);
                  saveTheme(user.username, k);
                }}
              />{" "}
              <b>{l}</b> <span className="mute">{d}</span>
            </span>
          </label>
        ))}
      </div>
      <p className="mute">Saved for {user.username} in this browser.</p>
    </Section>
  );
}

function System() {
  const v = useVersion();
  return (
    <Section title="Control plane" cli="netrove version">
      <ErrorBox error={v.error} />
      {v.data && (
        <KV
          items={[
            ["Version", v.data.version],
            ["Commit", v.data.commit],
            ["Built", v.data.buildDate],
            ["Go", v.data.goVersion],
            ["API", <a href="/api/v1/openapi.yaml">OpenAPI definition</a>],
            ["Metrics", <a href="/metrics">/metrics</a>],
          ]}
        />
      )}
    </Section>
  );
}
