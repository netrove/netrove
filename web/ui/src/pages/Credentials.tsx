import { useRef, useState } from "react";
import { api, call, type S } from "../api/client";
import { useAction, useCredentials } from "../lib/queries";
import { isAdmin, mayChange, mayDelete, useSession } from "../lib/session";
import * as v from "../lib/validate";
import { DataTable } from "../components/DataTable";
import { ConfirmDelete, Empty, ErrorBox, FormCard, Loading, Menu, Notice, PageHeader, Pill } from "../components/ui";
import { Icon } from "../components/icons";
import { Field, FormErrors, PasswordInput, RadioCards, TextArea, TextInput, useForm } from "../components/forms";

/** Shows whose a credential or access profile is. */
export function OwnerPill(props: { owner?: string; deleted?: boolean }) {
  const { user } = useSession();
  if (!props.owner) return <Pill tone="info">Shared</Pill>;
  if (props.deleted) return <Pill tone="warn">Deleted user</Pill>;
  if (props.owner === user.username) return <Pill tone="ok">You</Pill>;
  return <Pill tone="mute" icon="user">{props.owner}</Pill>;
}

/* ------------------------------------------------------------------ */
/* Credentials                                                         */
/* ------------------------------------------------------------------ */

export function Credentials() {
  const { user } = useSession();
  const admin = isAdmin(user);
  const creds = useCredentials();
  const { run, busy } = useAction();
  const [form, setForm] = useState<{ open: boolean; cred?: S["Credential"] }>({ open: false });
  const [deleting, setDeleting] = useState<string | null>(null);
  const formRef = useRef<HTMLDivElement>(null);
  const openForm = (cred?: S["Credential"]) => {
    setForm({ open: true, cred });
    window.setTimeout(() => formRef.current?.scrollIntoView({ behavior: "smooth", block: "start" }), 50);
  };
  const yes = (b: boolean) => (b ? <Icon name="check" className="ok" /> : <span className="mute">—</span>);
  return (
    <>
      <PageHeader
        icon="lock"
        title="Credentials"
        description={
          admin
            ? "Login details for devices, encrypted at rest. Credentials you add are shared: any admin can use them in shared access profiles. Users' personal credentials are listed too, but only their owner can change them."
            : "Your own login details for devices, encrypted at rest. Only you can change or use them, in your own access profiles. Shared credentials are managed by admins."
        }
        actions={
          <button type="button" className="btn primary lg" onClick={() => openForm()}>
            <Icon name="plus" /> {admin ? "Add Shared Credential" : "Add Credential"}
          </button>
        }
      />
      <Notice>Secrets are write-only: Netrove never shows a password or key again, not even to admins.</Notice>
      <ErrorBox error={creds.error} />
      {creds.isPending ? (
        <Loading what="credentials" />
      ) : (
        <DataTable
          id="credentials"
          noun="credential"
          rows={creds.data?.items ?? []}
          rowKey={(c) => c.metadata.name}
          activeKey={form.open ? form.cred?.metadata.name : undefined}
          empty={<Empty icon="lock" title="No credentials yet">Add one, then list it in an access profile.</Empty>}
          columns={[
            {
              key: "name",
              label: "Credential",
              value: (c) => c.metadata.name,
              render: (c) => (
                <>
                  <b>{c.metadata.name}</b>
                  {c.metadata.description && <span className="cell-sub">{c.metadata.description}</span>}
                </>
              ),
            },
            {
              key: "owner",
              label: "Owner",
              value: (c) => c.metadata.owner ?? "",
              render: (c) => <OwnerPill owner={c.metadata.owner} deleted={c.metadata.ownerDeleted} />,
            },
            { key: "user", label: "Username", value: (c) => c.spec.username ?? "—" },
            { key: "pw", label: "Password", value: (c) => (c.status?.hasPassword ? 1 : 0), render: (c) => yes(!!c.status?.hasPassword) },
            { key: "key", label: "SSH key", value: (c) => (c.status?.hasPrivateKey ? 1 : 0), render: (c) => yes(!!c.status?.hasPrivateKey) },
            { key: "enable", label: "Enable", value: (c) => (c.status?.hasEnablePassword ? 1 : 0), render: (c) => yes(!!c.status?.hasEnablePassword) },
            { key: "used", label: "Used by", value: (c) => (c.status?.usedBy ?? []).join(", ") || "—" },
          ]}
          actions={(c) => (
            <>
              {mayChange(user, c.metadata.owner) ? (
                <button type="button" className="btn icon" onClick={() => openForm(c)} title={`Edit ${c.metadata.name}`} aria-label={`Edit ${c.metadata.name}`}>
                  <Icon name="pencil" />
                </button>
              ) : (
                <span className="btn icon ghost" title={c.metadata.owner ? `Only ${c.metadata.owner} can change this credential` : "Only admins can change shared credentials"}>
                  <Icon name="lock" />
                </span>
              )}
              {mayDelete(user, c.metadata.owner) && (
                <Menu
                  items={[
                    {
                      label: (c.status?.usedBy ?? []).length > 0 ? "Delete… (still in use)" : "Delete…",
                      icon: "trash",
                      danger: true,
                      disabled: (c.status?.usedBy ?? []).length > 0,
                      onClick: () => setDeleting(c.metadata.name),
                    },
                  ]}
                  label={`More actions for ${c.metadata.name}`}
                />
              )}
            </>
          )}
        />
      )}
      <div ref={formRef}>
        <CredentialForm
          key={form.cred?.metadata.name ?? "new"}
          cred={form.cred}
          existing={(creds.data?.items ?? []).map((c) => c.metadata.name)}
          shared={admin}
          open={form.open}
          onToggle={(open) => setForm(open ? { open, cred: form.cred } : { open: false })}
          onDone={() => setForm({ open: false })}
        />
      </div>
      {deleting && (
        <ConfirmDelete
          hideButton
          open
          onOpenChange={(o) => !o && setDeleting(null)}
          name={deleting}
          label="Delete credential"
          busy={busy}
          consequence="The secrets are erased. A credential can only be deleted once no access profile lists it."
          onDelete={() => void run(() => call(api.DELETE("/credentials/{name}", { params: { path: { name: deleting } } })), `Deleted ${deleting}`)}
        />
      )}
    </>
  );
}

