import { Link } from "react-router";
import { useCollectors, useDevices, useFailureClasses, useRecentRuns, useRuns } from "../lib/queries";
import { deviceState, DeviceStatePill } from "../lib/status";
import { failureSummary } from "../lib/rates";
import { ago, duration, shortId } from "../lib/format";
import { QueueChart, RunRateChart } from "../components/charts";
import { ErrorBox, PageHeader, Section, Stat } from "../components/ui";
import { SimpleTable } from "../components/DataTable";
import { poolsFrom } from "./NodePools";
import { useAccessProfiles } from "../lib/queries";

export function Overview() {
  const devices = useDevices();
  const collectors = useCollectors();
  const profiles = useAccessProfiles();
  const running = useRuns({ state: "running" }, 1000);
  const queued = useRuns({ state: "queued" }, 1000);
  const failedHour = useRecentRuns({ state: "failed" }, 60);
  const changes = useRuns({ state: "succeeded" }, 300);
  const classes = useFailureClasses();

  const ds = devices.data?.items ?? [];
  const states = ds.map((d) => deviceState(d));
  const count = (...k: string[]) => states.filter((s) => k.includes(s)).length;
  const attention = ds.filter((d) => ["failing", "breaker", "overdue", "notready"].includes(deviceState(d)));
  const pools = poolsFrom(collectors.data?.items ?? [], profiles.data?.items ?? [], ds);
  const online = (collectors.data?.items ?? []).filter((c) => c.online).length;
  const totalCollectors = collectors.data?.items.length ?? 0;
  const failures = failureSummary(failedHour.data?.items ?? []);
  const recentChanges = (changes.data?.items ?? []).filter((r) => r.changed).slice(0, 12);

  return (
    <>
      <PageHeader icon="gauge" title="Overview" description="The health of every backup at a glance: what is failing, what is running, and what changed recently." />
      <ErrorBox error={devices.error} title="Cannot load devices" />
      <div className="stats">
        <Stat to="/devices" icon="router" label="Devices" value={ds.length} />
        <Stat to="/devices?state=ok" icon="check" tone="ok" label="Ready" value={count("ok")} />
        <Stat to="/devices?state=failing" icon="alert" tone={count("failing", "breaker") ? "bad" : "mute"} label="Failing" value={count("failing", "breaker")} />
        <Stat to="/devices?state=overdue" icon="clock" tone={count("overdue") ? "warn" : "mute"} label="Overdue" value={count("overdue")} />
        <Stat to="/devices?state=notready" icon="help" tone={count("notready") ? "warn" : "mute"} label="Not ready" value={count("notready")} />
        <Stat to="/runs?state=running" icon="activity" label="Running" value={running.data?.items.length ?? "—"} />
        <Stat to="/runs?state=queued" icon="layers" tone="mute" label="Queued" value={queued.data?.items.length ?? "—"} />
        <Stat to="/node-pools" icon="server" tone={online < totalCollectors ? "bad" : "ok"} label="Collectors online" value={`${1 + online} / ${1 + totalCollectors}`} />
      </div>

      <div className="grid2">
        <Section title="Backup runs" icon="activity" extra="per minute" cli="netrove get runs">
          <RunRateChart filter={{}} />
        </Section>
        <Section title="Run queue" icon="layers" extra="sampled on each refresh" cli="netrove get runs --state queued">
          <QueueChart />
        </Section>
      </div>

      <div className="grid2">
        <Section title="Node pools" icon="network" cli="netrove get collectors">
          <SimpleTable
            heads={["Pool", "Collectors online", "Running", "Devices"]}
            numeric={[1, 2, 3]}
            rows={pools.map((p) => [
              <Link to={`/node-pools/${encodeURIComponent(p.name)}`}>{p.name}</Link>,
              <span className={p.online < p.collectors.length ? "bad" : undefined}>
                {p.online} / {p.collectors.length}
              </span>,
              p.running,
              p.devices,
            ])}
          />
        </Section>
        <Section title="Failures in the last hour" icon="alert" cli="netrove get runs --state failed">
          <ErrorBox error={failedHour.error} />
          <SimpleTable
            heads={["Failure", "Runs", "Devices", "Latest", "What to check"]}
            numeric={[1, 2]}
            empty="No failed backups in the last hour."
            rows={failures.map((f) => [
              <Link to={`/runs?state=failed&failureClass=${f.failureClass}`} className="bad">{f.failureClass}</Link>,
              f.runs,
              f.devices.length,
              ago(f.latest),
              <span className="mute" style={{ whiteSpace: "normal" }}>
                {classes.data?.items.find((c) => c.name === f.failureClass)?.advice ?? ""}
              </span>,
            ])}
          />
        </Section>
      </div>

      <Section title="Needs attention" icon="alert" extra={`${attention.length} devices`} cli="netrove get devices">
        <SimpleTable
          heads={["Device", "State", "Failure", "Backup group", "Last success", "Problems"]}
          empty="Every device is backing up on schedule."
          rows={attention.slice(0, 50).map((d) => [
            <Link to={`/devices/${encodeURIComponent(d.metadata.name)}`}>{d.metadata.name}</Link>,
            <DeviceStatePill d={d} />,
            <span className="bad">{d.status?.lastFailureClass ?? ""}</span>,
            <Link to={`/backup-groups/${encodeURIComponent(d.spec.backupGroup ?? "daily")}`}>{d.spec.backupGroup ?? "daily"}</Link>,
            ago(d.status?.lastSuccessAt),
            <span className="mute">{d.status?.problems.join("; ")}</span>,
          ])}
        />
        {attention.length > 50 && (
          <p>
            <Link to="/devices?state=failing">Show all {attention.length}</Link>
          </p>
        )}
      </Section>

      <Section title="Recent configuration changes" icon="git" cli="netrove get runs --state succeeded">
        <SimpleTable
          heads={["Device", "Version", "Changed", "Run", "Took"]}
          empty="No configuration changes recently."
          rows={recentChanges.map((r) => [
            <Link to={`/devices/${encodeURIComponent(r.device)}`}>{r.device}</Link>,
            r.versionNumber != null ? (
              <Link to={`/devices/${encodeURIComponent(r.device)}?to=${r.versionNumber}#versions`}>v{r.versionNumber}</Link>
            ) : (
              "—"
            ),
            ago(r.finishedAt),
            <Link to={`/runs/${r.id}`}>{shortId(r.id)}</Link>,
            duration(r.durationMs),
          ])}
        />
      </Section>
    </>
  );
}
