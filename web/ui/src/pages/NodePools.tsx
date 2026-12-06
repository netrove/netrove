import { useState } from "react";
import { Link, useParams } from "react-router";
import { api, call, type S } from "../api/client";
import { useAccessProfiles, useAction, useCollectors, useDevices } from "../lib/queries";
import { isAdmin, useSession } from "../lib/session";
import { ago, isLocalURL, stamp } from "../lib/format";
import { DataTable, SimpleTable } from "../components/DataTable";
import { ErrorBox, KV, Loading, Pill, Section } from "../components/ui";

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
    error: c.error ?? p.error ?? d.error,
  };
}

export function NodePools() {
  const { pools, loading, error } = usePools();
  return (
    <>
      <h1>Node Pools</h1>
      <p className="mute">
        A node pool is the set of collectors that can reach a group of devices. Access profiles pick the pool; the controller's built-in collector
        serves the <code>default</code> pool.
      </p>
      <ErrorBox error={error} />
      {loading ? (
        <Loading />
      ) : (
        <DataTable
          id="node-pools"
          noun="pool"
          rows={pools}
          rowKey={(p) => p.name}
          columns={[
            { key: "name", label: "Name", value: (p) => p.name, render: (p) => <Link to={`/node-pools/${encodeURIComponent(p.name)}`}>{p.name}</Link> },
            {
              key: "online",
              label: "Collectors online",
              numeric: true,
              value: (p) => p.online,
              render: (p) => <span className={p.online < p.collectors.length ? "bad" : undefined}>{p.online} / {p.collectors.length}</span>,
            },
            { key: "running", label: "Running", numeric: true, value: (p) => p.running },
            { key: "devices", label: "Devices", numeric: true, value: (p) => p.devices },
            { key: "profiles", label: "Access profiles", value: (p) => p.profiles.join(", "), wrap: true },
            {
              key: "state",
              label: "State",
              value: (p) => (p.collectors.length === 0 ? 0 : p.online < p.collectors.length ? 1 : 2),
              render: (p) =>
                p.collectors.length === 0 ? (
                  <Pill tone="bad">No collectors</Pill>
                ) : p.online === 0 ? (
                  <Pill tone="bad">Offline</Pill>
                ) : p.online < p.collectors.length ? (
                  <Pill tone="warn">Reduced</Pill>
                ) : (
                  <Pill tone="ok">OK</Pill>
                ),
            },
          ]}
        />
      )}
      <AddCollector />
    </>
  );
}

