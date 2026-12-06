import { useEffect, useMemo, useState, type FormEvent } from "react";
import { Link, useNavigate, useParams, useSearchParams } from "react-router";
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
import { ago, bytes, duration, labelText, parseLabels, stamp, ts, until, shortId } from "../lib/format";
import { DataTable, SimpleTable } from "../components/DataTable";
import { ConfirmDelete, ErrorBox, KV, Loading, Section, useFail } from "../components/ui";
import { compact, Field, NameSelect, num } from "../components/forms";
import { DiffView } from "../components/Diff";
import { RunTrace } from "./Runs";

const devPath = (n: string) => `/devices/${encodeURIComponent(n)}`;

export function Devices() {
  const { user } = useSession();
  const devices = useDevices();
  const [params, setParams] = useSearchParams();
  const state = params.get("state") ?? "";
  const { run, busy } = useAction();
  const rows = useMemo(() => {
    const all = devices.data?.items ?? [];
    if (!state) return all;
    const want = state === "failing" ? ["failing", "breaker"] : [state];
    return all.filter((d) => want.includes(deviceState(d)));
  }, [devices.data, state]);

  const backup = (ds: Device[]) =>
    run(
      async () => {
        for (const d of ds) await call(api.POST("/devices/{name}/backup", { params: { path: { name: d.metadata.name } }, body: {} }));
        return ds.length;
      },
      (n) => `Queued ${n} backup${n === 1 ? "" : "s"}`,
      ds.length === 1 ? `netrove backup ${ds[0].metadata.name}` : undefined,
    );
  const setEnabled = (ds: Device[], enabled: boolean) =>
    run(
      async () => {
        for (const d of ds) await putDevice({ ...d, spec: { ...d.spec, enabled } });
        return ds.length;
      },
      (n) => `${enabled ? "Enabled" : "Disabled"} ${n} device${n === 1 ? "" : "s"}`,
    );

  return (
    <>
      <h1>Devices</h1>
      <ErrorBox error={devices.error} title="Cannot load devices" />
      {devices.isPending ? (
        <Loading />
      ) : (
        <DataTable
          id="devices"
          noun="device"
          rows={rows}
          rowKey={(d) => d.metadata.name}
          initialQuery={params.get("q") ?? ""}
          empty={
            canOperate(user) ? (
              <>No devices yet. Add one below, or import an Oxidized router.db with <code>netrove import devices</code>.</>
            ) : (
              "You cannot see any devices. An admin can give you access to a scope."
            )
          }
          filters={
            <label>
              State
              <select
                value={state}
                onChange={(e) => {
                  const p = new URLSearchParams(params);
                  if (e.target.value) p.set("state", e.target.value);
                  else p.delete("state");
                  setParams(p, { replace: true });
                }}
              >
                <option value="">All</option>
                {deviceStates.map((s) => (
                  <option key={s.key} value={s.key}>
                    {s.label}
                  </option>
                ))}
              </select>
            </label>
          }
          bulk={
            canOperate(user)
              ? (sel, clear) => (
                  <>
                    <button disabled={busy} onClick={() => void backup(sel).then(clear)}>
                      Back up now
                    </button>
                    <button disabled={busy} onClick={() => void setEnabled(sel, false).then(clear)}>
                      Disable
                    </button>
                    <button disabled={busy} onClick={() => void setEnabled(sel, true).then(clear)}>
                      Enable
                    </button>
                  </>
                )
              : undefined
          }
          columns={[
            { key: "name", label: "Name", value: (d) => d.metadata.name, render: (d) => <Link to={devPath(d.metadata.name)}>{d.metadata.name}</Link> },
            { key: "address", label: "Address", value: (d) => d.spec.address + (d.spec.port ? `:${d.spec.port}` : "") },
            { key: "template", label: "Template", value: (d) => d.spec.template ?? "" },
            { key: "access", label: "Access profile", value: (d) => d.spec.accessProfile ?? "default" },
            { key: "backupGroup", label: "Backup group", value: (d) => d.spec.backupGroup ?? "daily" },
            { key: "outputGroup", label: "Output group", value: (d) => d.spec.outputGroup ?? "default" },
            { key: "group", label: "Group", value: (d) => d.spec.group ?? "", hidden: true },
            { key: "labels", label: "Labels", value: (d) => labelText(d.metadata.labels), hidden: true },
            {
              key: "state",
              label: "State",
              value: (d) => deviceState(d),
              render: (d) => (
                <>
                  <DeviceStatePill d={d} />{" "}
                  {d.status?.lastFailureClass && ["failing", "breaker"].includes(deviceState(d)) && (
                    <span className="mute">{d.status.lastFailureClass}</span>
                  )}
                </>
              ),
            },
            { key: "last", label: "Last success", numeric: true, value: (d) => ts(d.status?.lastSuccessAt), render: (d) => ago(d.status?.lastSuccessAt) },
            { key: "next", label: "Next run", numeric: true, value: (d) => ts(d.status?.nextRunAt), render: (d) => until(d.status?.nextRunAt) },
            { key: "version", label: "Version", numeric: true, value: (d) => d.status?.latestVersion ?? 0, render: (d) => (d.status?.latestVersion ? `v${d.status.latestVersion}` : "—") },
            { key: "fails", label: "Failures in a row", numeric: true, value: (d) => d.status?.consecutiveFailures ?? 0, hidden: true },
          ]}
        />
      )}
      {canOperate(user) && <DeviceForm />}
    </>
  );
}

