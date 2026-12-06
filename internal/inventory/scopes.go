package inventory

import (
	"context"
	"database/sql"
	"fmt"
	"slices"
	"strings"

	"github.com/netrove/netrove/internal/validate"
)

const tblScopes = "scopes"

// ScopeSpec selects devices by group and labels, and limits the output
// groups those devices may use.
type ScopeSpec struct {
	DeviceGroups []string          `json:"deviceGroups,omitempty"`
	Labels       map[string]string `json:"labels,omitempty"`
	// OutputGroups the scope's devices may use; empty allows any.
	OutputGroups []string `json:"outputGroups,omitempty"`
}

// Matches reports whether a device is in the scope.
func (s ScopeSpec) Matches(d Object[DeviceSpec]) bool {
	if len(s.DeviceGroups) > 0 && !slices.Contains(s.DeviceGroups, d.Spec.Group) {
		return false
	}
	for k, v := range s.Labels {
		if got, ok := d.Meta.Labels[k]; !ok || got != v {
			return false
		}
	}
	return true
}

// AllowsOutput reports whether the scope lets its devices use group.
func (s ScopeSpec) AllowsOutput(group string) bool {
	return len(s.OutputGroups) == 0 || slices.Contains(s.OutputGroups, group)
}

func (s *ScopeSpec) validate(v *validate.Errors) {
	if len(s.DeviceGroups) == 0 && len(s.Labels) == 0 {
		v.Add("spec", "set deviceGroups, labels or both; a scope that selects every device is the same as no scope")
	}
	for i, g := range s.DeviceGroups {
		if strings.TrimSpace(g) == "" {
			v.Add(fmt.Sprintf("spec.deviceGroups[%d]", i), "must not be empty")
		}
	}
	for k := range s.Labels {
		if !labelKeyRE.MatchString(k) {
			v.Add("spec.labels."+k, "label keys use letters, digits, '.', '_', '/' and '-'")
		}
	}
}

// GetScope returns a scope.
func (s *Service) GetScope(ctx context.Context, name string) (Object[ScopeSpec], error) {
	return getObject[ScopeSpec](ctx, s, s.db, tblScopes, name)
}

// ListScopes returns all scopes.
func (s *Service) ListScopes(ctx context.Context) ([]Object[ScopeSpec], error) {
	return listObjects[ScopeSpec](ctx, s, tblScopes, "")
}

// PutScope validates and stores a scope.
func (s *Service) PutScope(ctx context.Context, o Object[ScopeSpec], mode WriteMode) (Object[ScopeSpec], bool, error) {
	m, created, err := s.put(ctx, tblScopes, o.Meta, o.Spec, mode, func(ctx context.Context, tx *sql.Tx, v *validate.Errors) error {
		o.Spec.validate(v)
		for i, g := range o.Spec.OutputGroups {
			if err := s.checkRef(ctx, tx, v, fmt.Sprintf("spec.outputGroups[%d]", i), tblOutputGroups, g); err != nil {
				return err
			}
		}
		return nil
	}, nil)
	o.Meta = m
	return o, created, err
}

// ScopeUsers returns the usernames assigned to each scope.
func (s *Service) ScopeUsers(ctx context.Context) (map[string][]string, error) {
	rows, err := s.db.QueryContext(ctx, "SELECT us.scope, u.username FROM user_scopes us JOIN users u ON u.id = us.user_id ORDER BY u.username")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string][]string{}
	for rows.Next() {
		var scope, user string
		if err := rows.Scan(&scope, &user); err != nil {
			return nil, err
		}
		out[scope] = append(out[scope], user)
	}
	return out, rows.Err()
}

// DeleteScope deletes a scope no user is assigned to.
func (s *Service) DeleteScope(ctx context.Context, name string) error {
	return s.db.InTx(ctx, func(tx *sql.Tx) error {
		rows, err := tx.QueryContext(ctx, s.db.Rebind("SELECT u.username FROM user_scopes us JOIN users u ON u.id = us.user_id WHERE us.scope = ? ORDER BY u.username"), name)
		if err != nil {
			return err
		}
		var users []string
		for rows.Next() {
			var u string
			if err := rows.Scan(&u); err != nil {
				_ = rows.Close()
				return err
			}
			users = append(users, "user "+u)
		}
		_ = rows.Close()
		if len(users) > 0 {
			return &InUseError{Kind: "scope", Name: name, UsedBy: users, Total: len(users)}
		}
		return s.deleteRow(ctx, tx, tblScopes, name)
	})
}
