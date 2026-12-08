package inventory

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/netrove/netrove/internal/templates"
	"github.com/netrove/netrove/internal/validate"
)

func (s *Service) put(ctx context.Context, table string, m Meta, spec any, mode WriteMode,
	check func(ctx context.Context, tx *sql.Tx, v *validate.Errors) error,
	extra func(tx *sql.Tx) (map[string]any, error),
) (Meta, bool, error) {
	var out Meta
	var created bool
	err := s.db.InTx(ctx, func(tx *sql.Tx) error {
		if owned[table] {
			// The owner is fixed at creation. Checking inside the
			// transaction means a caller authorized against the stored
			// owner cannot race a change of hands.
			var cur string
			err := tx.QueryRowContext(ctx, s.db.Rebind("SELECT owner FROM "+table+" WHERE name = ?"), m.Name).Scan(&cur)
			if err != nil && !errors.Is(err, sql.ErrNoRows) {
				return err
			}
			if err == nil && cur != m.Owner {
				return fmt.Errorf("%s %q %w", kindOf[table], m.Name, ErrNotOwner)
			}
		}
		v := &validate.Errors{}
		validateMeta(v, m)
		if check != nil {
			if err := check(ctx, tx, v); err != nil {
				return err
			}
		}
		if err := v.Err(); err != nil {
			return err
		}
		var cols map[string]any
		if extra != nil {
			var err error
			if cols, err = extra(tx); err != nil {
				return err
			}
		}
		if owned[table] {
			if cols == nil {
				cols = map[string]any{}
			}
			cols["owner"] = m.Owner
		}
		var err error
		out, created, err = s.write(ctx, tx, table, m, spec, cols, mode)
		return err
	})
	return out, created, err
}

// --- Access profiles ---

// GetAccessProfile returns an access profile.
func (s *Service) GetAccessProfile(ctx context.Context, name string) (Object[AccessProfileSpec], error) {
	return getObject[AccessProfileSpec](ctx, s, s.db, tblAccessProfiles, name)
}

// ListAccessProfiles returns all access profiles.
func (s *Service) ListAccessProfiles(ctx context.Context) ([]Object[AccessProfileSpec], error) {
	return listObjects[AccessProfileSpec](ctx, s, tblAccessProfiles, "")
}

// PutAccessProfile validates and stores an access profile.
func (s *Service) PutAccessProfile(ctx context.Context, o Object[AccessProfileSpec], mode WriteMode) (Object[AccessProfileSpec], bool, error) {
	o.Spec.Default()
	m, created, err := s.put(ctx, tblAccessProfiles, o.Meta, o.Spec, mode, func(ctx context.Context, tx *sql.Tx, v *validate.Errors) error {
		o.Spec.validate(v)
		for i, c := range o.Spec.Credentials {
			field := fmt.Sprintf("spec.credentials[%d]", i)
			if err := s.checkRef(ctx, tx, v, field, tblCredentials, c); err != nil {
				return err
			}
			if err := s.checkCredentialOwner(ctx, tx, v, field, c, o.Meta.Owner); err != nil {
				return err
			}
		}
		return nil
	}, nil)
	o.Meta = m
	return o, created, err
}

// DeleteAccessProfile deletes an access profile no device uses.
func (s *Service) DeleteAccessProfile(ctx context.Context, name string) error {
	return s.deleteUnused(ctx, tblAccessProfiles, "access_profile", name)
}

func (s *Service) deleteUnused(ctx context.Context, table, column, name string) error {
	return s.db.InTx(ctx, func(tx *sql.Tx) error {
		users, total, err := s.devicesUsing(ctx, tx, column, name)
		if err != nil {
			return err
		}
		if total > 0 {
			return &InUseError{Kind: kindOf[table], Name: name, UsedBy: users, Total: total}
		}
		return s.deleteRow(ctx, tx, table, name)
	})
}

// AccessProfileDeviceCounts returns device counts per access profile.
func (s *Service) AccessProfileDeviceCounts(ctx context.Context) (map[string]int, error) {
	return s.deviceCounts(ctx, "access_profile")
}

// --- Backup groups ---

