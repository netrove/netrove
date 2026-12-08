// Package inventory manages the objects that decide whether and how a
// device is backed up: devices, access profiles, credentials, backup groups
// and output groups. Templates live in package templates.
//
// A device is ready once it has a template, an access profile with at least
// one credential, a backup group and an output group.
package inventory

import (
	"fmt"
	"net"
	"regexp"
	"strings"
	"time"

	"github.com/robfig/cron/v3"

	"github.com/netrove/netrove/internal/validate"
)

// Default object names, created on first start.
const (
	DefaultAccessProfile = "default"
	DefaultBackupGroup   = "daily"
	DefaultOutputGroup   = "default"
)

// Meta is common to every object.
type Meta struct {
	Name        string            `json:"name"`
	Description string            `json:"description,omitempty"`
	Labels      map[string]string `json:"labels,omitempty"`
	CreatedAt   time.Time         `json:"createdAt"`
	UpdatedAt   time.Time         `json:"updatedAt"`
	// Version increments on every change. Zero on input means "don't check".
	Version int64 `json:"resourceVersion,string"`
	// Owner is the ID of the user a credential or access profile belongs
	// to; empty for shared objects and for kinds without owners. It is set
	// when an object is created and cannot change afterwards.
	Owner string `json:"-"`
}

// Object pairs metadata with a spec.
type Object[S any] struct {
	Meta Meta
	Spec S
}

