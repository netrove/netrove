package apiserver

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"time"

	"github.com/netrove/netrove/internal/apigen"
	"github.com/netrove/netrove/internal/inventory"
	"github.com/netrove/netrove/internal/templates"
	"github.com/netrove/netrove/internal/validate"
)

func ptr[T any](v T) *T { return &v }

// convert copies between API and domain types that share JSON field names.
func convert(src, dst any) error {
	b, err := json.Marshal(src)
	if err != nil {
		return err
	}
	return json.Unmarshal(b, dst)
}

func toMeta(m inventory.Meta) apigen.ObjectMeta {
	out := apigen.ObjectMeta{Name: m.Name, CreatedAt: &m.CreatedAt, UpdatedAt: &m.UpdatedAt, ResourceVersion: ptr(strconv.FormatInt(m.Version, 10))}
	if m.Description != "" {
		out.Description = &m.Description
	}
	if len(m.Labels) > 0 {
		out.Labels = &m.Labels
	}
	return out
}

func fromMeta(m apigen.ObjectMeta) inventory.Meta {
	out := inventory.Meta{Name: m.Name}
	if m.Description != nil {
		out.Description = *m.Description
	}
	if m.Labels != nil {
		out.Labels = *m.Labels
	}
	if m.ResourceVersion != nil {
		out.Version, _ = strconv.ParseInt(*m.ResourceVersion, 10, 64)
	}
	return out
}

// matchName rejects a body whose name differs from the URL's.
func matchName(bodyName, urlName string) error {
	if bodyName != urlName {
		return problem{status: http.StatusBadRequest, title: "Name mismatch",
			detail: fmt.Sprintf("metadata.name %q does not match %q in the URL; objects cannot be renamed", bodyName, urlName)}
	}
	return nil
}

// ListAccessProfiles implements GET.
func (s *Server) ListAccessProfiles(ctx context.Context, _ apigen.ListAccessProfilesRequestObject) (apigen.ListAccessProfilesResponseObject, error) {
	objs, err := s.Inventory.ListAccessProfiles(ctx)
	if err != nil {
		return nil, err
	}
	counts, err := s.visibleCounts(ctx, byAccessProfile, s.Inventory.AccessProfileDeviceCounts)
	if err != nil {
		return nil, err
	}
	ow, err := s.owners(ctx)
	if err != nil {
		return nil, err
	}
	items := make([]apigen.AccessProfile, 0, len(objs))
	for _, o := range objs {
		items = append(items, toAccessProfile(o, counts[o.Meta.Name], ow))
	}
	return apigen.ListAccessProfiles200JSONResponse{Items: items}, nil
}

// GetAccessProfile implements GET by name.
func (s *Server) GetAccessProfile(ctx context.Context, r apigen.GetAccessProfileRequestObject) (apigen.GetAccessProfileResponseObject, error) {
	o, err := s.Inventory.GetAccessProfile(ctx, r.Name)
	if err != nil {
		return nil, err
	}
	counts, err := s.visibleCounts(ctx, byAccessProfile, s.Inventory.AccessProfileDeviceCounts)
	if err != nil {
		return nil, err
	}
	ow, err := s.owners(ctx)
	if err != nil {
		return nil, err
	}
	return apigen.GetAccessProfile200JSONResponse(toAccessProfile(o, counts[o.Meta.Name], ow)), nil
}

