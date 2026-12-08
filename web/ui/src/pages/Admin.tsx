import { useRef, useState, type ReactNode } from "react";
import { NavLink, useParams } from "react-router";
import { api, call, type Role, type S, type User } from "../api/client";
import { useAction, useDevices, useOutputGroups, useScopes, useTokens, useUsers, useVersion } from "../lib/queries";
import { isAdmin, useSession } from "../lib/session";
import { loadTheme, saveTheme, type Theme } from "../lib/theme";
import { ago, labelText, stamp } from "../lib/format";
import * as v from "../lib/validate";
import { DataTable } from "../components/DataTable";
import { ConfirmDelete, Dialog, Empty, ErrorBox, FormCard, KV, Loading, Menu, Notice, PageHeader, Pill, Secret, Section, useConfirm, type MenuItem } from "../components/ui";
import { Icon, type IconName } from "../components/icons";
import { ChipPicker, CreatableSelect, Field, FormErrors, FormGroup, LabelsEditor, PasswordInput, RadioCards, SelectInput, TextInput, useForm, type Form } from "../components/forms";

const ADMIN_PAGES: [string, string, IconName][] = [
  ["users", "Users", "users"],
  ["scopes", "Scopes", "shield"],
];
const USER_PAGES: [string, string, IconName][] = [
  ["account", "My account", "user"],
  ["tokens", "API tokens", "token"],
  ["appearance", "Appearance", "monitor"],
  ["system", "System", "server"],
];

export function Admin() {
  const { sub = "account" } = useParams();
  const { user } = useSession();
  const admin = isAdmin(user);
  const pages: Record<string, ReactNode> = {
    users: admin ? <Users /> : null,
    scopes: admin ? <Scopes /> : null,
    account: <Account />,
    tokens: <Tokens />,
    appearance: <Appearance />,
    system: <System />,
  };
  return (
    <>
      <PageHeader icon="settings" title="Administration" description="Users and what they may see, your own account and API tokens." />
      <div className="settings">
        <nav className="subnav" aria-label="Administration pages">
          {admin && <span>Organization</span>}
          {admin &&
            ADMIN_PAGES.map(([k, l, i]) => (
              <NavLink key={k} to={`/admin/${k}`}>
                <Icon name={i} /> {l}
              </NavLink>
            ))}
          <span>Personal</span>
          {USER_PAGES.map(([k, l, i]) => (
            <NavLink key={k} to={`/admin/${k}`}>
              <Icon name={i} /> {l}
            </NavLink>
          ))}
        </nav>
        <div>{pages[sub] ?? <Empty icon="help" title="This page does not exist" />}</div>
      </div>
    </>
  );
}

/* ------------------------------------------------------------------ */
/* Users                                                               */
/* ------------------------------------------------------------------ */

const ROLE_OPTIONS: { value: Role; label: string; description: string; icon: IconName }[] = [
  { value: "viewer", label: "Viewer", icon: "eye", description: "Reads configurations, versions and status." },
  { value: "operator", label: "Operator", icon: "play", description: "Also runs backups and manages devices." },
  { value: "admin", label: "Admin", icon: "shield", description: "Also manages credentials, settings and users. Always sees every device." },
];

type Access = "none" | "all" | "scopes";
const ACCESS_OPTIONS = (none: boolean): { value: Access; label: string; description: string; icon: IconName }[] => [
  ...(none ? [{ value: "none" as Access, label: "No devices yet", icon: "lock" as IconName, description: "Sees nothing until you grant access." }] : []),
  { value: "all", label: "All devices", icon: "globe", description: "Sees every device, now and in future." },
  { value: "scopes", label: "Devices of scopes", icon: "shield", description: "Sees only devices in the scopes picked below." },
];

function access(u: User): ReactNode {
  if (u.role === "admin" || u.allDevices) return "All devices";
  if (!u.scopes?.length) return <span className="warn">No devices</span>;
  return u.scopes.join(", ");
}

