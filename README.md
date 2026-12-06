# Netrove

Netrove backs up network device configurations, tracks every change, and
makes the history easy to search, compare and act on. It is built as an
open alternative to Oxidized for teams that manage hundreds to thousands of
devices.

> **Status: early development.** Netrove is not ready for production use.
> The first usable release is v0.2.

## Goals

- **Transparent, controllable scheduling.** Every device has a known next
  backup time; you can see the queue, pause it, and change schedules through
  the API without restarting anything.
- **Built for failure.** Retries that know which errors are worth retrying,
  circuit breakers per device and per site, concurrency limits, and task
  leases so work is never lost or duplicated.
- **Observable.** Each run is traceable step by step, failures fall into a
  fixed set of classes with a suggested fix, and Prometheus metrics are built
  in.
- **Distributed collection.** One control plane, any number of collector
  nodes near your devices. Collectors only make outbound HTTPS connections.
- **Declarative device templates.** Supporting a new platform is a YAML file
  plus recorded test sessions, no Go required.
- **Many outputs.** Git (compatible with the Oxidized repository layout),
  FTP/SFTP, HTTP and S3-compatible storage.
- **API first.** The web UI and the `netrove` CLI are both clients of the
  same REST API, described in [`api/openapi.yaml`](api/openapi.yaml).

## Quick start

Netrove ships as a single container image. Until images are published,
build it from this repository:

```sh
docker build -t netrove/netrove https://github.com/netrove/netrove.git#main
docker run -d --name netrove -p 8443:8443 -v netrove-data:/data netrove/netrove
```

On first start Netrove creates a self-signed certificate; pass `--tls-cert`
and `--tls-key` (or `NETROVE_TLS_CERT` and `NETROVE_TLS_KEY`) to use your
own. The management UI is served at https://localhost:8443; the CLI is built
into the same binary.

There is no default password. Until the first admin exists, the controller
prints a one-time setup code in its log (`docker logs netrove`). Open the UI
and enter it to create the admin account, or use the CLI:

```sh
docker exec -it netrove netrove setup --server https://localhost:8443 \
  --insecure-skip-tls-verify --code ABCD-EFGH-JKLM
docker exec -it netrove netrove whoami
```

To try Netrove without network devices, start the built-in simulated Cisco
IOS-XE switch next to the controller and add it as a device at 127.0.0.1
port 2222 (SSH) or 2323 (Telnet), user `lab`, password `lab-password`.
`simulate-device --change` edits its configuration so the next backup finds
a change.

```sh
docker exec -d netrove netrove simulate-device
docker exec netrove netrove simulate-device --change
```

`netrove login` saves the server and session in `~/.config/netrove/config.json`.
For scripts and monitoring, create an API token with
`netrove create token NAME` and pass it as `NETROVE_TOKEN` or
`Authorization: Bearer <token>`.

Built-in roles: **viewer** reads configurations and status, **operator** can
also run backups and manage devices, **admin** can also manage credentials,
settings and users.

Viewers and operators see no devices until an admin grants them some:
either every device (`--all-devices`) or the devices of one or more scopes.
A scope selects devices by device group, labels or both, and can limit which
output groups those devices use (for example a separate git repository).
Devices a user may not see, with their runs, logs, versions and diffs, do not
appear anywhere in the API, the CLI or the UI, and new or changed devices
must stay inside the user's scopes. Admins always see every device.

```sh
netrove create scope east --device-groups dc-east --output-groups east-git
netrove create user eva --role operator --scopes east
netrove create user noc --role viewer --all-devices
netrove set user eva --no-devices    # take access away
```

Upgrading from a version without this rule keeps existing viewers and
operators that had no scopes on every device; review them with
`netrove get users`.

`/metrics` includes per-device series only for an API token of an admin or
of a user with every device (`Authorization: Bearer ...`); otherwise it
reports totals only.

## Adding devices

Every device gets four assignments: a **template** (what kind of device it
is), an **access profile** (how to connect: protocol, port, credential chain),
a **backup group** (when to back it up) and an **output group** (where new
versions go). Defaults exist out of the box, so a device only needs an
address and a template once the default access profile has a credential:

```sh
netrove create credential tacacs --username backup --password-stdin
netrove apply -f - <<'EOF'
kind: AccessProfile
metadata: {name: default}
spec: {credentials: [tacacs]}
EOF
netrove create device core-sw01 --address 10.0.0.1 --template cisco-ios
netrove get devices
```

Everything can also be managed declaratively: `netrove get devices -o yaml`
exports objects, and `netrove apply -f DIR` creates or updates them.
Credentials are encrypted with a master key kept in `master.key` in the data
directory (or `NETROVE_MASTER_KEY`); back it up separately from the database.

