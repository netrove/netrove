import { useEffect, useMemo, useRef, useState } from "react";
import { Link, useNavigate, useParams, useSearchParams } from "react-router";
import { useQueryClient } from "@tanstack/react-query";
import { api, call, type Device } from "../api/client";
import {
  useAccessProfiles,
  useAction,
  useBackupGroups,
  useDevice,
  useDeviceVersions,
  useDevices,
  useDiff,
  useFailureClasses,
  useOutputGroups,
  useRuns,
  useTemplates,
} from "../lib/queries";
import { canOperate, isAdmin, useSession } from "../lib/session";
import { deviceState, DeviceStatePill, deviceStates, isLive, RunStatePill } from "../lib/status";
import { ago, bytes, duration, labelText, stamp, ts, until, shortId, plural } from "../lib/format";
import * as v from "../lib/validate";
import { DataTable, SimpleTable } from "../components/DataTable";
import { ConfirmDelete, Empty, ErrorBox, FormCard, KV, Loading, Menu, Notice, PageHeader, Section, useConfirm, type MenuItem } from "../components/ui";
import { Icon } from "../components/icons";
import {
  CreatableSelect,
  Field,
  FormErrors,
  FormGroup,
  LabelsEditor,
  NumberInput,
  SelectInput,
  TextArea,
  TextInput,
  Toggle,
  num,
  useForm,
  type OptionGroup,
} from "../components/forms";
import { DiffView } from "../components/Diff";
import { RunTrace } from "./Runs";

const devPath = (n: string) => `/devices/${encodeURIComponent(n)}`;

async function putDevice(d: Device) {
  return call(api.PUT("/devices/{name}", { params: { path: { name: d.metadata.name } }, body: { metadata: d.metadata, spec: d.spec } }));
}