function Users() {
  const users = useUsers();
  const scopes = useScopes();
  const { user: me } = useSession();
  const { run, busy } = useAction();
  const confirm = useConfirm();
  const [open, setOpen] = useState(false);
  const [edit, setEdit] = useState<User | null>(null);
  const [pw, setPw] = useState<User | null>(null);
  const [deleting, setDeleting] = useState<string | null>(null);
  const formRef = useRef<HTMLDivElement>(null);
  const scopeNames = (scopes.data?.items ?? []).map((s) => s.metadata.name);
  const update = (username: string, body: S["UserUpdate"], msg: string) => run(() => call(api.PATCH("/users/{username}", { params: { path: { username } }, body })), msg);

  const menu = (u: User): MenuItem[] => [
    { label: "Set a new password…", icon: "lock", onClick: () => setPw(u) },
    u.disabled
      ? { label: "Enable user", icon: "check", onClick: () => void update(u.username, { disabled: false }, `Enabled ${u.username}`) }
      : {
          label: "Disable user",
          icon: "pause",
          onClick: async () => {
            if (await confirm({ title: `Disable ${u.username}?`, message: "They are logged out and cannot log in or use their API tokens until you enable them again.", confirmLabel: "Disable user", danger: true }))
              void update(u.username, { disabled: true }, `Disabled ${u.username}`);
          },
        },
    { divider: true, label: "" },
    { label: "Delete…", icon: "trash", danger: true, onClick: () => setDeleting(u.username) },
  ];

  return (
    <>
      <div className="split" style={{ justifyContent: "space-between", marginBottom: 14 }}>
        <div>
          <h2 style={{ margin: 0 }}>Users</h2>
          <p className="muted-p" style={{ margin: "4px 0 0" }}>
            Viewers and operators see no devices until you grant them all devices or the devices of some scopes.
          </p>
        </div>
        <button
          type="button"
          className="btn primary"
          onClick={() => {
            setOpen(true);
            window.setTimeout(() => formRef.current?.scrollIntoView({ behavior: "smooth", block: "start" }), 50);
          }}
        >
          <Icon name="plus" /> Add User
        </button>
      </div>
      <ErrorBox error={users.error} />
      {users.isPending ? (
        <Loading what="users" />
      ) : (
        <DataTable
          id="users"
          noun="user"
          rows={users.data?.items ?? []}
          rowKey={(u) => u.username}
          columns={[
            {
              key: "user",
              label: "User",
              value: (u) => u.username,
              render: (u) => (
                <span className="split">
                  <span className="avatar">{u.username.slice(0, 2)}</span>
                  <b>{u.username}</b>
                  {u.username === me.username && <Pill tone="info">you</Pill>}
                </span>
              ),
            },
            { key: "role", label: "Role", value: (u) => u.role, render: (u) => <Pill tone={u.role === "admin" ? "info" : "mute"}>{u.role}</Pill> },
            { key: "sees", label: "Sees", value: (u) => (u.role === "admin" || u.allDevices ? "all devices" : (u.scopes ?? []).join(" ")), render: access },
            { key: "state", label: "State", value: (u) => (u.disabled ? 1 : 0), render: (u) => (u.disabled ? <Pill tone="mute">Disabled</Pill> : <Pill tone="ok">Active</Pill>) },
            { key: "login", label: "Last login", value: (u) => u.lastLoginAt ?? "", render: (u) => ago(u.lastLoginAt) },
            { key: "created", label: "Created", value: (u) => u.createdAt ?? "", render: (u) => ago(u.createdAt), hidden: true },
          ]}
          actions={(u) =>
            u.username === me.username ? (
              <NavLink className="btn sm" to="/admin/account">
                My account
              </NavLink>
            ) : (
              <>
                <button type="button" className="btn icon" onClick={() => setEdit(u)} title={`Edit ${u.username}`} aria-label={`Edit ${u.username}`}>
                  <Icon name="pencil" />
                </button>
                <Menu items={menu(u)} label={`More actions for ${u.username}`} />
              </>
            )
          }
        />
      )}
      <div ref={formRef}>
        <AddUser key={String(open)} open={open} onToggle={setOpen} scopes={scopeNames} existing={(users.data?.items ?? []).map((u) => u.username)} />
      </div>
      {edit && <EditUser key={edit.username} u={edit} scopes={scopeNames} onClose={() => setEdit(null)} />}
      {pw && <SetPassword key={pw.username} u={pw} onClose={() => setPw(null)} />}
      {deleting && (
        <ConfirmDelete
          hideButton
          open
          onOpenChange={(o) => !o && setDeleting(null)}
          name={deleting}
          label="Delete user"
          busy={busy}
          consequence="The user and their API tokens are removed. Their past actions stay in the run history."
          onDelete={() => void run(() => call(api.DELETE("/users/{username}", { params: { path: { username: deleting } } })), `Deleted ${deleting}`)}
        />
      )}
    </>
  );
}