func (s *Server) saveAccessProfile(ctx context.Context, body *apigen.AccessProfile, name string, mode inventory.WriteMode) (apigen.AccessProfile, bool, error) {
	if body == nil {
		return apigen.AccessProfile{}, false, errNoBody
	}
	if name != "" {
		if err := matchName(body.Metadata.Name, name); err != nil {
			return apigen.AccessProfile{}, false, err
		}
	}
	o := inventory.Object[inventory.AccessProfileSpec]{Meta: fromMeta(body.Metadata)}
	if err := convert(body.Spec, &o.Spec); err != nil {
		return apigen.AccessProfile{}, false, err
	}
	cur, exists, err := ownerOf(s.Inventory.GetAccessProfile, func(o inventory.Object[inventory.AccessProfileSpec]) inventory.Meta { return o.Meta })(ctx, o.Meta.Name)
	if err != nil {
		return apigen.AccessProfile{}, false, err
	}
	if o.Meta.Owner, err = ownerForWrite(caller(ctx), "access profile", o.Meta.Name, cur, exists, mode, true); err != nil {
		return apigen.AccessProfile{}, false, err
	}
	saved, created, err := s.Inventory.PutAccessProfile(ctx, o, mode)
	if err != nil {
		return apigen.AccessProfile{}, false, err
	}
	counts, err := s.visibleCounts(ctx, byAccessProfile, s.Inventory.AccessProfileDeviceCounts)
	if err != nil {
		return apigen.AccessProfile{}, false, err
	}
	ow, err := s.owners(ctx)
	if err != nil {
		return apigen.AccessProfile{}, false, err
	}
	return toAccessProfile(saved, counts[saved.Meta.Name], ow), created, nil
}

// CreateAccessProfile implements POST.
func (s *Server) CreateAccessProfile(ctx context.Context, r apigen.CreateAccessProfileRequestObject) (apigen.CreateAccessProfileResponseObject, error) {
	out, _, err := s.saveAccessProfile(ctx, r.Body, "", inventory.CreateOnly)
	if err != nil {
		return nil, err
	}
	return apigen.CreateAccessProfile201JSONResponse(out), nil
}

// PutAccessProfile implements PUT.
func (s *Server) PutAccessProfile(ctx context.Context, r apigen.PutAccessProfileRequestObject) (apigen.PutAccessProfileResponseObject, error) {
	out, created, err := s.saveAccessProfile(ctx, r.Body, r.Name, inventory.Upsert)
	if err != nil {
		return nil, err
	}
	if created {
		return apigen.PutAccessProfile201JSONResponse(out), nil
	}
	return apigen.PutAccessProfile200JSONResponse(out), nil
}

// DeleteAccessProfile implements DELETE.
func (s *Server) DeleteAccessProfile(ctx context.Context, r apigen.DeleteAccessProfileRequestObject) (apigen.DeleteAccessProfileResponseObject, error) {
	o, err := s.Inventory.GetAccessProfile(ctx, r.Name)
	if err != nil {
		return nil, err
	}
	if !mayDelete(caller(ctx), o.Meta.Owner) {
		return nil, notYours("access profile", r.Name, o.Meta.Owner)
	}
	if err := s.Inventory.DeleteAccessProfile(ctx, r.Name); err != nil {
		return nil, err
	}
	return apigen.DeleteAccessProfile204Response{}, nil
}

func toAccessProfile(o inventory.Object[inventory.AccessProfileSpec], devices int, ow owners) apigen.AccessProfile {
	out := apigen.AccessProfile{Kind: ptr("AccessProfile"), Metadata: toMeta(o.Meta), Status: &apigen.UsageStatus{Devices: devices}}
	ow.apply(&out.Metadata, o.Meta.Owner)
	_ = convert(o.Spec, &out.Spec)
	return out
}

// ListBackupGroups implements GET.
func (s *Server) ListBackupGroups(ctx context.Context, _ apigen.ListBackupGroupsRequestObject) (apigen.ListBackupGroupsResponseObject, error) {
	objs, err := s.Inventory.ListBackupGroups(ctx)
	if err != nil {
		return nil, err
	}
	counts, err := s.visibleCounts(ctx, byBackupGroup, s.Inventory.BackupGroupDeviceCounts)
	if err != nil {
		return nil, err
	}
	items := make([]apigen.BackupGroup, 0, len(objs))
	for _, o := range objs {
		items = append(items, toBackupGroup(o, counts[o.Meta.Name]))
	}
	return apigen.ListBackupGroups200JSONResponse{Items: items}, nil
}

// GetBackupGroup implements GET by name.
func (s *Server) GetBackupGroup(ctx context.Context, r apigen.GetBackupGroupRequestObject) (apigen.GetBackupGroupResponseObject, error) {
	o, err := s.Inventory.GetBackupGroup(ctx, r.Name)
	if err != nil {
		return nil, err
	}
	counts, err := s.visibleCounts(ctx, byBackupGroup, s.Inventory.BackupGroupDeviceCounts)
	if err != nil {
		return nil, err
	}
	return apigen.GetBackupGroup200JSONResponse(toBackupGroup(o, counts[o.Meta.Name])), nil
}