export function Devices() {
  const { user } = useSession();
  const qc = useQueryClient();
  const devices = useDevices();
  const [params, setParams] = useSearchParams();
  const state = params.get("state") ?? "";
  const { run, busy } = useAction();
  const [form, setForm] = useState<{ open: boolean; device?: Device }>({ open: false });
  const [deleting, setDeleting] = useState<string | null>(null);
  const formRef = useRef<HTMLDivElement>(null);
  const ops = canOperate(user);
  const rows = useMemo(() => {
    const all = devices.data?.items ?? [];
    if (!state) return all;
    const want = state === "failing" ? ["failing", "breaker"] : [state];
    return all.filter((d) => want.includes(deviceState(d)));
  }, [devices.data, state]);

  const openForm = (device?: Device) => {
    setForm({ open: true, device });
    window.setTimeout(() => formRef.current?.scrollIntoView({ behavior: "smooth", block: "start" }), 50);
  };
  const backup = (ds: Device[]) =>
    run(
      async () => {
        for (const d of ds) await call(api.POST("/devices/{name}/backup", { params: { path: { name: d.metadata.name } }, body: {} }));
        return ds.length;
      },
      (n) => `Queued ${plural(n, "backup")}`,
      ds.length === 1 ? `netrove backup ${ds[0].metadata.name}` : undefined,
    );
  const setEnabled = (ds: Device[], enabled: boolean) =>
    run(
      async () => {
        for (const d of ds) await putDevice({ ...d, spec: { ...d.spec, enabled } });
        return ds.length;
      },
      (n) => `${enabled ? "Enabled" : "Disabled"} ${plural(n, "device")}`,
    );

  const menu = (d: Device): MenuItem[] => {
    const items: MenuItem[] = [{ label: "View details and versions", icon: "eye", to: devPath(d.metadata.name) }];
    if (ops)
      items.push(
        { label: "Back up now", icon: "play", onClick: () => void backup([d]), disabled: !d.status?.ready || d.spec.enabled === false },
        d.spec.enabled === false
          ? { label: "Enable scheduled backups", icon: "check", onClick: () => void setEnabled([d], true) }
          : { label: "Disable scheduled backups", icon: "pause", onClick: () => void setEnabled([d], false) },
        { label: "Show runs", icon: "activity", to: `/runs?device=${encodeURIComponent(d.metadata.name)}` },
        { divider: true, label: "" },
        { label: "Delete…", icon: "trash", danger: true, onClick: () => setDeleting(d.metadata.name) },
      );
    return items;
  };

  return (
    <>
      <PageHeader
        icon="router"
        title="Devices"
        description="Every network device Netrove backs up. A device is ready once it has a template, an access profile with a credential, a backup group and an output group."
        actions={
          ops && (
            <button type="button" className="btn primary lg" onClick={() => openForm()}>
              <Icon name="plus" /> Add Device
            </button>
          )
        }
      />
      <ErrorBox error={devices.error} title="Cannot load devices" />
      {devices.isPending ? (
        <Loading what="devices" />
      ) : (
        <DataTable
          id="devices"
          noun="device"
          rows={rows}
          rowKey={(d) => d.metadata.name}
          initialQuery={params.get("q") ?? ""}
          activeKey={form.open ? form.device?.metadata.name : undefined}
          onRefresh={() => void qc.invalidateQueries()}
          refreshing={devices.isFetching}
          empty={
            ops ? (
              <Empty icon="router" title="No devices yet">
                Add one with <b>Add Device</b>, or import an Oxidized router.db with <code>netrove import devices</code>.
              </Empty>
            ) : (
              <Empty icon="lock" title="You cannot see any devices">
                An admin can give you access to a scope.
              </Empty>
            )
          }
          filters={
            <label className="control select filter-select">
              <Icon name="filter" className="lead" />
              <select
                value={state}
                aria-label="Filter by state"
                onChange={(e) => {
                  const p = new URLSearchParams(params);
                  if (e.target.value) p.set("state", e.target.value);
                  else p.delete("state");
                  setParams(p, { replace: true });
                }}
              >
                <option value="">All states</option>
                {deviceStates.map((s) => (
                  <option key={s.key} value={s.key}>
                    {s.label}
                  </option>
                ))}
              </select>
              <Icon name="chevronDown" className="chev" />
            </label>
          }
          bulk={
            ops
              ? (sel, clear) => (
                  <>
                    <button type="button" className="btn sm" disabled={busy} onClick={() => void backup(sel).then(clear)}>
                      <Icon name="play" /> Back up now
                    </button>
                    <button type="button" className="btn sm" disabled={busy} onClick={() => void setEnabled(sel, false).then(clear)}>
                      <Icon name="pause" /> Disable
                    </button>
                    <button type="button" className="btn sm" disabled={busy} onClick={() => void setEnabled(sel, true).then(clear)}>
                      <Icon name="check" /> Enable
                    </button>
                  </>
                )
              : undefined
          }
          columns={[
            {
              key: "name",
              label: "Name",
              value: (d) => d.metadata.name,
              render: (d) => (
                <>
                  <Link to={devPath(d.metadata.name)}>{d.metadata.name}</Link>
                  {d.metadata.description && <span className="cell-sub">{d.metadata.description}</span>}
                </>
              ),
            },
            { key: "address", label: "Address", value: (d) => d.spec.address + (d.spec.port ? `:${d.spec.port}` : ""), render: (d) => <code>{d.spec.address + (d.spec.port ? `:${d.spec.port}` : "")}</code> },
            { key: "template", label: "Template", value: (d) => d.spec.template ?? "" },
            { key: "access", label: "Access profile", value: (d) => d.spec.accessProfile ?? "default" },
            { key: "backupGroup", label: "Backup group", value: (d) => d.spec.backupGroup ?? "daily" },
            { key: "outputGroup", label: "Output group", value: (d) => d.spec.outputGroup ?? "default" },
            { key: "group", label: "Device group", value: (d) => d.spec.group ?? "", hidden: true },
            { key: "labels", label: "Labels", value: (d) => labelText(d.metadata.labels), hidden: true },
            {
              key: "state",
              label: "State",
              value: (d) => deviceState(d),
              render: (d) => (
                <span className="split">
                  <DeviceStatePill d={d} />
                  {d.status?.lastFailureClass && ["failing", "breaker"].includes(deviceState(d)) && <span className="mute">{d.status.lastFailureClass}</span>}
                </span>
              ),
            },
            { key: "last", label: "Last success", numeric: true, value: (d) => ts(d.status?.lastSuccessAt), render: (d) => ago(d.status?.lastSuccessAt) },
            { key: "next", label: "Next run", numeric: true, value: (d) => ts(d.status?.nextRunAt), render: (d) => until(d.status?.nextRunAt) },
            { key: "version", label: "Version", numeric: true, value: (d) => d.status?.latestVersion ?? 0, render: (d) => (d.status?.latestVersion ? `v${d.status.latestVersion}` : "—") },
            { key: "fails", label: "Failures in a row", numeric: true, value: (d) => d.status?.consecutiveFailures ?? 0, hidden: true },
          ]}
          actions={(d) => (
            <>
              {ops && (
                <button type="button" className="btn icon" title={`Edit ${d.metadata.name}`} aria-label={`Edit ${d.metadata.name}`} onClick={() => openForm(d)}>
                  <Icon name="pencil" />
                </button>
              )}
              <Menu items={menu(d)} label={`More actions for ${d.metadata.name}`} />
            </>
          )}
        />
      )}
      {ops && (
        <div ref={formRef}>
          <DeviceForm
            key={form.device?.metadata.name ?? "new"}
            device={form.device}
            existing={(devices.data?.items ?? []).map((d) => d.metadata.name)}
            knownGroups={[...new Set((devices.data?.items ?? []).map((d) => d.spec.group).filter((g): g is string => !!g))].sort()}
            knownLabelKeys={[...new Set((devices.data?.items ?? []).flatMap((d) => Object.keys(d.metadata.labels ?? {})))].sort()}
            open={form.open}
            onToggle={(open) => setForm(open ? { open, device: form.device } : { open: false })}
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
          label="Delete device"
          busy={busy}
          consequence="Its backups stop. The configuration history already delivered to outputs (such as git) stays there."
          onDelete={() => void run(() => call(api.DELETE("/devices/{name}", { params: { path: { name: deleting } } })), `Deleted ${deleting}`)}
        />
      )}
    </>
  );
}

