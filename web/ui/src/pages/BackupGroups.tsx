import { useEffect, useState, type FormEvent } from "react";
import { Link, useNavigate, useParams } from "react-router";
import { api, call, type S } from "../api/client";
import { useAction, useBackupGroups, useDevices, useRuns } from "../lib/queries";
import { canOperate, isAdmin, useSession } from "../lib/session";
import { deviceState, DeviceStatePill, RunStatePill } from "../lib/status";
import { ago, plural, until } from "../lib/format";
import { DataTable, SimpleTable } from "../components/DataTable";
import { ConfirmDelete, ErrorBox, KV, Loading, Pill, Section } from "../components/ui";
import { compact, Field, num } from "../components/forms";
import { QueueChart, RunRateChart } from "../components/charts";
import { SchedulePreview } from "../components/SchedulePreview";

type Group = S["BackupGroup"];
const path = (n: string) => `/backup-groups/${encodeURIComponent(n)}`;

export function scheduleText(s?: S["Schedule"]): string {
  if (!s) return "—";
  if (s.every) return `every ${s.every}`;
  if (s.dailyAt) return `daily at ${s.dailyAt} ${s.timezone ?? "UTC"}`;
  if (s.cron) return `cron ${s.cron} (${s.timezone ?? "UTC"})`;
  return "—";
}

export function BackupGroups() {
  const { user } = useSession();
  const groups = useBackupGroups();
  const devices = useDevices();
  const running = useRuns({ state: "running" }, 1000);
  const queued = useRuns({ state: "queued" }, 1000);
  const count = (l: { items: { backupGroup: string }[] } | undefined, g: string) => l?.items.filter((r) => r.backupGroup === g).length ?? 0;
  const devs = (g: string) => (devices.data?.items ?? []).filter((d) => (d.spec.backupGroup ?? "daily") === g);
  return (
    <>
      <h1>Backup Groups</h1>
      <p className="mute">A backup group decides when its devices are backed up, how many at once, and how failures are retried.</p>
      <ErrorBox error={groups.error} />
      {groups.isPending ? (
        <Loading />
      ) : (
        <DataTable
          id="backup-groups"
          noun="backup group"
          rows={groups.data?.items ?? []}
          rowKey={(g) => g.metadata.name}
          columns={[
            { key: "name", label: "Name", value: (g) => g.metadata.name, render: (g) => <Link to={path(g.metadata.name)}>{g.metadata.name}</Link> },
            { key: "devices", label: "Devices", numeric: true, value: (g) => g.status?.devices ?? 0 },
            { key: "schedule", label: "Schedule", value: (g) => scheduleText(g.spec.schedule) },
            { key: "state", label: "State", value: (g) => (g.spec.paused ? 1 : 0), render: (g) => (g.spec.paused ? <Pill tone="mute">Paused</Pill> : <Pill tone="ok">Active</Pill>) },
            { key: "running", label: "Running", numeric: true, value: (g) => count(running.data, g.metadata.name) },
            { key: "queued", label: "Queued", numeric: true, value: (g) => count(queued.data, g.metadata.name) },
            {
              key: "failing",
              label: "Failing",
              numeric: true,
              value: (g) => devs(g.metadata.name).filter((d) => ["failing", "breaker"].includes(deviceState(d))).length,
              render: (g) => {
                const n = devs(g.metadata.name).filter((d) => ["failing", "breaker"].includes(deviceState(d))).length;
                return <span className={n ? "bad" : undefined}>{n}</span>;
              },
            },
            { key: "concurrency", label: "Concurrency", numeric: true, value: (g) => g.spec.concurrency ?? 16 },
            { key: "priority", label: "Priority", numeric: true, value: (g) => g.spec.priority ?? 0 },
            { key: "retry", label: "Attempts", numeric: true, value: (g) => g.spec.retry?.attempts ?? 3, hidden: true },
            { key: "breaker", label: "Breaker after", numeric: true, value: (g) => g.spec.breaker?.consecutiveFailures ?? 5, hidden: true },
          ]}
        />
      )}
      {isAdmin(user) && (
        <Section title="Add a backup group" open={false} cli="netrove create backup-group NAME --every 4h">
          <GroupForm />
        </Section>
      )}
    </>
  );
}

