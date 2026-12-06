import { useEffect, useState, type FormEvent } from "react";
import { Link, useNavigate, useParams } from "react-router";
import { api, call, type S } from "../api/client";
import { useAccessProfiles, useAction, useCredentials, useDevices } from "../lib/queries";
import { isAdmin, useSession } from "../lib/session";
import { DeviceStatePill } from "../lib/status";
import { ago } from "../lib/format";
import { DataTable, SimpleTable } from "../components/DataTable";
import { ConfirmDelete, ErrorBox, KV, Loading, Section } from "../components/ui";
import { compact, Field, num } from "../components/forms";

type AP = S["AccessProfile"];
const path = (n: string) => `/access-profiles/${encodeURIComponent(n)}`;

const proto = (a: AP) => {
  const p = a.spec.protocol ?? "ssh";
  const port = a.spec.port ?? (p === "telnet" ? 23 : 22);
  return p === "ssh-then-telnet" ? `SSH :${port}, else Telnet :${a.spec.telnetPort ?? 23}` : `${p === "ssh" ? "SSH" : "Telnet"} :${port}`;
};

export function AccessProfiles() {
  const { user } = useSession();
  const aps = useAccessProfiles();
  return (
    <>
      <h1>Access Profiles</h1>
      <p className="mute">An access profile says how to connect to devices: protocol, port, the credentials to try in order, and which node pool reaches them.</p>
      <ErrorBox error={aps.error} />
      {aps.isPending ? (
        <Loading />
      ) : (
        <DataTable
          id="access-profiles"
          noun="access profile"
          rows={aps.data?.items ?? []}
          rowKey={(a) => a.metadata.name}
          columns={[
            { key: "name", label: "Name", value: (a) => a.metadata.name, render: (a) => <Link to={path(a.metadata.name)}>{a.metadata.name}</Link> },
            { key: "proto", label: "Protocol", value: proto },
            { key: "creds", label: "Credential chain", value: (a) => (a.spec.credentials ?? []).join(" → ") },
            { key: "pool", label: "Node pool", value: (a) => a.spec.nodePool ?? "default", render: (a) => <Link to={`/node-pools/${encodeURIComponent(a.spec.nodePool ?? "default")}`}>{a.spec.nodePool ?? "default"}</Link> },
            { key: "devices", label: "Devices", numeric: true, value: (a) => a.status?.devices ?? 0 },
            { key: "legacy", label: "Legacy SSH", value: (a) => (a.spec.legacyAlgorithms ? "yes" : "no"), hidden: true },
            { key: "timeouts", label: "Timeouts", value: (a) => `${a.spec.connectTimeoutSeconds ?? 15}s / ${a.spec.commandTimeoutSeconds ?? 120}s`, hidden: true },
          ]}
        />
      )}
      {isAdmin(user) && (
        <Section title="Add an access profile" open={false} cli="netrove create access-profile NAME --credentials tacacs,local">
          <APForm />
        </Section>
      )}
    </>
  );
}