type Values = {
  name: string;
  address: string;
  port: string;
  template: string;
  accessProfile: string;
  backupGroup: string;
  outputGroup: string;
  group: string;
  labels: v.LabelRow[];
  description: string;
  enabled: boolean;
};

const SERVER_FIELDS: Record<string, keyof Values> = {
  "metadata.name": "name",
  "metadata.description": "description",
  "metadata.labels": "labels",
  "spec.address": "address",
  "spec.port": "port",
  "spec.template": "template",
  "spec.accessProfile": "accessProfile",
  "spec.backupGroup": "backupGroup",
  "spec.outputGroup": "outputGroup",
  "spec.group": "group",
};

/** Adds a device, or edits one when `device` is given. */
function DeviceForm(props: {
  device?: Device;
  existing: string[];
  knownGroups: string[];
  knownLabelKeys: string[];
  open: boolean;
  onToggle?: (open: boolean) => void;
  onDone?: () => void;
}) {
  const { device } = props;
  const nav = useNavigate();
  const templates = useTemplates();
  const profiles = useAccessProfiles();
  const bgroups = useBackupGroups();
  const ogroups = useOutputGroups();
  const { run, busy } = useAction();
  const names = (l?: { items: { metadata: { name: string } }[] }) => (l?.items ?? []).map((x) => x.metadata.name);
  // Others' personal profiles cannot be picked (the server refuses), but a device keeps the one it has.
  const { user: me } = useSession();
  const profileNames = (profiles.data?.items ?? [])
    .filter((p) => !p.metadata.owner || p.metadata.owner === me.username || p.metadata.name === device?.spec.accessProfile)
    .map((p) => p.metadata.name);
  const bgNames = names(bgroups.data);
  const ogNames = names(ogroups.data);
  const pick = (want: string, have: string[]) => (have.length === 0 || have.includes(want) ? want : have[0]);

  const init = (): Values => ({
    name: device?.metadata.name ?? "",
    address: device?.spec.address ?? "",
    port: device?.spec.port?.toString() ?? "",
    template: device?.spec.template ?? "",
    accessProfile: device?.spec.accessProfile ?? pick("default", profileNames),
    backupGroup: device?.spec.backupGroup ?? pick("daily", bgNames),
    outputGroup: device?.spec.outputGroup ?? pick("default", ogNames),
    group: device?.spec.group ?? "",
    labels: v.mapToLabels(device?.metadata.labels),
    description: device?.metadata.description ?? "",
    enabled: device?.spec.enabled ?? true,
  });
  const f = useForm<Values>(init, (x) => ({
    name: device ? undefined : v.check(x.name, v.name, (n) => (props.existing.includes(n) ? `A device named ${n} already exists.` : undefined)),
    address: v.host(x.address),
    port: v.port(x.port),
    template: x.template ? undefined : "Pick the kind of device.",
    accessProfile: x.accessProfile ? undefined : "Pick how to connect.",
    backupGroup: x.backupGroup ? undefined : "Pick when to back it up.",
    outputGroup: x.outputGroup ? undefined : "Pick where versions go.",
    group: v.group(x.group),
    labels: v.labelErrors(x.labels).some((e) => e.key || e.value) ? "Fix the labels marked below." : undefined,
    description: v.maxLen(1000)(x.description),
  }));
  const x = f.values;
  useEffect(() => f.reset(init()), [device?.metadata.resourceVersion, profiles.isSuccess, bgroups.isSuccess, ogroups.isSuccess]); // eslint-disable-line react-hooks/exhaustive-deps

  const tplGroups: OptionGroup[] = useMemo(() => {
    const by = new Map<string, { value: string; label: string }[]>();
    for (const t of templates.data?.items ?? []) {
      const vendor = t.vendor || "Other";
      if (!by.has(vendor)) by.set(vendor, []);
      by.get(vendor)!.push({ value: t.name, label: `${t.name}${t.platforms?.length ? ` — ${t.platforms.join(", ")}` : ""}` });
    }
    return [...by.entries()].sort(([a], [b]) => a.localeCompare(b)).map(([label, options]) => ({ label, options }));
  }, [templates.data]);
  const profile = profiles.data?.items.find((p) => p.metadata.name === x.accessProfile);
  const defaultPort = profile ? String(profile.spec.port ?? (profile.spec.protocol === "telnet" ? 23 : 22)) : "22";

  const submit = f.onSubmit((x) => {
    const body: Device = {
      metadata: {
        name: x.name,
        description: x.description || undefined,
        labels: v.labelsToMap(x.labels),
        resourceVersion: device?.metadata.resourceVersion,
      },
      spec: {
        address: x.address.trim(),
        port: num(x.port),
        template: x.template,
        accessProfile: x.accessProfile,
        backupGroup: x.backupGroup,
        outputGroup: x.outputGroup,
        group: x.group || undefined,
        enabled: x.enabled,
      },
    };
    const onError = (e: unknown) => f.serverError(e, SERVER_FIELDS);
    if (device) void run(() => putDevice(body), `Saved ${x.name}`, `netrove apply -f ${x.name}.yaml`, onError).then((ok) => ok && props.onDone?.());
    else
      void run(() => call(api.POST("/devices", { body })), `Added ${x.name}`, `netrove create device ${x.name} --address ${x.address}`, onError).then((d) => {
        if (!d) return;
        props.onDone?.();
        nav(devPath(d.metadata.name));
      });
  });

  return (
    <FormCard
      icon={device ? "pencil" : "plus"}
      title={device ? `Edit device ${device.metadata.name}` : "Add a Device"}
      open={props.open}
      onToggle={props.onToggle}
      onSubmit={submit}
      onCancel={() => {
        f.reset(init());
        props.onDone?.();
      }}
      submitLabel={device ? "Save changes" : "Add Device"}
      busy={busy}
      formRef={f.formRef}
      problems={f.problems}
      showProblems={f.submitted}
      cli={device ? undefined : `netrove create device ${x.name || "NAME"} --address ${x.address || "ADDRESS"}${x.template ? ` --template ${x.template}` : ""}`}
    >
      <FormErrors items={f.serverOther} />
      <FormGroup title="Device" description="What the device is and where to reach it." />
      <Field label="Name" required info="A unique name for the device, usually its hostname. Used in git file names and the CLI. It cannot be changed later." hint={device ? "The name cannot be changed." : "Lowercase letters, digits, '.', '_' or '-'."} error={f.err("name")}>
        <TextInput {...f.bind("name")} icon="tag" placeholder="e.g. chi-core-sw01" disabled={!!device} autoFocus={!device} maxLength={63} />
      </Field>
      <Field label="Address" required info="The hostname or IP address (IPv4 or IPv6) Netrove connects to. Leave the port out; it goes in the Port field." error={f.err("address")}>
        <TextInput {...f.bind("address")} icon="globe" placeholder="e.g. 10.20.0.1 or sw01.example.net" mono />
      </Field>
      <Field label="Port" info="Only set this when the device listens on a different port than its access profile uses. Leave it empty to use the profile's port." hint={`Empty uses the access profile's port (${defaultPort}).`} error={f.err("port")}>
        <NumberInput {...f.bind("port")} icon="plug" min={1} max={65535} placeholder={defaultPort} />
      </Field>
      <Field label="Template" required info="The kind of device. The template says how to log in, which commands produce the configuration and how to clean it." error={f.err("template")}>
        <SelectInput {...f.bind("template")} icon="template" groups={tplGroups} placeholder={templates.isPending ? "Loading templates…" : "Pick a device type…"} />
      </Field>

      <FormGroup title="Assignments" description="How Netrove connects, when it backs the device up and where new versions go." />
      <Field label="Access profile" required info="How to connect: protocol, port and the credentials to try in order. Manage them under Access Profiles." error={f.err("accessProfile")}>
        <SelectInput {...f.bind("accessProfile")} icon="key" options={profileNames.map((n) => ({ value: n, label: n }))} placeholder={profileNames.length ? undefined : "No access profiles yet"} />
      </Field>
      <Field label="Backup group" required info="When the device is backed up and how failures are retried. Manage them under Backup Groups." error={f.err("backupGroup")}>
        <SelectInput {...f.bind("backupGroup")} icon="database" options={bgNames.map((n) => ({ value: n, label: n }))} placeholder={bgNames.length ? undefined : "No backup groups yet"} />
      </Field>
      <Field label="Output group" required info="Where new configuration versions are delivered, such as a git repository. Manage them under Outputs." error={f.err("outputGroup")}>
        <SelectInput {...f.bind("outputGroup")} icon="git" options={ogNames.map((n) => ({ value: n, label: n }))} placeholder={ogNames.length ? undefined : "No output groups yet"} />
      </Field>
      <Field label="Device group" info="Optional. Groups devices the way Oxidized does: git layouts with groups put each group in its own folder or repository, and scopes can select devices by group." hint="Optional." error={f.err("group")}>
        <CreatableSelect {...f.bind("group")} icon="folder" options={props.knownGroups} placeholder="No group" newLabel="＋ New group…" newPlaceholder="e.g. dc-east" />
      </Field>

      <FormGroup title="Details" />
      <Field span={7} label="Labels" info="Key = value tags such as site=chicago or role=core. Scopes use them to decide who sees the device, and the device list can search them." error={f.err("labels")}>
        <LabelsEditor rows={x.labels} onChange={(rows) => f.set("labels", rows)} showErrors={f.submitted || x.labels.some((r) => r.key !== "" || r.value !== "")} keys={props.knownLabelKeys} />
      </Field>
      <Field span={5} label="Description" info="Optional. Shown under the name in the device list." error={f.err("description")}>
        <TextArea {...f.bind("description")} icon="file" placeholder="Optional description…" rows={3} maxLength={1000} />
      </Field>
      <div style={{ gridColumn: "1 / -1" }}>
        <Toggle
          checked={x.enabled}
          onChange={(b) => f.set("enabled", b)}
          label="Back up on schedule"
          description="Turn off to stop scheduled backups of this device without deleting it. Manual backups still work."
        />
      </div>
    </FormCard>
  );
}

