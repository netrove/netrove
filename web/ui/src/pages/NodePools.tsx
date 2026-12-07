import { useRef, useState } from "react";
import { Link, useParams } from "react-router";
import { useQueryClient } from "@tanstack/react-query";
import { api, call, type S } from "../api/client";
import { useAccessProfiles, useAction, useCollectors, useDevices } from "../lib/queries";
import { isAdmin, useSession } from "../lib/session";
import { ago, stamp } from "../lib/format";
import * as v from "../lib/validate";
import { DataTable, SimpleTable } from "../components/DataTable";
import { Empty, ErrorBox, FormCard, KV, Loading, Notice, PageHeader, Pill, Secret, Section, useConfirm } from "../components/ui";
import { Icon } from "../components/icons";
import { CreatableSelect, Field, FormErrors, SelectInput, useForm } from "../components/forms";

export type Pool = {
  name: string;
  collectors: (S["Collector"] & { builtin?: boolean })[];
  online: number;
  running: number;
  profiles: string[];
  devices: number;
};

const BUILTIN_POOL = "default";

/** Node pools are named by collectors and access profiles; the controller's built-in collector serves "default". */
export function poolsFrom(collectors: S["Collector"][], profiles: S["AccessProfile"][], devices: S["Device"][]): Pool[] {
  const byProfile = new Map(profiles.map((p) => [p.metadata.name, p.spec.nodePool ?? BUILTIN_POOL]));
  const names = new Set<string>([BUILTIN_POOL, ...collectors.map((c) => c.nodePool), ...byProfile.values()]);
  return [...names].sort().map((name) => {
    const cs: Pool["collectors"] = collectors.filter((c) => c.nodePool === name);
    if (name === BUILTIN_POOL) {
      cs.unshift({ name: "builtin", nodePool: name, online: true, builtin: true, createdAt: "", lastSeenAt: new Date().toISOString(), address: "controller" });
    }
    const ps = profiles.filter((p) => (p.spec.nodePool ?? BUILTIN_POOL) === name).map((p) => p.metadata.name);
    return {
      name,
      collectors: cs,
      online: cs.filter((c) => c.online).length,
      running: cs.reduce((n, c) => n + (c.runningRuns ?? 0), 0),
      profiles: ps,
      devices: devices.filter((d) => byProfile.get(d.spec.accessProfile ?? "default") === name).length,
    };
  });
}

function usePools() {
  const c = useCollectors();
  const p = useAccessProfiles();
  const d = useDevices();
  return {
    pools: poolsFrom(c.data?.items ?? [], p.data?.items ?? [], d.data?.items ?? []),
    loading: c.isPending || p.isPending,
    fetching: c.isFetching,
    error: c.error ?? p.error ?? d.error,
  };
}

function PoolState({ p }: { p: Pool }) {
  if (p.collectors.length === 0) return <Pill tone="bad">No collectors</Pill>;
  if (p.online === 0) return <Pill tone="bad">Offline</Pill>;
  if (p.online < p.collectors.length) return <Pill tone="warn">Reduced</Pill>;
  return <Pill tone="ok">Healthy</Pill>;
}

