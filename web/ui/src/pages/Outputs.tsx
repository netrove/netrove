import { useEffect, useRef, useState } from "react";
import { Link, useNavigate, useParams } from "react-router";
import { useQueryClient } from "@tanstack/react-query";
import { api, call, type S } from "../api/client";
import { useAction, useCredentials, useDevices, useOutputGroups } from "../lib/queries";
import { isAdmin, useSession } from "../lib/session";
import { DeviceStatePill } from "../lib/status";
import { ago, plural } from "../lib/format";
import * as v from "../lib/validate";
import { DataTable, SimpleTable } from "../components/DataTable";
import { ConfirmDelete, Empty, ErrorBox, FormCard, KV, Loading, Menu, Notice, PageHeader, Section, type MenuItem } from "../components/ui";
import { Icon } from "../components/icons";
import { Field, FormErrors, FormGroup, RadioCards, SelectInput, TextInput, useForm } from "../components/forms";

type OG = S["OutputGroup"];
type Target = S["OutputTarget"];
type Layout = "flat" | "single-repo-groups" | "repo-per-group";
const path = (n: string) => `/outputs/${encodeURIComponent(n)}`;

const targetDest = (t: Target) => (t.git ? (t.git.remote ? `${t.git.repository ?? t.name} → ${t.git.remote}` : `${t.git.repository ?? t.name} (local)`) : "—");

export function Outputs() {
  const { user } = useSession();
  const qc = useQueryClient();
  const groups = useOutputGroups();
  const { run, busy } = useAction();
  const [form, setForm] = useState<{ open: boolean; group?: OG }>({ open: false });
  const [deleting, setDeleting] = useState<string | null>(null);
  const formRef = useRef<HTMLDivElement>(null);
  const admin = isAdmin(user);
  const openForm = (group?: OG) => {
    setForm({ open: true, group });
    window.setTimeout(() => formRef.current?.scrollIntoView({ behavior: "smooth", block: "start" }), 50);
  };
  const menu = (g: OG): MenuItem[] => {
    const items: MenuItem[] = [{ label: "View details", icon: "eye", to: path(g.metadata.name) }];
    if (admin) items.push({ divider: true, label: "" }, { label: "Delete…", icon: "trash", danger: true, disabled: (g.status?.devices ?? 0) > 0, onClick: () => setDeleting(g.metadata.name) });
    return items;
  };
  return (
    <>
      <PageHeader
        icon="git"
        title="Outputs"
        description="An output group is where new configuration versions are delivered. Git output keeps Oxidized's repository layouts, so existing tooling keeps working."
        actions={
          admin && (
            <button type="button" className="btn primary lg" onClick={() => openForm()}>
              <Icon name="plus" /> Add Output Group
            </button>
          )
        }
      />
      <ErrorBox error={groups.error} title="Cannot load output groups" />
      {groups.isPending ? (
        <Loading what="output groups" />
      ) : (
        <DataTable
          id="outputs"
          noun="output group"
          rows={groups.data?.items ?? []}
          rowKey={(g) => g.metadata.name}
          activeKey={form.open ? form.group?.metadata.name : undefined}
          onRefresh={() => void qc.invalidateQueries()}
          refreshing={groups.isFetching}
          empty={<Empty icon="git" title="No output groups yet">Add one to deliver configurations to a git repository.</Empty>}
          columns={[
            {
              key: "name",
              label: "Name",
              value: (g) => g.metadata.name,
              render: (g) => (
                <>
                  <Link to={path(g.metadata.name)}>{g.metadata.name}</Link>
                  {g.metadata.description && <span className="cell-sub">{g.metadata.description}</span>}
                </>
              ),
            },
            { key: "devices", label: "Devices", numeric: true, value: (g) => g.status?.devices ?? 0 },
            { key: "targets", label: "Targets", numeric: true, value: (g) => g.spec.targets?.length ?? 0 },
            { key: "dest", label: "Destinations", value: (g) => (g.spec.targets ?? []).map(targetDest).join(", "), wrap: true },
          ]}
          actions={(g) => (
            <>
              {admin && (
                <button type="button" className="btn icon" title={`Edit ${g.metadata.name}`} aria-label={`Edit ${g.metadata.name}`} onClick={() => openForm(g)}>
                  <Icon name="pencil" />
                </button>
              )}
              <Menu items={menu(g)} label={`More actions for ${g.metadata.name}`} />
            </>
          )}
        />
      )}
      {admin && (
        <div ref={formRef}>
          <OutputForm
            key={form.group?.metadata.name ?? "new"}
            group={form.group}
            existing={(groups.data?.items ?? []).map((g) => g.metadata.name)}
            open={form.open}
            onToggle={(open) => setForm(open ? { open, group: form.group } : { open: false })}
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
          label="Delete output group"
          busy={busy}
          consequence="An output group can only be deleted once no device uses it. Repositories already written stay on disk."
          onDelete={() => void run(() => call(api.DELETE("/output-groups/{name}", { params: { path: { name: deleting } } })), `Deleted ${deleting}`)}
        />
      )}
    </>
  );
}