export function DeviceDetail() {
  const { name = "" } = useParams();
  const { user } = useSession();
  const nav = useNavigate();
  const q = useDevice(name);
  const runs = useRuns({ device: name }, 25);
  const classes = useFailureClasses();
  const devices = useDevices();
  const { run, busy } = useAction();
  const confirm = useConfirm();
  const [editing, setEditing] = useState(false);
  const crumbs: [string, string][] = [["/devices", "Devices"]];

  if (q.isPending) return <Loading />;
  if (q.error)
    return (
      <>
        <PageHeader icon="router" title={name} crumbs={crumbs} />
        <ErrorBox error={q.error} />
      </>
    );
  const d = q.data;
  const s = d.status;
  const live = runs.data?.items.find((r) => isLive(r));
  const lastFailed = runs.data?.items.find((r) => r.state === "failed");
  const showTrouble = lastFailed && ["failing", "breaker"].includes(deviceState(d));
  const ops = canOperate(user);
  const backup = (force: boolean) =>
    void run(
      () => call(api.POST("/devices/{name}/backup", { params: { path: { name: d.metadata.name } }, body: { force } })),
      (r) => `Backup ${r.state === "queued" ? "queued" : r.state}`,
      `netrove backup ${d.metadata.name}${force ? " --force" : ""}`,
    ).then((r) => r && nav(`/runs/${r.id}`));

  const more: MenuItem[] = [
    {
      label: "Back up, accepting a much smaller config",
      icon: "alert",
      onClick: async () => {
        if (
          await confirm({
            title: "Accept a much smaller configuration?",
            message: "Netrove normally refuses a configuration that shrank so much it looks truncated. Use this when the device really lost most of its configuration on purpose.",
            confirmLabel: "Back up and accept",
            icon: "alert",
          })
        )
          backup(true);
      },
    },
    {
      label: "Reset circuit breaker",
      icon: "refresh",
      disabled: !s?.breakerOpenUntil,
      onClick: () => void run(() => call(api.POST("/devices/{name}/reset-breaker", { params: { path: { name: d.metadata.name } } })), "Circuit breaker closed"),
    },
    { label: "Show all runs", icon: "activity", to: `/runs?device=${encodeURIComponent(d.metadata.name)}` },
  ];
  if (isAdmin(user))
    more.push({
      label: "Forget SSH host key…",
      icon: "key",
      onClick: async () => {
        if (
          await confirm({
            title: "Forget the SSH host key?",
            message: "On its next backup Netrove trusts whatever host key the device presents and remembers it. Do this only after the device's key changed on purpose (for example a replaced device).",
            confirmLabel: "Forget host key",
            danger: true,
          })
        )
          void run(() => call(api.POST("/devices/{name}/forget-host-key", { params: { path: { name: d.metadata.name } } })), "Host key forgotten", `netrove forget-host-key ${d.metadata.name}`);
      },
    });

  return (
    <>
      <PageHeader
        icon="router"
        crumbs={crumbs}
        title={d.metadata.name}
        badge={<DeviceStatePill d={d} />}
        description={d.metadata.description || `${d.spec.template ?? "No template"} at ${d.spec.address}${d.spec.port ? `:${d.spec.port}` : ""}`}
        actions={
          ops && (
            <>
              <button type="button" className="btn primary" disabled={busy} onClick={() => backup(false)}>
                <Icon name="play" /> Back up now
              </button>
              <button type="button" className="btn" onClick={() => setEditing(true)}>
                <Icon name="pencil" /> Edit
              </button>
              <Menu items={more} />
            </>
          )
        }
      />
      {s && !s.ready && (
        <Notice tone="warn">
          <b>Not ready to back up.</b>
          <ul>
            {s.problems.map((p) => (
              <li key={p}>{p}</li>
            ))}
          </ul>
        </Notice>
      )}
      {ops && editing && (
        <DeviceForm
          device={d}
          existing={[]}
          knownGroups={[...new Set((devices.data?.items ?? []).map((x) => x.spec.group).filter((g): g is string => !!g))].sort()}
          knownLabelKeys={[...new Set((devices.data?.items ?? []).flatMap((x) => Object.keys(x.metadata.labels ?? {})))].sort()}
          open
          onDone={() => setEditing(false)}
        />
      )}
      <Section title="Overview" icon="info" cli={`netrove describe device ${d.metadata.name}`}>
        <KV
          items={[
            ["Address", <code>{d.spec.address + (d.spec.port ? `:${d.spec.port}` : "")}</code>],
            ["Template", d.spec.template ? <Link to={`/templates/${d.spec.template}`}>{d.spec.template}</Link> : "—"],
            ["Access profile", <Link to={`/access-profiles/${encodeURIComponent(d.spec.accessProfile ?? "default")}`}>{d.spec.accessProfile ?? "default"}</Link>],
            ["Backup group", <Link to={`/backup-groups/${encodeURIComponent(d.spec.backupGroup ?? "daily")}`}>{d.spec.backupGroup ?? "daily"}</Link>],
            ["Output group", <Link to={`/outputs/${encodeURIComponent(d.spec.outputGroup ?? "default")}`}>{d.spec.outputGroup ?? "default"}</Link>],
            ["Device group", d.spec.group || "—"],
            ["Labels", labelText(d.metadata.labels) || "—"],
            ["Last success", <span title={stamp(s?.lastSuccessAt)}>{ago(s?.lastSuccessAt)}</span>],
            ["Last failure", s?.lastFailureAt ? <span title={stamp(s.lastFailureAt)}>{ago(s.lastFailureAt)} <span className="bad">{s.lastFailureClass}</span></span> : "—"],
            ["Next run", d.spec.enabled === false ? "disabled" : <span title={stamp(s?.nextRunAt)}>{until(s?.nextRunAt)}</span>],
            ["Failures in a row", s?.consecutiveFailures ?? 0],
            ["Circuit breaker", s?.breakerOpenUntil && Date.parse(s.breakerOpenUntil) > Date.now() ? <span className="bad">open, probe {until(s.breakerOpenUntil)}</span> : "closed"],
            ["Latest version", s?.latestVersion ? `v${s.latestVersion}` : "—"],
          ]}
        />
      </Section>

      {live && (
        <Section title="Backup in progress" icon="activity" extra={<Link to={`/runs/${live.id}`}>open trace</Link>}>
          <RunTrace id={live.id} compact />
        </Section>
      )}

      {showTrouble && (
        <Section title="Troubleshoot" icon="alert" extra={<Link to={`/runs/${lastFailed.id}`}>last failed run</Link>}>
          <p>
            <b className="bad">{lastFailed.failureClass}</b> {lastFailed.message && <>— {lastFailed.message}</>}
          </p>
          <ol className="steps">
            {lastFailed.steps.map((st, i) => (
              <li key={i}>
                <b className={st.ok ? "ok" : "bad"}>{st.ok ? "✓" : "✗"}</b> {st.name} <span>{duration(st.durationMs)} {st.detail}</span>
              </li>
            ))}
          </ol>
          <Notice tone="info">
            <b>What to check:</b> {lastFailed.advice ?? classes.data?.items.find((c) => c.name === lastFailed.failureClass)?.advice ?? "See the run log."}
          </Notice>
        </Section>
      )}

      <Versions device={d.metadata.name} />

      <Section title="Recent runs" icon="activity" cli={`netrove get runs --device ${d.metadata.name}`}>
        <ErrorBox error={runs.error} />
        <SimpleTable
          heads={["Run", "Queued", "Reason", "Collector", "Took", "Result", "Version"]}
          empty="No backups yet."
          rows={(runs.data?.items ?? []).map((r) => [
            <Link to={`/runs/${r.id}`}>{shortId(r.id)}</Link>,
            ago(r.queuedAt),
            r.reason + (r.attempt > 1 ? ` #${r.attempt}` : ""),
            r.collector ?? "—",
            duration(r.durationMs),
            <span className="split">
              <RunStatePill r={r} /> {r.failureClass && <span className="bad">{r.failureClass}</span>}
            </span>,
            r.versionNumber != null ? `v${r.versionNumber}${r.changed ? " (new)" : ""}` : "—",
          ])}
        />
      </Section>

      {ops && (
        <Section title="Danger zone" icon="trash" open={false}>
          <p className="muted-p">Deleting a device stops its backups. Its configuration history stays in the outputs it was delivered to.</p>
          <ConfirmDelete
            name={d.metadata.name}
            label="Delete device"
            busy={busy}
            consequence="Its backups stop. History already delivered to outputs stays there."
            onDelete={() =>
              void run(() => call(api.DELETE("/devices/{name}", { params: { path: { name: d.metadata.name } } })), `Deleted ${d.metadata.name}`).then((ok) => ok && nav("/devices"))
            }
          />
        </Section>
      )}
    </>
  );
}

