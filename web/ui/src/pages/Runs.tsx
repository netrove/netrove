import { useEffect, useRef, useState } from "react";
import { Link, useParams, useSearchParams } from "react-router";
import { api, call, type FailureClassName, type RunState, type S } from "../api/client";
import { useFailureClasses, useRecentRuns, useRun, useRuns, type RunFilter } from "../lib/queries";
import { isLive, RunStatePill } from "../lib/status";
import { failureSummary } from "../lib/rates";
import { ago, duration, stamp, ts, shortId } from "../lib/format";
import { DataTable, SimpleTable } from "../components/DataTable";
import { ErrorBox, KV, Loading, Notice, PageHeader, Pill, Section } from "../components/ui";
import { Icon } from "../components/icons";

const STATES: RunState[] = ["queued", "running", "succeeded", "failed", "skipped"];

export function Runs() {
  const [params, setParams] = useSearchParams();
  const f: RunFilter = {
    state: (params.get("state") as RunState) || undefined,
    failureClass: (params.get("failureClass") as FailureClassName) || undefined,
    device: params.get("device") || undefined,
    backupGroup: params.get("backupGroup") || undefined,
  };
  const runs = useRuns(f, 500);
  const classes = useFailureClasses();
  const setParam = (k: string, v: string) => {
    const p = new URLSearchParams(params);
    if (v) p.set(k, v);
    else p.delete(k);
    setParams(p, { replace: true });
  };
  const cli = ["netrove get runs", ...Object.entries(f).filter(([k, v]) => v && k !== "backupGroup").map(([k, v]) => `--${k.replace(/[A-Z]/g, (c) => "-" + c.toLowerCase())} ${v}`)].join(" ");

  const select = (key: string, label: string, value: string, opts: string[], all: string) => (
    <label className="control select filter-select">
      <Icon name="filter" className="lead" />
      <select value={value} onChange={(e) => setParam(key, e.target.value)} aria-label={label}>
        <option value="">{all}</option>
        {opts.map((o) => (
          <option key={o} value={o}>
            {o}
          </option>
        ))}
      </select>
      <Icon name="chevronDown" className="chev" />
    </label>
  );

  return (
    <>
      <PageHeader icon="activity" title="Runs" description="Every backup attempt: what was queued, what ran, how long it took and why it failed. Newest first." />
      <FailureAnalysis onPick={(c) => setParams(new URLSearchParams({ state: "failed", failureClass: c }), { replace: true })} />
      <Section title="Backup runs" icon="list" extra="newest first, up to 500" cli={cli}>
        <ErrorBox error={runs.error} />
        {runs.isPending ? (
          <Loading />
        ) : (
          <DataTable
            id="runs"
            noun="run"
            rows={runs.data?.items ?? []}
            rowKey={(r) => r.id}
            filters={
              <>
                {select("state", "Filter by state", f.state ?? "", STATES, "All states")}
                {select("failureClass", "Filter by failure", f.failureClass ?? "", (classes.data?.items ?? []).map((c) => c.name), "Any failure")}
                {f.device && (
                  <button type="button" className="chip on" onClick={() => setParam("device", "")} title="Remove this filter">
                    Device: {f.device} <Icon name="x" size={13} />
                  </button>
                )}
                {f.backupGroup && (
                  <button type="button" className="chip on" onClick={() => setParam("backupGroup", "")} title="Remove this filter">
                    Group: {f.backupGroup} <Icon name="x" size={13} />
                  </button>
                )}
              </>
            }
            columns={[
              { key: "id", label: "Run", value: (r) => r.id, render: (r) => <Link to={`/runs/${r.id}`}>{shortId(r.id)}</Link> },
              { key: "device", label: "Device", value: (r) => r.device, render: (r) => <Link to={`/devices/${encodeURIComponent(r.device)}`}>{r.device}</Link> },
              { key: "group", label: "Backup group", value: (r) => r.backupGroup },
              { key: "reason", label: "Reason", value: (r) => r.reason + (r.attempt > 1 ? ` #${r.attempt}` : "") },
              {
                key: "state",
                label: "State",
                value: (r) => r.state,
                render: (r) => (
                  <>
                    <RunStatePill r={r} /> {r.state === "running" && r.currentStep && <span className="mute">{r.currentStep}</span>}
                  </>
                ),
              },
              { key: "failure", label: "Failure", value: (r) => r.failureClass ?? "", render: (r) => <span className="bad">{r.failureClass ?? ""}</span> },
              { key: "message", label: "Message", value: (r) => r.message ?? "", hidden: true, wrap: true },
              { key: "queued", label: "Queued", numeric: true, value: (r) => ts(r.queuedAt), render: (r) => <span title={stamp(r.queuedAt)}>{ago(r.queuedAt)}</span> },
              { key: "took", label: "Took", numeric: true, value: (r) => r.durationMs ?? 0, render: (r) => duration(r.durationMs) },
              { key: "collector", label: "Collector", value: (r) => r.collector ?? "" },
              { key: "pool", label: "Node pool", value: (r) => r.nodePool, hidden: true },
              { key: "version", label: "Version", numeric: true, value: (r) => r.versionNumber ?? 0, render: (r) => (r.versionNumber != null ? `v${r.versionNumber}${r.changed ? " ●" : ""}` : "—") },
              { key: "by", label: "Requested by", value: (r) => r.requestedBy ?? "", hidden: true },
            ]}
          />
        )}
      </Section>
    </>
  );
}