func (s *Server) saveBackupGroup(ctx context.Context, body *apigen.BackupGroup, name string, mode inventory.WriteMode) (apigen.BackupGroup, bool, error) {
	if body == nil {
		return apigen.BackupGroup{}, false, errNoBody
	}
	if name != "" {
		if err := matchName(body.Metadata.Name, name); err != nil {
			return apigen.BackupGroup{}, false, err
		}
	}
	o := inventory.Object[inventory.BackupGroupSpec]{Meta: fromMeta(body.Metadata)}
	if err := convert(body.Spec, &o.Spec); err != nil {
		return apigen.BackupGroup{}, false, err
	}
	saved, created, err := s.Inventory.PutBackupGroup(ctx, o, mode)
	if err != nil {
		return apigen.BackupGroup{}, false, err
	}
	counts, err := s.visibleCounts(ctx, byBackupGroup, s.Inventory.BackupGroupDeviceCounts)
	if err != nil {
		return apigen.BackupGroup{}, false, err
	}
	return toBackupGroup(saved, counts[saved.Meta.Name]), created, nil
}

// CreateBackupGroup implements POST.
func (s *Server) CreateBackupGroup(ctx context.Context, r apigen.CreateBackupGroupRequestObject) (apigen.CreateBackupGroupResponseObject, error) {
	out, _, err := s.saveBackupGroup(ctx, r.Body, "", inventory.CreateOnly)
	if err != nil {
		return nil, err
	}
	return apigen.CreateBackupGroup201JSONResponse(out), nil
}

// PutBackupGroup implements PUT.
func (s *Server) PutBackupGroup(ctx context.Context, r apigen.PutBackupGroupRequestObject) (apigen.PutBackupGroupResponseObject, error) {
	out, created, err := s.saveBackupGroup(ctx, r.Body, r.Name, inventory.Upsert)
	if err != nil {
		return nil, err
	}
	if created {
		return apigen.PutBackupGroup201JSONResponse(out), nil
	}
	return apigen.PutBackupGroup200JSONResponse(out), nil
}

// DeleteBackupGroup implements DELETE.
func (s *Server) DeleteBackupGroup(ctx context.Context, r apigen.DeleteBackupGroupRequestObject) (apigen.DeleteBackupGroupResponseObject, error) {
	if err := s.Inventory.DeleteBackupGroup(ctx, r.Name); err != nil {
		return nil, err
	}
	return apigen.DeleteBackupGroup204Response{}, nil
}

// PreviewSchedule implements POST /schedule-preview.
func (s *Server) PreviewSchedule(_ context.Context, r apigen.PreviewScheduleRequestObject) (apigen.PreviewScheduleResponseObject, error) {
	if r.Body == nil {
		return nil, errNoBody
	}
	var sched inventory.Schedule
	if err := convert(*r.Body, &sched); err != nil {
		return nil, err
	}
	if err := sched.Validate(); err != nil {
		return nil, err
	}
	n := 5
	if r.Params.Count != nil {
		n = min(max(*r.Params.Count, 1), 50)
	}
	runs, spread := sched.Matches(time.Now(), n)
	out := apigen.PreviewSchedule200JSONResponse{NextRuns: make([]time.Time, 0, len(runs)), SpreadSeconds: int(spread / time.Second)}
	for _, t := range runs {
		out.NextRuns = append(out.NextRuns, t.UTC())
	}
	_ = convert(sched, &out.Schedule)
	return out, nil
}

func toBackupGroup(o inventory.Object[inventory.BackupGroupSpec], devices int) apigen.BackupGroup {
	out := apigen.BackupGroup{Kind: ptr("BackupGroup"), Metadata: toMeta(o.Meta), Status: &apigen.UsageStatus{Devices: devices}}
	_ = convert(o.Spec, &out.Spec)
	return out
}