function AddCollector({ pool }: { pool?: string }) {
  const { user } = useSession();
  const { run, busy } = useAction();
  const [name, setName] = useState(pool ?? "");
  const [hours, setHours] = useState(1);
  const [tok, setTok] = useState<S["JoinToken"] | null>(null);
  const [server, setServer] = useState("");
  if (!isAdmin(user)) return null;
  const local = isLocalURL(server);
  const cmd = tok
    ? `docker run -d --name netrove-collector --restart unless-stopped -v netrove-collector:/data netrove/netrove collector \\\n  --server ${server} \\\n  --join-token ${tok.token}${tok.caCertSha256 ? ` \\\n  --ca-cert-sha256 ${tok.caCertSha256}` : ""}`
    : "";
  return (
    <Section title="Add a collector" open={!!pool} cli={`netrove create join-token --pool ${name || "<pool>"}`}>
      <p>
        Create a one-time join token, then run the command on a host that can reach the devices. The collector connects out to this control plane
        over HTTPS; nothing connects in to it.
      </p>
      <form
        className="grid"
        onSubmit={(e) => {
          e.preventDefault();
          void run(
            () => call(api.POST("/join-tokens", { body: { nodePool: name, expiresInSeconds: hours * 3600 } })),
            "Join token created",
          ).then((t) => {
            if (!t) return;
            setTok(t);
            setServer(t.serverUrl || window.location.origin);
          });
        }}
      >
        <label>
          Node pool
          <input value={name} onChange={(e) => setName(e.target.value)} required placeholder="dallas-dc" disabled={!!pool} />
        </label>
        <label>
          Expires after (hours)
          <input type="number" min={1} max={168} value={hours} onChange={(e) => setHours(Number(e.target.value))} />
        </label>
        <div>
          <button className="pri" disabled={busy || !name}>
            Create join token
          </button>
        </div>
      </form>
      {tok && (
        <>
          <p>
            The token works once and expires {stamp(tok.expiresAt)}. It is shown only now.
          </p>
          <label>
            Controller address, as the collector's host reaches it{" "}
            <input
              value={server}
              onChange={(e) => setServer(e.target.value.trim())}
              placeholder="https://netrove.example.com:8443"
              style={{ width: "28em" }}
            />
          </label>
          {local ? (
            <p className="warn">
              {new URL(server).host} only works on the controller's own host. Change it to an address the collector's host can reach. To have join commands use the right address, start the controller with
              NETROVE_EXTERNAL_URL set to it.
            </p>
          ) : (
            !tok.serverUrlConfigured &&
            server === tok.serverUrl && (
              <p className="mute">
                This is the address your browser uses. If the collector's host reaches the controller differently, change it here, or set
                NETROVE_EXTERNAL_URL on the controller.
              </p>
            )
          )}
          <pre className="yaml">{cmd}</pre>
        </>
      )}
    </Section>
  );
}

export function NodePoolDetail() {
  const { name = "" } = useParams();
  const { user } = useSession();
  const { pools, loading, error } = usePools();
  const { run, busy } = useAction();
  const p = pools.find((x) => x.name === name);
  if (loading) return <Loading />;
  return (
    <>
      <div className="crumb">
        <Link to="/node-pools">Node Pools</Link> /
      </div>
      <h1>{name}</h1>
      <ErrorBox error={error} />
      {!p ? (
        <p>No collector or access profile uses this pool.</p>
      ) : (
        <>
          <Section title="Overview">
            <KV
              items={[
                ["Collectors online", `${p.online} / ${p.collectors.length}`],
                ["Running backups", p.running],
                ["Devices", <Link to={`/devices?q=${encodeURIComponent(p.profiles.join(" "))}`}>{p.devices}</Link>],
                ["Access profiles", p.profiles.map((n, i) => <span key={n}>{i > 0 && ", "}<Link to={`/access-profiles/${encodeURIComponent(n)}`}>{n}</Link></span>)],
              ]}
            />
          </Section>
          <Section title="Collectors" cli="netrove get collectors">
            <SimpleTable
              heads={["Collector", "State", "Version", "Address", "Running", "Last seen", "Joined", ""]}
              numeric={[4]}
              empty="No collectors in this pool yet. Add one below."
              rows={p.collectors.map((c) => [
                c.builtin ? <span>builtin <span className="mute">(controller)</span></span> : c.name,
                c.online ? <Pill tone="ok">Online</Pill> : <Pill tone="bad">Offline</Pill>,
                c.version ?? "—",
                c.address ?? "—",
                c.builtin ? "—" : (c.runningRuns ?? 0),
                c.builtin ? "—" : ago(c.lastSeenAt),
                c.builtin ? "—" : ago(c.createdAt),
                !c.builtin && isAdmin(user) ? (
                  <button
                    className="danger"
                    disabled={busy}
                    onClick={() => {
                      if (window.confirm(`Remove collector ${c.name}? Its token stops working; its running backups are retried elsewhere.`))
                        void run(() => call(api.DELETE("/collectors/{name}", { params: { path: { name: c.name } } })), `Removed ${c.name}`);
                    }}
                  >
                    Remove
                  </button>
                ) : (
                  ""
                ),
              ])}
            />
          </Section>
        </>
      )}
      <AddCollector pool={name} />
    </>
  );
}
