# Contributing to Netrove

Thanks for your interest in Netrove. The project is in early development
(v0.1); interfaces and the database schema will change without notice until
v0.2.

## Development

You need Go (see the version in `go.mod`), Node.js 22 or later for the web
UI, and, for image builds, Docker.

```sh
make test       # unit tests with the race detector
make lint       # go vet + golangci-lint
make generate   # regenerate code from api/openapi.yaml
make run        # run the control plane on http://127.0.0.1:8080 with state in ./data
make image      # build the container image
make ui         # rebuild the web UI into web/dist (commit the result)
```

### Web UI

The management UI is a React and Vite app in `web/ui`. Its build output in
`web/dist` is committed and embedded into the binary, so `go build` needs no
Node.js; CI rebuilds it and fails when the committed bundle is stale. It uses
only the public REST API, with TypeScript types generated from
`api/openapi.yaml` (`npm run generate`).

```sh
cd web/ui
npm ci
npm run dev     # http://localhost:5173, proxies /api to `make run` on :8080
npm test        # unit tests
npm run build   # type-check and build into ../dist
```

### Databases

Netrove supports SQLite, PostgreSQL and MySQL 8.0+. Store tests always run on
SQLite; to also run them on the other two, point these variables at servers
where the user may create databases (each test creates and drops its own):

```sh
export NETROVE_TEST_POSTGRES_URL='postgres://netrove:netrove@127.0.0.1:5432/netrove?sslmode=disable'
export NETROVE_TEST_MYSQL_URL='mysql://root:netrove@127.0.0.1:3306/netrove'
```

Schema changes go in `internal/store/migrations/<dialect>/NNNN_name.sql`, one
file per dialect with the same number and name; a test enforces this. Write
SQL that all three accept where possible and keep dialect differences inside
`internal/store`.

### The API comes first

`api/openapi.yaml` is the single source of truth for the REST API. The server
types (`internal/apigen`) and the Go client (`pkg/client`) are generated from
it and committed. After changing the spec, run `make generate` and commit the
result; CI fails when generated code is stale.

### Repository layout

| Path | Contents |
| --- | --- |
| `cmd/netrove` | The single binary's `main` |
| `pkg/app` | Public entry point, used by other editions |
| `pkg/ext` | Public extension points |
| `pkg/client` | Generated Go API client |
| `api` | OpenAPI definition and code generation config |
| `internal/cli` | Command line: server roles and client commands |
| `internal/controller` | Control plane HTTP server |
| `internal/apiserver` | `/api/v1` handlers |
| `internal/store` | Database access, dialects and migrations |
| `web` | Embedded web UI build output |
| `deploy` | Docker Compose examples |

### Conventions

- Standard library first. New third-party dependencies need a reason in the
  pull request; no ORMs and no web frameworks.
- Code, comments, docs and user-facing messages are in US English.
- Every error a user can see says what failed and what to do next.

## Contributions from outside the core team

External pull requests will be accepted once the contributor agreement is
published. Until then, please open an issue to discuss bugs and ideas.
