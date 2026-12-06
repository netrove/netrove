package apiserver

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"sort"
	"strings"

	"github.com/netrove/netrove/internal/apigen"
	"github.com/netrove/netrove/internal/auth"
	"github.com/netrove/netrove/internal/inventory"
	"github.com/netrove/netrove/internal/validate"
)

// view is the set of devices the caller may see. Admins and users without
// scopes see every device; everyone else sees the devices matching any of
// their scopes, and devices outside them behave as if they did not exist.
type view struct {
	all    bool
	names  []string
	scopes []inventory.Object[inventory.ScopeSpec]
}

func (v *view) sees(d inventory.Object[inventory.DeviceSpec]) bool {
	if v.all {
		return true
	}
	for _, sc := range v.scopes {
		if sc.Spec.Matches(d) {
			return true
		}
	}
	return false
}

// allowsOutput reports whether some scope that contains d lets it use its
// output group.
func (v *view) allowsOutput(d inventory.Object[inventory.DeviceSpec]) bool {
	if v.all {
		return true
	}
	for _, sc := range v.scopes {
		if sc.Spec.Matches(d) && sc.Spec.AllowsOutput(d.Spec.OutputGroup) {
			return true
		}
	}
	return false
}

// view loads the caller's scopes.
func (s *Server) view(ctx context.Context) (*view, error) {
	p, ok := PrincipalFrom(ctx)
	if !ok || p.User.SeesAllDevices() {
		return &view{all: true}, nil
	}
	// Without scopes a user sees nothing: access must be granted.
	names, err := s.Auth.UserScopes(ctx, p.User.ID)
	if err != nil {
		return nil, err
	}
	v := &view{names: names}
	for _, n := range names {
		sc, err := s.Inventory.GetScope(ctx, n)
		if err != nil {
			return nil, err
		}
		v.scopes = append(v.scopes, sc)
	}
	return v, nil
}

func deviceNotFound(name string) error { return notFoundf("device %q does not exist", name) }

// visibleDevice returns the device when the caller may see it. A device
// outside the caller's scopes is reported as not existing.
func (s *Server) visibleDevice(ctx context.Context, name string) (inventory.Device, *view, error) {
	v, err := s.view(ctx)
	if err != nil {
		return inventory.Device{}, nil, err
	}
	d, err := s.Inventory.GetDevice(ctx, name)
	if errors.Is(err, inventory.ErrNotFound) && !v.all {
		return inventory.Device{}, v, deviceNotFound(name)
	}
	if err != nil {
		return inventory.Device{}, v, err
	}
	if !v.sees(d.Object) {
		return inventory.Device{}, v, deviceNotFound(name)
	}
	return d, v, nil
}

// checkDevice fails unless the caller may see the device. Unrestricted
// callers pass even for devices that no longer exist, so that the history
// of deleted devices stays reachable to them.
func (s *Server) checkDevice(ctx context.Context, name string) error {
	v, err := s.view(ctx)
	if err != nil || v.all {
		return err
	}
	_, _, err = s.visibleDevice(ctx, name)
	return err
}

// visibleDeviceNames lists the devices a restricted caller sees, or nil
// for an unrestricted one.
func (s *Server) visibleDeviceNames(ctx context.Context, v *view) ([]string, error) {
	if v.all {
		return nil, nil
	}
	devs, err := s.Inventory.ListDevices(ctx, inventory.DeviceFilter{})
	if err != nil {
		return nil, err
	}
	out := []string{}
	for _, d := range devs {
		if v.sees(d.Object) {
			out = append(out, d.Meta.Name)
		}
	}
	return out, nil
}

// checkDeviceWrite checks that a restricted caller keeps a new or changed
// device inside their scopes and uses an allowed output group.
func checkDeviceWrite(v *view, d inventory.Object[inventory.DeviceSpec]) error {
	if v.all {
		return nil
	}
	ve := &validate.Errors{}
	if !v.sees(d) {
		if len(v.names) == 0 {
			ve.Add("spec.group", "you have no scopes, so you cannot add devices; ask an admin for a scope or for access to all devices")
		} else {
			ve.Add("spec.group", "the device would be outside your scopes (%s); use a device group and labels they include", strings.Join(v.names, ", "))
		}
	} else if !v.allowsOutput(d) {
		ve.Add("spec.outputGroup", "your scopes do not allow output group %q for this device", d.Spec.OutputGroup)
	}
	return ve.Err()
}

// visibleCounts returns per-object device counts, counting only the
// devices the caller sees.
func (s *Server) visibleCounts(ctx context.Context, key func(inventory.DeviceSpec) string,
	all func(context.Context) (map[string]int, error),
) (map[string]int, error) {
	v, err := s.view(ctx)
	if err != nil {
		return nil, err
	}
	if v.all {
		return all(ctx)
	}
	devs, err := s.Inventory.ListDevices(ctx, inventory.DeviceFilter{})
	if err != nil {
		return nil, err
	}
	out := map[string]int{}
	for _, d := range devs {
		if v.sees(d.Object) {
			out[key(d.Spec)]++
		}
	}
	return out, nil
}

func byAccessProfile(d inventory.DeviceSpec) string { return d.AccessProfile }
func byBackupGroup(d inventory.DeviceSpec) string   { return d.BackupGroup }
func byOutputGroup(d inventory.DeviceSpec) string   { return d.OutputGroup }
func byTemplate(d inventory.DeviceSpec) string      { return d.Template }

// --- Scope objects ---

