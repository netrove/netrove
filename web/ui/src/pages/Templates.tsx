import { Link, useParams } from "react-router";
import { useDevices, useTemplate, useTemplates } from "../lib/queries";
import { DataTable, SimpleTable } from "../components/DataTable";
import { ErrorBox, KV, Loading, PageHeader, Pill, Section } from "../components/ui";
import { DeviceStatePill } from "../lib/status";
import { ago } from "../lib/format";

export function Templates() {
  const t = useTemplates();
  return (
    <>
      <PageHeader
        icon="template"
        title="Templates"
        description="A template says how to log in to a kind of device, which commands produce its configuration and how to clean it. Templates are YAML; built-in ones cover the common vendors."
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
          columns={[
            { key: "name", label: "Name", value: (x) => x.name, render: (x) => <Link to={`/templates/${encodeURIComponent(x.name)}`}>{x.name}</Link> },
            { key: "vendor", label: "Vendor", value: (x) => x.vendor },
            { key: "platforms", label: "Platforms", value: (x) => (x.platforms ?? []).join(", "), wrap: true },
            { key: "devices", label: "Devices", numeric: true, value: (x) => x.devices ?? 0 },
            { key: "source", label: "Source", value: (x) => x.source, render: (x) => <Pill tone={x.source === "custom" ? "info" : "mute"}>{x.source}</Pill> },
            { key: "desc", label: "Description", value: (x) => x.description ?? "", wrap: true },
          ]}
        />
      )}
    </>
  );
}

export function TemplateDetail() {
  const { name = "" } = useParams();
  const t = useTemplate(name);
  const devices = useDevices();
  const ds = (devices.data?.items ?? []).filter((d) => d.spec.template === name);
  return (
    <>
      <PageHeader icon="template" crumbs={[["/templates", "Templates"]]} title={name} description={t.data?.description} badge={t.data && <Pill tone={t.data.source === "custom" ? "info" : "mute"}>{t.data.source}</Pill>} />
      <ErrorBox error={t.error} />
      {t.isPending ? (
        <Loading />
      ) : (
        t.data && (
          <>
            <Section title="Overview" icon="info" cli={`netrove describe template ${name}`}>
              <KV
                items={[
                  ["Vendor", t.data.vendor],
                  ["Platforms", (t.data.platforms ?? []).join(", ") || "—"],
                  ["Source", t.data.source],
                  ["Devices", t.data.devices ?? ds.length],
                  ["Description", t.data.description || "—"],
                ]}
              />
            </Section>
            <Section title="Definition" icon="file">
              <pre className="yaml">{t.data.yaml}</pre>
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
