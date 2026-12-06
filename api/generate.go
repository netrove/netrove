// Package api holds the OpenAPI definition of the Netrove API, which is the
// single source of truth for the server types, the Go client and the web UI
// types. Run `go generate ./api` after editing openapi.yaml.
package api

//go:generate go tool oapi-codegen -config server.cfg.yaml openapi.yaml
//go:generate go tool oapi-codegen -config client.cfg.yaml openapi.yaml

import _ "embed"

// Spec is the raw OpenAPI document, served at /api/v1/openapi.yaml.
//
//go:embed openapi.yaml
var Spec []byte
