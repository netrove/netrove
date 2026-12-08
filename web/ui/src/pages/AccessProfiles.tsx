import { useEffect, useRef, useState } from "react";
import { Link, useNavigate, useParams } from "react-router";
import { useQueryClient } from "@tanstack/react-query";
import { api, call, type S } from "../api/client";
import { useAccessProfiles, useAction, useCollectors, useCredentials, useDevices } from "../lib/queries";
import { canOperate, isAdmin, mayChange, mayDelete, sameOwner, useSession } from "../lib/session";
import { OwnerPill } from "./Credentials";
import { DeviceStatePill } from "../lib/status";
import { ago, plural } from "../lib/format";
import * as v from "../lib/validate";
import { DataTable, SimpleTable } from "../components/DataTable";
import { ConfirmDelete, Empty, ErrorBox, FormCard, KV, Loading, Menu, Notice, PageHeader, Pill, Section, type MenuItem } from "../components/ui";
import { Icon } from "../components/icons";
import { CreatableSelect, Field, FormErrors, FormGroup, NumberInput, RadioCards, TextInput, Toggle, num, useForm } from "../components/forms";

type AP = S["AccessProfile"];
type Protocol = NonNullable<AP["spec"]["protocol"]>;
const path = (n: string) => `/access-profiles/${encodeURIComponent(n)}`;

const proto = (a: AP) => {
  const p = a.spec.protocol ?? "ssh";
  const port = a.spec.port ?? (p === "telnet" ? 23 : 22);
  return p === "ssh-then-telnet" ? `SSH :${port}, else Telnet :${a.spec.telnetPort ?? 23}` : `${p === "ssh" ? "SSH" : "Telnet"} :${port}`;
};

export function AccessProfiles() {
  const { user } = useSession();
  const qc = useQueryClient();
  const aps = useAccessProfiles();
  const { run, busy } = useAction();
  const [form, setForm] = useState<{ open: boolean; ap?: AP }>({ open: false });
  const [deleting, setDeleting] = useState<string | null>(null);
  const formRef = useRef<HTMLDivElement>(null);
  const canAdd = canOperate(user);
  const openForm = (ap?: AP) => {
    setForm({ open: true, ap });
    window.setTimeout(() => formRef.current?.scrollIntoView({ behavior: "smooth", block: "start" }), 50);
  };
  const menu = (a: AP): MenuItem[] => {
    const items: MenuItem[] = [{ label: "View details", icon: "eye", to: path(a.metadata.name) }];
    if (mayDelete(user, a.metadata.owner))
      items.push({ divider: true, label: "" }, { label: "Delete…", icon: "trash", danger: true, disabled: (a.status?.devices ?? 0) > 0, onClick: () => setDeleting(a.metadata.name) });
    return items;
  };
  return (
    <>
      <PageHeader
        icon="key"
        title="Access Profiles"
        description="An access profile says how to connect to devices: protocol, port, the credentials to try in order, and which node pool reaches them. Shared profiles are managed by admins; operators can make their own with their own credentials."
        actions={
          canAdd && (
            <button type="button" className="btn primary lg" onClick={() => openForm()}>
              <Icon name="plus" /> Add Access Profile
            </button>
          )
        }
      />
      <ErrorBox error={aps.error} title="Cannot load access profiles" />
      {aps.isPending ? (
        <Loading what="access profiles" />
      ) : (
        <DataTable
          id="access-profiles"
          noun="access profile"
          rows={aps.data?.items ?? []}
          rowKey={(a) => a.metadata.name}
          activeKey={form.open ? form.ap?.metadata.name : undefined}
          onRefresh={() => void qc.invalidateQueries()}
          refreshing={aps.isFetching}
          empty={<Empty icon="key" title="No access profiles yet">Add one to tell Netrove how to log in to devices.</Empty>}
          columns={[
            {
              key: "name",
              label: "Name",
              value: (a) => a.metadata.name,
              render: (a) => (
                <>
                  <Link to={path(a.metadata.name)}>{a.metadata.name}</Link>
                  {a.metadata.description && <span className="cell-sub">{a.metadata.description}</span>}
                </>
              ),
            },
            {
              key: "owner",
              label: "Owner",
              value: (a) => a.metadata.owner ?? "",
              render: (a) => <OwnerPill owner={a.metadata.owner} deleted={a.metadata.ownerDeleted} />,
            },
            {
              key: "proto",
              label: "Protocol",
              value: proto,
              render: (a) => (
                <span className="split">
                  {proto(a)}
                  {a.spec.protocol && a.spec.protocol !== "ssh" && (
                    <Pill tone="warn" icon="alert">
                      unencrypted
                    </Pill>
                  )}
                </span>
              ),
            },
            {
              key: "creds",
              label: "Credential chain",
              value: (a) => (a.spec.credentials ?? []).join(" → "),
              render: (a) => ((a.spec.credentials ?? []).length ? (a.spec.credentials ?? []).join(" → ") : <span className="warn">none — cannot log in</span>),
            },
            { key: "pool", label: "Node pool", value: (a) => a.spec.nodePool ?? "default", render: (a) => <Link to={`/node-pools/${encodeURIComponent(a.spec.nodePool ?? "default")}`}>{a.spec.nodePool ?? "default"}</Link> },
            { key: "devices", label: "Devices", numeric: true, value: (a) => a.status?.devices ?? 0 },
            { key: "legacy", label: "Legacy SSH", value: (a) => (a.spec.legacyAlgorithms ? "yes" : "no"), hidden: true },
            { key: "timeouts", label: "Timeouts", value: (a) => `${a.spec.connectTimeoutSeconds ?? 15}s / ${a.spec.commandTimeoutSeconds ?? 120}s`, hidden: true },
          ]}
          actions={(a) => (
            <>
              {mayChange(user, a.metadata.owner) && (
                <button type="button" className="btn icon" title={`Edit ${a.metadata.name}`} aria-label={`Edit ${a.metadata.name}`} onClick={() => openForm(a)}>
                  <Icon name="pencil" />
                </button>
              )}
              <Menu items={menu(a)} label={`More actions for ${a.metadata.name}`} />
            </>
          )}
        />
      )}
      {canAdd && (
        <div ref={formRef}>
          <APForm
            key={form.ap?.metadata.name ?? "new"}
            ap={form.ap}
            existing={(aps.data?.items ?? []).map((a) => a.metadata.name)}
            open={form.open}
            onToggle={(open) => setForm(open ? { open, ap: form.ap } : { open: false })}
            onDone={() => setForm({ open: false })}
          />
        </div>
      )}
      {deleting && (
        <ConfirmDelete
          hideButton
          open
          onOpenChange={(o) => !o && setDeleting(null)}
          name={deleting}
          label="Delete access profile"
          busy={busy}
          consequence="An access profile can only be deleted once no device uses it. The credentials it lists are kept."
          onDelete={() => void run(() => call(api.DELETE("/access-profiles/{name}", { params: { path: { name: deleting } } })), `Deleted ${deleting}`)}
        />
      )}
    </>
  );
}