// ListOutputGroups implements GET.
func (s *Server) ListOutputGroups(ctx context.Context, _ apigen.ListOutputGroupsRequestObject) (apigen.ListOutputGroupsResponseObject, error) {
	objs, err := s.Inventory.ListOutputGroups(ctx)
	if err != nil {
		return nil, err
	}
	counts, err := s.visibleCounts(ctx, byOutputGroup, s.Inventory.OutputGroupDeviceCounts)
	if err != nil {
		return nil, err
	}
	items := make([]apigen.OutputGroup, 0, len(objs))
	for _, o := range objs {
		items = append(items, toOutputGroup(o, counts[o.Meta.Name]))
	}
	return apigen.ListOutputGroups200JSONResponse{Items: items}, nil
}

// GetOutputGroup implements GET by name.
func (s *Server) GetOutputGroup(ctx context.Context, r apigen.GetOutputGroupRequestObject) (apigen.GetOutputGroupResponseObject, error) {
	o, err := s.Inventory.GetOutputGroup(ctx, r.Name)
	if err != nil {
		return nil, err
	}
	counts, err := s.visibleCounts(ctx, byOutputGroup, s.Inventory.OutputGroupDeviceCounts)
	if err != nil {
		return nil, err
	}
	return apigen.GetOutputGroup200JSONResponse(toOutputGroup(o, counts[o.Meta.Name])), nil
}

func (s *Server) saveOutputGroup(ctx context.Context, body *apigen.OutputGroup, name string, mode inventory.WriteMode) (apigen.OutputGroup, bool, error) {
	if body == nil {
		return apigen.OutputGroup{}, false, errNoBody
	}
	if name != "" {
		if err := matchName(body.Metadata.Name, name); err != nil {
			return apigen.OutputGroup{}, false, err
		}
	}
	o := inventory.Object[inventory.OutputGroupSpec]{Meta: fromMeta(body.Metadata)}
	if err := convert(body.Spec, &o.Spec); err != nil {
		return apigen.OutputGroup{}, false, err
	}
	saved, created, err := s.Inventory.PutOutputGroup(ctx, o, mode)
	if err != nil {
		return apigen.OutputGroup{}, false, err
	}
	counts, err := s.visibleCounts(ctx, byOutputGroup, s.Inventory.OutputGroupDeviceCounts)
	if err != nil {
		return apigen.OutputGroup{}, false, err
	}
	return toOutputGroup(saved, counts[saved.Meta.Name]), created, nil
}

// CreateOutputGroup implements POST.
func (s *Server) CreateOutputGroup(ctx context.Context, r apigen.CreateOutputGroupRequestObject) (apigen.CreateOutputGroupResponseObject, error) {
	out, _, err := s.saveOutputGroup(ctx, r.Body, "", inventory.CreateOnly)
	if err != nil {
		return nil, err
	}
	return apigen.CreateOutputGroup201JSONResponse(out), nil
}

// PutOutputGroup implements PUT.
func (s *Server) PutOutputGroup(ctx context.Context, r apigen.PutOutputGroupRequestObject) (apigen.PutOutputGroupResponseObject, error) {
	out, created, err := s.saveOutputGroup(ctx, r.Body, r.Name, inventory.Upsert)
	if err != nil {
		return nil, err
	}
	if created {
		return apigen.PutOutputGroup201JSONResponse(out), nil
	}
	return apigen.PutOutputGroup200JSONResponse(out), nil
}

// DeleteOutputGroup implements DELETE.
func (s *Server) DeleteOutputGroup(ctx context.Context, r apigen.DeleteOutputGroupRequestObject) (apigen.DeleteOutputGroupResponseObject, error) {
	if err := s.Inventory.DeleteOutputGroup(ctx, r.Name); err != nil {
		return nil, err
	}
	return apigen.DeleteOutputGroup204Response{}, nil
}

func toOutputGroup(o inventory.Object[inventory.OutputGroupSpec], devices int) apigen.OutputGroup {
	out := apigen.OutputGroup{Kind: ptr("OutputGroup"), Metadata: toMeta(o.Meta), Status: &apigen.UsageStatus{Devices: devices}}
	_ = convert(o.Spec, &out.Spec)
	return out
}

// --- Devices ---

