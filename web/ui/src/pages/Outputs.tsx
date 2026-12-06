import { useEffect, useState, type FormEvent } from "react";
import { Link, useNavigate, useParams } from "react-router";
import { api, call, type S } from "../api/client";
import { useAction, useCredentials, useDevices, useOutputGroups } from "../lib/queries";
import { isAdmin, useSession } from "../lib/session";
import { DeviceStatePill } from "../lib/status";
import { ago } from "../lib/format";
import { DataTable, SimpleTable } from "../components/DataTable";
import { ConfirmDelete, ErrorBox, KV, Loading, Section } from "../components/ui";
import { compact } from "../components/forms";

type OG = S["OutputGroup"];
type Target = S["OutputTarget"];
const path = (n: string) => `/outputs/${encodeURIComponent(n)}`;

const targetType = (t: Target) => (t.git ? "git" : "unknown");
const targetDest = (t: Target) => (t.git ? (t.git.remote ? `${t.git.repository ?? t.name} → ${t.git.remote}` : `${t.git.repository ?? t.name} (local)`) : "—");

export function Outputs() {
  const { user } = useSession();
  const groups = useOutputGroups();
  return (
    <>
      <h1>Outputs</h1>
      <p className="mute">
        An output group is where new configuration versions are delivered. Git output keeps Oxidized's repository layouts, so existing tooling keeps
        working.
      </p>
      <ErrorBox error={groups.error} />
      {groups.isPending ? (
        <Loading />
      ) : (
        <DataTable
          id="outputs"
          noun="output group"
          rows={groups.data?.items ?? []}
          rowKey={(g) => g.metadata.name}
          columns={[
            { key: "name", label: "Name", value: (g) => g.metadata.name, render: (g) => <Link to={path(g.metadata.name)}>{g.metadata.name}</Link> },
            { key: "devices", label: "Devices", numeric: true, value: (g) => g.status?.devices ?? 0 },
            { key: "targets", label: "Targets", numeric: true, value: (g) => g.spec.targets?.length ?? 0 },
            { key: "dest", label: "Destinations", value: (g) => (g.spec.targets ?? []).map(targetDest).join(", "), wrap: true },
            { key: "desc", label: "Description", value: (g) => g.metadata.description ?? "", hidden: true },
          ]}
        />
      )}
      {isAdmin(user) && (
        <Section title="Add an output group" open={false} cli="netrove create output-group NAME --git-remote URL">
          <OutputForm />
        </Section>
      )}
    </>
  );
}

const blankTarget = (): Target => ({ name: "", git: { layout: "flat", remoteBranch: "main" } });