type AccessValues = { role: Role; access: Access; scopes: string[] };
const accessRules = (x: AccessValues) => ({
  scopes: x.role !== "admin" && x.access === "scopes" && x.scopes.length === 0 ? "Pick at least one scope, or choose another option above." : undefined,
});

function AccessFields<V extends AccessValues & Record<string, unknown>>({ f, scopes, allowNone }: { f: Form<V>; scopes: string[]; allowNone: boolean }) {
  const x = f.values;
  return (
    <>
      <Field span={12} label="Role" required info="What the user may do. Every role can read configurations of the devices it sees.">
        <RadioCards<Role> value={x.role} onChange={(r) => f.set("role", r as V["role"])} options={ROLE_OPTIONS} />
      </Field>
      {x.role === "admin" ? (
        <div style={{ gridColumn: "1 / -1" }}>
          <Notice tone="info">Admins always see every device; scopes do not apply to them.</Notice>
        </div>
      ) : (
        <>
          <Field span={12} label="Devices the user sees" required info="Devices outside what the user sees do not appear anywhere for them: not in lists, runs, versions or diffs.">
            <RadioCards<Access> value={x.access} onChange={(a) => f.set("access", a as V["access"])} options={ACCESS_OPTIONS(allowNone)} />
          </Field>
          {x.access === "scopes" && (
            <Field span={12} label="Scopes" required info="The user sees the devices of every scope picked here." error={f.err("scopes")}>
              <ChipPicker
                options={scopes}
                value={x.scopes}
                onChange={(s) => f.set("scopes", s as V["scopes"])}
                empty={
                  <>
                    No scopes exist yet. <NavLink to="/admin/scopes">Create one under Scopes</NavLink> first.
                  </>
                }
              />
            </Field>
          )}
        </>
      )}
    </>
  );
}

function AddUser(props: { open: boolean; onToggle: (o: boolean) => void; scopes: string[]; existing: string[] }) {
  const { run, busy } = useAction();
  type V = AccessValues & { username: string; password: string; again: string };
  const f = useForm<V>(
    () => ({ username: "", password: "", again: "", role: "viewer", access: "none", scopes: [] }),
    (x) => ({
      username: v.check(x.username, v.username, (n) => (props.existing.includes(n) ? `A user named ${n} already exists.` : undefined)),
      password: v.password(x.password),
      again: v.matches(x.password)(x.again),
      ...accessRules(x),
    }),
  );
  const submit = f.onSubmit((x) => {
    const body: S["UserCreate"] = { username: x.username, password: x.password, role: x.role };
    if (x.role !== "admin") {
      if (x.access === "all") body.allDevices = true;
      else if (x.access === "scopes") body.scopes = x.scopes;
    }
    void run(() => call(api.POST("/users", { body })), `Added ${x.username}`, `netrove create user ${x.username} --role ${x.role}`, (e) =>
      f.serverError(e, { username: "username", password: "password", scopes: "scopes" }),
    ).then((u) => u && props.onToggle(false));
  });
  return (
    <FormCard
      icon="plus"
      title="Add a User"
      open={props.open}
      onToggle={props.onToggle}
      onSubmit={submit}
      onCancel={() => props.onToggle(false)}
      submitLabel="Add User"
      busy={busy}
      formRef={f.formRef}
      problems={f.problems}
      showProblems={f.submitted}
    >
      <FormErrors items={f.serverOther} />
      <Field span={4} label="Username" required info="Used to log in. Lowercase letters, digits, '.', '_', '@' or '-'; an email address works." error={f.err("username")}>
        <TextInput {...f.bind("username")} icon="user" placeholder="e.g. eva" autoFocus maxLength={64} />
      </Field>
      <Field span={4} label="Password" required info={`At least ${v.MIN_PASSWORD} characters. Give it to the user privately; they can change it under My account.`} error={f.err("password")}>
        <PasswordInput {...f.bind("password")} />
      </Field>
      <Field span={4} label="Password again" required info="Type the password again to rule out typos." error={f.err("again")}>
        <PasswordInput {...f.bind("again")} />
      </Field>
      <AccessFields f={f} scopes={props.scopes} allowNone />
    </FormCard>
  );
}