function Versions({ device }: { device: string }) {
  const [params] = useSearchParams();
  const vs = useDeviceVersions(device);
  const items = vs.data?.items ?? [];
  const [to, setTo] = useState<number | null>(params.get("to") ? Number(params.get("to")) : null);
  const [from, setFrom] = useState<number | null>(null);
  const latest = items[0]?.number;
  const toN = to ?? latest ?? -1;
  const fromN = from ?? items.find((x) => x.number < toN)?.number ?? toN;
  const diff = useDiff(device, fromN, toN);
  const [show, setShow] = useState<number | null>(null);

  return (
    <details className="card sec" open id="versions">
      <summary>
        <Icon name="chevronRight" className="sec-chev" />
        <Icon name="git" className="sec-ico" />
        <span className="sec-title">Versions and diff</span>
        <small>{plural(items.length, "version")}</small>
      </summary>
      <div className="body">
        <ErrorBox error={vs.error} />
        <SimpleTable
          heads={["Version", "Captured", "Lines", "+", "−", "Size", "Compare from", "to", ""]}
          numeric={[2, 3, 4, 5]}
          empty="No configuration stored yet. It appears after the first successful backup."
          rows={items.slice(0, 50).map((x) => [
            <b>v{x.number}</b>,
            <span title={stamp(x.createdAt)}>{ago(x.createdAt)}</span>,
            x.lines,
            <span className="ok">{x.linesAdded || ""}</span>,
            <span className="bad">{x.linesRemoved || ""}</span>,
            bytes(x.size),
            <input type="radio" name="from" aria-label={`Compare from v${x.number}`} checked={x.number === fromN} onChange={() => setFrom(x.number)} />,
            <input type="radio" name="to" aria-label={`Compare to v${x.number}`} checked={x.number === toN} onChange={() => setTo(x.number)} />,
            <button type="button" className="btn sm" onClick={() => setShow(show === x.number ? null : x.number)}>
              <Icon name={show === x.number ? "eyeOff" : "eye"} size={14} /> {show === x.number ? "Hide" : "View"}
            </button>,
          ])}
        />
        {show != null && <ConfigView device={device} number={show} />}
        {items.length > 1 && fromN !== toN && (
          <>
            <p style={{ marginBottom: 0 }}>
              <b>
                v{fromN} → v{toN}
              </b>{" "}
              {diff.data && (
                <>
                  <span className="ok">+{diff.data.linesAdded}</span> <span className="bad">−{diff.data.linesRemoved}</span>
                </>
              )}
            </p>
            <ErrorBox error={diff.error} />
            {diff.isPending ? <Loading /> : diff.data && <DiffView unified={diff.data.unified} />}
          </>
        )}
        <div className="cli">
          <Icon name="terminal" size={14} />
          <code>
            netrove diff {device} --from {fromN} --to {toN}
          </code>
        </div>
      </div>
    </details>
  );
}

