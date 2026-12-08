import { useMemo, useState } from "react";
import { Link, useNavigate, useParams } from "react-router";
import { api, call, type S } from "../api/client";
import { useAction, useDevices, useTemplate, useTemplates } from "../lib/queries";
import { isAdmin, useSession } from "../lib/session";
import { DataTable, SimpleTable } from "../components/DataTable";
import { ConfirmDelete, Empty, ErrorBox, KV, Loading, Menu, Notice, PageHeader, Pill, Section, type MenuItem } from "../components/ui";
import { Icon } from "../components/icons";
import { TemplateDesigner } from "../components/TemplateDesigner";
import { DeviceStatePill } from "../lib/status";
import { decompile } from "../lib/templateGraph";
import { ago, plural } from "../lib/format";

type Summary = S["TemplateSummary"];
const path = (n: string) => `/templates/${encodeURIComponent(n)}`;
const editPath = (n: string) => `${path(n)}/edit`;
const copyPath = (n: string) => `/templates/new?from=${encodeURIComponent(n)}`;

function SourcePill({ t }: { t: Pick<Summary, "source" | "problem"> }) {
  if (t.problem)
    return (
      <Pill tone="bad" icon="alert">
        invalid
      </Pill>
    );
  return <Pill tone={t.source === "custom" ? "info" : "mute"}>{t.source === "custom" ? "custom" : "built-in"}</Pill>;
}

function useDeleteTemplate() {
  const { run, busy } = useAction();
  const navigate = useNavigate();
  return {
    busy,
    remove: async (name: string, after?: string) => {
      const ok = await run(() => call(api.DELETE("/templates/{name}", { params: { path: { name } } })), `Deleted template ${name}`, `netrove delete template ${name}`);
      if (ok && after) navigate(after);
    },
  };
}

export function Templates() {
  const { user } = useSession();
  const t = useTemplates();
  const admin = isAdmin(user);
  const navigate = useNavigate();
  const del = useDeleteTemplate();
  const [deleting, setDeleting] = useState<Summary | null>(null);

  const menu = (x: Summary): MenuItem[] => {
    const items: MenuItem[] = [{ label: "View details", icon: "eye", to: path(x.name) }];
    if (admin) {
      if (x.source === "custom") items.push({ label: "Edit", icon: "pencil", to: editPath(x.name) });
      items.push({ label: "Duplicate", icon: "copy", to: copyPath(x.name) });
      if (x.source === "custom") {
        items.push({ divider: true, label: "" }, { label: "Delete…", icon: "trash", danger: true, onClick: () => setDeleting(x), disabled: (x.devices ?? 0) > 0 });
      }
    }
    return items;
  };

  return (
    <>
      <PageHeader
        icon="template"
        title="Templates"
        description="A template says how to log in to a kind of device, which commands produce its configuration and how to clean it. Built-in ones cover the common vendors; build your own visually or in YAML."
        actions={
          admin && (
            <button type="button" className="btn primary lg" onClick={() => navigate("/templates/new")}>
              <Icon name="plus" /> New Template
            </button>
          )
        }
      />
      <ErrorBox error={t.error} />
      {t.isPending ? (
        <Loading />
      ) : (
        <DataTable
          id="templates"
          noun="template"
          rows={t.data?.items ?? []}
          rowKey={(x) => x.name}
          empty={<Empty icon="template" title="No templates" />}
          columns={[
            { key: "name", label: "Name", value: (x) => x.name, render: (x) => <Link to={path(x.name)}>{x.name}</Link> },
            { key: "vendor", label: "Vendor", value: (x) => x.vendor },
            { key: "platforms", label: "Platforms", value: (x) => (x.platforms ?? []).join(", "), wrap: true },
            { key: "devices", label: "Devices", numeric: true, value: (x) => x.devices ?? 0 },
            { key: "source", label: "Source", value: (x) => (x.problem ? "invalid" : x.source), render: (x) => <SourcePill t={x} /> },
            { key: "updated", label: "Changed", value: (x) => x.updatedAt ?? "", render: (x) => (x.updatedAt ? ago(x.updatedAt) : "—"), hidden: true },
            { key: "desc", label: "Description", value: (x) => x.description ?? "", wrap: true },
          ]}
          actions={(x) => (
            <>
              {admin && x.source === "custom" && (
                <Link className="btn icon" to={editPath(x.name)} title={`Edit ${x.name}`} aria-label={`Edit ${x.name}`}>
                  <Icon name="pencil" />
                </Link>
              )}
              <Menu items={menu(x)} label={`More actions for ${x.name}`} />
            </>
          )}
        />
      )}
      {deleting && (
        <ConfirmDelete
          hideButton
          open
          onOpenChange={(o) => !o && setDeleting(null)}
          name={deleting.name}
          label={`Delete ${deleting.name}`}
          busy={del.busy}
          consequence="The template is removed. No device uses it, so no backups are affected."
          onDelete={() => void del.remove(deleting.name).then(() => setDeleting(null))}
        />
      )}
    </>
  );
}

