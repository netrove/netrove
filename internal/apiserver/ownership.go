package apiserver

import (
	"context"
	"errors"
	"fmt"
	"net/http"

	"github.com/netrove/netrove/internal/apigen"
	"github.com/netrove/netrove/internal/auth"
	"github.com/netrove/netrove/internal/inventory"
)

// Credentials and access profiles are either personal (owned by the user
// who created them) or shared (owner empty, created by an admin).
//
//   - Operators create personal ones; admins create shared ones.
//   - Only the owner changes a personal object, admins included; admins
//     change shared ones. The owner or any admin may delete one.
//   - Operators see shared credentials and their own; admins see all.
//     Secrets are never returned to anyone.
//   - A personal access profile lists only its owner's credentials and a
//     shared one only shared credentials (enforced by the inventory).
//   - Only a personal profile's owner may point a device at it or change
//     the address of a device using it (checkProfileUse), so no one can
//     aim another user's password at a host they control.

func caller(ctx context.Context) auth.User {
	p, _ := PrincipalFrom(ctx)
	return p.User
}

func isAdmin(u auth.User) bool { return u.Role.Includes(auth.Admin) }

func maySee(u auth.User, owner string) bool    { return owner == "" || owner == u.ID || isAdmin(u) }
func mayChange(u auth.User, owner string) bool { return owner == u.ID || (owner == "" && isAdmin(u)) }
func mayDelete(u auth.User, owner string) bool { return mayChange(u, owner) || isAdmin(u) }

// newOwner is the owner of an object the caller creates.
func newOwner(u auth.User) string {
	if isAdmin(u) {
		return ""
	}
	return u.ID
}

func notYours(kind, name, owner string) error {
	if owner == "" {
		return problem{status: http.StatusForbidden, title: "Shared " + kind,
			detail: fmt.Sprintf("%s %q is shared, so only admins can change it; create your own %s instead", kind, name, kind)}
	}
	return problem{status: http.StatusForbidden, title: "Not yours",
		detail: fmt.Sprintf("%s %q belongs to another user; only its owner can change it", kind, name)}
}

func nameTaken(name string) error {
	return problem{status: http.StatusConflict, title: "Name taken", detail: fmt.Sprintf("the name %q is not available; choose another", name)}
}

// owners maps user IDs to usernames for the owner field of responses.
type owners map[string]string

func (s *Server) owners(ctx context.Context) (owners, error) {
	users, err := s.Auth.ListUsers(ctx)
	if err != nil {
		return nil, err
	}
	out := owners{}
	for _, u := range users {
		out[u.ID] = u.Username
	}
	return out, nil
}

func (o owners) apply(m *apigen.ObjectMeta, id string) {
	if id == "" {
		return
	}
	if name, ok := o[id]; ok {
		m.Owner = &name
		return
	}
	m.Owner, m.OwnerDeleted = ptr("(deleted user)"), ptr(true)
}

// ownerOf returns the owner of an existing object and whether it exists.
func ownerOf[S any](get func(context.Context, string) (S, error), meta func(S) inventory.Meta) func(context.Context, string) (string, bool, error) {
	return func(ctx context.Context, name string) (string, bool, error) {
		o, err := get(ctx, name)
		if errors.Is(err, inventory.ErrNotFound) {
			return "", false, nil
		}
		if err != nil {
			return "", false, err
		}
		return meta(o).Owner, true, nil
	}
}

// ownerForWrite decides the owner of an object being written and whether
// the caller may write it. visible says whether objects of the kind owned
// by others can be seen at all; when not, their names are reported as
// taken rather than revealed.
func ownerForWrite(u auth.User, kind, name, cur string, exists bool, mode inventory.WriteMode, visible bool) (string, error) {
	if !exists {
		return newOwner(u), nil
	}
	if mode == inventory.CreateOnly {
		if !visible && !maySee(u, cur) {
			return "", nameTaken(name)
		}
		return cur, nil // the inventory reports that it exists
	}
	if !visible && !maySee(u, cur) {
		return "", nameTaken(name)
	}
	if !mayChange(u, cur) {
		return "", notYours(kind, name, cur)
	}
	return cur, nil
}

// checkProfileUse stops a device from being pointed at another user's
// personal access profile, and a device using one from being sent to a
// different address or port, except by the profile's owner. Changes that
// keep the address, port and profile (descriptions, labels, groups) are
// left to the usual device rules.
func (s *Server) checkProfileUse(ctx context.Context, d inventory.Object[inventory.DeviceSpec]) error {
	cur, err := s.Inventory.GetDevice(ctx, d.Meta.Name)
	if err != nil && !errors.Is(err, inventory.ErrNotFound) {
		return err
	}
	if err == nil && cur.Spec.AccessProfile == d.Spec.AccessProfile && cur.Spec.Address == d.Spec.Address && cur.Spec.Port == d.Spec.Port {
		return nil
	}
	ap, err := s.Inventory.GetAccessProfile(ctx, d.Spec.AccessProfile)
	if errors.Is(err, inventory.ErrNotFound) {
		return nil // reported by the inventory's validation
	}
	if err != nil {
		return err
	}
	u := caller(ctx)
	if ap.Meta.Owner == "" || ap.Meta.Owner == u.ID {
		return nil
	}
	return problem{status: http.StatusForbidden, title: "Personal access profile",
		detail: fmt.Sprintf("access profile %q belongs to another user, and only they can use it for a device or change the address of a device that uses it; pick a shared access profile or one of your own", d.Spec.AccessProfile)}
}
