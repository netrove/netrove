import { useEffect, useMemo, useState } from "react";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import { NavLink, Navigate, Route, Routes } from "react-router";
import { api, ApiError, call, setUnauthorizedHandler } from "./api/client";
import { Session, isAdmin, useSession, type SessionCtx } from "./lib/session";
import { applyTheme, loadTheme } from "./lib/theme";
import { useCollectors, useVersion } from "./lib/queries";
import { ErrorBox, Loading } from "./components/ui";
import { Login, Setup } from "./pages/Auth";
import { Overview } from "./pages/Overview";
import { DeviceDetail, Devices } from "./pages/Devices";
import { RunDetail, Runs } from "./pages/Runs";
import { BackupGroupDetail, BackupGroups } from "./pages/BackupGroups";
import { OutputDetail, Outputs } from "./pages/Outputs";
import { NodePoolDetail, NodePools } from "./pages/NodePools";
import { TemplateDetail, Templates } from "./pages/Templates";
import { AccessProfileDetail, AccessProfiles } from "./pages/AccessProfiles";
import { Admin } from "./pages/Admin";

const TABS: [string, string][] = [
  ["/", "Overview"],
  ["/devices", "Devices"],
  ["/runs", "Runs"],
  ["/backup-groups", "Backup Groups"],
  ["/outputs", "Outputs"],
  ["/node-pools", "Node Pools"],
  ["/templates", "Templates"],
  ["/access-profiles", "Access Profiles"],
  ["/admin", "Admin"],
];

const REFRESH_KEY = "netrove.refresh";

export function App() {
  const qc = useQueryClient();
  const setup = useQuery({ queryKey: ["setup"], queryFn: () => call(api.GET("/setup")), staleTime: Infinity, retry: 1 });
  const me = useQuery({
    queryKey: ["whoami"],
    queryFn: () => call(api.GET("/whoami")),
    enabled: setup.data?.required === false,
    retry: false,
    staleTime: 60_000,
  });

  useEffect(() => {
    setUnauthorizedHandler(() => {
      if (qc.getQueryData(["whoami"])) qc.resetQueries({ queryKey: ["whoami"] });
    });
  }, [qc]);

  if (setup.isPending) return <div className="center"><Loading /></div>;
  if (setup.error) return <div className="center"><ErrorBox error={setup.error} title="Cannot reach the control plane" /></div>;
  if (setup.data.required) return <Setup />;
  if (me.isPending) return <div className="center"><Loading /></div>;
  if (me.error) {
    if (me.error instanceof ApiError && me.error.status === 401) return <Login />;
    return <div className="center"><ErrorBox error={me.error} /></div>;
  }
  return <Shell user={me.data} />;
}

function Shell({ user }: { user: SessionCtx["user"] }) {
  const qc = useQueryClient();
  const [refresh, setRefresh] = useState<number>(() => Number(localStorage.getItem(REFRESH_KEY) ?? 5000));
  useEffect(() => applyTheme(loadTheme(user.username)), [user.username]);

  const ctx = useMemo<SessionCtx>(
    () => ({
      user,
      refresh: refresh > 0 ? refresh : false,
      logout: () => {
        void api.POST("/logout").finally(() => {
          qc.clear();
          void qc.invalidateQueries();
        });
      },
    }),
    [user, refresh, qc],
  );

  return (
    <Session.Provider value={ctx}>
      <Header refresh={refresh} setRefresh={(v) => { setRefresh(v); localStorage.setItem(REFRESH_KEY, String(v)); }} />
      <nav className="tabs gut" aria-label="Sections">
        {TABS.map(([to, label]) => (
          <NavLink key={to} to={to} end={to === "/"}>
            {label}
          </NavLink>
        ))}
      </nav>
      <main className="gut">
        <Routes>
          <Route path="/" element={<Overview />} />
          <Route path="/devices" element={<Devices />} />
          <Route path="/devices/:name" element={<DeviceDetail />} />
          <Route path="/runs" element={<Runs />} />
          <Route path="/runs/:id" element={<RunDetail />} />
          <Route path="/backup-groups" element={<BackupGroups />} />
          <Route path="/backup-groups/:name" element={<BackupGroupDetail />} />
          <Route path="/outputs" element={<Outputs />} />
          <Route path="/outputs/:name" element={<OutputDetail />} />
          <Route path="/node-pools" element={<NodePools />} />
          <Route path="/node-pools/:name" element={<NodePoolDetail />} />
          <Route path="/templates" element={<Templates />} />
          <Route path="/templates/:name" element={<TemplateDetail />} />
          <Route path="/access-profiles" element={<AccessProfiles />} />
          <Route path="/access-profiles/:name" element={<AccessProfileDetail />} />
          <Route path="/admin" element={<Navigate to={isAdmin(user) ? "/admin/users" : "/admin/account"} replace />} />
          <Route path="/admin/:sub" element={<Admin />} />
          <Route path="*" element={<p>This page does not exist. <NavLink to="/">Go to the overview</NavLink>.</p>} />
        </Routes>
      </main>
    </Session.Provider>
  );
}

function Header(props: { refresh: number; setRefresh: (v: number) => void }) {
  const v = useVersion();
  const collectors = useCollectors();
  const offline = collectors.data?.items.filter((c) => !c.online).length ?? 0;
  const { user, logout } = useSession();
  return (
    <header className="top gut">
      <div className="brand">
        <b>Netrove</b>
        <span title={offline ? `${offline} collector(s) offline` : "Control plane reachable"}>
          <span className={`lamp${offline ? " bad" : ""}`} />
          {v.data ? `v${v.data.version.replace(/^v/, "")}` : ""}
        </span>
      </div>
      <div className="meta">
        <label>
          Refresh{" "}
          <select value={props.refresh} onChange={(e) => props.setRefresh(Number(e.target.value))}>
            <option value={5000}>every 5 s</option>
            <option value={10000}>every 10 s</option>
            <option value={30000}>every 30 s</option>
            <option value={0}>manually</option>
          </select>
        </label>
        <NavLink to="/admin/account">
          {user.username} · {user.role}
        </NavLink>
        <button onClick={logout}>Log out</button>
      </div>
    </header>
  );
}