/** Failed runs of the last 24 hours, grouped by structured failure class. */
function FailureAnalysis({ onPick }: { onPick: (failureClass: string) => void }) {
  const failed = useRecentRuns({ state: "failed" }, 1440);
  const classes = useFailureClasses();
  const sum = failureSummary(failed.data?.items ?? []);
  const total = sum.reduce((n, f) => n + f.runs, 0);
  return (
    <Section title="Failure analysis" icon="alert" extra="last 24 hours" cli="netrove get runs --state failed">
      <ErrorBox error={failed.error} />
      <SimpleTable
        heads={["Failure class", "Runs", "Share", "Devices", "Latest", "Retried", "What to check"]}
        numeric={[1, 2, 3]}
        empty="No failed backups in the last 24 hours."
        rows={sum.map((f) => {
          const fc = classes.data?.items.find((c) => c.name === f.failureClass);
          return [
            <button className="link bad" onClick={() => onPick(f.failureClass)}>
              {f.failureClass}
            </button>,
            f.runs,
            `${Math.round((100 * f.runs) / total)}%`,
            <span title={f.devices.slice(0, 20).join(", ")}>{f.devices.length}</span>,
            ago(f.latest),
            fc ? (fc.retryable ? <Pill tone="warn">automatically</Pill> : <Pill tone="mute">no</Pill>) : "—",
            <span className="mute" style={{ whiteSpace: "normal" }}>{fc?.advice}</span>,
          ];
        })}
      />
      {failed.data?.truncated && <Notice tone="warn">More than 5,000 failed runs; the oldest are not counted.</Notice>}
    </Section>
  );
}

export function RunDetail() {
  const { id = "" } = useParams();
  return <RunTrace id={id} />;
}

/** A run's live trace: summary, steps, deliveries and log. */
export function RunTrace({ id, compact }: { id: string; compact?: boolean }) {
  const [live, setLive] = useState(true);
  const q = useRun(id, live);
  const r = q.data;
  useEffect(() => {
    if (r) setLive(isLive(r));
  }, [r]);
  if (q.isPending) return <Loading />;
  if (q.error) return <ErrorBox error={q.error} />;
  if (!r) return null;

  const steps = (
    <ol className="steps">
      {r.steps.map((s, i) => (
        <li key={i}>
          <b className={s.ok ? "ok" : "bad"}>{s.ok ? "✓" : "✗"}</b> {s.name} <span>{duration(s.durationMs)}{s.detail ? ` · ${s.detail}` : ""}</span>
        </li>
      ))}
      {r.state === "running" && (
        <li>
          <span className="spin info" /> {r.currentStep ?? "working"} <span>in progress</span>
        </li>
      )}
      {r.state === "queued" && (
        <li>
          <b className="mute">·</b> waiting for a collector in pool {r.nodePool}
          {r.notBefore && Date.parse(r.notBefore) > Date.now() && <span> (retry {ago(r.notBefore).replace(" ago", "")} from now)</span>}
        </li>
      )}
    </ol>
  );

  if (compact)
    return (
      <>
        <p>
          <RunStatePill r={r} /> queued {ago(r.queuedAt)}
          {r.collector && <> on {r.collector}</>}
        </p>
        {steps}
      </>
    );

  return (
    <>
      <PageHeader
        icon="activity"
        crumbs={[["/runs", "Runs"]]}
        title={`Run ${shortId(r.id)}`}
        badge={<RunStatePill r={r} />}
        description={
          <>
            Backup of <Link to={`/devices/${encodeURIComponent(r.device)}`}>{r.device}</Link>, queued {ago(r.queuedAt)}
            {r.collector && <> on {r.collector}</>}.
          </>
        }
      />
      {r.state === "failed" && (
        <Notice tone="bad">
          <b>{r.failureClass}</b>
          {r.message && <> — {r.message}</>}
          {r.advice && <div style={{ marginTop: 4 }}>What to check: {r.advice}</div>}
        </Notice>
      )}
      <Section title="Summary" icon="info" cli={`netrove describe run ${r.id}`}>
        <KV
          items={[
            ["Device", <Link to={`/devices/${encodeURIComponent(r.device)}`}>{r.device}</Link>],
            ["Backup group", <Link to={`/backup-groups/${encodeURIComponent(r.backupGroup)}`}>{r.backupGroup}</Link>],
            ["Node pool", <Link to={`/node-pools/${encodeURIComponent(r.nodePool)}`}>{r.nodePool}</Link>],
            ["Collector", r.collector ?? "—"],
            ["Reason", r.reason + (r.requestedBy ? ` by ${r.requestedBy}` : "")],
            ["Attempt", r.attempt],
            ["Queued", stamp(r.queuedAt)],
            ["Started", stamp(r.startedAt)],
            ["Finished", stamp(r.finishedAt)],
            ["Took", duration(r.durationMs)],
            ["Credential used", r.credentialUsed ?? "—"],
            [
              "Version",
              r.versionNumber != null ? (
                <Link to={`/devices/${encodeURIComponent(r.device)}?to=${r.versionNumber}#versions`}>
                  v{r.versionNumber} {r.changed ? "(new)" : "(unchanged)"}
                </Link>
              ) : (
                "—"
              ),
            ],
            ["Forced", r.force ? "yes" : "no"],
          ]}
        />
      </Section>
      <Section title="Steps" icon="list" extra={isLive(r) ? "live" : undefined}>
        {steps}
      </Section>
      {r.deliveries && r.deliveries.length > 0 && (
        <Section title="Deliveries" icon="git">
          <Deliveries items={r.deliveries} />
        </Section>
      )}
      <RunLog id={r.id} live={isLive(r)} />
    </>
  );
}

