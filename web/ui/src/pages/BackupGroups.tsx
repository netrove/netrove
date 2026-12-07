import { useEffect, useRef, useState } from "react";
import { Link, useNavigate, useParams } from "react-router";
import { useQueryClient } from "@tanstack/react-query";
import { api, call, type S } from "../api/client";
import { useAction, useBackupGroups, useDevices, useRuns } from "../lib/queries";
import { canOperate, isAdmin, useSession } from "../lib/session";
import { deviceState, DeviceStatePill, RunStatePill } from "../lib/status";
import { ago, plural, until } from "../lib/format";
import * as v from "../lib/validate";
import { DataTable, SimpleTable } from "../components/DataTable";
import { ConfirmDelete, Empty, ErrorBox, FormCard, KV, Loading, Menu, PageHeader, Pill, Section, useConfirm, type MenuItem } from "../components/ui";
import { Icon } from "../components/icons";
import { DurationInput, Field, FormErrors, NumberInput, SelectInput, TextArea, TextInput, TimeOfDay, TimezoneSelect, num, useForm } from "../components/forms";
import { QueueChart, RunRateChart } from "../components/charts";
import { SchedulePreview } from "../components/SchedulePreview";

type Group = S["BackupGroup"];
const path = (n: string) => `/backup-groups/${encodeURIComponent(n)}`;

export function scheduleText(s?: S["Schedule"]): string {
  if (!s) return "—";
  if (s.every) return `Every ${s.every}`;
  if (s.dailyAt) return `Daily at ${s.dailyAt} ${s.timezone ?? "UTC"}`;
  if (s.cron) return `Cron ${s.cron} (${s.timezone ?? "UTC"})`;
  return "—";
}

function StatePill({ g }: { g: Group }) {
  return g.spec.paused ? (
    <Pill tone="mute" icon="pause">
      Paused
    </Pill>
  ) : (
    <Pill tone="ok" icon="play">
      Active
    </Pill>
  );
}

/** Queues a backup of every ready, enabled device in a group, after asking. */
function useBackupWholeGroup() {
  const { run } = useAction();
  const confirm = useConfirm();
  return async (name: string, devices: S["Device"][]) => {
    const targets = devices.filter((d) => (d.spec.backupGroup ?? "daily") === name && d.spec.enabled !== false && d.status?.ready);
    const ok = await confirm({
      title: `Back up ${name} now?`,
      message:
        targets.length === 0
          ? "No device in this group is enabled and ready to back up."
          : `This queues a backup for ${plural(targets.length, "device")} right away, outside the schedule. The group's concurrency limit still applies.`,
      confirmLabel: targets.length ? `Queue ${plural(targets.length, "backup")}` : "OK",
      icon: "play",
    });
    if (!ok || targets.length === 0) return;
    await run(
      async () => {
        for (const d of targets) await call(api.POST("/devices/{name}/backup", { params: { path: { name: d.metadata.name } }, body: {} }));
        return targets.length;
      },
      (n) => `Queued ${plural(n, "backup")}`,
    );
  };
}

function setPaused(g: Group, paused: boolean) {
  return call(api.PUT("/backup-groups/{name}", { params: { path: { name: g.metadata.name } }, body: { metadata: g.metadata, spec: { ...g.spec, paused } } }));
}