export function NodePools() {
  const { user } = useSession();
  const qc = useQueryClient();
  const { pools, loading, fetching, error } = usePools();
  const [open, setOpen] = useState(false);
  const [pool, setPool] = useState("");
  const formRef = useRef<HTMLDivElement>(null);
  const add = (p = "") => {
    setPool(p);
    setOpen(true);
    window.setTimeout(() => formRef.current?.scrollIntoView({ behavior: "smooth", block: "start" }), 50);
  };
  return (
    <>
      <PageHeader
        icon="network"
        title="Node Pools"
        description={
          <>
            A node pool is the set of collectors that can reach a group of devices. Access profiles pick the pool; the controller's built-in collector serves the <code>default</code> pool.
          </>
        }
        actions={
          isAdmin(user) && (
            <button type="button" className="btn primary lg" onClick={() => add()}>
              <Icon name="plus" /> Add Collector
            </button>
          )
        }
      />
      <ErrorBox error={error} />
      {loading ? (
        <Loading what="node pools" />
      ) : (
        <DataTable
          id="node-pools"
          noun="pool"
          rows={pools}
          rowKey={(p) => p.name}
          onRefresh={() => void qc.invalidateQueries()}
          refreshing={fetching}
          columns={[
            { key: "name", label: "Name", value: (p) => p.name, render: (p) => <Link to={`/node-pools/${encodeURIComponent(p.name)}`}>{p.name}</Link> },
            { key: "state", label: "State", value: (p) => (p.collectors.length === 0 ? 0 : p.online < p.collectors.length ? 1 : 2), render: (p) => <PoolState p={p} /> },
            {
              key: "online",
              label: "Collectors online",
              numeric: true,
              value: (p) => p.online,
              render: (p) => (
                <span className={p.online < p.collectors.length ? "bad" : undefined}>
                  {p.online} / {p.collectors.length}
                </span>
              ),
            },
            { key: "running", label: "Running", numeric: true, value: (p) => p.running },
            { key: "devices", label: "Devices", numeric: true, value: (p) => p.devices },
            { key: "profiles", label: "Access profiles", value: (p) => p.profiles.join(", "), wrap: true },
          ]}
          actions={(p) =>
            isAdmin(user) ? (
              <button type="button" className="btn sm" onClick={() => add(p.name)} title={`Add a collector to ${p.name}`}>
                <Icon name="plus" size={14} /> Collector
              </button>
            ) : (
              <Link className="btn sm" to={`/node-pools/${encodeURIComponent(p.name)}`}>
                <Icon name="eye" size={14} /> View
              </Link>
            )
          }
        />
      )}
      <div ref={formRef}>
        <AddCollector key={pool} pool={pool} pools={pools.map((p) => p.name)} open={open} onToggle={setOpen} />
      </div>
    </>
  );
}

const EXPIRY: [number, string][] = [
  [3600, "1 hour"],
  [4 * 3600, "4 hours"],
  [24 * 3600, "1 day"],
  [3 * 86400, "3 days"],
  [7 * 86400, "7 days"],
];

function AddCollector(props: { pool?: string; fixed?: boolean; pools: string[]; open: boolean; onToggle?: (o: boolean) => void }) {
  const { user } = useSession();
  const { run, busy } = useAction();
  const [tok, setTok] = useState<S["JoinToken"] | null>(null);
  const f = useForm<{ pool: string; expires: string }>(
    () => ({ pool: props.pool ?? "", expires: "3600" }),
    (x) => ({ pool: v.name(x.pool) }),
  );
  if (!isAdmin(user)) return null;
  const server = window.location.origin;
  const cmd = tok
    ? `docker run -d --name netrove-collector --restart unless-stopped -v netrove-collector:/data netrove/netrove collector \\\n  --server ${server} \\\n  --join-token ${tok.token}${tok.caCertSha256 ? ` \\\n  --ca-cert-sha256 ${tok.caCertSha256}` : ""}`
    : "";
  const submit = f.onSubmit((x) =>
    void run(
      () => call(api.POST("/join-tokens", { body: { nodePool: x.pool, expiresInSeconds: Number(x.expires) } })),
      "Join token created",
      `netrove create join-token --pool ${x.pool}`,
      (e) => f.serverError(e, { nodePool: "pool", expiresInSeconds: "expires" }),
    ).then((t) => t && setTok(t)),
  );
  return (
    <FormCard
      icon="plus"
      title="Add a Collector"
      description="Collectors connect out to this control plane over HTTPS; nothing connects in to them."
      open={props.open}
      onToggle={props.onToggle}
      onSubmit={submit}
      submitLabel="Create join token"
      busy={busy}
      formRef={f.formRef}
      problems={f.problems}
      showProblems={f.submitted}
    >
      <FormErrors items={f.serverOther} />
      <Field
        span={4}
        label="Node pool"
        required
        info="The pool the new collector serves. Access profiles send their devices to a pool by name, so pick the pool whose devices this host can reach."
        error={f.err("pool")}
        hint="Pick an existing pool or create a new one."
      >
        {props.fixed ? (
          <SelectInput value={f.values.pool} onChange={() => {}} icon="network" options={[{ value: f.values.pool, label: f.values.pool }]} disabled />
        ) : (
          <CreatableSelect {...f.bind("pool")} icon="network" options={props.pools} placeholder="Pick a pool…" newLabel="＋ New pool…" newPlaceholder="e.g. dallas-dc" />
        )}
      </Field>
      <Field span={4} label="Token expires after" required info="The join token works once. If it is not used within this time, it expires and you create a new one.">
        <SelectInput {...f.bind("expires")} icon="hourglass" options={EXPIRY.map(([s, l]) => ({ value: String(s), label: l }))} />
      </Field>
      <div style={{ gridColumn: "1 / -1" }}>
        {tok ? (
          <>
            <Notice tone="ok" icon="check">
              Run this on a host that can reach the devices. The token works once and expires {stamp(tok.expiresAt)}. <b>It is shown only now.</b>
            </Notice>
            <pre className="yaml">{cmd}</pre>
            <div style={{ marginTop: 10 }}>
              <Secret value={tok.token} label="Join token" />
            </div>
          </>
        ) : (
          <Notice tone="info">After you create the token, this panel shows the command to start the collector.</Notice>
        )}
      </div>
    </FormCard>
  );
}

