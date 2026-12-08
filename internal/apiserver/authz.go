package apiserver

import (
	"context"
	"errors"
	"net/http"

	"github.com/netrove/netrove/internal/apigen"
	"github.com/netrove/netrove/internal/auth"
)

// access is who may call an operation.
type access struct {
	public    bool      // no authentication needed
	collector bool      // a collector token is required instead of a user
	role      auth.Role // minimum role otherwise
}

// operationAccess lists every operation. An operation missing from this map
// is denied to everyone, so forgetting an entry fails closed; a test checks
// that every operation in the spec is listed.
var operationAccess = map[string]access{
	"GetVersion":     {public: true},
	"GetSetupStatus": {public: true},
	"CompleteSetup":  {public: true},
	"Login":          {public: true},
	"Logout":         {role: auth.Viewer},
	"Whoami":         {role: auth.Viewer},
	"ListTokens":     {role: auth.Viewer},
	"CreateToken":    {role: auth.Viewer},
	"DeleteToken":    {role: auth.Viewer},
	"ListUsers":      {role: auth.Admin},
	"CreateUser":     {role: auth.Admin},
	"GetUser":        {role: auth.Admin},
	"UpdateUser":     {role: auth.Viewer}, // self-service password change; the service checks the rest
	"DeleteUser":     {role: auth.Admin},

	"ListTemplates":  {role: auth.Viewer},
	"GetTemplate":    {role: auth.Viewer},
	"CheckTemplate":  {role: auth.Viewer}, // stores nothing
	"CreateTemplate": {role: auth.Admin},  // templates decide what runs on devices
	"PutTemplate":    {role: auth.Admin},
	"DeleteTemplate": {role: auth.Admin},

	"ListDevices":  {role: auth.Viewer},
	"GetDevice":    {role: auth.Viewer},
	"CreateDevice": {role: auth.Operator},
	"PutDevice":    {role: auth.Operator},
	"DeleteDevice": {role: auth.Operator},

	"BackupDevice":        {role: auth.Operator},
	"ResetDeviceBreaker":  {role: auth.Operator},
	"ForgetDeviceHostKey": {role: auth.Admin}, // weakens host verification once
	"ListDeviceVersions":  {role: auth.Viewer},
	"GetDeviceVersion":    {role: auth.Viewer},
	"DiffDeviceVersions":  {role: auth.Viewer},
	"ListRuns":            {role: auth.Viewer},
	"GetRun":              {role: auth.Viewer},
	"GetRunLog":           {role: auth.Viewer},
	"CreateJoinToken":     {role: auth.Admin},
	"ListCollectors":      {role: auth.Viewer},
	"DeleteCollector":     {role: auth.Admin},
	"RegisterCollector":   {public: true}, // the join token is checked by the handler
	"CollectorClaim":      {collector: true},
	"CollectorRenew":      {collector: true},
	"CollectorProgress":   {collector: true},
	"CollectorComplete":   {collector: true},
	"CollectorRelease":    {collector: true},
	"ListFailureClasses":  {role: auth.Viewer},

	// Operators keep their own credentials and access profiles; shared ones
	// are admin territory. The handlers check ownership (ownership.go).
	"ListCredentials":  {role: auth.Operator},
	"GetCredential":    {role: auth.Operator},
	"CreateCredential": {role: auth.Operator},
	"PutCredential":    {role: auth.Operator},
	"DeleteCredential": {role: auth.Operator},

	// Scopes decide who sees which devices, so only admins manage them.
	"ListScopes":  {role: auth.Admin},
	"GetScope":    {role: auth.Admin},
	"CreateScope": {role: auth.Admin},
	"PutScope":    {role: auth.Admin},
	"DeleteScope": {role: auth.Admin},

	"ListAccessProfiles":  {role: auth.Viewer},
	"GetAccessProfile":    {role: auth.Viewer},
	"CreateAccessProfile": {role: auth.Operator},
	"PutAccessProfile":    {role: auth.Operator},
	"DeleteAccessProfile": {role: auth.Operator},

	"ListBackupGroups":  {role: auth.Viewer},
	"PreviewSchedule":   {role: auth.Viewer},
	"GetBackupGroup":    {role: auth.Viewer},
	"CreateBackupGroup": {role: auth.Admin},
	"PutBackupGroup":    {role: auth.Admin},
	"DeleteBackupGroup": {role: auth.Admin},

	"ListOutputGroups":  {role: auth.Viewer},
	"GetOutputGroup":    {role: auth.Viewer},
	"CreateOutputGroup": {role: auth.Admin},
	"PutOutputGroup":    {role: auth.Admin},
	"DeleteOutputGroup": {role: auth.Admin},
}

var (
	errAuthRequired = errors.New("authentication required")
	errCSRF         = errors.New("requests authenticated with the session cookie must send the " + CSRFHeader + " header")
)

func (s *Server) authorize(next apigen.StrictHandlerFunc, operationID string) apigen.StrictHandlerFunc {
	return func(ctx context.Context, w http.ResponseWriter, r *http.Request, req any) (any, error) {
		a, ok := operationAccess[operationID]
		if !ok {
			s.Log.ErrorContext(ctx, "operation has no access rule; denying", "operation", operationID)
			return nil, auth.ErrForbidden
		}
		if a.public {
			return next(ctx, w, r, req)
		}
		if a.collector {
			c, err := s.authenticateCollector(ctx, r)
			if err != nil {
				return nil, err
			}
			return next(context.WithValue(ctx, collectorKey, c), w, r, req)
		}
		p, ok := PrincipalFrom(ctx)
		if !ok {
			if err := infoFrom(ctx).authErr; err != nil && !errors.Is(err, auth.ErrUnauthenticated) {
				return nil, err // e.g. the database is down
			}
			return nil, errAuthRequired
		}
		info := infoFrom(ctx)
		if info.viaCookie && info.unsafe && !info.csrfHeader {
			return nil, errCSRF
		}
		if !p.User.Role.Includes(a.role) {
			return nil, auth.ErrForbidden
		}
		return next(ctx, w, r, req)
	}
}

func mustPrincipal(ctx context.Context) auth.Principal {
	p, ok := PrincipalFrom(ctx)
	if !ok {
		panic("apiserver: handler reached without a principal; check operationAccess")
	}
	return p
}