function EditUser(props: { u: User; scopes: string[]; onClose: () => void }) {
  const { u } = props;
  const { run, busy } = useAction();
  const f = useForm<AccessValues>(() => ({ role: u.role, access: u.allDevices ? "all" : u.scopes?.length ? "scopes" : "none", scopes: u.scopes ?? [] }), accessRules);
  const save = f.onSubmit((x) => {
    const b: S["UserUpdate"] = { role: x.role };
    if (x.role !== "admin") {
      if (x.access === "all") b.allDevices = true;
      else b.scopes = x.access === "scopes" ? x.scopes : [];
    }
    void run(() => call(api.PATCH("/users/{username}", { params: { path: { username: u.username } }, body: b })), `Saved ${u.username}`, undefined, (e) =>
      f.serverError(e, { scopes: "scopes", role: "role" }),
    ).then((ok) => ok && props.onClose());
  });
  return (
    <Dialog
      open
      wide
      onClose={props.onClose}
      icon="user"
      title={`Edit ${u.username}`}
      description="Change what the user may do and which devices they see."
      footer={
        <>
          <button type="button" className="btn" onClick={props.onClose}>
            Cancel
          </button>
          <button type="submit" form="edit-user" className="btn primary" disabled={busy}>
            {busy && <span className="spin" />} Save changes
          </button>
        </>
      }
    >
      <form id="edit-user" ref={f.formRef} onSubmit={save} noValidate>
        <div className="form-grid">
          <FormErrors items={f.serverOther} />
          <AccessFields f={f} scopes={props.scopes} allowNone />
        </div>
      </form>
    </Dialog>
  );
}

function SetPassword(props: { u: User; onClose: () => void }) {
  const { run, busy } = useAction();
  const f = useForm<{ password: string; again: string }>(
    () => ({ password: "", again: "" }),
    (x) => ({ password: v.password(x.password), again: v.matches(x.password)(x.again) }),
  );
  const save = f.onSubmit((x) =>
    void run(() => call(api.PATCH("/users/{username}", { params: { path: { username: props.u.username } }, body: { password: x.password } })), `Password for ${props.u.username} changed`, undefined, (e) =>
      f.serverError(e, { password: "password" }),
    ).then((ok) => ok && props.onClose()),
  );
  return (
    <Dialog
      open
      onClose={props.onClose}
      icon="lock"
      title={`Set a new password for ${props.u.username}`}
      description="Their existing sessions stay logged in. Give them the new password privately."
      footer={
        <>
          <button type="button" className="btn" onClick={props.onClose}>
            Cancel
          </button>
          <button type="submit" form="set-pw" className="btn primary" disabled={busy}>
            Set password
          </button>
        </>
      }
    >
      <form id="set-pw" ref={f.formRef} onSubmit={save} noValidate>
        <div className="form-grid">
          <FormErrors items={f.serverOther} />
          <Field span={12} label="New password" required info={`At least ${v.MIN_PASSWORD} characters.`} error={f.err("password")}>
            <PasswordInput {...f.bind("password")} autoFocus />
          </Field>
          <Field span={12} label="New password again" required error={f.err("again")}>
            <PasswordInput {...f.bind("again")} />
          </Field>
        </div>
      </form>
    </Dialog>
  );
}

/* ------------------------------------------------------------------ */
/* Scopes                                                              */
/* ------------------------------------------------------------------ */