type Values = {
  name: string;
  description: string;
  protocol: Protocol;
  port: string;
  telnetPort: string;
  credentials: string[];
  nodePool: string;
  legacy: boolean;
  connectTimeout: string;
  commandTimeout: string;
};

const SERVER_FIELDS: Record<string, keyof Values> = {
  "metadata.name": "name",
  "metadata.description": "description",
  "spec.protocol": "protocol",
  "spec.port": "port",
  "spec.telnetPort": "telnetPort",
  "spec.credentials": "credentials",
  "spec.nodePool": "nodePool",
  "spec.connectTimeoutSeconds": "connectTimeout",
  "spec.commandTimeoutSeconds": "commandTimeout",
};

function APForm(props: { ap?: AP; existing: string[]; open: boolean; onToggle?: (open: boolean) => void; onDone?: () => void }) {
  const { ap } = props;
  const { user } = useSession();
  const nav = useNavigate();
  const creds = useCredentials();
  // A personal profile lists only its owner's credentials, a shared one only shared credentials.
  const owner = ap ? ap.metadata.owner : isAdmin(user) ? undefined : user.username;
  const aps = useAccessProfiles();
  const collectors = useCollectors();
  const { run, busy } = useAction();
  const init = (): Values => ({
    name: ap?.metadata.name ?? "",
    description: ap?.metadata.description ?? "",
    protocol: ap?.spec.protocol ?? "ssh",
    port: ap?.spec.port?.toString() ?? "",
    telnetPort: ap?.spec.telnetPort?.toString() ?? "",
    credentials: ap?.spec.credentials ?? [],
    nodePool: ap?.spec.nodePool ?? "default",
    legacy: ap?.spec.legacyAlgorithms ?? false,
    connectTimeout: ap?.spec.connectTimeoutSeconds?.toString() ?? "15",
    commandTimeout: ap?.spec.commandTimeoutSeconds?.toString() ?? "120",
  });
  const f = useForm<Values>(init, (x) => ({
    name: ap ? undefined : v.check(x.name, v.name, (n) => (props.existing.includes(n) ? `An access profile named ${n} already exists.` : undefined)),
    port: v.port(x.port),
    telnetPort: x.protocol === "ssh-then-telnet" ? v.port(x.telnetPort) : undefined,
    credentials: x.credentials.length === 0 ? "Add at least one credential, or devices using this profile cannot log in." : undefined,
    nodePool: v.name(x.nodePool),
    connectTimeout: v.int(1, 300, { required: true, unit: "seconds" })(x.connectTimeout),
    commandTimeout: v.int(1, 3600, { required: true, unit: "seconds" })(x.commandTimeout),
    description: v.maxLen(1000)(x.description),
  }));
  const x = f.values;
  useEffect(() => f.reset(init()), [ap?.metadata.resourceVersion]); // eslint-disable-line react-hooks/exhaustive-deps
  const allCreds = (creds.data?.items ?? []).filter((c) => sameOwner(c.metadata.owner, owner)).map((c) => c.metadata.name);
  const unused = allCreds.filter((n) => !x.credentials.includes(n));
  const pools = [...new Set(["default", ...(collectors.data?.items ?? []).map((c) => c.nodePool), ...(aps.data?.items ?? []).map((a) => a.spec.nodePool ?? "default")])].sort();
  const defPort = x.protocol === "telnet" ? "23" : "22";

  const submit = f.onSubmit((x) => {
    const body: AP = {
      metadata: { name: x.name, description: x.description || undefined, labels: ap?.metadata.labels, resourceVersion: ap?.metadata.resourceVersion },
      spec: {
        protocol: x.protocol,
        port: num(x.port),
        telnetPort: x.protocol === "ssh-then-telnet" ? num(x.telnetPort) : undefined,
        credentials: x.credentials,
        nodePool: x.nodePool,
        legacyAlgorithms: x.protocol !== "telnet" && x.legacy,
        connectTimeoutSeconds: num(x.connectTimeout),
        commandTimeoutSeconds: num(x.commandTimeout),
      },
    };
    const onError = (e: unknown) => f.serverError(e, SERVER_FIELDS);
    if (ap) void run(() => call(api.PUT("/access-profiles/{name}", { params: { path: { name: x.name } }, body })), `Saved ${x.name}`, undefined, onError).then((ok) => ok && props.onDone?.());
    else
      void run(() => call(api.POST("/access-profiles", { body })), `Added ${x.name}`, undefined, onError).then((a) => {
        if (!a) return;
        props.onDone?.();
        nav(path(a.metadata.name));
      });
  });
  const move = (i: number, d: number) => {
    const c = [...x.credentials];
    [c[i], c[i + d]] = [c[i + d], c[i]];
    f.set("credentials", c);
  };

  return (
    <FormCard
      icon={ap ? "pencil" : "plus"}
      title={ap ? `Edit access profile ${ap.metadata.name}` : "Add an Access Profile"}
      open={props.open}
      onToggle={props.onToggle}
      onSubmit={submit}
      onCancel={() => {
        f.reset(init());
        props.onDone?.();
      }}
      submitLabel={ap ? "Save changes" : "Add Access Profile"}
      busy={busy}
      formRef={f.formRef}
      problems={f.problems}
      showProblems={f.submitted}
      cli={ap ? undefined : `netrove create access-profile ${x.name || "NAME"} --credentials ${x.credentials.join(",") || "CREDENTIAL"} --protocol ${x.protocol}`}
    >
      <FormErrors items={f.serverOther} />
      <Field label="Name" required info="Devices pick an access profile by this name. It cannot be changed later." hint={ap ? "The name cannot be changed." : "Lowercase letters, digits, '.', '_' or '-'."} error={f.err("name")}>
        <TextInput {...f.bind("name")} icon="tag" placeholder="e.g. tacacs-ssh" disabled={!!ap} autoFocus={!ap} maxLength={63} />
      </Field>
      <Field label="Node pool" required info="The collectors that can reach these devices. The controller's built-in collector serves the default pool; remote collectors join other pools." error={f.err("nodePool")}>
        <CreatableSelect {...f.bind("nodePool")} icon="network" options={pools} newLabel="＋ New pool…" newPlaceholder="e.g. dallas-dc" />
      </Field>
      <Field span={6} label="Description" info="Optional. Shown under the name in lists." error={f.err("description")}>
        <TextInput {...f.bind("description")} icon="file" placeholder="Optional description…" maxLength={1000} />
      </Field>

      <FormGroup title="Connection" description="How Netrove logs in to the devices." />
      <Field span={12} label="Protocol" required info="SSH is encrypted and the default. Telnet sends passwords in clear text; use it only for old devices without SSH.">
        <RadioCards<Protocol>
          value={x.protocol}
          onChange={(p) => f.set("protocol", p)}
          options={[
            { value: "ssh", label: "SSH", icon: "lock", description: "Encrypted. Use this for every device that supports it." },
            { value: "ssh-then-telnet", label: "SSH, else Telnet", icon: "retry", description: "Tries SSH first; uses Telnet only when SSH is not available, never after SSH rejected the login.", tone: "warn" },
            { value: "telnet", label: "Telnet only", icon: "alert", description: "Unencrypted. Passwords cross the network in clear text.", tone: "warn" },
          ]}
        />
      </Field>
      <Field
        label={x.protocol === "telnet" ? "Telnet port" : "SSH port"}
        info="The TCP port to connect to. A device can override it with its own port."
        hint={`Empty uses ${defPort}.`}
        error={f.err("port")}
      >
        <NumberInput {...f.bind("port")} icon="plug" min={1} max={65535} placeholder={defPort} />
      </Field>
      {x.protocol === "ssh-then-telnet" && (
        <Field label="Telnet port" info="The port used when falling back to Telnet." hint="Empty uses 23." error={f.err("telnetPort")}>
          <NumberInput {...f.bind("telnetPort")} icon="plug" min={1} max={65535} placeholder="23" />
        </Field>
      )}
      <Field label="Connect timeout" info="How long to wait for the device to answer and log in. 1 to 300 seconds." error={f.err("connectTimeout")}>
        <NumberInput {...f.bind("connectTimeout")} icon="clock" min={1} max={300} suffix="seconds" />
      </Field>
      <Field label="Command timeout" info="How long one command may run before the backup fails. Large configurations can take a while. 1 to 3600 seconds." error={f.err("commandTimeout")}>
        <NumberInput {...f.bind("commandTimeout")} icon="hourglass" min={1} max={3600} suffix="seconds" />
      </Field>
      {x.protocol !== "telnet" && (
        <div style={{ gridColumn: "1 / -1" }}>
          <Toggle
            checked={x.legacy}
            onChange={(b) => f.set("legacy", b)}
            label="Allow legacy SSH algorithms"
            description="Also offer diffie-hellman-group1-sha1, ssh-rsa and CBC ciphers. Needed for some old devices; weaker, so leave off unless logins fail with no common algorithm."
          />
        </div>
      )}

      <FormGroup
        title="Credentials"
        description={
          owner
            ? "Tried in this order until one logs in. This profile is personal, so it can only use your own credentials, managed under Credentials."
            : "Tried in this order until one logs in. This profile is shared, so it can only use shared credentials, managed under Credentials."
        }
      />
      <Field span={8} label="Credential chain" required info="Netrove tries each credential in turn and stops at the first that logs in. Put the one most devices accept first." error={f.err("credentials")}>
        <div className="chain">
          {x.credentials.length === 0 && <div className="chips-empty">No credentials in the chain yet. Add one below.</div>}
          {x.credentials.map((c, i) => (
            <div className="chain-item" key={c}>
              <span className="step-no">{i + 1}</span>
              <Icon name="key" />
              <b>{c}</b>
              <small>{i === 0 ? "tried first" : `tried if #${i} fails`}</small>
              <button type="button" className="btn icon sm ghost" disabled={i === 0} onClick={() => move(i, -1)} aria-label={`Move ${c} up`} title="Move up">
                <Icon name="arrowUp" size={14} />
              </button>
              <button type="button" className="btn icon sm ghost" disabled={i === x.credentials.length - 1} onClick={() => move(i, 1)} aria-label={`Move ${c} down`} title="Move down">
                <Icon name="arrowDown" size={14} />
              </button>
              <button type="button" className="btn icon sm ghost" onClick={() => f.set("credentials", x.credentials.filter((y) => y !== c))} aria-label={`Remove ${c}`} title="Remove">
                <Icon name="x" size={14} />
              </button>
            </div>
          ))}
          {unused.length > 0 && (
            <label className="control select" style={{ maxWidth: "22em" }}>
              <Icon name="plus" className="lead" />
              <select value="" onChange={(e) => e.target.value && f.set("credentials", [...x.credentials, e.target.value])} aria-label="Add a credential">
                <option value="">Add a credential…</option>
                {unused.map((n) => (
                  <option key={n}>{n}</option>
                ))}
              </select>
              <Icon name="chevronDown" className="chev" />
            </label>
          )}
          {creds.isSuccess && allCreds.length === 0 && (
            <Notice tone="warn">
              {owner ? "You have no credentials of your own yet." : "No shared credentials exist yet."} <Link to="/credentials">Add one under Credentials</Link> first.
            </Notice>
          )}
        </div>
      </Field>
    </FormCard>
  );
}