func toDevice(d inventory.Device) apigen.Device {
	out := apigen.Device{Kind: ptr("Device"), Metadata: toMeta(d.Meta), Status: &apigen.DeviceStatus{Ready: d.Ready, Problems: d.Problems}}
	_ = convert(d.Spec, &out.Spec)
	return out
}

// ListDevices implements GET /devices.
func (s *Server) ListDevices(ctx context.Context, _ apigen.ListDevicesRequestObject) (apigen.ListDevicesResponseObject, error) {
	devs, err := s.Inventory.ListDevices(ctx, inventory.DeviceFilter{})
	if err != nil {
		return nil, err
	}
	v, err := s.view(ctx)
	if err != nil {
		return nil, err
	}
	bs, err := s.backupStatuses(ctx)
	if err != nil {
		return nil, err
	}
	items := make([]apigen.Device, 0, len(devs))
	for _, d := range devs {
		if !v.sees(d.Object) {
			continue
		}
		out := toDevice(d)
		bs.apply(&out)
		items = append(items, out)
	}
	return apigen.ListDevices200JSONResponse{Items: items}, nil
}

// GetDevice implements GET /devices/{name}.
func (s *Server) GetDevice(ctx context.Context, r apigen.GetDeviceRequestObject) (apigen.GetDeviceResponseObject, error) {
	d, _, err := s.visibleDevice(ctx, r.Name)
	if err != nil {
		return nil, err
	}
	out := toDevice(d)
	bs, err := s.backupStatuses(ctx)
	if err != nil {
		return nil, err
	}
	bs.apply(&out)
	return apigen.GetDevice200JSONResponse(out), nil
}

func (s *Server) saveDevice(ctx context.Context, body *apigen.Device, name string, mode inventory.WriteMode) (apigen.Device, bool, error) {
	if body == nil {
		return apigen.Device{}, false, errNoBody
	}
	if name != "" {
		if err := matchName(body.Metadata.Name, name); err != nil {
			return apigen.Device{}, false, err
		}
	}
	o := inventory.Object[inventory.DeviceSpec]{Meta: fromMeta(body.Metadata)}
	if err := convert(body.Spec, &o.Spec); err != nil {
		return apigen.Device{}, false, err
	}
	o.Spec.Default()
	v, err := s.view(ctx)
	if err != nil {
		return apigen.Device{}, false, err
	}
	if !v.all {
		existing, err := s.Inventory.GetDevice(ctx, o.Meta.Name)
		switch {
		case err == nil && !v.sees(existing.Object):
			// The name is taken by a device the caller cannot see.
			return apigen.Device{}, false, problem{status: http.StatusConflict, title: "Name taken",
				detail: fmt.Sprintf("the name %q is not available; choose another", o.Meta.Name)}
		case err != nil && !errors.Is(err, inventory.ErrNotFound):
			return apigen.Device{}, false, err
		}
		if err := checkDeviceWrite(v, o); err != nil {
			return apigen.Device{}, false, err
		}
	}
	if err := s.checkProfileUse(ctx, o); err != nil {
		return apigen.Device{}, false, err
	}
	d, created, err := s.Inventory.PutDevice(ctx, o, mode)
	if err != nil {
		return apigen.Device{}, false, err
	}
	return toDevice(d), created, nil
}

// CreateDevice implements POST /devices.
func (s *Server) CreateDevice(ctx context.Context, r apigen.CreateDeviceRequestObject) (apigen.CreateDeviceResponseObject, error) {
	out, _, err := s.saveDevice(ctx, r.Body, "", inventory.CreateOnly)
	if err != nil {
		return nil, err
	}
	return apigen.CreateDevice201JSONResponse(out), nil
}

// PutDevice implements PUT /devices/{name}.
func (s *Server) PutDevice(ctx context.Context, r apigen.PutDeviceRequestObject) (apigen.PutDeviceResponseObject, error) {
	out, created, err := s.saveDevice(ctx, r.Body, r.Name, inventory.Upsert)
	if err != nil {
		return nil, err
	}
	if created {
		return apigen.PutDevice201JSONResponse(out), nil
	}
	return apigen.PutDevice200JSONResponse(out), nil
}