// GetBackupGroup returns a backup group.
func (s *Service) GetBackupGroup(ctx context.Context, name string) (Object[BackupGroupSpec], error) {
	return getObject[BackupGroupSpec](ctx, s, s.db, tblBackupGroups, name)
}

// ListBackupGroups returns all backup groups.
func (s *Service) ListBackupGroups(ctx context.Context) ([]Object[BackupGroupSpec], error) {
	return listObjects[BackupGroupSpec](ctx, s, tblBackupGroups, "")
}

// PutBackupGroup validates and stores a backup group.
func (s *Service) PutBackupGroup(ctx context.Context, o Object[BackupGroupSpec], mode WriteMode) (Object[BackupGroupSpec], bool, error) {
	o.Spec.Default()
	m, created, err := s.put(ctx, tblBackupGroups, o.Meta, o.Spec, mode, func(_ context.Context, _ *sql.Tx, v *validate.Errors) error {
		o.Spec.validate(v)
		return nil
	}, nil)
	o.Meta = m
	return o, created, err
}

// DeleteBackupGroup deletes a backup group no device uses.
func (s *Service) DeleteBackupGroup(ctx context.Context, name string) error {
	return s.deleteUnused(ctx, tblBackupGroups, "backup_group", name)
}

// BackupGroupDeviceCounts returns device counts per backup group.
func (s *Service) BackupGroupDeviceCounts(ctx context.Context) (map[string]int, error) {
	return s.deviceCounts(ctx, "backup_group")
}

// --- Output groups ---

// GetOutputGroup returns an output group.
func (s *Service) GetOutputGroup(ctx context.Context, name string) (Object[OutputGroupSpec], error) {
	return getObject[OutputGroupSpec](ctx, s, s.db, tblOutputGroups, name)
}

// ListOutputGroups returns all output groups.
func (s *Service) ListOutputGroups(ctx context.Context) ([]Object[OutputGroupSpec], error) {
	return listObjects[OutputGroupSpec](ctx, s, tblOutputGroups, "")
}

// PutOutputGroup validates and stores an output group.
func (s *Service) PutOutputGroup(ctx context.Context, o Object[OutputGroupSpec], mode WriteMode) (Object[OutputGroupSpec], bool, error) {
	o.Spec.Default()
	m, created, err := s.put(ctx, tblOutputGroups, o.Meta, o.Spec, mode, func(ctx context.Context, tx *sql.Tx, v *validate.Errors) error {
		o.Spec.validate(v)
		for i, t := range o.Spec.Targets {
			if t.Git != nil && t.Git.RemoteCredential != "" {
				field := fmt.Sprintf("spec.targets[%d].git.remoteCredential", i)
				if err := s.checkRef(ctx, tx, v, field, tblCredentials, t.Git.RemoteCredential); err != nil {
					return err
				}
				// Output groups are shared, so they may only use shared
				// credentials.
				if err := s.checkCredentialOwner(ctx, tx, v, field, t.Git.RemoteCredential, ""); err != nil {
					return err
				}
			}
		}
		return nil
	}, nil)
	o.Meta = m
	return o, created, err
}

// DeleteOutputGroup deletes an output group no device uses.
func (s *Service) DeleteOutputGroup(ctx context.Context, name string) error {
	return s.deleteUnused(ctx, tblOutputGroups, "output_group", name)
}

// OutputGroupDeviceCounts returns device counts per output group.
func (s *Service) OutputGroupDeviceCounts(ctx context.Context) (map[string]int, error) {
	return s.deviceCounts(ctx, "output_group")
}

// --- Credentials ---

// checkCredentialOwner requires credential name to belong to owner: a
// personal access profile may only list its owner's credentials and a
// shared one only shared credentials. Otherwise anyone able to point a
// device at a host they control could have Netrove send them another
// user's password.
func (s *Service) checkCredentialOwner(ctx context.Context, q queryer, v *validate.Errors, field, name, owner string) error {
	var got string
	err := q.QueryRowContext(ctx, s.db.Rebind("SELECT owner FROM credentials WHERE name = ?"), name).Scan(&got)
	if errors.Is(err, sql.ErrNoRows) {
		return nil // reported by checkRef
	}
	if err != nil || got == owner {
		return err
	}
	switch {
	case owner == "":
		v.Add(field, "credential %q is someone's personal credential; shared objects can only use shared credentials", name)
	case got == "":
		v.Add(field, "credential %q is shared; a personal access profile can only use your own credentials, so create one of your own", name)
	default:
		v.Add(field, "credential %q belongs to another user; you can only use your own credentials", name)
	}
	return nil
}

