package templates

import (
	"embed"
	"fmt"
	"io/fs"
	"sort"
	"strings"
	"sync"
)

//go:embed builtin/*.yaml
var builtinFS embed.FS

// Registry holds the built-in templates. Custom templates are stored in the
// database and merged in by the inventory service.
type Registry struct {
	mu        sync.RWMutex
	templates map[string]*Template
}

// NewRegistry returns a registry with the built-in templates. It fails only
// when a built-in template is broken, which the test suite prevents.
func NewRegistry() (*Registry, error) {
	r := &Registry{templates: map[string]*Template{}}
	entries, err := fs.ReadDir(builtinFS, "builtin")
	if err != nil {
		return nil, err
	}
	for _, e := range entries {
		raw, err := fs.ReadFile(builtinFS, "builtin/"+e.Name())
		if err != nil {
			return nil, err
		}
		t, err := Parse(raw, SourceBuiltin)
		if err != nil {
			return nil, fmt.Errorf("built-in template %s: %w", e.Name(), err)
		}
		if want := strings.TrimSuffix(e.Name(), ".yaml"); t.Name() != want {
			return nil, fmt.Errorf("built-in template %s is named %q", e.Name(), t.Name())
		}
		r.templates[t.Name()] = t
	}
	return r, nil
}

// Get returns a template by name.
func (r *Registry) Get(name string) (*Template, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	t, ok := r.templates[name]
	return t, ok
}

// List returns all templates sorted by name.
func (r *Registry) List() []*Template {
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := make([]*Template, 0, len(r.templates))
	for _, t := range r.templates {
		out = append(out, t)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name() < out[j].Name() })
	return out
}

// Names returns the sorted template names.
func (r *Registry) Names() []string {
	var out []string
	for _, t := range r.List() {
		out = append(out, t.Name())
	}
	return out
}