type Auth = "password" | "key" | "both";

function CredentialForm(props: { cred?: S["Credential"]; existing: string[]; shared: boolean; open: boolean; onToggle: (o: boolean) => void; onDone: () => void }) {
  const { cred } = props;
  const { run, busy } = useAction();
  const fileRef = useRef<HTMLInputElement>(null);
  const had = { password: !!cred?.status?.hasPassword, key: !!cred?.status?.hasPrivateKey };
  type V = { name: string; description: string; username: string; auth: Auth; password: string; privateKey: string; privateKeyPassphrase: string; enablePassword: string };
  const f = useForm<V>(
    () => ({
      name: cred?.metadata.name ?? "",
      description: cred?.metadata.description ?? "",
      username: cred?.spec.username ?? "",
      auth: had.key && had.password ? "both" : had.key ? "key" : "password",
      password: "",
      privateKey: "",
      privateKeyPassphrase: "",
      enablePassword: "",
    }),
    (x) => {
      const wantPw = x.auth !== "key";
      const wantKey = x.auth !== "password";
      return {
        name: cred ? undefined : v.check(x.name, v.name, (n) => (props.existing.includes(n) ? `A credential named ${n} already exists.` : undefined)),
        username: v.maxLen(200)(x.username) ?? (x.username.trim() === "" && x.auth !== "password" ? "SSH key logins need a username." : undefined),
        password: wantPw && x.password === "" && !had.password ? "Enter the password." : undefined,
        privateKey: wantKey ? (x.privateKey === "" && !had.key ? "Paste the private key or load it from a file." : v.privateKey(x.privateKey)) : undefined,
        description: v.maxLen(1000)(x.description),
      };
    },
  );
  const x = f.values;
  const submit = f.onSubmit((x) => {
    // Omitted secrets are kept when replacing a credential; an empty string removes one.
    const spec: S["Credential"]["spec"] = { username: x.username.trim() };
    if (x.auth !== "key" && x.password) spec.password = x.password;
    if (x.auth === "key" && cred && had.password) spec.password = "";
    if (x.auth !== "password" && x.privateKey) spec.privateKey = x.privateKey.trim() + "\n";
    if (x.auth !== "password" && x.privateKeyPassphrase) spec.privateKeyPassphrase = x.privateKeyPassphrase;
    if (x.auth === "password" && cred && had.key) spec.privateKey = "";
    if (x.enablePassword) spec.enablePassword = x.enablePassword;
    const body: S["Credential"] = { metadata: { name: x.name, description: x.description || undefined, resourceVersion: cred?.metadata.resourceVersion }, spec };
    const onError = (e: unknown) =>
      f.serverError(e, {
        "metadata.name": "name",
        "metadata.description": "description",
        "spec.username": "username",
        "spec.password": "password",
        "spec.privateKey": "privateKey",
        "spec.privateKeyPassphrase": "privateKeyPassphrase",
        "spec.enablePassword": "enablePassword",
      });
    const p = cred
      ? run(() => call(api.PUT("/credentials/{name}", { params: { path: { name: x.name } }, body })), `Saved ${x.name}`, undefined, onError)
      : run(() => call(api.POST("/credentials", { body })), `Added ${x.name}`, `netrove create credential ${x.name} --username ${x.username}`, onError);
    void p.then((ok) => ok && props.onDone());
  });
  const keep = (has: boolean) => (cred && has ? "Leave empty to keep the stored one." : undefined);
  return (
    <FormCard
      icon={cred ? "pencil" : "plus"}
      title={cred ? `Edit credential ${cred.metadata.name}` : props.shared ? "Add a Shared Credential" : "Add a Credential"}
      open={props.open}
      onToggle={props.onToggle}
      onSubmit={submit}
      onCancel={props.onDone}
      submitLabel={cred ? "Save changes" : "Add Credential"}
      busy={busy}
      formRef={f.formRef}
      problems={f.problems}
      showProblems={f.submitted}
    >
      <FormErrors items={f.serverOther} />
      {!cred && (
        <Notice>
          {props.shared
            ? "This credential will be shared: admins can list it in shared access profiles and output groups. Operators cannot use it in their own profiles."
            : "This credential will be yours: only you can change it or list it in your access profiles. Admins can see its name and username, never its secrets, and can delete it."}
        </Notice>
      )}
      <Field label="Name" required info="Access profiles list credentials by this name, which is unique across all users. It cannot be changed later." hint={cred ? "The name cannot be changed." : "Lowercase letters, digits, '.', '_' or '-'."} error={f.err("name")}>
        <TextInput {...f.bind("name")} icon="tag" placeholder="e.g. tacacs" disabled={!!cred} autoFocus={!cred} maxLength={63} />
      </Field>
      <Field
        label="Username"
        required={x.auth !== "password"}
        info="The username Netrove logs in with. Leave it empty only for Telnet devices that ask for a password alone."
        hint={x.auth === "password" ? "Empty only for password-only Telnet devices." : undefined}
        error={f.err("username")}
      >
        <TextInput {...f.bind("username")} icon="user" placeholder="e.g. backup" autoComplete="off" />
      </Field>
      <Field span={6} label="Description" info="Optional. Shown under the name in the list." error={f.err("description")}>
        <TextInput {...f.bind("description")} icon="file" placeholder="Optional description…" maxLength={1000} />
      </Field>
      <Field span={12} label="Log in with" required info="How the device checks the login. With both, Netrove offers the key first and the password if the key is refused.">
        <RadioCards<Auth>
          value={x.auth}
          onChange={(a) => f.set("auth", a)}
          options={[
            { value: "password", label: "Password", icon: "lock", description: "Works over SSH and Telnet." },
            { value: "key", label: "SSH private key", icon: "key", description: "SSH only. More secure than a shared password." },
            { value: "both", label: "Key, then password", icon: "layers", description: "Tries the key first, then the password." },
          ]}
        />
      </Field>
      {x.auth !== "key" && (
        <Field span={6} label="Password" required={!had.password} info="Stored encrypted and never shown again." hint={keep(had.password)} error={f.err("password")}>
          <PasswordInput {...f.bind("password")} placeholder={cred && had.password ? "•••••••• (stored)" : undefined} />
        </Field>
      )}
      <Field
        span={6}
        label="Enable password"
        info="Optional. For devices that need 'enable' to reach privileged mode, such as Cisco IOS. Empty when the login is already privileged."
        hint={keep(!!cred?.status?.hasEnablePassword) ?? "Optional."}
        error={f.err("enablePassword")}
      >
        <PasswordInput {...f.bind("enablePassword")} placeholder={cred?.status?.hasEnablePassword ? "•••••••• (stored)" : undefined} />
      </Field>
      {x.auth !== "password" && (
        <>
          <Field
            span={12}
            label="SSH private key"
            required={!had.key}
            info="The private key in OpenSSH or PEM format, from -----BEGIN to -----END. Stored encrypted and never shown again."
            hint={keep(had.key)}
            error={f.err("privateKey")}
          >
            <div style={{ display: "grid", gap: 8 }}>
              <TextArea {...f.bind("privateKey")} icon="key" mono rows={5} placeholder={cred && had.key ? "(stored — paste a new key to replace it)" : "-----BEGIN OPENSSH PRIVATE KEY-----\n…\n-----END OPENSSH PRIVATE KEY-----"} />
              <div className="split">
                <button type="button" className="btn sm" onClick={() => fileRef.current?.click()}>
                  <Icon name="upload" size={14} /> Load from file…
                </button>
                <input
                  ref={fileRef}
                  type="file"
                  hidden
                  onChange={(e) => {
                    const file = e.target.files?.[0];
                    if (file) void file.text().then((t) => f.set("privateKey", t.trim()));
                    e.target.value = "";
                  }}
                />
                <span className="mute">The file is read in your browser and sent only when you save.</span>
              </div>
            </div>
          </Field>
          <Field span={6} label="Key passphrase" info="Only if the private key is encrypted with a passphrase." hint={keep(had.key) ?? "Optional."} error={f.err("privateKeyPassphrase")}>
            <PasswordInput {...f.bind("privateKeyPassphrase")} />
          </Field>
        </>
      )}
    </FormCard>
  );
}