var secretFields = []string{"password", "privateKey", "privateKeyPassphrase", "enablePassword"}

func (cs CredentialSecrets) field(name string) *string {
	switch name {
	case "password":
		return cs.Password
	case "privateKey":
		return cs.PrivateKey
	case "privateKeyPassphrase":
		return cs.PrivateKeyPassphrase
	default:
		return cs.EnablePassword
	}
}

func sealedAAD(cred, field string) string { return "credential:" + cred + ":" + field }

func (s *Service) storedSecrets(ctx context.Context, q queryer, name string) (map[string]string, error) {
	var raw string
	err := q.QueryRowContext(ctx, s.db.Rebind("SELECT secrets FROM credentials WHERE name = ?"), name).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return map[string]string{}, nil
	}
	if err != nil {
		return nil, err
	}
	out := map[string]string{}
	return out, json.Unmarshal([]byte(raw), &out)
}

// PutCredential validates and stores a credential, encrypting its secrets.
func (s *Service) PutCredential(ctx context.Context, o Object[CredentialSpec], sec CredentialSecrets, mode WriteMode) (Credential, bool, error) {
	var sealed map[string]string
	m, created, err := s.put(ctx, tblCredentials, o.Meta, o.Spec, mode, func(_ context.Context, _ *sql.Tx, v *validate.Errors) error {
		if len(o.Spec.Username) > 255 {
			v.Add("spec.username", "use at most 255 characters")
		}
		return nil
	}, func(tx *sql.Tx) (map[string]any, error) {
		var err error
		if sealed, err = s.storedSecrets(ctx, tx, o.Meta.Name); err != nil {
			return nil, err
		}
		for _, f := range secretFields {
			val := sec.field(f)
			switch {
			case val == nil:
				// keep the stored value
			case *val == "":
				delete(sealed, f)
			default:
				ct, err := s.box.Seal(*val, sealedAAD(o.Meta.Name, f))
				if err != nil {
					return nil, err
				}
				sealed[f] = ct
			}
		}
		b, _ := json.Marshal(sealed)
		return map[string]any{"secrets": string(b)}, nil
	})
	if err != nil {
		return Credential{}, false, err
	}
	o.Meta = m
	c := Credential{Object: o}
	c.HasPassword, c.HasPrivateKey, c.HasEnablePassword = sealed["password"] != "", sealed["privateKey"] != "", sealed["enablePassword"] != ""
	c.UsedBy, err = s.credentialUsers(ctx, o.Meta.Name)
	return c, created, err
}

// GetCredential returns a credential without its secrets.
func (s *Service) GetCredential(ctx context.Context, name string) (Credential, error) {
	o, err := getObject[CredentialSpec](ctx, s, s.db, tblCredentials, name)
	if err != nil {
		return Credential{}, err
	}
	return s.describeCredential(ctx, o)
}

func (s *Service) describeCredential(ctx context.Context, o Object[CredentialSpec]) (Credential, error) {
	sealed, err := s.storedSecrets(ctx, s.db, o.Meta.Name)
	if err != nil {
		return Credential{}, err
	}
	c := Credential{Object: o}
	c.HasPassword, c.HasPrivateKey, c.HasEnablePassword = sealed["password"] != "", sealed["privateKey"] != "", sealed["enablePassword"] != ""
	c.UsedBy, err = s.credentialUsers(ctx, o.Meta.Name)
	return c, err
}