export function BackupGroups() {
  const { user } = useSession();
  const qc = useQueryClient();
  const groups = useBackupGroups();
  const devices = useDevices();
  const running = useRuns({ state: "running" }, 1000);
  const queued = useRuns({ state: "queued" }, 1000);
  const { run, busy } = useAction();
  const backupAll = useBackupWholeGroup();
  const [form, setForm] = useState<{ open: boolean; group?: Group }>({ open: false });
  const [deleting, setDeleting] = useState<string | null>(null);
  const formRef = useRef<HTMLDivElement>(null);
  const admin = isAdmin(user);

  const count = (l: { items: { backupGroup: string }[] } | undefined, g: string) => l?.items.filter((r) => r.backupGroup === g).length ?? 0;
  const devs = (g: string) => (devices.data?.items ?? []).filter((d) => (d.spec.backupGroup ?? "daily") === g);
  const failing = (g: string) => devs(g).filter((d) => ["failing", "breaker"].includes(deviceState(d))).length;
  const openForm = (group?: Group) => {
    setForm({ open: true, group });
    window.setTimeout(() => formRef.current?.scrollIntoView({ behavior: "smooth", block: "start" }), 50);
  };

  const menu = (g: Group): MenuItem[] => {
    const items: MenuItem[] = [{ label: "View details", icon: "eye", to: path(g.metadata.name) }];
    if (canOperate(user)) items.push({ label: "Back up all devices now", icon: "play", onClick: () => void backupAll(g.metadata.name, devices.data?.items ?? []) });
    if (admin) {
      items.push(
        g.spec.paused
          ? { label: "Resume schedule", icon: "play", onClick: () => void run(() => setPaused(g, false), `Resumed ${g.metadata.name}`) }
          : { label: "Pause schedule", icon: "pause", onClick: () => void run(() => setPaused(g, true), `Paused ${g.metadata.name}`) },
        { divider: true, label: "" },
        { label: "Delete…", icon: "trash", danger: true, onClick: () => setDeleting(g.metadata.name), disabled: (g.status?.devices ?? 0) > 0 },
      );
    }
    return items;
  };

  return (
    <>
      <PageHeader
        icon="database"
        title="Backup Groups"
        description="A backup group decides when its devices are backed up, how many at once, and how failures are retried."
        actions={
          admin && (
            <button type="button" className="btn primary lg" onClick={() => openForm()}>
              <Icon name="plus" /> Add Backup Group
            </button>
          )
        }
      />
      <ErrorBox error={groups.error} title="Cannot load backup groups" />
      {groups.isPending ? (
        <Loading what="backup groups" />
      ) : (
        <DataTable
          id="backup-groups"
          noun="backup group"
          rows={groups.data?.items ?? []}
          rowKey={(g) => g.metadata.name}
          activeKey={form.open ? form.group?.metadata.name : undefined}
          onRefresh={() => void qc.invalidateQueries()}
          refreshing={groups.isFetching}
          empty={<Empty icon="database" title="No backup groups yet">Add one to decide when devices are backed up.</Empty>}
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
            {
              key: "schedule",
              label: "Schedule",
              value: (g) => scheduleText(g.spec.schedule),
              render: (g) => (
                <span className="sched">
                  <Icon name={g.spec.schedule?.every ? "retry" : "calendar"} />
                  {scheduleText(g.spec.schedule)}
                </span>
              ),
            },
            { key: "state", label: "State", value: (g) => (g.spec.paused ? 1 : 0), render: (g) => <StatePill g={g} /> },
            { key: "running", label: "Running", numeric: true, value: (g) => count(running.data, g.metadata.name) },
            { key: "queued", label: "Queued", numeric: true, value: (g) => count(queued.data, g.metadata.name) },
            {
              key: "failing",
              label: "Failing",
              numeric: true,
              value: (g) => failing(g.metadata.name),
              render: (g) => <span className={failing(g.metadata.name) ? "bad" : undefined}>{failing(g.metadata.name)}</span>,
            },
            { key: "concurrency", label: "Concurrency", numeric: true, value: (g) => g.spec.concurrency ?? 16 },
            { key: "priority", label: "Priority", numeric: true, value: (g) => g.spec.priority ?? 0 },
            { key: "retry", label: "Attempts", numeric: true, value: (g) => g.spec.retry?.attempts ?? 3, hidden: true },
            { key: "breaker", label: "Breaker after", numeric: true, value: (g) => g.spec.breaker?.consecutiveFailures ?? 5, hidden: true },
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
          <GroupForm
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
          label="Delete backup group"
          busy={busy}
          consequence="The group's schedule and settings are removed. A group can only be deleted once no device uses it."
          onDelete={() => void run(() => call(api.DELETE("/backup-groups/{name}", { params: { path: { name: deleting } } })), `Deleted ${deleting}`)}
        />
      )}
    </>
  );
}

type Mode = "every" | "daily" | "cron";

type Values = {
  name: string;
  description: string;
  mode: Mode;
  every: string;
  dailyAt: string;
  cron: string;
  timezone: string;
  concurrency: string;
  priority: string;
  attempts: string;
  initialBackoff: string;
  maxBackoff: string;
  failures: string;
  openFor: string;
};