async function putDevice(d: Device) {
  return call(
    api.PUT("/devices/{name}", {
      params: { path: { name: d.metadata.name } },
      body: { metadata: d.metadata, spec: d.spec },
    }),
  );
}

/** Creates a device, or edits one when `device` is given. */
function DeviceForm({ device }: { device?: Device }) {
  const nav = useNavigate();
  const templates = useTemplates();
  const profiles = useAccessProfiles();
  const bgroups = useBackupGroups();
  const ogroups = useOutputGroups();
  const { run, busy } = useAction();
  const fail = useFail();
  const init = () => ({
    name: device?.metadata.name ?? "",
    address: device?.spec.address ?? "",
    port: device?.spec.port?.toString() ?? "",
    template: device?.spec.template ?? "",
    accessProfile: device?.spec.accessProfile ?? "default",
    backupGroup: device?.spec.backupGroup ?? "daily",
    outputGroup: device?.spec.outputGroup ?? "default",
    group: device?.spec.group ?? "",
    labels: labelText(device?.metadata.labels),
    description: device?.metadata.description ?? "",
    enabled: device?.spec.enabled ?? true,
  });
  const [f, setF] = useState(init);
  useEffect(() => setF(init()), [device?.metadata.resourceVersion]); // eslint-disable-line react-hooks/exhaustive-deps
  const set = (k: keyof typeof f) => (v: string | boolean) => setF({ ...f, [k]: v });

  const submit = (e: FormEvent) => {
    e.preventDefault();
    let labels: Record<string, string>;
    try {
      labels = parseLabels(f.labels);
    } catch (x) {
      fail(x);
      return;
    }
    const body: Device = {
      metadata: compact({ name: f.name, description: f.description, labels, resourceVersion: device?.metadata.resourceVersion }),
      spec: compact({
        address: f.address,
        port: num(f.port),
        template: f.template,
        accessProfile: f.accessProfile,
        backupGroup: f.backupGroup,
        outputGroup: f.outputGroup,
        group: f.group,
        enabled: f.enabled,
      }),
    };
    if (device) {
      void run(() => putDevice(body), `Saved ${f.name}`, `netrove apply -f ${f.name}.yaml`);
    } else {
      void run(() => call(api.POST("/devices", { body })), `Added ${f.name}`, `netrove create device ${f.name} --address ${f.address}`).then(
        (d) => d && nav(devPath(d.metadata.name)),
      );
    }
  };

  const names = (l?: { items: { metadata: { name: string } }[] }) => (l?.items ?? []).map((x) => x.metadata.name);
  return (
    <Section title={device ? "Settings" : "Add a device"} open={!device ? false : true} cli={device ? `netrove describe device ${device.metadata.name}` : "netrove create device NAME --address ADDRESS"}>
      <form className="grid" onSubmit={submit}>
        {!device && (
          <Field label="Name">
            <input value={f.name} onChange={(e) => set("name")(e.target.value)} required placeholder="chi-core-sw01" />
          </Field>
        )}
        <Field label="Address">
          <input value={f.address} onChange={(e) => set("address")(e.target.value)} required placeholder="10.20.0.1" />
        </Field>
        <Field label="Port (optional)" hint="Overrides the access profile's port">
          <input value={f.port} onChange={(e) => set("port")(e.target.value)} inputMode="numeric" placeholder="from access profile" />
        </Field>
        <label>
          Template
          <select value={f.template} onChange={(e) => set("template")(e.target.value)}>
            <option value="">(none)</option>
            {(templates.data?.items ?? []).map((t) => (
              <option key={t.name} value={t.name}>
                {t.name} · {t.vendor}
              </option>
            ))}
          </select>
        </label>
        <NameSelect label="Access profile" value={f.accessProfile} onChange={set("accessProfile")} names={names(profiles.data)} />
        <NameSelect label="Backup group" value={f.backupGroup} onChange={set("backupGroup")} names={names(bgroups.data)} />
        <NameSelect label="Output group" value={f.outputGroup} onChange={set("outputGroup")} names={names(ogroups.data)} />
        <Field label="Group (git layout)" hint="Used by git layouts with groups, as in Oxidized">
          <input value={f.group} onChange={(e) => set("group")(e.target.value)} placeholder="optional" />
        </Field>
        <Field label="Labels">
          <input value={f.labels} onChange={(e) => set("labels")(e.target.value)} placeholder="site=chi role=core" />
        </Field>
        <Field label="Description">
          <input value={f.description} onChange={(e) => set("description")(e.target.value)} />
        </Field>
        <label className="check">
          <input type="checkbox" checked={f.enabled} onChange={(e) => set("enabled")(e.target.checked)} /> Back up on schedule
        </label>
        <div>
          <button className="pri" disabled={busy}>
            {device ? "Save" : "Add device"}
          </button>
        </div>
      </form>
    </Section>
  );
}