Access profiles log in over SSH by default. For old devices without SSH, set
`protocol: telnet` (port 23), or `protocol: ssh-then-telnet` to try SSH first
and use Telnet only when SSH is not available on the device: refused, timed
out or no common algorithm, never after SSH rejected a login. Telnet answers
the device's `Username:` and `Password:` prompts (or a password alone) and
sends them unencrypted, so each Telnet run log says so; start the controller
with `--disable-telnet` to refuse Telnet everywhere.

```sh
netrove create access-profile legacy --credentials tacacs --protocol ssh-then-telnet
```

Backup groups run on an interval (`--every 4h`), once a day (`--daily-at
02:00`) or on a cron expression (`--cron`), in the group's `--timezone`.
Cron takes the standard five fields (minute, hour, day of month, month, day of
week) or `@daily`, `@weekly` and `@hourly`. Devices are not all started at
the same second: each device gets a fixed offset of up to 30 minutes after
the scheduled time, or up to the next scheduled time if that is sooner.

```sh
netrove create backup-group business-hours --cron '0 8-18/2 * * 1-5' --timezone America/New_York
```

Built-in templates: `cisco-ios`, `cisco-nxos`, `cisco-iosxr`, `cisco-asa`,
`junos`, `arista-eos`, `paloalto-panos`, `fortinet-fortios`, `aruba-aoscx`,
`f5-bigip` (tmsh shell), `checkpoint-gaia` (Gaia OS settings, not policy),
`dell-os10`, `extreme-exos`, `mikrotik-routeros` and `linux`. Run
`netrove get templates` to list them and `netrove get template NAME -o yaml`
for details.

## Collectors on other hosts

The controller backs up devices itself. To reach devices in another site or
network, run a collector on a host there. Collectors only connect out to the
controller over HTTPS, so the collector's host must reach the controller's
address and port; the controller never connects to collectors.

1. Start the controller with the address other hosts use to reach it, and
   publish its port:

   ```sh
   docker run -d --name netrove -p 8443:8443 -v netrove-data:/data \
     -e NETROVE_EXTERNAL_URL=https://netrove.example.com:8443 netrove/netrove
   ```

   Without it, join commands use the address your browser or CLI used, which
   is wrong when that is `localhost`. The UI and CLI warn about that and let
   you change the address (`--server-url`).

2. Create a join token in **Node Pools → Add a collector**, or with
   `netrove create join-token --pool branch-a`. It prints the command to run.

3. On the collector's host, run that command:

   ```sh
   docker run -d --name netrove-collector --restart unless-stopped \
     -v netrove-collector:/data netrove/netrove collector \
     --server https://netrove.example.com:8443 \
     --join-token nrvj_... --ca-cert-sha256 3f9a...
   ```

   `--ca-cert-sha256` pins the controller's certificate, so the self-signed
   certificate is safe to use. The token works once; afterwards the collector
   keeps its identity in its data volume.

4. Point access profiles at the pool (`nodePool: branch-a`). Devices using
   those profiles are then backed up by that pool's collectors.

If the collector cannot reach the controller, it says what to check: a name
it cannot resolve, a refused connection (port not published, firewall), a
timeout, or an address such as `localhost` that points at itself. If a proxy
terminates TLS in front of the controller, run the controller with
`--insecure-http` behind it and give the proxy's URL as the external URL.

## Configuration

Every flag can also be set as an environment variable.

| Flag | Environment | Default |
| --- | --- | --- |
| `--listen` | `NETROVE_LISTEN` | `:8443` |
| `--data-dir` | `NETROVE_DATA_DIR` | `/data` |
| `--tls-cert`, `--tls-key` | `NETROVE_TLS_CERT`, `NETROVE_TLS_KEY` | self-signed |
| `--database-url` | `NETROVE_DATABASE_URL` | `sqlite:///data/netrove.db` |
| `--insecure-http` | `NETROVE_INSECURE_HTTP` | `false` |
| `--external-url` | `NETROVE_EXTERNAL_URL` | the URL the request used |
| `--disable-telnet` | `NETROVE_DISABLE_TELNET` | `false` |
| `--log-format` | `NETROVE_LOG_FORMAT` | `json` |
| `--log-level` | `NETROVE_LOG_LEVEL` | `info` |
| | `NETROVE_MASTER_KEY` | `master.key` in the data dir |

PostgreSQL (`postgres://...`) and MySQL 8.0+ (`mysql://user:pass@host:3306/db`)
are supported for larger installations. The schema is migrated automatically
at startup; `netrove admin migrate --dry-run` shows pending migrations.

Health and metrics endpoints: `/healthz`, `/readyz`, `/metrics`.

## License

The Netrove core is licensed under the [Apache License 2.0](LICENSE).
Netrove Enterprise is a separate, commercially licensed product built on top
of this core.