// DeleteDevice implements DELETE /devices/{name}.
func (s *Server) DeleteDevice(ctx context.Context, r apigen.DeleteDeviceRequestObject) (apigen.DeleteDeviceResponseObject, error) {
	if _, _, err := s.visibleDevice(ctx, r.Name); err != nil {
		return nil, err
	}
	if err := s.Inventory.DeleteDevice(ctx, r.Name); err != nil {
		return nil, err
	}
	return apigen.DeleteDevice204Response{}, nil
}

// --- Credentials ---

func toCredential(c inventory.Credential, ow owners) apigen.Credential {
	out := apigen.Credential{Kind: ptr("Credential"), Metadata: toMeta(c.Meta), Status: &apigen.CredentialStatus{
		HasPassword: c.HasPassword, HasPrivateKey: c.HasPrivateKey, HasEnablePassword: c.HasEnablePassword, UsedBy: c.UsedBy,
	}}
	ow.apply(&out.Metadata, c.Meta.Owner)
	if c.Spec.Username != "" {
		out.Spec.Username = &c.Spec.Username
	}
	return out
}

// ListCredentials implements GET /credentials.
func (s *Server) ListCredentials(ctx context.Context, _ apigen.ListCredentialsRequestObject) (apigen.ListCredentialsResponseObject, error) {
	creds, err := s.Inventory.ListCredentials(ctx)
	if err != nil {
		return nil, err
	}
	ow, err := s.owners(ctx)
	if err != nil {
		return nil, err
	}
	u := caller(ctx)
	items := make([]apigen.Credential, 0, len(creds))
	for _, c := range creds {
		if maySee(u, c.Meta.Owner) {
			items = append(items, toCredential(c, ow))
		}
	}
	return apigen.ListCredentials200JSONResponse{Items: items}, nil
}

// GetCredential implements GET /credentials/{name}.
func (s *Server) GetCredential(ctx context.Context, r apigen.GetCredentialRequestObject) (apigen.GetCredentialResponseObject, error) {
	c, err := s.visibleCredential(ctx, r.Name)
	if err != nil {
		return nil, err
	}
	ow, err := s.owners(ctx)
	if err != nil {
		return nil, err
	}
	return apigen.GetCredential200JSONResponse(toCredential(c, ow)), nil
}

// visibleCredential returns a credential the caller may see; others'
// personal credentials are reported as not existing.
func (s *Server) visibleCredential(ctx context.Context, name string) (inventory.Credential, error) {
	c, err := s.Inventory.GetCredential(ctx, name)
	if err != nil {
		return inventory.Credential{}, err
	}
	if !maySee(caller(ctx), c.Meta.Owner) {
		return inventory.Credential{}, fmt.Errorf("credential %q: %w", name, inventory.ErrNotFound)
	}
	return c, nil
}

func (s *Server) saveCredential(ctx context.Context, body *apigen.Credential, name string, mode inventory.WriteMode) (apigen.Credential, bool, error) {
	if body == nil {
		return apigen.Credential{}, false, errNoBody
	}
	if name != "" {
		if err := matchName(body.Metadata.Name, name); err != nil {
			return apigen.Credential{}, false, err
		}
	}
	o := inventory.Object[inventory.CredentialSpec]{Meta: fromMeta(body.Metadata)}
	if body.Spec.Username != nil {
		o.Spec.Username = *body.Spec.Username
	}
	sec := inventory.CredentialSecrets{
		Password: body.Spec.Password, PrivateKey: body.Spec.PrivateKey,
		PrivateKeyPassphrase: body.Spec.PrivateKeyPassphrase, EnablePassword: body.Spec.EnablePassword,
	}
	cur, exists, err := ownerOf(s.Inventory.GetCredential, func(c inventory.Credential) inventory.Meta { return c.Meta })(ctx, o.Meta.Name)
	if err != nil {
		return apigen.Credential{}, false, err
	}
	if o.Meta.Owner, err = ownerForWrite(caller(ctx), "credential", o.Meta.Name, cur, exists, mode, false); err != nil {
		return apigen.Credential{}, false, err
	}
	c, created, err := s.Inventory.PutCredential(ctx, o, sec, mode)
	if err != nil {
		return apigen.Credential{}, false, err
	}
	ow, err := s.owners(ctx)
	if err != nil {
		return apigen.Credential{}, false, err
	}
	return toCredential(c, ow), created, nil
}