export function NodePoolDetail() {
  const { name = "" } = useParams();
  const { user } = useSession();
  const { pools, loading, error } = usePools();
  const { run, busy } = useAction();
  const confirm = useConfirm();
  const [open, setOpen] = useState(false);
  const p = pools.find((x) => x.name === name);
  if (loading) return <Loading />;
  return (
    <>
      <PageHeader
        icon="network"
        crumbs={[["/node-pools", "Node Pools"]]}
        title={name}
        badge={p && <PoolState p={p} />}
        description={p ? `${p.online} of ${p.collectors.length} collectors online, serving ${p.devices} devices.` : undefined}
        actions={
          isAdmin(user) && (
            <button type="button" className="btn primary" onClick={() => setOpen(true)}>
              <Icon name="plus" /> Add Collector
            </button>
          )
        }
      />
      <ErrorBox error={error} />
      {!p ? (
        <Empty icon="network" title="No collector or access profile uses this pool" />
      ) : (
        <>
          <Section title="Overview" icon="info">
            <KV
              items={[
                ["Collectors online", `${p.online} / ${p.collectors.length}`],
                ["Running backups", p.running],
                ["Devices", <Link to={`/devices?q=${encodeURIComponent(p.profiles.join(" "))}`}>{p.devices}</Link>],
                [
                  "Access profiles",
                  p.profiles.length
                    ? p.profiles.map((n, i) => (
                        <span key={n}>
                          {i > 0 && ", "}
                          <Link to={`/access-profiles/${encodeURIComponent(n)}`}>{n}</Link>
                        </span>
                      ))
                    : "—",
                ],
              ]}
            />
          </Section>
          <Section title="Collectors" icon="server" cli="netrove get collectors">
            <SimpleTable
              heads={["Collector", "State", "Version", "Address", "Running", "Last seen", "Joined", ""]}
              numeric={[4]}
              empty="No collectors in this pool yet. Add one with Add Collector."
              rows={p.collectors.map((c) => [
                c.builtin ? (
                  <span>
                    builtin <span className="mute">(controller)</span>
                  </span>
                ) : (
                  c.name
                ),
                c.online ? <Pill tone="ok">Online</Pill> : <Pill tone="bad">Offline</Pill>,
                c.version ?? "—",
                c.address ?? "—",
                c.builtin ? "—" : (c.runningRuns ?? 0),
                c.builtin ? "—" : ago(c.lastSeenAt),
                c.builtin ? "—" : ago(c.createdAt),
                !c.builtin && isAdmin(user) ? (
                  <button
                    type="button"
                    className="btn sm danger"
                    disabled={busy}
                    onClick={async () => {
                      if (
                        await confirm({
                          title: `Remove collector ${c.name}?`,
                          message: "Its token stops working at once. Backups it is running are retried on another collector in the pool.",
                          confirmLabel: "Remove collector",
                          danger: true,
                        })
                      )
                        void run(() => call(api.DELETE("/collectors/{name}", { params: { path: { name: c.name } } })), `Removed ${c.name}`);
                    }}
                  >
                    <Icon name="trash" size={14} /> Remove
                  </button>
                ) : (
                  ""
                ),
              ])}
            />
          </Section>
        </>
      )}
      <AddCollector pool={name} fixed pools={[name]} open={open} onToggle={setOpen} />
    </>
  );
}