// ListCredentials returns all credentials without secrets.
func (s *Service) ListCredentials(ctx context.Context) ([]Credential, error) {
	objs, err := listObjects[CredentialSpec](ctx, s, tblCredentials, "")
	if err != nil {
		return nil, err
	}
	out := make([]Credential, 0, len(objs))
	for _, o := range objs {
		c, err := s.describeCredential(ctx, o)
		if err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, nil
}

// CredentialSecrets decrypts a credential's secrets for a backup run.
func (s *Service) CredentialSecrets(ctx context.Context, name string) (CredentialSpec, CredentialSecrets, error) {
	o, err := getObject[CredentialSpec](ctx, s, s.db, tblCredentials, name)
	if err != nil {
		return CredentialSpec{}, CredentialSecrets{}, err
	}
	sealed, err := s.storedSecrets(ctx, s.db, name)
	if err != nil {
		return CredentialSpec{}, CredentialSecrets{}, err
	}
	var out CredentialSecrets
	for _, f := range secretFields {
		ct, ok := sealed[f]
		if !ok {
			continue
		}
		pt, err := s.box.Open(ct, sealedAAD(name, f))
		if err != nil {
			return CredentialSpec{}, CredentialSecrets{}, fmt.Errorf("credential %q %s: %w", name, f, err)
		}
		switch f {
		case "password":
			out.Password = &pt
		case "privateKey":
			out.PrivateKey = &pt
		case "privateKeyPassphrase":
			out.PrivateKeyPassphrase = &pt
		case "enablePassword":
			out.EnablePassword = &pt
		}
	}
	return o.Spec, out, nil
}

// credentialUsers lists the access profiles and output groups using name.
func (s *Service) credentialUsers(ctx context.Context, name string) ([]string, error) {
	out := []string{}
	aps, err := s.ListAccessProfiles(ctx)
	if err != nil {
		return nil, err
	}
	for _, ap := range aps {
		for _, c := range ap.Spec.Credentials {
			if c == name {
				out = append(out, "access profile "+ap.Meta.Name)
			}
		}
	}
	ogs, err := s.ListOutputGroups(ctx)
	if err != nil {
		return nil, err
	}
	for _, og := range ogs {
		for _, t := range og.Spec.Targets {
			if t.Git != nil && t.Git.RemoteCredential == name {
				out = append(out, "output group "+og.Meta.Name)
				break
			}
		}
	}
	return out, nil
}

// DeleteCredential deletes a credential nothing uses.
func (s *Service) DeleteCredential(ctx context.Context, name string) error {
	users, err := s.credentialUsers(ctx, name)
	if err != nil {
		return err
	}
	if len(users) > 0 {
		shown := users
		if len(shown) > 5 {
			shown = shown[:5]
		}
		return &InUseError{Kind: "credential", Name: name, UsedBy: shown, Total: len(users)}
	}
	return s.deleteRow(ctx, s.db, tblCredentials, name)
}

// --- Devices ---

// Device is a device with its readiness.
type Device struct {
	Object[DeviceSpec]
	Ready    bool
	Problems []string
}

// DeviceFilter narrows ListDevices. Empty fields match everything.
type DeviceFilter struct {
	Template, AccessProfile, BackupGroup, OutputGroup string
}

// GetDevice returns a device with its readiness.
func (s *Service) GetDevice(ctx context.Context, name string) (Device, error) {
	o, err := getObject[DeviceSpec](ctx, s, s.db, tblDevices, name)
	if err != nil {
		return Device{}, err
	}
	devs, err := s.withStatus(ctx, []Object[DeviceSpec]{o})
	if err != nil {
		return Device{}, err
	}
	return devs[0], nil
}

// ListDevices returns devices matching f, with readiness.
func (s *Service) ListDevices(ctx context.Context, f DeviceFilter) ([]Device, error) {
	var where []string
	var args []any
	for col, val := range map[string]string{"template": f.Template, "access_profile": f.AccessProfile, "backup_group": f.BackupGroup, "output_group": f.OutputGroup} {
		if val != "" {
			where = append(where, col+" = ?")
			args = append(args, val)
		}
	}
	objs, err := listObjects[DeviceSpec](ctx, s, tblDevices, joinAnd(where), args...)
	if err != nil {
		return nil, err
	}
	return s.withStatus(ctx, objs)
}

func joinAnd(parts []string) string {
	out := ""
	for i, p := range parts {
		if i > 0 {
			out += " AND "
		}
		out += p
	}
	return out
}

// withStatus computes readiness for devices, reading each referenced access
// profile once.
func (s *Service) withStatus(ctx context.Context, objs []Object[DeviceSpec]) ([]Device, error) {
	profiles := map[string]*Object[AccessProfileSpec]{}
	all, err := s.ListTemplates(ctx)
	if err != nil {
		return nil, err
	}
	tmpls := make(map[string]*templates.Template, len(all))
	for _, t := range all {
		tmpls[t.Name()] = t
	}
	out := make([]Device, 0, len(objs))
	for _, o := range objs {
		d := Device{Object: o, Problems: []string{}}
		if t, ok := tmpls[o.Spec.Template]; !ok {
			d.Problems = append(d.Problems, fmt.Sprintf("template %q does not exist; pick one of: %s", o.Spec.Template, choices(templateNames(all))))
		} else if !t.Valid() {
			d.Problems = append(d.Problems, fmt.Sprintf("template %q is invalid; fix it on the Templates page or with 'netrove apply -f': %s", t.Name(), t.Problem))
		}
		ap, seen := profiles[o.Spec.AccessProfile]
		if !seen {
			p, err := s.GetAccessProfile(ctx, o.Spec.AccessProfile)
			if err != nil && !errors.Is(err, ErrNotFound) {
				return nil, err
			}
			if err == nil {
				ap = &p
			}
			profiles[o.Spec.AccessProfile] = ap
		}
		if ap != nil && len(ap.Spec.Credentials) == 0 {
			d.Problems = append(d.Problems, fmt.Sprintf("access profile %q has no credentials; add one with 'netrove edit access-profile %s'", ap.Meta.Name, ap.Meta.Name))
		}
		if !o.Spec.IsEnabled() {
			d.Problems = append(d.Problems, "backups are disabled for this device")
		}
		d.Ready = len(d.Problems) == 0
		out = append(out, d)
	}
	return out, nil
}

// PutDevice validates and stores a device.
func (s *Service) PutDevice(ctx context.Context, o Object[DeviceSpec], mode WriteMode) (Device, bool, error) {
	o.Spec.Default()
	m, created, err := s.put(ctx, tblDevices, o.Meta, o.Spec, mode, func(ctx context.Context, tx *sql.Tx, v *validate.Errors) error {
		o.Spec.validate(v)
		if o.Spec.Template != "" {
			ok, err := s.templateExists(ctx, tx, o.Spec.Template)
			if err != nil {
				return err
			}
			if !ok {
				all, err := s.ListTemplates(ctx)
				if err != nil {
					return err
				}
				v.Add("spec.template", "template %q does not exist; pick one of: %s", o.Spec.Template, choices(templateNames(all)))
			}
		}
		for _, r := range []struct{ field, table, name string }{
			{"spec.accessProfile", tblAccessProfiles, o.Spec.AccessProfile},
			{"spec.backupGroup", tblBackupGroups, o.Spec.BackupGroup},
			{"spec.outputGroup", tblOutputGroups, o.Spec.OutputGroup},
		} {
			if err := s.checkRef(ctx, tx, v, r.field, r.table, r.name); err != nil {
				return err
			}
		}
		return nil
	}, func(*sql.Tx) (map[string]any, error) {
		return map[string]any{
			"address": o.Spec.Address, "template": o.Spec.Template, "access_profile": o.Spec.AccessProfile,
			"backup_group": o.Spec.BackupGroup, "output_group": o.Spec.OutputGroup, "enabled": o.Spec.IsEnabled(),
		}, nil
	})
	if err != nil {
		return Device{}, false, err
	}
	o.Meta = m
	devs, err := s.withStatus(ctx, []Object[DeviceSpec]{o})
	if err != nil {
		return Device{}, false, err
	}
	return devs[0], created, nil
}

// DeleteDevice deletes a device. Its configuration history is kept until
// the retention policy removes it.
func (s *Service) DeleteDevice(ctx context.Context, name string) error {
	return s.deleteRow(ctx, s.db, tblDevices, name)
}

// TemplateDeviceCounts returns device counts per template.
func (s *Service) TemplateDeviceCounts(ctx context.Context) (map[string]int, error) {
	return s.deviceCounts(ctx, "template")
}