export function TemplateDetail() {
  const { name = "" } = useParams();
  const { user } = useSession();
  const admin = isAdmin(user);
  const t = useTemplate(name);
  const devices = useDevices();
  const del = useDeleteTemplate();
  const [view, setView] = useState<"diagram" | "yaml">("diagram");
  const ds = (devices.data?.items ?? []).filter((d) => d.spec.template === name);
  const graph = useMemo(() => (t.data?.definition ? decompile(t.data.definition) : null), [t.data?.definition]);
  const custom = t.data?.source === "custom";
  const used = t.data?.devices ?? ds.length;

  return (
    <>
      <PageHeader
        icon="template"
        crumbs={[["/templates", "Templates"]]}
        title={name}
        description={t.data?.description}
        badge={t.data && <SourcePill t={t.data} />}
        actions={
          admin &&
          t.data && (
            <>
              {custom && (
                <Link className="btn primary" to={editPath(name)}>
                  <Icon name="pencil" /> Edit
                </Link>
              )}
              <Link className="btn" to={copyPath(name)} title="Start a new template from a copy of this one">
                <Icon name="copy" /> Duplicate
              </Link>
              {custom && (
                <ConfirmDelete
                  name={name}
                  label="Delete"
                  busy={del.busy}
                  consequence={used ? `${plural(used, "device")} still use this template; move them to another template first.` : "The template is removed. No device uses it."}
                  onDelete={() => void del.remove(name, "/templates")}
                />
              )}
            </>
          )
        }
      />
      <ErrorBox error={t.error} />
      {t.isPending ? (
        <Loading />
      ) : (
        t.data && (
          <>
            {t.data.problem && (
              <Notice tone="bad" icon="alert">
                This template no longer validates, so devices using it cannot be backed up: {t.data.problem}
                {admin && (
                  <>
                    {" "}
                    <Link to={`${editPath(name)}?mode=yaml`}>Fix it in the YAML editor</Link>.
                  </>
                )}
              </Notice>
            )}
            <Section title="Overview" icon="info" cli={`netrove get template ${name} -o yaml`}>
              <KV
                items={[
                  ["Vendor", t.data.vendor],
                  ["Platforms", (t.data.platforms ?? []).join(", ") || "—"],
                  ["Source", t.data.source === "custom" ? "Custom" : "Built in (read-only; duplicate it to change it)"],
                  ["Devices", used],
                  ...(custom ? ([["Last changed", ago(t.data.updatedAt)]] as [string, string][]) : []),
                  ["Description", t.data.description || "—"],
                ]}
              />
            </Section>
            <Section
              title="Definition"
              icon="file"
              actions={
                graph && (
                  <div className="seg sm" role="radiogroup" aria-label="Show the definition as">
                    {(
                      [
                        ["diagram", "Diagram", "workflow"],
                        ["yaml", "YAML", "code"],
                      ] as const
                    ).map(([v, label, icon]) => (
                      <button key={v} type="button" role="radio" aria-checked={view === v} className={view === v ? "on" : undefined} onClick={() => setView(v)}>
                        <Icon name={icon} /> {label}
                      </button>
                    ))}
                  </div>
                )
              }
            >
              {graph && view === "diagram" ? <TemplateDesigner graph={graph} problems={[]} readOnly height={520} fitKey={name} /> : <pre className="yaml">{t.data.yaml}</pre>}
            </Section>
            <Section title="Devices using it" icon="router" extra={`${ds.length}`} open={ds.length > 0 && ds.length <= 50}>
              <SimpleTable
                heads={["Device", "State", "Last success"]}
                rows={ds.map((d) => [<Link to={`/devices/${encodeURIComponent(d.metadata.name)}`}>{d.metadata.name}</Link>, <DeviceStatePill d={d} />, ago(d.status?.lastSuccessAt)])}
              />
            </Section>
          </>
        )
      )}
    </>
  );
}