const SERVER_FIELDS: Record<string, keyof Values> = {
  "metadata.name": "name",
  "metadata.description": "description",
  "spec.schedule.every": "every",
  "spec.schedule.dailyAt": "dailyAt",
  "spec.schedule.cron": "cron",
  "spec.schedule.timezone": "timezone",
  "spec.concurrency": "concurrency",
  "spec.priority": "priority",
  "spec.retry.attempts": "attempts",
  "spec.retry.initialBackoff": "initialBackoff",
  "spec.retry.maxBackoff": "maxBackoff",
  "spec.breaker.consecutiveFailures": "failures",
  "spec.breaker.openFor": "openFor",
};

const CRON_PRESETS: [string, string][] = [
  ["0 * * * *", "Every hour"],
  ["0 */4 * * *", "Every 4 hours"],
  ["0 2 * * *", "Daily 02:00"],
  ["0 8-18/2 * * 1-5", "Weekdays 08–18, every 2 h"],
  ["30 1 * * 0", "Sundays 01:30"],
  ["0 3 1 * *", "1st of the month 03:00"],
];

const browserZone = () => {
  try {
    return Intl.DateTimeFormat().resolvedOptions().timeZone || "UTC";
  } catch {
    return "UTC";
  }
};

function initial(group?: Group): Values {
  const s = group?.spec;
  return {
    name: group?.metadata.name ?? "",
    description: group?.metadata.description ?? "",
    mode: s?.schedule?.cron ? "cron" : s?.schedule?.every ? "every" : "daily",
    cron: s?.schedule?.cron ?? "0 2 * * *",
    every: s?.schedule?.every ?? "4h",
    dailyAt: s?.schedule?.dailyAt ?? "02:00",
    timezone: s?.schedule?.timezone ?? browserZone(),
    concurrency: String(s?.concurrency ?? 16),
    priority: String(s?.priority ?? 0),
    attempts: String(s?.retry?.attempts ?? 3),
    initialBackoff: s?.retry?.initialBackoff ?? "30s",
    maxBackoff: s?.retry?.maxBackoff ?? "10m",
    failures: String(s?.breaker?.consecutiveFailures ?? 5),
    openFor: s?.breaker?.openFor ?? "1h",
  };
}