function Scopes() {
  const scopes = useScopes();
  const { run, busy } = useAction();
  const [form, setForm] = useState<{ open: boolean; scope?: S["Scope"] }>({ open: false });
  const [deleting, setDeleting] = useState<string | null>(null);
  const formRef = useRef<HTMLDivElement>(null);
  const openForm = (scope?: S["Scope"]) => {
    setForm({ open: true, scope });
    window.setTimeout(() => formRef.current?.scrollIntoView({ behavior: "smooth", block: "start" }), 50);
  };
  return (
    <>
      <div className="split" style={{ justifyContent: "space-between", marginBottom: 14 }}>
        <div>
          <h2 style={{ margin: 0 }}>Scopes</h2>
          <p className="muted-p" style={{ margin: "4px 0 0" }}>
            A scope is a slice of the devices, by device group and labels. Viewers and operators see only the devices of their scopes.
          </p>
        </div>
        <button type="button" className="btn primary" onClick={() => openForm()}>
          <Icon name="plus" /> Add Scope
        </button>
      </div>
      <ErrorBox error={scopes.error} />
      {scopes.isPending ? (
        <Loading what="scopes" />
      ) : (
        <DataTable
          id="scopes"
          noun="scope"
          rows={scopes.data?.items ?? []}
          rowKey={(s) => s.metadata.name}
          activeKey={form.open ? form.scope?.metadata.name : undefined}
          empty={<Empty icon="shield" title="No scopes yet">A scope lets you give viewers and operators only some devices.</Empty>}
          columns={[
            {
              key: "name",
              label: "Scope",
              value: (s) => s.metadata.name,
              render: (s) => (
                <>
                  <b>{s.metadata.name}</b>
                  {s.metadata.description && <span className="cell-sub">{s.metadata.description}</span>}
                </>
              ),
            },
            { key: "groups", label: "Device groups", value: (s) => (s.spec.deviceGroups ?? []).join(", ") || "any" },
            { key: "labels", label: "Labels", value: (s) => labelText(s.spec.labels) || "any" },
            { key: "outputs", label: "Output groups", value: (s) => (s.spec.outputGroups ?? []).join(", ") || "any" },
            { key: "devices", label: "Devices", numeric: true, value: (s) => s.status?.devices ?? 0 },
            { key: "users", label: "Users", value: (s) => (s.status?.users ?? []).join(", ") || "—" },
          ]}
          actions={(s) => (
            <>
              <button type="button" className="btn icon" onClick={() => openForm(s)} title={`Edit ${s.metadata.name}`} aria-label={`Edit ${s.metadata.name}`}>
                <Icon name="pencil" />
              </button>
              <Menu items={[{ label: "Delete…", icon: "trash", danger: true, onClick: () => setDeleting(s.metadata.name) }]} label={`More actions for ${s.metadata.name}`} />
            </>
          )}
        />
      )}
      <div ref={formRef}>
        <ScopeForm
          key={form.scope?.metadata.name ?? "new"}
          scope={form.scope}
          existing={(scopes.data?.items ?? []).map((s) => s.metadata.name)}
          open={form.open}
          onToggle={(open) => setForm(open ? { open, scope: form.scope } : { open: false })}
          onDone={() => setForm({ open: false })}
        />
      </div>
      {deleting && (
        <ConfirmDelete
          hideButton
          open
          onOpenChange={(o) => !o && setDeleting(null)}
          name={deleting}
          label="Delete scope"
          busy={busy}
          consequence="Users who saw devices only through this scope stop seeing them."
          onDelete={() => void run(() => call(api.DELETE("/scopes/{name}", { params: { path: { name: deleting } } })), `Deleted ${deleting}`)}
        />
      )}
    </>
  );
}

