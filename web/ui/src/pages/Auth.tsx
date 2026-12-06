import { useState, type FormEvent } from "react";
import { useQueryClient } from "@tanstack/react-query";
import { api, call } from "../api/client";
import { ErrorBox } from "../components/ui";

export function Login() {
  const qc = useQueryClient();
  const [username, setUsername] = useState("");
  const [password, setPassword] = useState("");
  const [err, setErr] = useState<unknown>(null);
  const [busy, setBusy] = useState(false);
  const submit = async (e: FormEvent) => {
    e.preventDefault();
    setBusy(true);
    setErr(null);
    try {
      const s = await call(api.POST("/login", { body: { username, password } }));
      qc.setQueryData(["whoami"], s.user);
    } catch (x) {
      setErr(x);
    } finally {
      setBusy(false);
    }
  };
  return (
    <div className="center">
      <div className="card">
        <h1>Netrove</h1>
        <p>Log in to manage configuration backups.</p>
        <ErrorBox error={err} title="Login failed" />
        <form onSubmit={submit}>
          <label>
            Username
            <input autoFocus autoComplete="username" value={username} onChange={(e) => setUsername(e.target.value)} required />
          </label>
          <label>
            Password
            <input type="password" autoComplete="current-password" value={password} onChange={(e) => setPassword(e.target.value)} required />
          </label>
          <button className="pri" disabled={busy}>
            {busy ? "Logging in…" : "Log in"}
          </button>
        </form>
      </div>
    </div>
  );
}

export function Setup() {
  const qc = useQueryClient();
  const [setupCode, setCode] = useState("");
  const [username, setUsername] = useState("admin");
  const [password, setPassword] = useState("");
  const [again, setAgain] = useState("");
  const [err, setErr] = useState<unknown>(null);
  const [busy, setBusy] = useState(false);
  const submit = async (e: FormEvent) => {
    e.preventDefault();
    if (password !== again) {
      setErr(new Error("The passwords do not match."));
      return;
    }
    setBusy(true);
    setErr(null);
    try {
      const s = await call(api.POST("/setup", { body: { setupCode: setupCode.trim(), username, password } }));
      qc.setQueryData(["setup"], { required: false });
      qc.setQueryData(["whoami"], s.user);
    } catch (x) {
      setErr(x);
    } finally {
      setBusy(false);
    }
  };
  return (
    <div className="center">
      <div className="card">
        <h1>Welcome to Netrove</h1>
        <p>
          Create the first admin account. The one-time setup code is in the control plane's log on first start (look for{" "}
          <code>setup_code</code>, e.g. with <code>docker logs netrove</code>).
        </p>
        <ErrorBox error={err} title="Setup failed" />
        <form onSubmit={submit}>
          <label>
            Setup code
            <input autoFocus placeholder="XXXX-XXXX-XXXX" value={setupCode} onChange={(e) => setCode(e.target.value)} required />
          </label>
          <label>
            Admin username
            <input autoComplete="username" value={username} onChange={(e) => setUsername(e.target.value)} required />
          </label>
          <label>
            Password
            <input type="password" autoComplete="new-password" minLength={12} value={password} onChange={(e) => setPassword(e.target.value)} required />
          </label>
          <label>
            Password again
            <input type="password" autoComplete="new-password" value={again} onChange={(e) => setAgain(e.target.value)} required />
          </label>
          <button className="pri" disabled={busy}>
            {busy ? "Creating…" : "Create admin and log in"}
          </button>
        </form>
      </div>
    </div>
  );
}