/** Adds a backup group, or edits one when `group` is given. */
function GroupForm(props: { group?: Group; existing: string[]; open: boolean; onToggle?: (open: boolean) => void; onDone?: () => void }) {
  const { group } = props;
  const nav = useNavigate();
  const { run, busy } = useAction();
  const f = useForm<Values>(
    () => initial(group),
    (x) => ({
      name: group ? undefined : v.check(x.name, v.name, (n) => (props.existing.includes(n) ? `A backup group named ${n} already exists.` : undefined)),
      every: x.mode === "every" ? v.duration(300, 31 * 86400)(x.every) : undefined,
      dailyAt: x.mode === "daily" && !/^([01]\d|2[0-3]):[0-5]\d$/.test(x.dailyAt) ? "Pick a time." : undefined,
      cron: x.mode === "cron" ? v.cron(x.cron) : undefined,
      timezone: x.mode !== "every" ? v.required("A time zone")(x.timezone) : undefined,
      concurrency: v.int(1, 1000, { required: true })(x.concurrency),
      priority: v.int(-1000, 1000, { required: true })(x.priority),
      attempts: v.int(1, 10, { required: true })(x.attempts),
      initialBackoff: v.duration(1, 3600)(x.initialBackoff),
      maxBackoff:
        v.duration(1, 6 * 3600)(x.maxBackoff) ??
        (v.durationSeconds(x.maxBackoff) < v.durationSeconds(x.initialBackoff) ? "Must not be shorter than the first retry wait." : undefined),
      failures: v.int(1, 1000, { required: true })(x.failures),
      openFor: v.duration(60, 7 * 86400)(x.openFor),
      description: v.maxLen(1000)(x.description),
    }),
  );
  const x = f.values;
  useEffect(() => f.reset(initial(group)), [group?.metadata.resourceVersion]); // eslint-disable-line react-hooks/exhaustive-deps

  const schedule: S["Schedule"] =
    x.mode === "every" ? { every: x.every } : x.mode === "cron" ? { cron: x.cron.trim(), timezone: x.timezone } : { dailyAt: x.dailyAt, timezone: x.timezone };

  const submit = f.onSubmit((x) => {
    const body: Group = {
      metadata: { name: x.name, description: x.description || undefined, labels: group?.metadata.labels, resourceVersion: group?.metadata.resourceVersion },
      spec: {
        schedule,
        concurrency: num(x.concurrency),
        priority: num(x.priority),
        paused: group?.spec.paused ?? false,
        retry: { attempts: num(x.attempts), initialBackoff: x.initialBackoff, maxBackoff: x.maxBackoff },
        breaker: { consecutiveFailures: num(x.failures), openFor: x.openFor },
      },
    };
    const onError = (e: unknown) => f.serverError(e, SERVER_FIELDS);
    if (group)
      void run(() => call(api.PUT("/backup-groups/{name}", { params: { path: { name: x.name } }, body })), `Saved ${x.name}`, undefined, onError).then((ok) => ok && props.onDone?.());
    else
      void run(() => call(api.POST("/backup-groups", { body })), `Added ${x.name}`, `netrove create backup-group ${x.name}`, onError).then((g) => {
        if (!g) return;
        props.onDone?.();
        nav(path(g.metadata.name));
      });
  });

  const cli = `netrove create backup-group ${x.name || "NAME"} ${
    x.mode === "every" ? `--every ${x.every}` : x.mode === "cron" ? `--cron '${x.cron}' --timezone ${x.timezone}` : `--daily-at ${x.dailyAt} --timezone ${x.timezone}`
  }`;

  return (
    <FormCard
      icon={group ? "pencil" : "plus"}
      title={group ? `Edit backup group ${group.metadata.name}` : "Add a Backup Group"}
      open={props.open}
      onToggle={props.onToggle}
      onSubmit={submit}
      onCancel={() => {
        f.reset(initial(group));
        props.onDone?.();
      }}
      submitLabel={group ? "Save changes" : "Add Backup Group"}
      busy={busy}
      formRef={f.formRef}
      problems={f.problems}
      showProblems={f.submitted}
      cli={group ? undefined : cli}
    >
      <FormErrors items={f.serverOther} />
      <Field
        label="Name"
        required
        info="The name devices and the CLI use for this group. It cannot be changed later."
        hint={group ? "The name cannot be changed." : "Lowercase letters, digits, '.', '_' or '-'."}
        error={f.err("name")}
      >
        <TextInput {...f.bind("name")} icon="tag" placeholder="e.g. every-4h" disabled={!!group} autoFocus={!group} maxLength={63} />
      </Field>
      <Field label="Schedule" required info="How backups are scheduled: at a fixed interval, once a day at a set time, or by a cron expression for anything else.">
        <SelectInput
          value={x.mode}
          onChange={(m) => f.set("mode", m as Mode)}
          icon="calendar"
          options={[
            { value: "every", label: "At an interval" },
            { value: "daily", label: "Daily at a time" },
            { value: "cron", label: "Cron expression" },
          ]}
        />
      </Field>
      {x.mode === "every" && (
        <Field
          label="Every"
          required
          span={6}
          info="Time between two backups of the same device, from 5 minutes to 31 days. Start times are spread across the interval."
          error={f.err("every")}
          hint="From 5 minutes to 31 days."
        >
          <DurationInput {...f.bind("every")} units={["m", "h", "d"]} icon="retry" />
        </Field>
      )}
      {x.mode === "daily" && (
        <Field label="At (HH:MM)" required info="Local time in the selected time zone. Each device starts at its own fixed offset within the next 30 minutes." error={f.err("dailyAt")}>
          <TimeOfDay {...f.bind("dailyAt")} />
        </Field>
      )}
      {x.mode === "cron" && (
        <Field
          label="Cron expression"
          required
          info="Five fields: minute hour day-of-month month day-of-week, or @hourly, @daily, @weekly. Runs must be at least 5 minutes apart."
          error={f.err("cron")}
          hint={
            <span className="split">
              Common:
              {CRON_PRESETS.map(([c, l]) => (
                <button key={c} type="button" className="link" onClick={() => f.set("cron", c)} title={c}>
                  {l}
                </button>
              ))}
            </span>
          }
        >
          <TextInput {...f.bind("cron")} icon="clock" mono placeholder="0 2 * * *" />
        </Field>
      )}
      {x.mode !== "every" && (
        <Field label="Time zone" required info="The time zone the schedule is read in. Daylight saving changes are followed." error={f.err("timezone")}>
          <TimezoneSelect {...f.bind("timezone")} />
        </Field>
      )}
      <div className="preview-slot" style={{ gridColumn: "1 / -1" }}>
        <SchedulePreview schedule={schedule} />
      </div>
      <Field span={2} label="Concurrency" info="The most backups of this group that run at the same time, across all collectors. 1 to 1000." error={f.err("concurrency")}>
        <NumberInput {...f.bind("concurrency")} icon="layers" min={1} max={1000} />
      </Field>
      <Field span={2} label="Priority" info="When collectors are busy, queued runs from groups with a higher priority start first. -1000 to 1000; default 0." error={f.err("priority")}>
        <NumberInput {...f.bind("priority")} icon="flag" min={-1000} max={1000} />
      </Field>
      <Field span={2} label="Attempts" info="Total tries for a failure that can be retried (such as a timeout or refused connection), including the first. 1 to 10." error={f.err("attempts")}>
        <NumberInput {...f.bind("attempts")} icon="retry" min={1} max={10} />
      </Field>
      <Field span={2} label="First retry after" info="How long to wait before the first retry. Each later wait doubles, up to the longest retry wait. 1 second to 1 hour." error={f.err("initialBackoff")}>
        <DurationInput {...f.bind("initialBackoff")} units={["s", "m"]} />
      </Field>
      <Field span={2} label="Longest retry wait" info="The upper limit for the wait between retries. Not shorter than the first wait; at most 6 hours." error={f.err("maxBackoff")}>
        <DurationInput {...f.bind("maxBackoff")} units={["s", "m", "h"]} />
      </Field>
      <Field
        span={2}
        label="Open breaker after failures"
        info="After this many failed runs in a row, a device's scheduled backups pause (its circuit breaker opens) so a broken device stops failing over and over. 1 to 1000."
        error={f.err("failures")}
      >
        <NumberInput {...f.bind("failures")} icon="alert" min={1} max={1000} />
      </Field>
      <Field span={3} label="Breaker stays open for" info="How long a device's backups stay paused before one probe run tests it again. 1 minute to 7 days." error={f.err("openFor")}>
        <DurationInput {...f.bind("openFor")} units={["m", "h", "d"]} icon="hourglass" />
      </Field>
      <Field span={9} label="Description" info="Optional. Shown under the name in lists, to tell groups apart." error={f.err("description")}>
        <TextArea {...f.bind("description")} icon="file" placeholder="Optional description…" rows={1} maxLength={1000} />
      </Field>
    </FormCard>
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
  const backupAll = useBackupWholeGroup();
  const [editing, setEditing] = useState(false);
  if (groups.isPending) return <Loading />;
  const g = groups.data?.items.find((x) => x.metadata.name === name);
  const crumbs: [string, string][] = [["/backup-groups", "Backup Groups"]];
  if (!g)
    return (
      <>
        <PageHeader icon="database" title={name} crumbs={crumbs} />
        <ErrorBox error={groups.error ?? new Error("This backup group does not exist or you cannot see it.")} />
      </>
    );
  const ds = (devices.data?.items ?? []).filter((d) => (d.spec.backupGroup ?? "daily") === name);
  const breakers = ds.filter((d) => deviceState(d) === "breaker");
  const failing = ds.filter((d) => deviceState(d) === "failing");
  const now = Date.now();
  const ticks = ds.map((d) => d.status?.nextRunAt).filter((t): t is string => !!t && Date.parse(t) - now < 86_400_000);
  const q = [...(running.data?.items ?? []), ...(queued.data?.items ?? [])];
  const admin = isAdmin(user);

  return (
    <>
      <PageHeader
        icon="database"
        crumbs={crumbs}
        title={name}
        badge={<StatePill g={g} />}
        description={g.metadata.description || scheduleText(g.spec.schedule)}
        actions={
          <>
            {canOperate(user) && (
              <button type="button" className="btn" disabled={busy || ds.length === 0} onClick={() => void backupAll(name, ds)}>
                <Icon name="play" /> Back up all now
              </button>
            )}
            {admin && (
              <button
                type="button"
                className="btn"
                disabled={busy}
                onClick={() => void run(() => setPaused(g, !g.spec.paused), g.spec.paused ? "Schedule resumed" : "Schedule paused")}
              >
                <Icon name={g.spec.paused ? "play" : "pause"} /> {g.spec.paused ? "Resume schedule" : "Pause schedule"}
              </button>
            )}
            {admin && (
              <button type="button" className="btn primary" onClick={() => setEditing(true)}>
                <Icon name="pencil" /> Edit
              </button>
            )}
          </>
        }
      />
      {admin && editing && (
        <GroupForm group={g} existing={[]} open onDone={() => setEditing(false)} />
      )}
      <Section title="Overview" icon="info" cli={`netrove describe backup-group ${name}`}>
        <KV
          items={[
            ["Schedule", scheduleText(g.spec.schedule)],
            ["Devices", <Link to={`/devices?q=${encodeURIComponent(name)}`}>{g.status?.devices ?? ds.length}</Link>],
            ["Running / queued", `${running.data?.items.length ?? "—"} / ${queued.data?.items.length ?? "—"}`],
            ["Failing", <span className={failing.length ? "bad" : undefined}>{failing.length}</span>],
            ["Breakers open", <span className={breakers.length ? "bad" : undefined}>{breakers.length}</span>],
            ["Concurrency", g.spec.concurrency ?? 16],
            ["Priority", g.spec.priority ?? 0],
            ["Retry", `${g.spec.retry?.attempts ?? 3} attempts, waiting ${g.spec.retry?.initialBackoff ?? "30s"} up to ${g.spec.retry?.maxBackoff ?? "10m"}`],
            ["Circuit breaker", `opens after ${g.spec.breaker?.consecutiveFailures ?? 5} failures, for ${g.spec.breaker?.openFor ?? "1h"}`],
            ["Description", g.metadata.description || "—"],
          ]}
        />
      </Section>
      <div className="grid2">
        <Section title="Run rate" icon="activity" extra="per minute">
          <RunRateChart filter={{ backupGroup: name }} />
        </Section>
        <Section title="Run queue" icon="layers">
          <QueueChart backupGroup={name} />
        </Section>
      </div>
      <Section title="Next 24 hours" icon="calendar" extra={plural(ticks.length, "device") + " due"}>
        <SchedulePreview schedule={g.spec.schedule ?? {}} />
        <div className="timeline" aria-label="Scheduled runs">
          {ticks.map((t, i) => (
            <i key={i} title={new Date(t).toLocaleString()} style={{ left: `${Math.max(0, ((Date.parse(t) - now) / 86_400_000) * 100).toFixed(2)}%` }} />
          ))}
        </div>
        <div className="axis">
          <span>now</span>
          <span>+6h</span>
          <span>+12h</span>
          <span>+18h</span>
          <span>+24h</span>
        </div>
      </Section>
      <Section title="Running and queued" icon="list" extra={`${q.length} runs`} cli="netrove get runs --state queued">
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
      <Section title="Circuit breakers" icon="alert" extra={`${breakers.length} open`} open={breakers.length > 0}>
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
                type="button"
                className="btn sm"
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
      <Section title="Devices" icon="router" extra={`${ds.length}`} open={false}>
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
      {admin && (
        <Section title="Danger zone" icon="trash" open={false}>
          <p className="muted-p">A backup group can be deleted once no device uses it. {ds.length > 0 && <b className="warn">{plural(ds.length, "device")} still use it.</b>}</p>
          <ConfirmDelete
            name={name}
            label="Delete backup group"
            busy={busy || ds.length > 0}
            consequence="The group's schedule and settings are removed."
            onDelete={() => void run(() => call(api.DELETE("/backup-groups/{name}", { params: { path: { name } } })), `Deleted ${name}`).then((ok) => ok && nav("/backup-groups"))}
          />
        </Section>
      )}
    </>
  );
}
