import { useEffect, useMemo, useState } from "react";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import { NavLink, Navigate, Route, Routes } from "react-router";
import { api, ApiError, call, setUnauthorizedHandler } from "./api/client";
import { Session, canOperate, isAdmin, useSession, type SessionCtx } from "./lib/session";
import { applyTheme, loadTheme } from "./lib/theme";
import { useCollectors, useVersion } from "./lib/queries";
import { ErrorBox, Loading } from "./components/ui";
import { Icon, type IconName } from "./components/icons";
import { Login, Setup } from "./pages/Auth";
import { Overview } from "./pages/Overview";
import { DeviceDetail, Devices } from "./pages/Devices";
import { RunDetail, Runs } from "./pages/Runs";
import { BackupGroupDetail, BackupGroups } from "./pages/BackupGroups";
import { OutputDetail, Outputs } from "./pages/Outputs";
import { NodePoolDetail, NodePools } from "./pages/NodePools";
import { TemplateDetail, Templates } from "./pages/Templates";
import { Credentials } from "./pages/Credentials";
import { TemplateEditor } from "./pages/TemplateEditor";
import { AccessProfileDetail, AccessProfiles } from "./pages/AccessProfiles";
import { Admin } from "./pages/Admin";

const NAV: [string, [string, string, IconName][]][] = [
  [
    "Monitor",
    [
      ["/", "Overview", "gauge"],
      ["/runs", "Runs", "activity"],
    ],
  ],
  [
    "Inventory",
    [
      ["/devices", "Devices", "router"],
      ["/backup-groups", "Backup Groups", "database"],
      ["/access-profiles", "Access Profiles", "key"],
      ["/credentials", "Credentials", "lock"],
      ["/outputs", "Outputs", "git"],
      ["/templates", "Templates", "template"],
      ["/node-pools", "Node Pools", "network"],
    ],
  ],
  ["Settings", [["/admin", "Administration", "settings"]]],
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
      <div className="shell">
        <Sidebar />
        <div className="main">
          <Header refresh={refresh} setRefresh={(v) => { setRefresh(v); localStorage.setItem(REFRESH_KEY, String(v)); }} />
          <main className="content">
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
              <Route path="/templates/new" element={<TemplateEditor />} />
              <Route path="/templates/:name" element={<TemplateDetail />} />
              <Route path="/templates/:name/edit" element={<TemplateEditor />} />
              <Route path="/access-profiles" element={<AccessProfiles />} />
              <Route path="/access-profiles/:name" element={<AccessProfileDetail />} />
              <Route path="/credentials" element={canOperate(user) ? <Credentials /> : <p>Only operators and admins manage credentials.</p>} />
              <Route path="/admin/credentials" element={<Navigate to="/credentials" replace />} />
              <Route path="/admin" element={<Navigate to={isAdmin(user) ? "/admin/users" : "/admin/account"} replace />} />
              <Route path="/admin/:sub" element={<Admin />} />
              <Route path="*" element={<p>This page does not exist. <NavLink to="/">Go to the overview</NavLink>.</p>} />
            </Routes>
          </main>
        </div>
      </div>
    </Session.Provider>
  );
}

function Sidebar() {
  const { user } = useSession();
  const v = useVersion();
  const collectors = useCollectors();
  const offline = collectors.data?.items.filter((c) => !c.online).length ?? 0;
  return (
    <aside className="sidebar">
      <NavLink to="/" className="brand" aria-label="Netrove overview">
        <span className="brand-mark">
          <Icon name="database" size={19} />
        </span>
        <span>
          <b>Netrove</b>
          <small>Config backup</small>
        </span>
      </NavLink>
      {NAV.map(([group, items]) => (
        <nav className="nav-group" key={group} aria-label={group}>
          <span>{group}</span>
          {items.filter(([to]) => to !== "/credentials" || canOperate(user)).map(([to, label, icon]) => (
            <NavLink key={to} to={to} end={to === "/"}>
              <Icon name={icon} size={17} />
              {label}
            </NavLink>
          ))}
        </nav>
      ))}
      <div className="side-foot">
        <div className="row" title={offline ? `${offline} collector(s) offline` : "Control plane reachable"}>
          <span className={`lamp${offline ? " bad" : ""}`} />
          {offline ? `${offline} collector${offline === 1 ? "" : "s"} offline` : "All systems normal"}
        </div>
        <div className="row">{v.data ? `Version ${v.data.version.replace(/^v/, "")}` : "Version …"}</div>
      </div>
    </aside>
  );
}

function Header(props: { refresh: number; setRefresh: (v: number) => void }) {
  const { user, logout } = useSession();
  return (
    <header className="topbar">
      <span className="spacer" />
      <label className="control select filter-select" title="How often pages reload their data">
        <Icon name="refresh" className="lead" />
        <select value={props.refresh} onChange={(e) => props.setRefresh(Number(e.target.value))} aria-label="Auto refresh">
          <option value={5000}>Auto refresh: 5 s</option>
          <option value={10000}>Auto refresh: 10 s</option>
          <option value={30000}>Auto refresh: 30 s</option>
          <option value={0}>Auto refresh: off</option>
        </select>
        <Icon name="chevronDown" className="chev" />
      </label>
      <NavLink to="/admin/account" className="user-chip" title="My account">
        <span className="avatar">{user.username.slice(0, 2)}</span>
        <span>
          {user.username} <small>· {user.role}</small>
        </span>
      </NavLink>
      <button type="button" className="btn ghost" onClick={logout} title="Log out">
        <Icon name="logout" /> Log out
      </button>
    </header>
  );
}