type TargetValues = { name: string; repository: string; layout: Layout; remote: string; remoteBranch: string; remoteCredential: string; authorName: string; authorEmail: string };
type TargetErrors = Partial<Record<keyof TargetValues, string>>;
type Values = { name: string; description: string; targets: TargetValues[] };

const blankTarget = (name = ""): TargetValues => ({ name, repository: "", layout: "flat", remote: "", remoteBranch: "main", remoteCredential: "", authorName: "", authorEmail: "" });
const fromTarget = (t: Target): TargetValues => ({
  name: t.name,
  repository: t.git?.repository ?? "",
  layout: (t.git?.layout as Layout) ?? "flat",
  remote: t.git?.remote ?? "",
  remoteBranch: t.git?.remoteBranch ?? "main",
  remoteCredential: t.git?.remoteCredential ?? "",
  authorName: t.git?.authorName ?? "",
  authorEmail: t.git?.authorEmail ?? "",
});

function targetErrors(ts: TargetValues[]): TargetErrors[] {
  const names = new Set<string>();
  const repos = new Set<string>();
  return ts.map((t) => {
    const e: TargetErrors = {};
    e.name = v.name(t.name) ?? (names.has(t.name) ? "Another target in this group has this name." : undefined);
    names.add(t.name);
    const repo = t.repository || t.name;
    e.repository = t.repository ? v.name(t.repository) : undefined;
    if (!e.repository && repo && repos.has(repo)) e.repository = "Two targets cannot write to the same repository.";
    repos.add(repo);
    e.remote = v.gitRemote(t.remote) ?? (t.remote && t.layout === "repo-per-group" && !t.remote.includes("{group}") ? "With one repository per group, put {group} in the URL, e.g. git@git.example.com:netops/{group}.git." : undefined);
    e.remoteBranch = t.remote ? v.branch(t.remoteBranch) : undefined;
    e.authorName = v.maxLen(200)(t.authorName);
    e.authorEmail = v.email(t.authorEmail);
    return e;
  });
}