function OutputForm({ group }: { group?: OG }) {
  const nav = useNavigate();
  const creds = useCredentials();
  const { run, busy } = useAction();
  const [name, setName] = useState(group?.metadata.name ?? "");
  const [description, setDescription] = useState(group?.metadata.description ?? "");
  const [targets, setTargets] = useState<Target[]>(group?.spec.targets?.length ? group.spec.targets : [{ ...blankTarget(), name: "git" }]);
  useEffect(() => {
    if (group) setTargets(group.spec.targets?.length ? group.spec.targets : []);
  }, [group?.metadata.resourceVersion]); // eslint-disable-line react-hooks/exhaustive-deps
  const upd = (i: number, t: Target) => setTargets(targets.map((x, j) => (j === i ? t : x)));
  const git = (i: number, k: keyof NonNullable<Target["git"]>, v: string) => upd(i, { ...targets[i], git: { ...targets[i].git, [k]: v } });

  const submit = (e: FormEvent) => {
    e.preventDefault();
    const body: OG = {
      metadata: compact({ name, description, labels: group?.metadata.labels, resourceVersion: group?.metadata.resourceVersion }),
      spec: { targets: targets.map((t) => ({ name: t.name, git: t.git && compact(t.git) })) },
    };
    if (group) void run(() => call(api.PUT("/output-groups/{name}", { params: { path: { name } }, body })), `Saved ${name}`);
    else void run(() => call(api.POST("/output-groups", { body })), `Added ${name}`).then((g) => g && nav(path(g.metadata.name)));
  };

  return (
    <form onSubmit={submit}>
      <div className="grid" style={{ display: "grid", gridTemplateColumns: "repeat(auto-fit,minmax(14em,1fr))", gap: "10px 16px" }}>
        {!group && (
          <label className="field">
            Name
            <input value={name} onChange={(e) => setName(e.target.value)} required placeholder="default" />
          </label>
        )}
        <label className="field">
          Description
          <input value={description} onChange={(e) => setDescription(e.target.value)} />
        </label>
      </div>
      {targets.map((t, i) => (
        <fieldset key={i} style={{ border: "1px solid var(--line)", borderRadius: 6, margin: "12px 0", padding: "8px 12px" }}>
          <legend>Git target {i + 1}</legend>
          <div style={{ display: "grid", gridTemplateColumns: "repeat(auto-fit,minmax(14em,1fr))", gap: "10px 16px", alignItems: "end" }}>
            <label className="field">
              Target name
              <input value={t.name} onChange={(e) => upd(i, { ...t, name: e.target.value })} required />
            </label>
            <label className="field" title="Local repository name under the data directory; defaults to the target name">
              Repository
              <input value={t.git?.repository ?? ""} onChange={(e) => git(i, "repository", e.target.value)} placeholder={t.name || "same as target"} />
            </label>
            <label className="field">
              Layout
              <select value={t.git?.layout ?? "flat"} onChange={(e) => git(i, "layout", e.target.value)}>
                <option value="flat">flat (one repo, no groups)</option>
                <option value="single-repo-groups">single-repo-groups</option>
                <option value="repo-per-group">repo-per-group</option>
              </select>
            </label>
            <label className="field">
              Push to remote (optional)
              <input value={t.git?.remote ?? ""} onChange={(e) => git(i, "remote", e.target.value)} placeholder="git@git.example.com:netops/configs.git" />
            </label>
            <label className="field">
              Remote branch
              <input value={t.git?.remoteBranch ?? ""} onChange={(e) => git(i, "remoteBranch", e.target.value)} placeholder="main" />
            </label>
            <label className="field">
              Push credential
              <select value={t.git?.remoteCredential ?? ""} onChange={(e) => git(i, "remoteCredential", e.target.value)}>
                <option value="">(none)</option>
                {(creds.data?.items ?? []).map((c) => (
                  <option key={c.metadata.name}>{c.metadata.name}</option>
                ))}
              </select>
            </label>
            <label className="field">
              Commit author
              <input value={t.git?.authorName ?? ""} onChange={(e) => git(i, "authorName", e.target.value)} placeholder="Netrove" />
            </label>
            <label className="field">
              Author email
              <input value={t.git?.authorEmail ?? ""} onChange={(e) => git(i, "authorEmail", e.target.value)} placeholder="netrove@localhost" />
            </label>
            <div>
              <button type="button" className="danger" onClick={() => setTargets(targets.filter((_, j) => j !== i))}>
                Remove target
              </button>
            </div>
          </div>
        </fieldset>
      ))}
      <div className="toolbar" style={{ marginTop: 10 }}>
        <button type="button" onClick={() => setTargets([...targets, blankTarget()])}>
          Add git target
        </button>
        <button className="pri" disabled={busy}>
          {group ? "Save" : "Add output group"}
        </button>
        <span className="mute">FTP, SFTP, HTTP and S3 targets are coming in a later release.</span>
      </div>
    </form>
  );
}

export function OutputDetail() {
  const { name = "" } = useParams();
  const { user } = useSession();
  const nav = useNavigate();
  const groups = useOutputGroups();
  const devices = useDevices();
  const { run, busy } = useAction();
  if (groups.isPending) return <Loading />;
  const g = groups.data?.items.find((x) => x.metadata.name === name);
  const crumb = (
    <div className="crumb">
      <Link to="/outputs">Outputs</Link> /
    </div>
  );
  if (!g)
    return (
      <>
        {crumb}
        <h1>{name}</h1>
        <ErrorBox error={groups.error ?? new Error("This output group does not exist or you cannot see it.")} />
      </>
    );
  const ds = (devices.data?.items ?? []).filter((d) => (d.spec.outputGroup ?? "default") === name);
  return (
    <>
      {crumb}
      <h1>{name}</h1>
      <Section title="Overview" cli={`netrove describe output-group ${name}`}>
        <KV
          items={[
            ["Devices", g.status?.devices ?? ds.length],
            ["Targets", g.spec.targets?.length ?? 0],
            ["Description", g.metadata.description || "—"],
            ["Updated", ago(g.metadata.updatedAt)],
          ]}
        />
      </Section>
      <Section title="Targets">
        <SimpleTable
          heads={["Name", "Type", "Repository", "Layout", "Remote", "Branch", "Push credential"]}
          empty="No targets: new versions are stored but not delivered anywhere."
          rows={(g.spec.targets ?? []).map((t) => [
            t.name,
            targetType(t),
            t.git?.repository ?? t.name,
            t.git?.layout ?? "flat",
            t.git?.remote ?? <span className="mute">local only</span>,
            t.git?.remoteBranch ?? "main",
            t.git?.remoteCredential ?? "—",
          ])}
        />
        <p className="mute">Delivery state for each version is on the run that created it (open a run from a device's recent runs).</p>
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
            <OutputForm group={g} />
          </Section>
          <Section title="Delete" open={false}>
            <p className="mute">An output group can be deleted once no device uses it. Repositories already written stay on disk.</p>
            <ConfirmDelete
              name={name}
              label="Delete output group"
              busy={busy}
              onDelete={() => void run(() => call(api.DELETE("/output-groups/{name}", { params: { path: { name } } })), `Deleted ${name}`).then((ok) => ok && nav("/outputs"))}
            />
          </Section>
        </>
      )}
    </>
  );
}