function ScopeForm(props: { scope?: S["Scope"]; existing: string[]; open: boolean; onToggle: (o: boolean) => void; onDone: () => void }) {
  const { scope } = props;
  const outputs = useOutputGroups();
  const devices = useDevices();
  const { run, busy } = useAction();
  type V = { name: string; description: string; deviceGroups: string[]; labels: v.LabelRow[]; outputGroups: string[]; newGroup: string };
  const f = useForm<V>(
    () => ({
      name: scope?.metadata.name ?? "",
      description: scope?.metadata.description ?? "",
      deviceGroups: scope?.spec.deviceGroups ?? [],
      labels: v.mapToLabels(scope?.spec.labels),
      outputGroups: scope?.spec.outputGroups ?? [],
      newGroup: "",
    }),
    (x) => {
      const labelsBad = v.labelErrors(x.labels).some((e) => e.key || e.value);
      const labelsSet = x.labels.some((r) => r.key !== "");
      return {
        name: scope ? undefined : v.check(x.name, v.name, (n) => (props.existing.includes(n) ? `A scope named ${n} already exists.` : undefined)),
        deviceGroups: x.deviceGroups.length === 0 && !labelsSet ? "Pick device groups, add labels, or both; a scope that selects every device is the same as no scope." : undefined,
        labels: labelsBad ? "Fix the labels marked below." : undefined,
        newGroup: v.group(x.newGroup),
        description: v.maxLen(1000)(x.description),
      };
    },
  );
  const x = f.values;
  const known = [...new Set([...(devices.data?.items ?? []).map((d) => d.spec.group).filter((g): g is string => !!g), ...x.deviceGroups])].sort();
  const submit = f.onSubmit((x) => {
    const labels = v.labelsToMap(x.labels);
    const body: S["Scope"] = {
      metadata: { name: x.name, description: x.description || undefined, resourceVersion: scope?.metadata.resourceVersion },
      spec: { deviceGroups: x.deviceGroups.length ? x.deviceGroups : undefined, labels: Object.keys(labels).length ? labels : undefined, outputGroups: x.outputGroups.length ? x.outputGroups : undefined },
    };
    const onError = (e: unknown) => f.serverError(e, { "metadata.name": "name", "metadata.description": "description", "spec.deviceGroups": "deviceGroups", "spec.labels": "labels", "spec.outputGroups": "outputGroups", spec: "deviceGroups" });
    const p = scope
      ? run(() => call(api.PUT("/scopes/{name}", { params: { path: { name: x.name } }, body })), `Saved ${x.name}`, undefined, onError)
      : run(() => call(api.POST("/scopes", { body })), `Added ${x.name}`, undefined, onError);
    void p.then((ok) => ok && props.onDone());
  });
  return (
    <FormCard
      icon={scope ? "pencil" : "plus"}
      title={scope ? `Edit scope ${scope.metadata.name}` : "Add a Scope"}
      open={props.open}
      onToggle={props.onToggle}
      onSubmit={submit}
      onCancel={props.onDone}
      submitLabel={scope ? "Save changes" : "Add Scope"}
      busy={busy}
      formRef={f.formRef}
      problems={f.problems}
      showProblems={f.submitted}
    >
      <FormErrors items={f.serverOther} />
      <Field label="Name" required info="Users are given scopes by this name. It cannot be changed later." hint={scope ? "The name cannot be changed." : "Lowercase letters, digits, '.', '_' or '-'."} error={f.err("name")}>
        <TextInput {...f.bind("name")} icon="tag" placeholder="e.g. dc-east" disabled={!!scope} autoFocus={!scope} maxLength={63} />
      </Field>
      <Field span={9} label="Description" info="Optional. Shown under the name in the list." error={f.err("description")}>
        <TextInput {...f.bind("description")} icon="file" placeholder="Optional description…" maxLength={1000} />
      </Field>
      <FormGroup title="Which devices" description="A device is in the scope when its device group is one of those picked (if any) and it has every label listed (if any)." />
      <Field span={12} label="Device groups" info="Devices whose Device group is any of these. Leave empty to match on labels only." error={f.err("deviceGroups")}>
        <div style={{ display: "grid", gap: 10 }}>
          <ChipPicker options={known} value={x.deviceGroups} onChange={(g) => f.set("deviceGroups", g)} empty="No device has a device group yet. Add one below." />
          <div className="split">
            <div style={{ width: "18em" }}>
              <CreatableSelect value={x.newGroup} onChange={(g) => f.set("newGroup", g)} options={[]} icon="folder" newPlaceholder="Another group, e.g. dc-west" invalid={!!f.err("newGroup")} />
            </div>
            <button
              type="button"
              className="btn"
              disabled={!x.newGroup || !!v.group(x.newGroup) || x.deviceGroups.includes(x.newGroup)}
              onClick={() => f.patch({ deviceGroups: [...x.deviceGroups, x.newGroup], newGroup: "" })}
            >
              <Icon name="plus" /> Add group
            </button>
          </div>
          {f.err("newGroup") && <div className="field-error">{f.err("newGroup")}</div>}
        </div>
      </Field>
      <Field span={12} label="Labels (all must match)" info="Devices that have every one of these labels." error={f.err("labels")}>
        <LabelsEditor rows={x.labels} onChange={(rows) => f.set("labels", rows)} showErrors={f.submitted || x.labels.some((r) => r.key !== "" || r.value !== "")} />
      </Field>
      <FormGroup title="Where their versions may go" />
      <Field span={12} label="Allowed output groups" info="Devices in this scope may only use these output groups (for example a separate git repository per team). None picked allows any." hint="None picked allows any output group.">
        <ChipPicker options={(outputs.data?.items ?? []).map((o) => o.metadata.name)} value={x.outputGroups} onChange={(o) => f.set("outputGroups", o)} />
      </Field>
    </FormCard>
  );
}