function OutputForm(props: { group?: OG; existing: string[]; open: boolean; onToggle?: (open: boolean) => void; onDone?: () => void }) {
  const { group } = props;
  const nav = useNavigate();
  const creds = useCredentials();
  const { run, busy } = useAction();
  const init = (): Values => ({
    name: group?.metadata.name ?? "",
    description: group?.metadata.description ?? "",
    targets: group ? (group.spec.targets ?? []).map(fromTarget) : [blankTarget("git")],
  });
  const f = useForm<Values>(init, (x) => ({
    name: group ? undefined : v.check(x.name, v.name, (n) => (props.existing.includes(n) ? `An output group named ${n} already exists.` : undefined)),
    description: v.maxLen(1000)(x.description),
    targets: targetErrors(x.targets).some((e) => Object.values(e).some(Boolean)) ? "Fix the target fields marked below." : undefined,
  }));
  const x = f.values;
  useEffect(() => f.reset(init()), [group?.metadata.resourceVersion]); // eslint-disable-line react-hooks/exhaustive-deps
  const terrs = targetErrors(x.targets);
  const [touched, setTouched] = useState<Set<string>>(new Set());
  const te = (i: number, k: keyof TargetValues) => (f.submitted || touched.has(`${i}.${k}`) ? terrs[i]?.[k] : undefined);
  const tb = (i: number, k: keyof TargetValues) => ({
    value: x.targets[i][k],
    onChange: (val: string) => f.set("targets", x.targets.map((t, j) => (j === i ? { ...t, [k]: val } : t))),
    onBlur: () => setTouched((s) => new Set(s).add(`${i}.${k}`)),
    invalid: !!te(i, k),
  });
  const credNames = (creds.data?.items ?? []).map((c) => c.metadata.name);

  const submit = f.onSubmit((x) => {
    const body: OG = {
      metadata: { name: x.name, description: x.description || undefined, labels: group?.metadata.labels, resourceVersion: group?.metadata.resourceVersion },
      spec: {
        targets: x.targets.map((t) => ({
          name: t.name,
          git: {
            repository: t.repository || undefined,
            layout: t.layout,
            remote: t.remote.trim() || undefined,
            remoteBranch: t.remote ? t.remoteBranch || undefined : undefined,
            remoteCredential: t.remote ? t.remoteCredential || undefined : undefined,
            authorName: t.authorName || undefined,
            authorEmail: t.authorEmail || undefined,
          },
        })),
      },
    };
    const onError = (e: unknown) => f.serverError(e, { "metadata.name": "name", "metadata.description": "description", "spec.targets": "targets" });
    if (group) void run(() => call(api.PUT("/output-groups/{name}", { params: { path: { name: x.name } }, body })), `Saved ${x.name}`, undefined, onError).then((ok) => ok && props.onDone?.());
    else
      void run(() => call(api.POST("/output-groups", { body })), `Added ${x.name}`, undefined, onError).then((g) => {
        if (!g) return;
        props.onDone?.();
        nav(path(g.metadata.name));
      });
  });

  return (
    <FormCard
      icon={group ? "pencil" : "plus"}
      title={group ? `Edit output group ${group.metadata.name}` : "Add an Output Group"}
      open={props.open}
      onToggle={props.onToggle}
      onSubmit={submit}
      onCancel={() => {
        f.reset(init());
        props.onDone?.();
      }}
      submitLabel={group ? "Save changes" : "Add Output Group"}
      busy={busy}
      formRef={f.formRef}
      problems={f.problems}
      showProblems={f.submitted}
      cli={group ? undefined : `netrove create output-group ${x.name || "NAME"}${x.targets[0]?.remote ? ` --git-remote ${x.targets[0].remote}` : ""}`}
    >
      <FormErrors items={f.serverOther} />
      <Field label="Name" required info="Devices pick an output group by this name. It cannot be changed later." hint={group ? "The name cannot be changed." : "Lowercase letters, digits, '.', '_' or '-'."} error={f.err("name")}>
        <TextInput {...f.bind("name")} icon="tag" placeholder="e.g. default" disabled={!!group} autoFocus={!group} maxLength={63} />
      </Field>
      <Field span={9} label="Description" info="Optional. Shown under the name in lists." error={f.err("description")}>
        <TextInput {...f.bind("description")} icon="file" placeholder="Optional description…" maxLength={1000} />
      </Field>
      <FormGroup title="Git targets" description="Each new configuration version is committed to every target. Without targets, versions are kept in the database only." />
      {f.err("targets") && (
        <div style={{ gridColumn: "1 / -1" }}>
          <Notice tone="bad">{f.err("targets")}</Notice>
        </div>
      )}
      {x.targets.map((t, i) => (
        <section className="target-card" key={i}>
          <header>
            <Icon name="git" /> Git target {i + 1}
            {t.name && <span className="mute">· {t.name}</span>}
            <button type="button" className="btn sm danger" onClick={() => f.set("targets", x.targets.filter((_, j) => j !== i))}>
              <Icon name="trash" size={14} /> Remove target
            </button>
          </header>
          <div className="form-grid">
            <Field label="Target name" required info="Identifies the target in delivery logs. Unique within this group." error={te(i, "name")}>
              <TextInput {...tb(i, "name")} icon="tag" placeholder="e.g. git" maxLength={63} />
            </Field>
            <Field label="Repository" info="The local repository's folder name in the data directory. Empty uses the target name." hint={`Empty uses “${t.name || "the target name"}”.`} error={te(i, "repository")}>
              <TextInput {...tb(i, "repository")} icon="folder" placeholder={t.name || "same as target"} maxLength={63} />
            </Field>
            <Field label="Commit author" info="The author name on each commit. Empty uses Netrove." error={te(i, "authorName")}>
              <TextInput {...tb(i, "authorName")} icon="user" placeholder="Netrove" />
            </Field>
            <Field label="Author email" info="The author email on each commit. Empty uses netrove@localhost." error={te(i, "authorEmail")}>
              <TextInput {...tb(i, "authorEmail")} icon="mail" type="email" placeholder="netrove@localhost" />
            </Field>
            <Field span={12} label="Layout" required info="How files are arranged, matching Oxidized's three git layouts. Groups come from each device's Device group.">
              <RadioCards<Layout>
                value={t.layout}
                onChange={(l) => tb(i, "layout").onChange(l)}
                options={[
                  { value: "flat", label: "Flat", icon: "file", description: "One repository, one file per device. Device groups are ignored." },
                  { value: "single-repo-groups", label: "One repository, folder per group", icon: "folder", description: "One repository with a folder for each device group." },
                  { value: "repo-per-group", label: "Repository per group", icon: "layers", description: "A separate repository for each device group." },
                ]}
              />
            </Field>
            <Field
              span={6}
              label="Push to remote"
              info="Optional. After each commit, push to this remote. Use an SSH (git@host:path) or HTTPS URL. With one repository per group, put {group} in the URL."
              hint="Optional. Leave empty to keep the repository local."
              error={te(i, "remote")}
            >
              <TextInput {...tb(i, "remote")} icon="link" mono placeholder={t.layout === "repo-per-group" ? "git@git.example.com:netops/{group}.git" : "git@git.example.com:netops/configs.git"} />
            </Field>
            {t.remote.trim() !== "" && (
              <>
                <Field label="Remote branch" required info="The branch to push to on the remote." error={te(i, "remoteBranch")}>
                  <TextInput {...tb(i, "remoteBranch")} icon="branch" mono placeholder="main" />
                </Field>
                <Field label="Push credential" info="The credential used to push: a password or token for HTTPS URLs, an SSH key for SSH URLs. Empty pushes without credentials." error={te(i, "remoteCredential")}>
                  <SelectInput {...tb(i, "remoteCredential")} icon="key" options={credNames.map((n) => ({ value: n, label: n }))} placeholder="No credential" />
                </Field>
              </>
            )}
          </div>
        </section>
      ))}
      <div style={{ gridColumn: "1 / -1" }} className="split">
        <button type="button" className="btn" onClick={() => f.set("targets", [...x.targets, blankTarget(x.targets.length ? "" : "git")])}>
          <Icon name="plus" /> Add git target
        </button>
        <span className="mute">FTP, SFTP, HTTP and S3 targets are coming in a later release.</span>
      </div>
    </FormCard>
  );
}