export function AccessProfileDetail() {
  const { name = "" } = useParams();
  const { user } = useSession();
  const nav = useNavigate();
  const aps = useAccessProfiles();
  const devices = useDevices();
  const { run, busy } = useAction();
  const [editing, setEditing] = useState(false);
  const crumbs: [string, string][] = [["/access-profiles", "Access Profiles"]];
  if (aps.isPending) return <Loading />;
  const a = aps.data?.items.find((x) => x.metadata.name === name);
  if (!a)
    return (
      <>
        <PageHeader icon="key" title={name} crumbs={crumbs} />
        <ErrorBox error={aps.error ?? new Error("This access profile does not exist.")} />
      </>
    );
  const ds = (devices.data?.items ?? []).filter((d) => (d.spec.accessProfile ?? "default") === name);
  const canEdit = mayChange(user, a.metadata.owner);
  const canDelete = mayDelete(user, a.metadata.owner);
  return (
    <>
      <PageHeader
        icon="key"
        crumbs={crumbs}
        title={name}
        description={a.metadata.description || proto(a)}
        actions={
          canEdit && (
            <button type="button" className="btn primary" onClick={() => setEditing(true)}>
              <Icon name="pencil" /> Edit
            </button>
          )
        }
      />
      {canEdit && editing && <APForm ap={a} existing={[]} open onDone={() => setEditing(false)} />}
      <Section title="Overview" icon="info" cli={`netrove describe access-profile ${name}`}>
        <KV
          items={[
            ["Owner", <OwnerPill owner={a.metadata.owner} deleted={a.metadata.ownerDeleted} />],
            ["Protocol", proto(a)],
            ["Node pool", <Link to={`/node-pools/${encodeURIComponent(a.spec.nodePool ?? "default")}`}>{a.spec.nodePool ?? "default"}</Link>],
            ["Devices", a.status?.devices ?? ds.length],
            ["Legacy SSH algorithms", a.spec.legacyAlgorithms ? "allowed" : "no"],
            ["Connect timeout", `${a.spec.connectTimeoutSeconds ?? 15} s`],
            ["Command timeout", `${a.spec.commandTimeoutSeconds ?? 120} s`],
            ["Description", a.metadata.description || "—"],
          ]}
        />
      </Section>
      <Section title="Credential chain" icon="key">
        {(a.spec.credentials ?? []).length === 0 ? (
          <Notice tone="warn">No credentials: devices using this profile cannot log in.</Notice>
        ) : (
          <div className="chain">
            {(a.spec.credentials ?? []).map((c, i) => (
              <div className="chain-item" key={c}>
                <span className="step-no">{i + 1}</span>
                <Icon name="key" />
                <b>{canOperate(user) ? <Link to="/credentials">{c}</Link> : c}</b>
                <small>{i === 0 ? "tried first" : `tried if #${i} fails`}</small>
              </div>
            ))}
          </div>
        )}
      </Section>
      <Section title="Devices using it" icon="router" extra={plural(ds.length, "device")} open={ds.length > 0 && ds.length <= 50}>
        <SimpleTable
          heads={["Device", "State", "Last success"]}
          rows={ds.map((d) => [<Link to={`/devices/${encodeURIComponent(d.metadata.name)}`}>{d.metadata.name}</Link>, <DeviceStatePill d={d} />, ago(d.status?.lastSuccessAt)])}
        />
      </Section>
      {canDelete && (
        <Section title="Danger zone" icon="trash" open={false}>
          <p className="muted-p">An access profile can be deleted once no device uses it. {ds.length > 0 && <b className="warn">{plural(ds.length, "device")} still use it.</b>}</p>
          <ConfirmDelete
            name={name}
            label="Delete access profile"
            busy={busy || ds.length > 0}
            onDelete={() => void run(() => call(api.DELETE("/access-profiles/{name}", { params: { path: { name } } })), `Deleted ${name}`).then((ok) => ok && nav("/access-profiles"))}
          />
        </Section>
      )}
    </>
  );
}
