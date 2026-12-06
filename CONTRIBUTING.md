# Contributing to Netrove

Thanks for your interest in Netrove. The project is in early development
(v0.1); interfaces and the database schema will change without notice until
v0.2.

## Development

You need Go (see the version in `go.mod`) and, for image builds, Docker.

```sh
make test       # unit tests with the race detector
make lint       # go vet + golangci-lint
make generate   # regenerate code from api/openapi.yaml
make run        # run the control plane on http://127.0.0.1:8080 with state in ./data
make image      # build the container image
```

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