export function OutputDetail() {
  const { name = "" } = useParams();
  const { user } = useSession();
  const nav = useNavigate();
  const groups = useOutputGroups();
  const devices = useDevices();
  const { run, busy } = useAction();
  const [editing, setEditing] = useState(false);
  const crumbs: [string, string][] = [["/outputs", "Outputs"]];
  if (groups.isPending) return <Loading />;
  const g = groups.data?.items.find((x) => x.metadata.name === name);
  if (!g)
    return (
      <>
        <PageHeader icon="git" title={name} crumbs={crumbs} />
        <ErrorBox error={groups.error ?? new Error("This output group does not exist or you cannot see it.")} />
      </>
    );
  const ds = (devices.data?.items ?? []).filter((d) => (d.spec.outputGroup ?? "default") === name);
  const admin = isAdmin(user);
  return (
    <>
      <PageHeader
        icon="git"
        crumbs={crumbs}
        title={name}
        description={g.metadata.description || `${plural(g.spec.targets?.length ?? 0, "target")}, ${plural(ds.length, "device")}`}
        actions={
          admin && (
            <button type="button" className="btn primary" onClick={() => setEditing(true)}>
              <Icon name="pencil" /> Edit
            </button>
          )
        }
      />
      {admin && editing && <OutputForm group={g} existing={[]} open onDone={() => setEditing(false)} />}
      <Section title="Overview" icon="info" cli={`netrove describe output-group ${name}`}>
        <KV
          items={[
            ["Devices", g.status?.devices ?? ds.length],
            ["Targets", g.spec.targets?.length ?? 0],
            ["Description", g.metadata.description || "—"],
            ["Updated", ago(g.metadata.updatedAt)],
          ]}
        />
      </Section>
      <Section title="Targets" icon="git">
        <SimpleTable
          heads={["Name", "Type", "Repository", "Layout", "Remote", "Branch", "Push credential"]}
          empty="No targets: new versions are stored but not delivered anywhere."
          rows={(g.spec.targets ?? []).map((t) => [
            t.name,
            t.git ? "git" : "unknown",
            t.git?.repository ?? t.name,
            t.git?.layout ?? "flat",
            t.git?.remote ? <code>{t.git.remote}</code> : <span className="mute">local only</span>,
            t.git?.remoteBranch ?? "main",
            t.git?.remoteCredential ?? "—",
          ])}
        />
        <p className="muted-p" style={{ marginTop: 12 }}>
          Delivery state for each version is on the run that created it (open a run from a device's recent runs).
        </p>
      </Section>
      <Section title="Devices using it" icon="router" extra={plural(ds.length, "device")} open={ds.length > 0 && ds.length <= 50}>
        <SimpleTable
          heads={["Device", "State", "Last success"]}
          rows={ds.map((d) => [<Link to={`/devices/${encodeURIComponent(d.metadata.name)}`}>{d.metadata.name}</Link>, <DeviceStatePill d={d} />, ago(d.status?.lastSuccessAt)])}
        />
      </Section>
      {admin && (
        <Section title="Danger zone" icon="trash" open={false}>
          <p className="muted-p">An output group can be deleted once no device uses it. Repositories already written stay on disk.</p>
          <ConfirmDelete
            name={name}
            label="Delete output group"
            busy={busy || ds.length > 0}
            onDelete={() => void run(() => call(api.DELETE("/output-groups/{name}", { params: { path: { name } } })), `Deleted ${name}`).then((ok) => ok && nav("/outputs"))}
          />
        </Section>
      )}
    </>
  );
}