func (s *Server) toScope(ctx context.Context, o inventory.Object[inventory.ScopeSpec], users map[string][]string) (apigen.Scope, error) {
	devs, err := s.Inventory.ListDevices(ctx, inventory.DeviceFilter{})
	if err != nil {
		return apigen.Scope{}, err
	}
	n := 0
	for _, d := range devs {
		if o.Spec.Matches(d.Object) {
			n++
		}
	}
	u := users[o.Meta.Name]
	if u == nil {
		u = []string{}
	}
	out := apigen.Scope{Kind: ptr("Scope"), Metadata: toMeta(o.Meta), Status: &apigen.ScopeStatus{Devices: n, Users: u}}
	_ = convert(o.Spec, &out.Spec)
	return out, nil
}

// ListScopes implements GET /scopes.
func (s *Server) ListScopes(ctx context.Context, _ apigen.ListScopesRequestObject) (apigen.ListScopesResponseObject, error) {
	objs, err := s.Inventory.ListScopes(ctx)
	if err != nil {
		return nil, err
	}
	users, err := s.Inventory.ScopeUsers(ctx)
	if err != nil {
		return nil, err
	}
	items := make([]apigen.Scope, 0, len(objs))
	for _, o := range objs {
		sc, err := s.toScope(ctx, o, users)
		if err != nil {
			return nil, err
		}
		items = append(items, sc)
	}
	return apigen.ListScopes200JSONResponse{Items: items}, nil
}

// GetScope implements GET /scopes/{name}.
func (s *Server) GetScope(ctx context.Context, r apigen.GetScopeRequestObject) (apigen.GetScopeResponseObject, error) {
	o, err := s.Inventory.GetScope(ctx, r.Name)
	if err != nil {
		return nil, err
	}
	users, err := s.Inventory.ScopeUsers(ctx)
	if err != nil {
		return nil, err
	}
	out, err := s.toScope(ctx, o, users)
	if err != nil {
		return nil, err
	}
	return apigen.GetScope200JSONResponse(out), nil
}

func (s *Server) saveScope(ctx context.Context, body *apigen.Scope, name string, mode inventory.WriteMode) (apigen.Scope, bool, error) {
	if body == nil {
		return apigen.Scope{}, false, errNoBody
	}
	if name != "" {
		if err := matchName(body.Metadata.Name, name); err != nil {
			return apigen.Scope{}, false, err
		}
	}
	o := inventory.Object[inventory.ScopeSpec]{Meta: fromMeta(body.Metadata)}
	if err := convert(body.Spec, &o.Spec); err != nil {
		return apigen.Scope{}, false, err
	}
	saved, created, err := s.Inventory.PutScope(ctx, o, mode)
	if err != nil {
		return apigen.Scope{}, false, err
	}
	users, err := s.Inventory.ScopeUsers(ctx)
	if err != nil {
		return apigen.Scope{}, false, err
	}
	out, err := s.toScope(ctx, saved, users)
	return out, created, err
}

// CreateScope implements POST /scopes.
func (s *Server) CreateScope(ctx context.Context, r apigen.CreateScopeRequestObject) (apigen.CreateScopeResponseObject, error) {
	out, _, err := s.saveScope(ctx, r.Body, "", inventory.CreateOnly)
	if err != nil {
		return nil, err
	}
	return apigen.CreateScope201JSONResponse(out), nil
}

// PutScope implements PUT /scopes/{name}.
func (s *Server) PutScope(ctx context.Context, r apigen.PutScopeRequestObject) (apigen.PutScopeResponseObject, error) {
	out, created, err := s.saveScope(ctx, r.Body, r.Name, inventory.Upsert)
	if err != nil {
		return nil, err
	}
	if created {
		return apigen.PutScope201JSONResponse(out), nil
	}
	return apigen.PutScope200JSONResponse(out), nil
}

// DeleteScope implements DELETE /scopes/{name}.
func (s *Server) DeleteScope(ctx context.Context, r apigen.DeleteScopeRequestObject) (apigen.DeleteScopeResponseObject, error) {
	if err := s.Inventory.DeleteScope(ctx, r.Name); err != nil {
		return nil, err
	}
	return apigen.DeleteScope204Response{}, nil
}

// --- User scopes ---

// checkDeviceAccess validates the device access of a user with the given
// role.
func (s *Server) checkDeviceAccess(ctx context.Context, role auth.Role, all bool, scopes []string) error {
	ve := &validate.Errors{}
	if len(scopes) > 0 && role.Includes(auth.Admin) {
		ve.Add("scopes", "admins always see every device; give scopes to viewers and operators only")
	}
	if len(scopes) > 0 && all {
		ve.Add("allDevices", "give allDevices or scopes, not both")
	}
	for i, n := range scopes {
		if _, err := s.Inventory.GetScope(ctx, n); errors.Is(err, inventory.ErrNotFound) {
			ve.Add(fmt.Sprintf("scopes[%d]", i), "scope %q does not exist", n)
		} else if err != nil {
			return err
		}
	}
	return ve.Err()
}

func (s *Server) userScopes(ctx context.Context, u auth.User) ([]string, error) {
	return s.Auth.UserScopes(ctx, u.ID)
}

func sortedCopy(in []string) []string {
	out := append([]string{}, in...)
	sort.Strings(out)
	return out
}

var errScopesAdminOnly = problem{status: http.StatusForbidden, title: "Forbidden", detail: "only admins can change which devices a user sees"}

// isNotFound reports a 404 problem.
func isNotFound(err error) bool {
	var p problem
	return errors.As(err, &p) && p.status == http.StatusNotFound
}