function APForm({ ap }: { ap?: AP }) {
  const nav = useNavigate();
  const creds = useCredentials();
  const { run, busy } = useAction();
  const init = () => ({
    name: ap?.metadata.name ?? "",
    description: ap?.metadata.description ?? "",
    protocol: ap?.spec.protocol ?? "ssh",
    port: ap?.spec.port?.toString() ?? "",
    telnetPort: ap?.spec.telnetPort?.toString() ?? "",
    credentials: ap?.spec.credentials ?? [],
    nodePool: ap?.spec.nodePool ?? "default",
    legacy: ap?.spec.legacyAlgorithms ?? false,
    connectTimeout: ap?.spec.connectTimeoutSeconds?.toString() ?? "",
    commandTimeout: ap?.spec.commandTimeoutSeconds?.toString() ?? "",
  });
  const [f, setF] = useState(init);
  useEffect(() => setF(init()), [ap?.metadata.resourceVersion]); // eslint-disable-line react-hooks/exhaustive-deps
  const set = (k: keyof typeof f) => (e: { target: { value: string } }) => setF({ ...f, [k]: e.target.value });
  const allCreds = (creds.data?.items ?? []).map((c) => c.metadata.name).filter((n) => !f.credentials.includes(n));

  const submit = (e: FormEvent) => {
    e.preventDefault();
    const body: AP = {
      metadata: compact({ name: f.name, description: f.description, labels: ap?.metadata.labels, resourceVersion: ap?.metadata.resourceVersion }),
      spec: compact({
        protocol: f.protocol as AP["spec"]["protocol"],
        port: num(f.port),
        telnetPort: f.protocol === "ssh-then-telnet" ? num(f.telnetPort) : undefined,
        credentials: f.credentials,
        nodePool: f.nodePool,
        legacyAlgorithms: f.legacy,
        connectTimeoutSeconds: num(f.connectTimeout),
        commandTimeoutSeconds: num(f.commandTimeout),
      }),
    };
    if (ap) void run(() => call(api.PUT("/access-profiles/{name}", { params: { path: { name: f.name } }, body })), `Saved ${f.name}`);
    else void run(() => call(api.POST("/access-profiles", { body })), `Added ${f.name}`).then((x) => x && nav(path(x.metadata.name)));
  };
  const move = (i: number, d: number) => {
    const c = [...f.credentials];
    [c[i], c[i + d]] = [c[i + d], c[i]];
    setF({ ...f, credentials: c });
  };

  return (
    <form className="grid" onSubmit={submit}>
      {!ap && (
        <Field label="Name">
          <input value={f.name} onChange={set("name")} required placeholder="default" />
        </Field>
      )}
      <label>
        Protocol
        <select value={f.protocol} onChange={set("protocol")}>
          <option value="ssh">SSH</option>
          <option value="ssh-then-telnet">SSH, else Telnet</option>
          <option value="telnet">Telnet (unencrypted)</option>
        </select>
      </label>
      <Field label="Port">
        <input value={f.port} onChange={set("port")} inputMode="numeric" placeholder={f.protocol === "telnet" ? "23" : "22"} />
      </Field>
      {f.protocol === "ssh-then-telnet" && (
        <Field label="Telnet port">
          <input value={f.telnetPort} onChange={set("telnetPort")} inputMode="numeric" placeholder="23" />
        </Field>
      )}
      <Field label="Node pool" hint="Collectors in this pool back up the devices">
        <input value={f.nodePool} onChange={set("nodePool")} placeholder="default" />
      </Field>
      <Field label="Connect timeout (s)">
        <input value={f.connectTimeout} onChange={set("connectTimeout")} inputMode="numeric" placeholder="15" />
      </Field>
      <Field label="Command timeout (s)">
        <input value={f.commandTimeout} onChange={set("commandTimeout")} inputMode="numeric" placeholder="120" />
      </Field>
      <Field label="Description">
        <input value={f.description} onChange={set("description")} />
      </Field>
      <label className="check" title="diffie-hellman-group1-sha1, ssh-rsa and CBC ciphers, for old devices">
        <input type="checkbox" checked={f.legacy} onChange={(e) => setF({ ...f, legacy: e.target.checked })} /> Allow legacy SSH algorithms
      </label>
      <div className="wide field">
        Credential chain (tried in order until one logs in)
        <ol className="steps" style={{ margin: "4px 0" }}>
          {f.credentials.map((c, i) => (
            <li key={c}>
              {c}{" "}
              <button type="button" className="link" disabled={i === 0} onClick={() => move(i, -1)}>
                ↑
              </button>{" "}
              <button type="button" className="link" disabled={i === f.credentials.length - 1} onClick={() => move(i, 1)}>
                ↓
              </button>{" "}
              <button type="button" className="link bad" onClick={() => setF({ ...f, credentials: f.credentials.filter((x) => x !== c) })}>
                remove
              </button>
            </li>
          ))}
        </ol>
        {allCreds.length > 0 && (
          <select value="" onChange={(e) => e.target.value && setF({ ...f, credentials: [...f.credentials, e.target.value] })} style={{ maxWidth: "20em" }}>
            <option value="">Add a credential…</option>
            {allCreds.map((n) => (
              <option key={n}>{n}</option>
            ))}
          </select>
        )}
        {creds.data?.items.length === 0 && (
          <span>
            No credentials yet. <Link to="/admin/credentials">Add one</Link> first.
          </span>
        )}
      </div>
      <div>
        <button className="pri" disabled={busy}>
          {ap ? "Save" : "Add access profile"}
        </button>
      </div>
    </form>
  );
}

export function AccessProfileDetail() {
  const { name = "" } = useParams();
  const { user } = useSession();
  const nav = useNavigate();
  const aps = useAccessProfiles();
  const devices = useDevices();
  const { run, busy } = useAction();
  if (aps.isPending) return <Loading />;
  const a = aps.data?.items.find((x) => x.metadata.name === name);
  const crumb = (
    <div className="crumb">
      <Link to="/access-profiles">Access Profiles</Link> /
    </div>
  );
  if (!a)
    return (
      <>
        {crumb}
        <h1>{name}</h1>
        <ErrorBox error={aps.error ?? new Error("This access profile does not exist.")} />
      </>
    );
  const ds = (devices.data?.items ?? []).filter((d) => (d.spec.accessProfile ?? "default") === name);
  return (
    <>
      {crumb}
      <h1>{name}</h1>
      <Section title="Overview" cli={`netrove describe access-profile ${name}`}>
        <KV
          items={[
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
      <Section title="Credential chain">
        {(a.spec.credentials ?? []).length === 0 ? (
          <p className="warn">No credentials: devices using this profile cannot log in.</p>
        ) : (
          <ol className="steps">
            {(a.spec.credentials ?? []).map((c) => (
              <li key={c}>
                {isAdmin(user) ? <Link to="/admin/credentials">{c}</Link> : c} <span>tried in this order; stops at the first that logs in</span>
              </li>
            ))}
          </ol>
        )}
      </Section>
      <Section title="Devices using it" extra={`${ds.length}`} open={ds.length > 0 && ds.length <= 50}>
        <SimpleTable
          heads={["Device", "State", "Last success"]}
          rows={ds.map((d) => [<Link to={`/devices/${encodeURIComponent(d.metadata.name)}`}>{d.metadata.name}</Link>, <DeviceStatePill d={d} />, ago(d.status?.lastSuccessAt)])}
        />
      </Section>
      {isAdmin(user) && (
        <>
          <Section title="Settings" open={false}>
            <APForm ap={a} />
          </Section>
          <Section title="Delete" open={false}>
            <ConfirmDelete
              name={name}
              label="Delete access profile"
              busy={busy}
              onDelete={() => void run(() => call(api.DELETE("/access-profiles/{name}", { params: { path: { name } } })), `Deleted ${name}`).then((ok) => ok && nav("/access-profiles"))}
            />
          </Section>
        </>
      )}
    </>
  );
}