/* ------------------------------------------------------------------ */
/* Personal pages                                                      */
/* ------------------------------------------------------------------ */

function Account() {
  const { user } = useSession();
  const { run, busy } = useAction();
  const f = useForm<{ current: string; password: string; again: string }>(
    () => ({ current: "", password: "", again: "" }),
    (x) => ({
      current: x.current === "" ? "Enter your current password." : undefined,
      password: v.password(x.password) ?? (x.password === x.current ? "Choose a password different from the current one." : undefined),
      again: v.matches(x.password)(x.again),
    }),
  );
  const submit = f.onSubmit((x) =>
    void run(
      () => call(api.PATCH("/users/{username}", { params: { path: { username: user.username } }, body: { password: x.password, currentPassword: x.current } })),
      "Password changed",
      undefined,
      (e) => f.serverError(e, { currentPassword: "current", password: "password" }),
    ).then((ok) => ok && f.reset({ current: "", password: "", again: "" })),
  );
  return (
    <>
      <Section title="My account" icon="user" cli="netrove whoami">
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
      <FormCard icon="lock" title="Change password" open onSubmit={submit} submitLabel="Change password" busy={busy} formRef={f.formRef} problems={f.problems} showProblems={f.submitted}>
        <FormErrors items={f.serverOther} />
        <Field span={4} label="Current password" required info="Proves it is you making the change." error={f.err("current")}>
          <PasswordInput {...f.bind("current")} autoComplete="current-password" />
        </Field>
        <Field span={4} label="New password" required info={`At least ${v.MIN_PASSWORD} characters.`} error={f.err("password")}>
          <PasswordInput {...f.bind("password")} />
        </Field>
        <Field span={4} label="New password again" required error={f.err("again")}>
          <PasswordInput {...f.bind("again")} />
        </Field>
      </FormCard>
    </>
  );
}

const TOKEN_EXPIRY: [string, string][] = [
  ["30", "30 days"],
  ["90", "90 days"],
  ["180", "180 days"],
  ["365", "1 year"],
  ["", "Never"],
];

