import { useState } from "react";
import { useQueryClient } from "@tanstack/react-query";
import { api, call } from "../api/client";
import * as v from "../lib/validate";
import { ErrorBox } from "../components/ui";
import { Icon } from "../components/icons";
import { Field, PasswordInput, TextInput, useForm } from "../components/forms";

function Brand() {
  return (
    <div className="brand">
      <span className="brand-mark">
        <Icon name="database" size={19} />
      </span>
      <span>
        <b>Netrove</b>
        <small>Network configuration backup</small>
      </span>
    </div>
  );
}

export function Login() {
  const qc = useQueryClient();
  const [err, setErr] = useState<unknown>(null);
  const [busy, setBusy] = useState(false);
  const f = useForm<{ username: string; password: string }>(
    () => ({ username: "", password: "" }),
    (x) => ({ username: x.username.trim() === "" ? "Enter your username." : undefined, password: x.password === "" ? "Enter your password." : undefined }),
  );
  const submit = f.onSubmit(async (x) => {
    setBusy(true);
    setErr(null);
    try {
      const s = await call(api.POST("/login", { body: { username: x.username.trim(), password: x.password } }));
      qc.setQueryData(["whoami"], s.user);
    } catch (e) {
      setErr(e);
    } finally {
      setBusy(false);
    }
  });
  return (
    <div className="center">
      <div className="auth-card">
        <Brand />
        <h1>Log in</h1>
        <p>Manage configuration backups of your network devices.</p>
        <ErrorBox error={err} title="Login failed" />
        <form onSubmit={submit} ref={f.formRef} noValidate>
          <Field label="Username" required error={f.err("username")}>
            <TextInput {...f.bind("username")} icon="user" autoComplete="username" autoFocus />
          </Field>
          <Field label="Password" required error={f.err("password")}>
            <PasswordInput {...f.bind("password")} autoComplete="current-password" />
          </Field>
          <button type="submit" className="btn primary lg" disabled={busy}>
            {busy && <span className="spin" />}
            {busy ? "Logging in…" : "Log in"}
          </button>
        </form>
      </div>
    </div>
  );
}

export function Setup() {
  const qc = useQueryClient();
  const [err, setErr] = useState<unknown>(null);
  const [busy, setBusy] = useState(false);
  const f = useForm<{ code: string; username: string; password: string; again: string }>(
    () => ({ code: "", username: "admin", password: "", again: "" }),
    (x) => ({
      code:
        x.code.trim() === ""
          ? "Enter the setup code."
          : /^[A-Z0-9]{12}$/.test(x.code.replace(/[-\s]/g, "").toUpperCase())
            ? undefined
            : "The code has 12 letters and digits, e.g. ABCD-EFGH-JKLM.",
      username: v.username(x.username),
      password: v.password(x.password),
      again: v.matches(x.password)(x.again),
    }),
  );
  const submit = f.onSubmit(async (x) => {
    setBusy(true);
    setErr(null);
    try {
      const s = await call(api.POST("/setup", { body: { setupCode: x.code.trim().toUpperCase(), username: x.username, password: x.password } }));
      qc.setQueryData(["setup"], { required: false });
      qc.setQueryData(["whoami"], s.user);
    } catch (e) {
      setErr(e);
    } finally {
      setBusy(false);
    }
  });
  return (
    <div className="center">
      <div className="auth-card">
        <Brand />
        <h1>Welcome to Netrove</h1>
        <p>Create the first admin account to get started.</p>
        <ErrorBox error={err} title="Setup failed" />
        <form onSubmit={submit} ref={f.formRef} noValidate>
          <Field
            label="Setup code"
            required
            info="A one-time code the control plane prints in its log until the first admin exists. Look for setup_code, e.g. with docker logs netrove."
            hint={
              <>
                Find it in the control plane's log: <code>docker logs netrove</code>
              </>
            }
            error={f.err("code")}
          >
            <TextInput {...f.bind("code")} icon="key" placeholder="ABCD-EFGH-JKLM" mono autoFocus maxLength={20} />
          </Field>
          <Field label="Admin username" required info="Lowercase letters, digits, '.', '_', '@' or '-'." error={f.err("username")}>
            <TextInput {...f.bind("username")} icon="user" autoComplete="username" />
          </Field>
          <Field label="Password" required info={`At least ${v.MIN_PASSWORD} characters.`} error={f.err("password")}>
            <PasswordInput {...f.bind("password")} />
          </Field>
          <Field label="Password again" required error={f.err("again")}>
            <PasswordInput {...f.bind("again")} />
          </Field>
          <button type="submit" className="btn primary lg" disabled={busy}>
            {busy && <span className="spin" />}
            {busy ? "Creating…" : "Create admin and log in"}
          </button>
        </form>
      </div>
    </div>
  );
}