function ConfigView({ device, number }: { device: string; number: number }) {
  const [cfg, setCfg] = useState<string | null>(null);
  const [err, setErr] = useState<unknown>(null);
  useEffect(() => {
    setCfg(null);
    call(api.GET("/devices/{name}/versions/{number}", { params: { path: { name: device, number } } }))
      .then((x) => setCfg(x.config))
      .catch(setErr);
  }, [device, number]);
  const download = () => {
    const a = document.createElement("a");
    a.href = URL.createObjectURL(new Blob([cfg ?? ""], { type: "text/plain" }));
    a.download = `${device}-v${number}.cfg`;
    a.click();
    URL.revokeObjectURL(a.href);
  };
  return (
    <div style={{ marginTop: 12 }}>
      <ErrorBox error={err} />
      {cfg == null ? (
        !err && <Loading />
      ) : (
        <>
          <div className="toolbar">
            <b>v{number}</b>
            <button type="button" className="btn sm" onClick={download}>
              <Icon name="download" size={14} /> Download
            </button>
            <button type="button" className="btn sm" onClick={() => void navigator.clipboard?.writeText(cfg)}>
              <Icon name="copy" size={14} /> Copy
            </button>
          </div>
          <pre className="yaml">{cfg}</pre>
        </>
      )}
    </div>
  );
}