// CreateCredential implements POST /credentials.
func (s *Server) CreateCredential(ctx context.Context, r apigen.CreateCredentialRequestObject) (apigen.CreateCredentialResponseObject, error) {
	out, _, err := s.saveCredential(ctx, r.Body, "", inventory.CreateOnly)
	if err != nil {
		return nil, err
	}
	return apigen.CreateCredential201JSONResponse(out), nil
}

// PutCredential implements PUT /credentials/{name}.
func (s *Server) PutCredential(ctx context.Context, r apigen.PutCredentialRequestObject) (apigen.PutCredentialResponseObject, error) {
	out, created, err := s.saveCredential(ctx, r.Body, r.Name, inventory.Upsert)
	if err != nil {
		return nil, err
	}
	if created {
		return apigen.PutCredential201JSONResponse(out), nil
	}
	return apigen.PutCredential200JSONResponse(out), nil
}

// DeleteCredential implements DELETE /credentials/{name}.
func (s *Server) DeleteCredential(ctx context.Context, r apigen.DeleteCredentialRequestObject) (apigen.DeleteCredentialResponseObject, error) {
	c, err := s.visibleCredential(ctx, r.Name)
	if err != nil {
		return nil, err
	}
	if !mayDelete(caller(ctx), c.Meta.Owner) {
		return nil, notYours("credential", r.Name, c.Meta.Owner)
	}
	if err := s.Inventory.DeleteCredential(ctx, r.Name); err != nil {
		return nil, err
	}
	return apigen.DeleteCredential204Response{}, nil
}

// --- Templates ---

func toTemplateSummary(t *templates.Template, devices int) apigen.TemplateSummary {
	out := apigen.TemplateSummary{Name: t.Name(), Vendor: t.Spec.Vendor, Source: apigen.TemplateSummarySource(t.Source), Devices: &devices}
	if t.Metadata.Description != "" {
		out.Description = &t.Metadata.Description
	}
	if len(t.Spec.Platforms) > 0 {
		out.Platforms = &t.Spec.Platforms
	}
	if t.Source == templates.SourceCustom {
		out.ResourceVersion = ptr(strconv.FormatInt(t.Version, 10))
		out.UpdatedAt = &t.UpdatedAt
	}
	if t.Problem != "" {
		out.Problem = &t.Problem
	}
	return out
}

// toTemplateDefinition returns the decoded document, or nil for a stored
// template that no longer decodes at all.
func toTemplateDefinition(t *templates.Template) *apigen.TemplateDocument {
	if t.APIVersion == "" && t.Kind == "" {
		return nil
	}
	var d apigen.TemplateDocument
	if err := convert(t, &d); err != nil {
		return nil
	}
	if d.Spec.Commands == nil {
		d.Spec.Commands = []apigen.TemplateCommand{}
	}
	return &d
}

func (s *Server) templateDetail(ctx context.Context, t *templates.Template) (apigen.TemplateDetail, error) {
	counts, err := s.visibleCounts(ctx, byTemplate, s.Inventory.TemplateDeviceCounts)
	if err != nil {
		return apigen.TemplateDetail{}, err
	}
	sum := toTemplateSummary(t, counts[t.Name()])
	return apigen.TemplateDetail{
		Name: sum.Name, Vendor: sum.Vendor, Description: sum.Description, Platforms: sum.Platforms,
		Source: apigen.TemplateDetailSource(sum.Source), Devices: sum.Devices, Yaml: t.Raw,
		ResourceVersion: sum.ResourceVersion, UpdatedAt: sum.UpdatedAt, Problem: sum.Problem,
		Definition: toTemplateDefinition(t),
	}, nil
}

// ListTemplates implements GET /templates.
func (s *Server) ListTemplates(ctx context.Context, _ apigen.ListTemplatesRequestObject) (apigen.ListTemplatesResponseObject, error) {
	counts, err := s.visibleCounts(ctx, byTemplate, s.Inventory.TemplateDeviceCounts)
	if err != nil {
		return nil, err
	}
	all, err := s.Inventory.ListTemplates(ctx)
	if err != nil {
		return nil, err
	}
	items := []apigen.TemplateSummary{}
	for _, t := range all {
		items = append(items, toTemplateSummary(t, counts[t.Name()]))
	}
	return apigen.ListTemplates200JSONResponse{Items: items, MaskPresets: templates.MaskPresets()}, nil
}