export function DeviceDetail() {
  const { name = "" } = useParams();
  const { user } = useSession();
  const nav = useNavigate();
  const q = useDevice(name);
  const runs = useRuns({ device: name }, 25);
  const classes = useFailureClasses();
  const { run, busy } = useAction();
  const [force, setForce] = useState(false);

  if (q.isPending) return <Loading />;
  if (q.error)
    return (
      <>
        <div className="crumb"><Link to="/devices">Devices</Link> /</div>
        <h1>{name}</h1>
        <ErrorBox error={q.error} />
      </>
    );
  const d = q.data;
  const s = d.status;
  const live = runs.data?.items.find((r) => isLive(r));
  const lastFailed = runs.data?.items.find((r) => r.state === "failed");
  const showTrouble = lastFailed && ["failing", "breaker"].includes(deviceState(d));
  const ops = canOperate(user);

  return (
    <>
      <div className="crumb">
        <Link to="/devices">Devices</Link> /
      </div>
      <h1>
        {d.metadata.name} <DeviceStatePill d={d} />
      </h1>
      {s && !s.ready && (
        <div className="error">
          <b>Not ready to back up:</b>
          <ul style={{ margin: "4px 0 0" }}>
            {s.problems.map((p) => (
              <li key={p}>{p}</li>
            ))}
          </ul>
        </div>
      )}
      <Section title="Overview" cli={`netrove describe device ${d.metadata.name}`}>
        <KV
          items={[
            ["Address", d.spec.address + (d.spec.port ? `:${d.spec.port}` : "")],
            ["Template", d.spec.template ? <Link to={`/templates/${d.spec.template}`}>{d.spec.template}</Link> : "—"],
            ["Access profile", <Link to={`/access-profiles/${encodeURIComponent(d.spec.accessProfile ?? "default")}`}>{d.spec.accessProfile ?? "default"}</Link>],
            ["Backup group", <Link to={`/backup-groups/${encodeURIComponent(d.spec.backupGroup ?? "daily")}`}>{d.spec.backupGroup ?? "daily"}</Link>],
            ["Output group", <Link to={`/outputs/${encodeURIComponent(d.spec.outputGroup ?? "default")}`}>{d.spec.outputGroup ?? "default"}</Link>],
            ["Group", d.spec.group || "—"],
            ["Labels", labelText(d.metadata.labels) || "—"],
            ["Last success", <span title={stamp(s?.lastSuccessAt)}>{ago(s?.lastSuccessAt)}</span>],
            ["Last failure", s?.lastFailureAt ? <span title={stamp(s.lastFailureAt)}>{ago(s.lastFailureAt)} <span className="bad">{s.lastFailureClass}</span></span> : "—"],
            ["Next run", d.spec.enabled === false ? "disabled" : <span title={stamp(s?.nextRunAt)}>{until(s?.nextRunAt)}</span>],
            ["Failures in a row", s?.consecutiveFailures ?? 0],
            ["Circuit breaker", s?.breakerOpenUntil && Date.parse(s.breakerOpenUntil) > Date.now() ? <span className="bad">open, probe {until(s.breakerOpenUntil)}</span> : "closed"],
            ["Latest version", s?.latestVersion ? `v${s.latestVersion}` : "—"],
            ["Description", d.metadata.description || "—"],
          ]}
        />
      </Section>

      {live && (
        <Section title="Backup in progress" extra={<Link to={`/runs/${live.id}`}>open trace</Link>}>
          <RunTrace id={live.id} compact />
        </Section>
      )}

      {showTrouble && (
        <Section title="Troubleshoot" extra={<Link to={`/runs/${lastFailed.id}`}>last failed run</Link>}>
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
          <p>
            <b>What to check:</b>{" "}
            {lastFailed.advice ?? classes.data?.items.find((c) => c.name === lastFailed.failureClass)?.advice ?? "See the run log."}
          </p>
        </Section>
      )}

      <Versions device={d.metadata.name} />

      <Section title="Recent runs" cli={`netrove get runs --device ${d.metadata.name}`}>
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
            <>
              <RunStatePill r={r} /> {r.failureClass && <span className="bad">{r.failureClass}</span>}
            </>,
            r.versionNumber != null ? `v${r.versionNumber}${r.changed ? " (new)" : ""}` : "—",
          ])}
        />
      </Section>

      {ops && <DeviceForm device={d} />}

      {ops && (
        <Section title="Actions" cli={`netrove backup ${d.metadata.name}${force ? " --force" : ""}`}>
          <div className="toolbar">
            <button
              className="pri"
              disabled={busy}
              onClick={() =>
                void run(
                  () => call(api.POST("/devices/{name}/backup", { params: { path: { name: d.metadata.name } }, body: { force } })),
                  (r) => `Backup ${r.state === "queued" ? "queued" : r.state}`,
                ).then((r) => r && nav(`/runs/${r.id}`))
              }
            >
              Back up now
            </button>
            <label title="Store the configuration even if it shrank so much that it looks truncated">
              <input type="checkbox" checked={force} onChange={(e) => setForce(e.target.checked)} /> Accept a much smaller config
            </label>
            <button
              disabled={busy || !s?.breakerOpenUntil}
              onClick={() =>
                void run(() => call(api.POST("/devices/{name}/reset-breaker", { params: { path: { name: d.metadata.name } } })), "Circuit breaker closed")
              }
            >
              Reset circuit breaker
            </button>
            {isAdmin(user) && (
              <button
                disabled={busy}
                onClick={() => {
                  if (window.confirm("Trust whatever SSH host key the device presents on its next backup?"))
                    void run(
                      () => call(api.POST("/devices/{name}/forget-host-key", { params: { path: { name: d.metadata.name } } })),
                      "Host key forgotten",
                      `netrove forget-host-key ${d.metadata.name}`,
                    );
                }}
              >
                Forget SSH host key
              </button>
            )}
          </div>
          <p className="mute">Deleting a device stops its backups. Its configuration history stays in the outputs it was delivered to.</p>
          <ConfirmDelete
            name={d.metadata.name}
            label="Delete device"
            busy={busy}
            onDelete={() =>
              void run(() => call(api.DELETE("/devices/{name}", { params: { path: { name: d.metadata.name } } })), `Deleted ${d.metadata.name}`).then((ok) =>
                ok && nav("/devices"),
              )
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
  const fromN = from ?? items.find((v) => v.number < toN)?.number ?? toN;
  const diff = useDiff(device, fromN, toN);
  const [show, setShow] = useState<number | null>(null);

  return (
    <details className="sec" open id="versions">
      <summary>
        Versions and diff<small>{items.length} versions</small>
      </summary>
      <div className="body">
        <ErrorBox error={vs.error} />
        <SimpleTable
          heads={["Version", "Captured", "Lines", "+", "−", "Size", "From", "To", ""]}
          numeric={[2, 3, 4, 5]}
          empty="No configuration stored yet. It appears after the first successful backup."
          rows={items.slice(0, 50).map((v) => [
            <b>v{v.number}</b>,
            <span title={stamp(v.createdAt)}>{ago(v.createdAt)}</span>,
            v.lines,
            <span className="ok">{v.linesAdded || ""}</span>,
            <span className="bad">{v.linesRemoved || ""}</span>,
            bytes(v.size),
            <input type="radio" name="from" aria-label={`Compare from v${v.number}`} checked={v.number === fromN} onChange={() => setFrom(v.number)} />,
            <input type="radio" name="to" aria-label={`Compare to v${v.number}`} checked={v.number === toN} onChange={() => setTo(v.number)} />,
            <button className="link" onClick={() => setShow(show === v.number ? null : v.number)}>
              {show === v.number ? "Hide" : "View"}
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
          <code>$ netrove diff {device} --from {fromN} --to {toN}</code>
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
      .then((v) => setCfg(v.config))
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
    <div style={{ marginTop: 10 }}>
      <ErrorBox error={err} />
      {cfg == null ? (
        !err && <Loading />
      ) : (
        <>
          <div className="toolbar">
            <b>v{number}</b>
            <button onClick={download}>Download</button>
            <button onClick={() => void navigator.clipboard?.writeText(cfg)}>Copy</button>
          </div>
          <pre className="yaml">{cfg}</pre>
        </>
      )}
    </div>
  );
}