function Deliveries({ items }: { items: S["Delivery"][] }) {
  const tone = { pending: "mute", delivered: "ok", superseded: "mute", failed: "bad" } as const;
  return (
    <SimpleTable
      heads={["Output group", "Target", "State", "Attempts", "Delivered", "Next attempt", "Last error"]}
      numeric={[3]}
      rows={items.map((d) => [
        <Link to={`/outputs/${encodeURIComponent(d.outputGroup)}`}>{d.outputGroup}</Link>,
        d.target,
        <Pill tone={tone[d.state]}>{d.state}</Pill>,
        d.attempts,
        ago(d.deliveredAt),
        d.nextAttemptAt ? stamp(d.nextAttemptAt) : "—",
        <span className="bad">{d.lastError ?? ""}</span>,
      ])}
    />
  );
}

/** Follows the run log: fetches lines after the last seq seen while the run is live. */
function RunLog({ id, live }: { id: string; live: boolean }) {
  const [lines, setLines] = useState<S["RunLogLine"][]>([]);
  const [err, setErr] = useState<unknown>(null);
  const last = useRef(0);
  const pre = useRef<HTMLPreElement>(null);
  useEffect(() => {
    last.current = 0;
    setLines([]);
  }, [id]);
  useEffect(() => {
    let stop = false;
    let timer: number | undefined;
    const tick = async () => {
      try {
        const l = await call(api.GET("/runs/{id}/log", { params: { path: { id }, query: { after: last.current } } }));
        if (stop) return;
        if (l.items.length) {
          last.current = l.items[l.items.length - 1].seq;
          setLines((x) => [...x, ...l.items]);
        }
        setErr(null);
        if (live || isLive({ state: l.state })) timer = window.setTimeout(tick, 1000);
      } catch (e) {
        if (!stop) setErr(e);
      }
    };
    void tick();
    return () => {
      stop = true;
      window.clearTimeout(timer);
    };
  }, [id, live]);
  useEffect(() => {
    const el = pre.current;
    if (el && live) el.scrollTop = el.scrollHeight;
  }, [lines, live]);
  const cls = { info: "", warn: "warn", error: "bad" } as const;
  return (
    <Section title="Log" icon="terminal" extra={`${lines.length} lines`} cli={`netrove logs ${id}${live ? " -f" : ""}`}>
      <ErrorBox error={err} />
      <pre className="log" ref={pre}>
        {lines.length === 0 && <span className="mute">No log lines yet.</span>}
        {lines.map((l) => (
          <div key={l.seq} className={cls[l.level] || undefined}>
            <span className="mute">{new Date(l.at).toLocaleTimeString()} {l.source.padEnd(10)}</span> {l.message}
          </div>
        ))}
      </pre>
    </Section>
  );
}