function GroupForm({ group }: { group?: Group }) {
  const nav = useNavigate();
  const { run, busy } = useAction();
  const init = () => {
    const s = group?.spec;
    return {
      name: group?.metadata.name ?? "",
      description: group?.metadata.description ?? "",
      mode: s?.schedule?.cron ? "cron" : s?.schedule?.dailyAt ? "daily" : "every",
      cron: s?.schedule?.cron ?? "0 2 * * *",
      every: s?.schedule?.every ?? "4h",
      dailyAt: s?.schedule?.dailyAt ?? "02:00",
      timezone: s?.schedule?.timezone ?? Intl.DateTimeFormat().resolvedOptions().timeZone ?? "UTC",
      concurrency: String(s?.concurrency ?? 16),
      priority: String(s?.priority ?? 0),
      attempts: String(s?.retry?.attempts ?? 3),
      initialBackoff: s?.retry?.initialBackoff ?? "30s",
      maxBackoff: s?.retry?.maxBackoff ?? "10m",
      failures: String(s?.breaker?.consecutiveFailures ?? 5),
      openFor: s?.breaker?.openFor ?? "1h",
      paused: s?.paused ?? false,
    };
  };
  const [f, setF] = useState(init);
  useEffect(() => setF(init()), [group?.metadata.resourceVersion]); // eslint-disable-line react-hooks/exhaustive-deps
  const set = (k: keyof typeof f) => (e: { target: { value: string } }) => setF({ ...f, [k]: e.target.value });

  const schedule: S["Schedule"] =
    f.mode === "every" ? { every: f.every } : f.mode === "cron" ? { cron: f.cron, timezone: f.timezone } : { dailyAt: f.dailyAt, timezone: f.timezone };

  const submit = (e: FormEvent) => {
    e.preventDefault();
    const body: Group = {
      metadata: compact({ name: f.name, description: f.description, labels: group?.metadata.labels, resourceVersion: group?.metadata.resourceVersion }),
      spec: {
        schedule,
        concurrency: num(f.concurrency),
        priority: num(f.priority),
        paused: f.paused,
        retry: compact({ attempts: num(f.attempts), initialBackoff: f.initialBackoff, maxBackoff: f.maxBackoff }),
        breaker: compact({ consecutiveFailures: num(f.failures), openFor: f.openFor }),
      },
    };
    if (group) void run(() => call(api.PUT("/backup-groups/{name}", { params: { path: { name: f.name } }, body })), `Saved ${f.name}`);
    else void run(() => call(api.POST("/backup-groups", { body })), `Added ${f.name}`).then((g) => g && nav(path(g.metadata.name)));
  };

  return (
    <form className="grid" onSubmit={submit}>
      {!group && (
        <Field label="Name">
          <input value={f.name} onChange={set("name")} required placeholder="every-4h" />
        </Field>
      )}
      <label>
        Schedule
        <select value={f.mode} onChange={set("mode")}>
          <option value="every">At an interval</option>
          <option value="daily">Daily at a time</option>
          <option value="cron">Cron expression</option>
        </select>
      </label>
      {f.mode === "every" && (
        <Field label="Every" hint="At least 5m. Start times are spread across the interval.">
          <input value={f.every} onChange={set("every")} required placeholder="4h" />
        </Field>
      )}
      {f.mode === "daily" && (
        <Field label="At (HH:MM)" hint="Start times are spread over the following 30 minutes.">
          <input value={f.dailyAt} onChange={set("dailyAt")} required pattern="\d{2}:\d{2}" />
        </Field>
      )}
      {f.mode === "cron" && (
        <Field label="Cron (minute hour day month weekday)" hint="Five fields, or @hourly, @daily, @weekly. Runs must be at least 5m apart.">
          <input value={f.cron} onChange={set("cron")} required placeholder="0 2,14 * * 1-5" spellCheck={false} style={{ fontFamily: "var(--mono)" }} />
        </Field>
      )}
      {f.mode !== "every" && (
        <Field label="Time zone">
          <input value={f.timezone} onChange={set("timezone")} placeholder="America/Chicago" list="netrove-timezones" />
        </Field>
      )}
      {f.mode !== "every" && (
        <datalist id="netrove-timezones">
          {Intl.supportedValuesOf("timeZone").map((z) => (
            <option key={z} value={z} />
          ))}
        </datalist>
      )}
      <div className="wide">
        <SchedulePreview schedule={schedule} />
      </div>
      <Field label="Concurrency" hint="Maximum backups running at once for this group">
        <input value={f.concurrency} onChange={set("concurrency")} inputMode="numeric" />
      </Field>
      <Field label="Priority" hint="Higher runs first when collectors are busy">
        <input value={f.priority} onChange={set("priority")} inputMode="numeric" />
      </Field>
      <Field label="Attempts" hint="Total attempts for retryable failures, including the first">
        <input value={f.attempts} onChange={set("attempts")} inputMode="numeric" />
      </Field>
      <Field label="First retry after">
        <input value={f.initialBackoff} onChange={set("initialBackoff")} />
      </Field>
      <Field label="Longest retry wait">
        <input value={f.maxBackoff} onChange={set("maxBackoff")} />
      </Field>
      <Field label="Open breaker after failures" hint="Failed runs in a row that pause a device's backups">
        <input value={f.failures} onChange={set("failures")} inputMode="numeric" />
      </Field>
      <Field label="Breaker stays open for">
        <input value={f.openFor} onChange={set("openFor")} />
      </Field>
      <Field label="Description">
        <input value={f.description} onChange={set("description")} />
      </Field>
      <div>
        <button className="pri" disabled={busy}>
          {group ? "Save" : "Add backup group"}
        </button>
      </div>
    </form>
  );
}