var (
	nameRE       = regexp.MustCompile(`^[a-z0-9]([a-z0-9._-]{0,61}[a-z0-9])?$`)
	labelKeyRE   = regexp.MustCompile(`^[A-Za-z0-9]([A-Za-z0-9._/-]{0,61}[A-Za-z0-9])?$`)
	hostnameRE   = regexp.MustCompile(`^[A-Za-z0-9]([A-Za-z0-9.-]{0,252}[A-Za-z0-9])?$`)
	groupRE      = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,62}$`)
	nameAdvice   = "use 1 to 63 lowercase letters, digits, '.', '_' or '-', starting and ending with a letter or digit"
	refAdviceFmt = "%s %q does not exist; create it first or pick one of: %s"
)

func validateMeta(v *validate.Errors, m Meta) {
	if !nameRE.MatchString(m.Name) {
		v.Add("metadata.name", "%s", nameAdvice)
	}
	if len(m.Description) > 1000 {
		v.Add("metadata.description", "use at most 1000 characters")
	}
	for k, val := range m.Labels {
		if !labelKeyRE.MatchString(k) {
			v.Add("metadata.labels."+k, "label keys use letters, digits, '.', '_', '/' or '-'")
		}
		if len(val) > 255 {
			v.Add("metadata.labels."+k, "label values use at most 255 characters")
		}
	}
}

// CredentialSpec is the non-secret part of a credential.
type CredentialSpec struct {
	Username string `json:"username,omitempty"`
}

// CredentialSecrets holds decrypted secrets. On update, a nil field keeps the
// stored value and a pointer to "" removes it.
type CredentialSecrets struct {
	Password             *string
	PrivateKey           *string
	PrivateKeyPassphrase *string
	EnablePassword       *string
}

// Credential is a credential with flags saying which secrets are set.
type Credential struct {
	Object[CredentialSpec]
	HasPassword, HasPrivateKey, HasEnablePassword bool
	UsedBy                                        []string
}

// Access profile protocols.
const (
	ProtocolSSH           = "ssh"
	ProtocolTelnet        = "telnet"
	ProtocolSSHThenTelnet = "ssh-then-telnet"
)

// UsesTelnet reports whether the profile may log in over Telnet.
func (s *AccessProfileSpec) UsesTelnet() bool {
	return s.Protocol == ProtocolTelnet || s.Protocol == ProtocolSSHThenTelnet
}

// AccessProfileSpec says how to connect to devices.
type AccessProfileSpec struct {
	// Protocol is ssh, telnet, or ssh-then-telnet: SSH first, and Telnet
	// only when SSH is not available on the device.
	Protocol string `json:"protocol"`
	Port     int    `json:"port"`
	// TelnetPort is the Telnet port for ssh-then-telnet.
	TelnetPort            int      `json:"telnetPort,omitempty"`
	Credentials           []string `json:"credentials"`
	LegacyAlgorithms      bool     `json:"legacyAlgorithms"`
	ConnectTimeoutSeconds int      `json:"connectTimeoutSeconds"`
	CommandTimeoutSeconds int      `json:"commandTimeoutSeconds"`
	NodePool              string   `json:"nodePool"`
}

// Default fills unset fields.
func (s *AccessProfileSpec) Default() {
	if s.Protocol == "" {
		s.Protocol = "ssh"
	}
	if s.Port == 0 {
		s.Port = 22
		if s.Protocol == ProtocolTelnet {
			s.Port = 23
		}
	}
	if s.Protocol == ProtocolSSHThenTelnet && s.TelnetPort == 0 {
		s.TelnetPort = 23
	}
	if s.Credentials == nil {
		s.Credentials = []string{}
	}
	if s.ConnectTimeoutSeconds == 0 {
		s.ConnectTimeoutSeconds = 15
	}
	if s.CommandTimeoutSeconds == 0 {
		s.CommandTimeoutSeconds = 120
	}
	if s.NodePool == "" {
		s.NodePool = "default"
	}
}

func (s *AccessProfileSpec) validate(v *validate.Errors) {
	switch s.Protocol {
	case ProtocolSSH, ProtocolTelnet, ProtocolSSHThenTelnet:
	default:
		v.Add("spec.protocol", "use ssh, telnet or ssh-then-telnet")
	}
	if s.TelnetPort < 0 || s.TelnetPort > 65535 {
		v.Add("spec.telnetPort", "use a TCP port from 1 to 65535")
	}
	if s.Port < 1 || s.Port > 65535 {
		v.Add("spec.port", "use a TCP port from 1 to 65535")
	}
	seen := map[string]bool{}
	for i, c := range s.Credentials {
		if seen[c] {
			v.Add(fmt.Sprintf("spec.credentials[%d]", i), "%q is listed twice", c)
		}
		seen[c] = true
	}
	if s.ConnectTimeoutSeconds < 1 || s.ConnectTimeoutSeconds > 300 {
		v.Add("spec.connectTimeoutSeconds", "use 1 to 300 seconds")
	}
	if s.CommandTimeoutSeconds < 1 || s.CommandTimeoutSeconds > 3600 {
		v.Add("spec.commandTimeoutSeconds", "use 1 to 3600 seconds")
	}
	if !nameRE.MatchString(s.NodePool) {
		v.Add("spec.nodePool", "%s", nameAdvice)
	}
}

// Schedule says when a backup group runs. Exactly one of Every, DailyAt
// and Cron.
type Schedule struct {
	Every   string `json:"every,omitempty"`
	DailyAt string `json:"dailyAt,omitempty"`
	// Cron is a standard five-field cron expression (minute hour
	// day-of-month month day-of-week) or a descriptor such as @daily,
	// evaluated in Timezone.
	Cron     string `json:"cron,omitempty"`
	Timezone string `json:"timezone"`
}

var cronParser = cron.NewParser(cron.Minute | cron.Hour | cron.Dom | cron.Month | cron.Dow | cron.Descriptor)

// CronSchedule parses Cron in the schedule's time zone.
func (s Schedule) CronSchedule() (*cron.SpecSchedule, error) {
	if strings.HasPrefix(s.Cron, "TZ=") || strings.HasPrefix(s.Cron, "CRON_TZ=") {
		return nil, fmt.Errorf("set the time zone in timezone, not in the expression")
	}
	if strings.HasPrefix(s.Cron, "@every") {
		return nil, fmt.Errorf("use every for intervals, e.g. every: 4h")
	}
	sched, err := cronParser.Parse(s.Cron)
	if err != nil {
		return nil, err
	}
	spec, ok := sched.(*cron.SpecSchedule)
	if !ok {
		return nil, fmt.Errorf("unsupported cron expression")
	}
	spec.Location = s.Location()
	return spec, nil
}

// minCronGap is the shortest time allowed between two runs of a cron
// schedule.
const minCronGap = 5 * time.Minute

func validCron(v *validate.Errors, s Schedule) {
	spec, err := s.CronSchedule()
	if err != nil {
		v.Add("spec.schedule.cron", "use a five-field cron expression such as \"0 2 * * *\" (minute hour day-of-month month day-of-week) or @daily: %v", err)
		return
	}
	// Check the gaps over a year of runs, at most 2000 of them.
	t := spec.Next(time.Date(2026, 1, 1, 0, 0, 0, 0, spec.Location))
	if t.IsZero() {
		v.Add("spec.schedule.cron", "the expression never matches a date")
		return
	}
	end := t.AddDate(1, 0, 0)
	for i := 0; i < 2000 && t.Before(end); i++ {
		n := spec.Next(t)
		if n.IsZero() {
			break
		}
		if n.Sub(t) < minCronGap {
			v.Add("spec.schedule.cron", "runs must be at least %s apart; %s and %s are closer", minCronGap, t.Format("15:04"), n.Format("15:04"))
			return
		}
		t = n
	}
}

// Interval returns Every as a duration (zero for daily schedules).
func (s Schedule) Interval() time.Duration {
	d, _ := time.ParseDuration(s.Every)
	return d
}

// Location returns the schedule's time zone.
func (s Schedule) Location() *time.Location {
	loc, err := time.LoadLocation(s.Timezone)
	if err != nil {
		return time.UTC
	}
	return loc
}

// RetryPolicy controls retries of retryable failures.
type RetryPolicy struct {
	Attempts       int    `json:"attempts"`
	InitialBackoff string `json:"initialBackoff"`
	MaxBackoff     string `json:"maxBackoff"`
}

// BreakerPolicy controls the per-device circuit breaker.
type BreakerPolicy struct {
	ConsecutiveFailures int    `json:"consecutiveFailures"`
	OpenFor             string `json:"openFor"`
}

// BackupGroupSpec says when and how devices are backed up.
type BackupGroupSpec struct {
	Schedule    Schedule      `json:"schedule"`
	Concurrency int           `json:"concurrency"`
	Priority    int           `json:"priority"`
	Paused      bool          `json:"paused"`
	Retry       RetryPolicy   `json:"retry"`
	Breaker     BreakerPolicy `json:"breaker"`
}

// Default fills unset fields.
func (s *BackupGroupSpec) Default() {
	s.Schedule.Default()
	if s.Concurrency == 0 {
		s.Concurrency = 16
	}
	if s.Retry.Attempts == 0 {
		s.Retry.Attempts = 3
	}
	if s.Retry.InitialBackoff == "" {
		s.Retry.InitialBackoff = "30s"
	}
	if s.Retry.MaxBackoff == "" {
		s.Retry.MaxBackoff = "10m"
	}
	if s.Breaker.ConsecutiveFailures == 0 {
		s.Breaker.ConsecutiveFailures = 5
	}
	if s.Breaker.OpenFor == "" {
		s.Breaker.OpenFor = "1h"
	}
}

var dailyAtRE = regexp.MustCompile(`^([01]\d|2[0-3]):[0-5]\d$`)

func validDuration(v *validate.Errors, field, s string, min, max time.Duration) time.Duration {
	d, err := time.ParseDuration(s)
	if err != nil {
		v.Add(field, "use a duration such as 30s, 10m or 4h")
		return 0
	}
	if d < min || d > max {
		v.Add(field, "use a duration from %s to %s", min, max)
	}
	return d
}

// Default fills an unset time and time zone.
func (s *Schedule) Default() {
	if s.Every == "" && s.DailyAt == "" && s.Cron == "" {
		s.DailyAt = "02:00"
	}
	if s.Timezone == "" {
		s.Timezone = "UTC"
	}
}

func (s Schedule) validate(v *validate.Errors) {
	n := 0
	for _, f := range []string{s.Every, s.DailyAt, s.Cron} {
		if f != "" {
			n++
		}
	}
	switch {
	case n > 1:
		v.Add("spec.schedule", "set one of every, dailyAt and cron")
	case s.Cron != "":
		validCron(v, s)
	case s.Every != "":
		validDuration(v, "spec.schedule.every", s.Every, 5*time.Minute, 31*24*time.Hour)
	case !dailyAtRE.MatchString(s.DailyAt):
		v.Add("spec.schedule.dailyAt", "use a 24-hour time such as 02:00")
	}
	if _, err := time.LoadLocation(s.Timezone); err != nil || s.Timezone == "Local" {
		v.Add("spec.schedule.timezone", "use an IANA time zone such as America/Chicago or UTC")
	}
}

// Validate checks a schedule on its own, after filling defaults.
func (s *Schedule) Validate() error {
	s.Default()
	var v validate.Errors
	s.validate(&v)
	return v.Err()
}

// DailySpread is the longest per-device offset added to a daily or cron
// scheduled time, so that thousands of devices do not all connect at once.
const DailySpread = 30 * time.Minute

// Matches returns the next n times after t at which a daily or cron
// schedule fires, before per-device spread, and the spread window. Interval
// schedules have no common times and return none, with the interval as
// the window. The schedule must be valid.
func (s Schedule) Matches(t time.Time, n int) ([]time.Time, time.Duration) {
	if every := s.Interval(); every > 0 {
		return nil, every
	}
	var out []time.Time
	spread := DailySpread
	if s.Cron != "" {
		spec, err := s.CronSchedule()
		if err != nil {
			return nil, 0
		}
		for f := spec.Next(t); !f.IsZero() && len(out) < n; f = spec.Next(f) {
			if len(out) > 0 {
				spread = min(spread, f.Sub(out[len(out)-1]))
			}
			out = append(out, f)
		}
		return out, spread
	}
	at, err := time.Parse("15:04", s.DailyAt)
	if err != nil {
		return nil, 0
	}
	loc := s.Location()
	local := t.In(loc)
	for day := 0; len(out) < n && day < n+2; day++ {
		d := local.AddDate(0, 0, day)
		// time.Date normalizes times that fall in a DST gap.
		if c := time.Date(d.Year(), d.Month(), d.Day(), at.Hour(), at.Minute(), 0, 0, loc); c.After(t) {
			out = append(out, c)
		}
	}
	return out, spread
}

func (s *BackupGroupSpec) validate(v *validate.Errors) {
	s.Schedule.validate(v)
	if s.Concurrency < 1 || s.Concurrency > 1000 {
		v.Add("spec.concurrency", "use 1 to 1000")
	}
	if s.Retry.Attempts < 1 || s.Retry.Attempts > 10 {
		v.Add("spec.retry.attempts", "use 1 to 10 attempts")
	}
	initial := validDuration(v, "spec.retry.initialBackoff", s.Retry.InitialBackoff, time.Second, time.Hour)
	maxB := validDuration(v, "spec.retry.maxBackoff", s.Retry.MaxBackoff, time.Second, 6*time.Hour)
	if initial > 0 && maxB > 0 && maxB < initial {
		v.Add("spec.retry.maxBackoff", "must not be shorter than initialBackoff")
	}
	if s.Breaker.ConsecutiveFailures < 1 || s.Breaker.ConsecutiveFailures > 1000 {
		v.Add("spec.breaker.consecutiveFailures", "use 1 to 1000")
	}
	validDuration(v, "spec.breaker.openFor", s.Breaker.OpenFor, time.Minute, 7*24*time.Hour)
}

// GitTarget writes versions to a git repository.
type GitTarget struct {
	Repository       string `json:"repository"`
	Layout           string `json:"layout"`
	Remote           string `json:"remote,omitempty"`
	RemoteBranch     string `json:"remoteBranch"`
	RemoteCredential string `json:"remoteCredential,omitempty"`
	AuthorName       string `json:"authorName"`
	AuthorEmail      string `json:"authorEmail"`
}

// Git layouts, matching Oxidized's.
const (
	LayoutFlat             = "flat"
	LayoutSingleRepoGroups = "single-repo-groups"
	LayoutRepoPerGroup     = "repo-per-group"
)

// OutputTarget is one destination. Exactly one type is set.
type OutputTarget struct {
	Name string     `json:"name"`
	Git  *GitTarget `json:"git,omitempty"`
}

// OutputGroupSpec lists destinations for new versions.
type OutputGroupSpec struct {
	Targets []OutputTarget `json:"targets"`
}

// Default fills unset fields.
func (s *OutputGroupSpec) Default() {
	if s.Targets == nil {
		s.Targets = []OutputTarget{}
	}
	for i := range s.Targets {
		if g := s.Targets[i].Git; g != nil {
			if g.Repository == "" {
				g.Repository = s.Targets[i].Name
			}
			if g.Layout == "" {
				g.Layout = LayoutFlat
			}
			if g.RemoteBranch == "" {
				g.RemoteBranch = "main"
			}
			if g.AuthorName == "" {
				g.AuthorName = "Netrove"
			}
			if g.AuthorEmail == "" {
				g.AuthorEmail = "netrove@localhost"
			}
		}
	}
}

func (s *OutputGroupSpec) validate(v *validate.Errors) {
	names := map[string]bool{}
	repos := map[string]bool{}
	for i, t := range s.Targets {
		p := fmt.Sprintf("spec.targets[%d]", i)
		if !nameRE.MatchString(t.Name) {
			v.Add(p+".name", "%s", nameAdvice)
		}
		if names[t.Name] {
			v.Add(p+".name", "%q is used by another target in this group", t.Name)
		}
		names[t.Name] = true
		if t.Git == nil {
			v.Add(p, "set a target type; this release supports git")
			continue
		}
		g := t.Git
		if !nameRE.MatchString(g.Repository) {
			v.Add(p+".git.repository", "%s", nameAdvice)
		}
		if repos[g.Repository] {
			v.Add(p+".git.repository", "two targets in one group cannot write to the same repository")
		}
		repos[g.Repository] = true
		switch g.Layout {
		case LayoutFlat, LayoutSingleRepoGroups, LayoutRepoPerGroup:
		default:
			v.Add(p+".git.layout", "use flat, single-repo-groups or repo-per-group")
		}
		if g.Layout == LayoutRepoPerGroup && g.Remote != "" && !strings.Contains(g.Remote, "{group}") {
			v.Add(p+".git.remote", "with the repo-per-group layout each group is its own repository; put {group} in the remote URL, e.g. git@github.com:acme/{group}.git")
		}
		if g.RemoteCredential != "" && g.Remote == "" {
			v.Add(p+".git.remoteCredential", "set remote too, or remove remoteCredential")
		}
		if !strings.Contains(g.AuthorEmail, "@") {
			v.Add(p+".git.authorEmail", "use an email address")
		}
	}
}

// DeviceSpec describes a device and its four assignments.
type DeviceSpec struct {
	Address       string `json:"address"`
	Port          int    `json:"port,omitempty"`
	Template      string `json:"template"`
	AccessProfile string `json:"accessProfile"`
	BackupGroup   string `json:"backupGroup"`
	OutputGroup   string `json:"outputGroup"`
	Group         string `json:"group,omitempty"`
	Enabled       *bool  `json:"enabled,omitempty"`
}

// IsEnabled reports whether backups are enabled (the default).
func (s DeviceSpec) IsEnabled() bool { return s.Enabled == nil || *s.Enabled }

// Default fills unset assignments with the default objects.
func (s *DeviceSpec) Default() {
	if s.AccessProfile == "" {
		s.AccessProfile = DefaultAccessProfile
	}
	if s.BackupGroup == "" {
		s.BackupGroup = DefaultBackupGroup
	}
	if s.OutputGroup == "" {
		s.OutputGroup = DefaultOutputGroup
	}
	if s.Enabled == nil {
		t := true
		s.Enabled = &t
	}
}

func (s *DeviceSpec) validate(v *validate.Errors) {
	addr := strings.TrimSpace(s.Address)
	switch {
	case addr == "":
		v.Add("spec.address", "is required: a hostname or IP address")
	case net.ParseIP(addr) == nil && !hostnameRE.MatchString(addr):
		v.Add("spec.address", "use a hostname or an IP address without a port")
	}
	if s.Port != 0 && (s.Port < 1 || s.Port > 65535) {
		v.Add("spec.port", "use a TCP port from 1 to 65535")
	}
	if s.Template == "" {
		v.Add("spec.template", "is required in this release, e.g. cisco-ios")
	}
	if s.Group != "" && !groupRE.MatchString(s.Group) {
		v.Add("spec.group", "use letters, digits, '.', '_' or '-'")
	}
}