// GetTemplate implements GET /templates/{name}. A stored template that no
// longer validates is still returned, with its problem, so it can be fixed.
func (s *Server) GetTemplate(ctx context.Context, r apigen.GetTemplateRequestObject) (apigen.GetTemplateResponseObject, error) {
	t, err := s.Inventory.Template(ctx, r.Name)
	if t == nil {
		return nil, err
	}
	out, err := s.templateDetail(ctx, t)
	if err != nil {
		return nil, err
	}
	return apigen.GetTemplate200JSONResponse(out), nil
}

func templateVersion(body *apigen.TemplateSource) (int64, error) {
	if body.ResourceVersion == nil || *body.ResourceVersion == "" {
		return 0, nil
	}
	v, err := strconv.ParseInt(*body.ResourceVersion, 10, 64)
	if err != nil {
		return 0, problem{status: http.StatusBadRequest, title: "Invalid request", detail: "resourceVersion must be the value read from the template"}
	}
	return v, nil
}

func (s *Server) saveTemplate(ctx context.Context, body *apigen.TemplateSource, name string, mode inventory.WriteMode) (apigen.TemplateDetail, bool, error) {
	if body == nil {
		return apigen.TemplateDetail{}, false, errNoBody
	}
	version, err := templateVersion(body)
	if err != nil {
		return apigen.TemplateDetail{}, false, err
	}
	t, created, err := s.Inventory.PutTemplate(ctx, []byte(body.Yaml), name, version, mode)
	if err != nil {
		return apigen.TemplateDetail{}, false, err
	}
	out, err := s.templateDetail(ctx, t)
	return out, created, err
}

// CreateTemplate implements POST /templates.
func (s *Server) CreateTemplate(ctx context.Context, r apigen.CreateTemplateRequestObject) (apigen.CreateTemplateResponseObject, error) {
	out, _, err := s.saveTemplate(ctx, r.Body, "", inventory.CreateOnly)
	if err != nil {
		return nil, err
	}
	return apigen.CreateTemplate201JSONResponse(out), nil
}

// PutTemplate implements PUT /templates/{name}.
func (s *Server) PutTemplate(ctx context.Context, r apigen.PutTemplateRequestObject) (apigen.PutTemplateResponseObject, error) {
	out, created, err := s.saveTemplate(ctx, r.Body, r.Name, inventory.Upsert)
	if err != nil {
		return nil, err
	}
	if created {
		return apigen.PutTemplate201JSONResponse(out), nil
	}
	return apigen.PutTemplate200JSONResponse(out), nil
}

// DeleteTemplate implements DELETE /templates/{name}.
func (s *Server) DeleteTemplate(ctx context.Context, r apigen.DeleteTemplateRequestObject) (apigen.DeleteTemplateResponseObject, error) {
	if err := s.Inventory.DeleteTemplate(ctx, r.Name); err != nil {
		return nil, err
	}
	return apigen.DeleteTemplate204Response{}, nil
}

// CheckTemplate implements POST /template-check.
func (s *Server) CheckTemplate(_ context.Context, r apigen.CheckTemplateRequestObject) (apigen.CheckTemplateResponseObject, error) {
	if r.Body == nil {
		return nil, errNoBody
	}
	t, err := s.Inventory.CheckTemplate([]byte(r.Body.Yaml))
	out := apigen.CheckTemplate200JSONResponse{Valid: err == nil, Problems: []apigen.FieldError{}}
	if t != nil {
		out.Definition = toTemplateDefinition(t)
	}
	if err != nil {
		var v *validate.Errors
		if !errors.As(err, &v) {
			return nil, err
		}
		for _, f := range v.Fields {
			fe := apigen.FieldError{Field: f.Field, Message: f.Message}
			if f.Line > 0 {
				fe.Line = ptr(f.Line)
			}
			out.Problems = append(out.Problems, fe)
		}
	}
	return out, nil
}