function Tokens() {
  const tokens = useTokens();
  const { run, busy } = useAction();
  const confirm = useConfirm();
  const [created, setCreated] = useState<S["TokenCreated"] | null>(null);
  const names = (tokens.data?.items ?? []).map((t) => t.name);
  const f = useForm<{ name: string; days: string }>(
    () => ({ name: "", days: "90" }),
    (x) => ({ name: x.name.trim() === "" ? "Enter a name." : x.name.length > 200 ? "Use at most 200 characters." : names.includes(x.name) ? "You already have a token with this name." : undefined }),
  );
  const submit = f.onSubmit((x) =>
    void run(
      () => call(api.POST("/tokens", { body: { name: x.name.trim(), expiresInDays: x.days ? Number(x.days) : undefined } })),
      "Token created",
      `netrove create token ${x.name}`,
      (e) => f.serverError(e, { name: "name", expiresInDays: "days" }),
    ).then((t) => {
      if (t) {
        setCreated(t);
        f.reset({ name: "", days: "90" });
      }
    }),
  );
  return (
    <>
      <Section title="API tokens" icon="token" cli="netrove get tokens">
        <p className="muted-p">Tokens let scripts, CI and monitoring use the API as you, with your role and devices. Send one as <code>Authorization: Bearer …</code>.</p>
        <ErrorBox error={tokens.error} />
        <DataTable
          id="tokens"
          noun="token"
          search={false}
          rows={tokens.data?.items ?? []}
          rowKey={(t) => t.id}
          empty="No tokens."
          columns={[
            { key: "name", label: "Name", value: (t) => t.name, render: (t) => <b>{t.name}</b> },
            { key: "prefix", label: "Token", value: (t) => t.prefix, render: (t) => <code>{t.prefix}…</code> },
            { key: "created", label: "Created", value: (t) => t.createdAt, render: (t) => ago(t.createdAt) },
            { key: "used", label: "Last used", value: (t) => t.lastUsedAt ?? "", render: (t) => ago(t.lastUsedAt) },
            {
              key: "expires",
              label: "Expires",
              value: (t) => t.expiresAt ?? "",
              render: (t) => (t.expiresAt ? (Date.parse(t.expiresAt) < Date.now() ? <span className="bad">expired</span> : stamp(t.expiresAt)) : "never"),
            },
          ]}
          actions={(t) => (
            <button
              type="button"
              className="btn sm danger"
              disabled={busy}
              onClick={async () => {
                if (await confirm({ title: `Revoke token ${t.name}?`, message: "Anything using it stops working at once.", confirmLabel: "Revoke token", danger: true }))
                  void run(() => call(api.DELETE("/tokens/{id}", { params: { path: { id: t.id } } })), `Revoked ${t.name}`);
              }}
            >
              <Icon name="trash" size={14} /> Revoke
            </button>
          )}
        />
      </Section>
      <FormCard icon="plus" title="Create a token" open onSubmit={submit} submitLabel="Create token" busy={busy} formRef={f.formRef} problems={f.problems} showProblems={f.submitted}>
        <FormErrors items={f.serverOther} />
        <Field span={6} label="Name" required info="What the token is for, so you recognize it later, e.g. prometheus or ci-export." error={f.err("name")}>
          <TextInput {...f.bind("name")} icon="tag" placeholder="e.g. prometheus" maxLength={200} />
        </Field>
        <Field span={6} label="Expires after" required info="After this, the token stops working. Shorter is safer; Never is convenient for long-lived monitoring.">
          <SelectInput {...f.bind("days")} icon="hourglass" options={TOKEN_EXPIRY.map(([d, l]) => ({ value: d, label: l }))} />
        </Field>
        {created && (
          <div style={{ gridColumn: "1 / -1" }}>
            <Notice tone="warn">
              <b>Copy the token now.</b> It is not shown again.
            </Notice>
            <Secret value={created.token} label="Token" />
          </div>
        )}
      </FormCard>
    </>
  );
}

function Appearance() {
  const { user } = useSession();
  const [t, setT] = useState<Theme>(() => loadTheme(user.username));
  const opts: { value: Theme; label: string; description: string; icon: IconName; swatch: string }[] = [
    { value: "system", label: "System", description: "Follows your computer's setting.", icon: "monitor", swatch: "linear-gradient(90deg,#f3f4fa 50%,#0f1224 50%)" },
    { value: "light", label: "Light", description: "Cool white, for bright rooms.", icon: "sun", swatch: "#f3f4fa" },
    { value: "dark", label: "Dark", description: "Navy, for the NOC at night.", icon: "moon", swatch: "#0f1224" },
  ];
  return (
    <Section title="Theme" icon="monitor">
      <div className="themes" role="radiogroup" aria-label="Theme">
        {opts.map((o) => (
          <label key={o.value} className={`radio-card${t === o.value ? " on" : ""}`} style={{ flexDirection: "column" }}>
            <span className="theme-swatch" style={{ background: o.swatch, width: "100%" }} />
            <span style={{ display: "flex", gap: 8, alignItems: "flex-start" }}>
              <input
                type="radio"
                name="theme"
                checked={t === o.value}
                onChange={() => {
                  setT(o.value);
                  saveTheme(user.username, o.value);
                }}
              />
              <span>
                <b>{o.label}</b>
                <small>{o.description}</small>
              </span>
            </span>
          </label>
        ))}
      </div>
      <p className="muted-p" style={{ marginTop: 12 }}>
        Saved for {user.username} in this browser.
      </p>
    </Section>
  );
}

function System() {
  const v = useVersion();
  return (
    <Section title="Control plane" icon="server" cli="netrove version">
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