export function BackupGroupDetail() {
  const { name = "" } = useParams();
  const { user } = useSession();
  const nav = useNavigate();
  const groups = useBackupGroups();
  const devices = useDevices();
  const running = useRuns({ backupGroup: name, state: "running" }, 200);
  const queued = useRuns({ backupGroup: name, state: "queued" }, 200);
  const { run, busy } = useAction();
  if (groups.isPending) return <Loading />;
  const g = groups.data?.items.find((x) => x.metadata.name === name);
  const crumb = (
    <div className="crumb">
      <Link to="/backup-groups">Backup Groups</Link> /
    </div>
  );
  if (!g)
    return (
      <>
        {crumb}
        <h1>{name}</h1>
        <ErrorBox error={groups.error ?? new Error("This backup group does not exist or you cannot see it.")} />
      </>
    );
  const ds = (devices.data?.items ?? []).filter((d) => (d.spec.backupGroup ?? "daily") === name);
  const breakers = ds.filter((d) => deviceState(d) === "breaker");
  const failing = ds.filter((d) => deviceState(d) === "failing");
  const now = Date.now();
  const ticks = ds.map((d) => d.status?.nextRunAt).filter((t): t is string => !!t && Date.parse(t) - now < 86_400_000);
  const q = [...(running.data?.items ?? []), ...(queued.data?.items ?? [])];
  const setPaused = (paused: boolean) =>
    run(
      () => call(api.PUT("/backup-groups/{name}", { params: { path: { name } }, body: { metadata: g.metadata, spec: { ...g.spec, paused } } })),
      paused ? "Paused" : "Resumed",
    );

  return (
    <>
      {crumb}
      <h1>
        {name} {g.spec.paused ? <Pill tone="mute">Paused</Pill> : <Pill tone="ok">Active</Pill>}
      </h1>
      <Section title="Overview" cli={`netrove describe backup-group ${name}`}>
        <KV
          items={[
            ["Schedule", scheduleText(g.spec.schedule)],
            ["Devices", <Link to={`/devices?q=${encodeURIComponent(name)}`}>{g.status?.devices ?? ds.length}</Link>],
            ["Running / queued", `${running.data?.items.length ?? "—"} / ${queued.data?.items.length ?? "—"}`],
            ["Failing", <span className={failing.length ? "bad" : undefined}>{failing.length}</span>],
            ["Breakers open", <span className={breakers.length ? "bad" : undefined}>{breakers.length}</span>],
            ["Concurrency", g.spec.concurrency ?? 16],
            ["Priority", g.spec.priority ?? 0],
            ["Retry", `${g.spec.retry?.attempts ?? 3} attempts, ${g.spec.retry?.initialBackoff ?? "30s"} to ${g.spec.retry?.maxBackoff ?? "10m"}`],
            ["Circuit breaker", `after ${g.spec.breaker?.consecutiveFailures ?? 5} failures, for ${g.spec.breaker?.openFor ?? "1h"}`],
            ["Description", g.metadata.description || "—"],
          ]}
        />
      </Section>
      <div className="grid2">
        <Section title="Run rate" extra="per minute">
          <RunRateChart filter={{ backupGroup: name }} />
        </Section>
        <Section title="Run queue">
          <QueueChart backupGroup={name} />
        </Section>
      </div>
      <Section title="Next 24 hours" extra={plural(ticks.length, "device") + " due"}>
        <SchedulePreview schedule={g.spec.schedule ?? {}} />
        <div className="timeline" aria-label="Scheduled runs" style={{ position: "relative", height: 56, background: "var(--panel2)", border: "1px solid var(--line)", borderRadius: 4, margin: "6px 0 4px" }}>
          {ticks.map((t, i) => (
            <i
              key={i}
              title={new Date(t).toLocaleString()}
              style={{ position: "absolute", top: 8, bottom: 8, width: 2, background: "var(--ink)", left: `${Math.max(0, ((Date.parse(t) - now) / 86_400_000) * 100).toFixed(2)}%` }}
            />
          ))}
        </div>
        <div className="toolbar mute" style={{ justifyContent: "space-between", fontSize: 12 }}>
          <span>now</span>
          <span>+6h</span>
          <span>+12h</span>
          <span>+18h</span>
          <span>+24h</span>
        </div>
      </Section>
      <Section title="Run queue" extra={`${q.length} runs`} cli="netrove get runs --state queued">
        <SimpleTable
          heads={["Device", "State", "Step", "Collector", "Attempt", "Queued"]}
          numeric={[4]}
          empty="Nothing running or queued."
          rows={q.slice(0, 100).map((r) => [
            <Link to={`/runs/${r.id}`}>{r.device}</Link>,
            <RunStatePill r={r} />,
            r.currentStep ?? "—",
            r.collector ?? "—",
            r.attempt,
            ago(r.queuedAt),
          ])}
        />
      </Section>
      <Section title="Circuit breakers" extra={`${breakers.length} open`} open={breakers.length > 0}>
        <SimpleTable
          heads={["Device", "Failure", "Failures in a row", "Next probe", ""]}
          numeric={[2]}
          empty="No open circuit breakers."
          rows={breakers.map((d) => [
            <Link to={`/devices/${encodeURIComponent(d.metadata.name)}`}>{d.metadata.name}</Link>,
            <span className="bad">{d.status?.lastFailureClass}</span>,
            d.status?.consecutiveFailures ?? 0,
            until(d.status?.breakerOpenUntil),
            canOperate(user) ? (
              <button
                disabled={busy}
                onClick={() => void run(() => call(api.POST("/devices/{name}/reset-breaker", { params: { path: { name: d.metadata.name } } })), "Circuit breaker closed")}
              >
                Reset
              </button>
            ) : (
              ""
            ),
          ])}
        />
      </Section>
      <Section title="Devices" extra={`${ds.length}`} open={false}>
        <SimpleTable
          heads={["Device", "State", "Last success", "Next run"]}
          rows={ds.map((d) => [
            <Link to={`/devices/${encodeURIComponent(d.metadata.name)}`}>{d.metadata.name}</Link>,
            <DeviceStatePill d={d} />,
            ago(d.status?.lastSuccessAt),
            until(d.status?.nextRunAt),
          ])}
        />
      </Section>
      {isAdmin(user) && (
        <Section title="Settings" open={false}>
          <GroupForm group={g} />
        </Section>
      )}
      {canOperate(user) && (
        <Section title="Actions">
          <div className="toolbar">
            <button
              className="pri"
              disabled={busy || ds.length === 0}
              onClick={() => {
                const targets = ds.filter((d) => d.spec.enabled !== false && d.status?.ready);
                if (!window.confirm(`Queue backups for ${targets.length} devices now?`)) return;
                void run(
                  async () => {
                    for (const d of targets) await call(api.POST("/devices/{name}/backup", { params: { path: { name: d.metadata.name } }, body: {} }));
                    return targets.length;
                  },
                  (n) => `Queued ${n} backups`,
                );
              }}
            >
              Back up whole group now
            </button>
            {isAdmin(user) && (
              <button disabled={busy} onClick={() => void setPaused(!g.spec.paused)}>
                {g.spec.paused ? "Resume schedule" : "Pause schedule"}
              </button>
            )}
          </div>
          {isAdmin(user) && (
            <>
              <p className="mute">A backup group can be deleted once no device uses it.</p>
              <ConfirmDelete
                name={name}
                label="Delete backup group"
                busy={busy}
                onDelete={() =>
                  void run(() => call(api.DELETE("/backup-groups/{name}", { params: { path: { name } } })), `Deleted ${name}`).then((ok) => ok && nav("/backup-groups"))
                }
              />
            </>
          )}
        </Section>
      )}
    </>
  );
}
