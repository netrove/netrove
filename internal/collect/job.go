// Package collect logs in to devices and runs their template's commands.
// It runs on collector nodes (and in the controller's built-in collector)
// and does no cleaning, storage or output: it returns raw command output
// with timings and a failure class, and the control plane does the rest.
package collect

import (
	"strconv"
	"time"

	"github.com/netrove/netrove/internal/failure"
)

// Job is everything a collector needs for one backup. It travels from the
// control plane to the collector, so it is plain data.
type Job struct {
	RunID    string `json:"runId"`
	Device   string `json:"device"`
	Address  string `json:"address"`
	Port     int    `json:"port"`
	Template string `json:"template"`
	// TemplateYAML is the template definition, so collectors need no copy.
	TemplateYAML string `json:"templateYaml"`

	// Protocols are tried in order; a later one is used only when an
	// earlier one is not available on the device. Empty means SSH.
	Protocols []string `json:"protocols,omitempty"`
	// TelnetPort is the Telnet port when SSH comes first; otherwise Port.
	TelnetPort       int          `json:"telnetPort,omitempty"`
	Credentials      []Credential `json:"credentials"`
	LegacyAlgorithms bool         `json:"legacyAlgorithms"`
	ConnectTimeout   Duration     `json:"connectTimeout"`
	CommandTimeout   Duration     `json:"commandTimeout"`
	// HostKey is the SSH host key seen before (authorized_keys format), or
	// empty on first contact. A different key fails the run.
	HostKey string `json:"hostKey,omitempty"`
}

// Protocols a job can use.
const (
	ProtocolSSH    = "ssh"
	ProtocolTelnet = "telnet"
)

// Credential is one entry of the credential chain, decrypted.
type Credential struct {
	Name                 string `json:"name"`
	Username             string `json:"username"`
	Password             string `json:"password,omitempty"`
	PrivateKey           string `json:"privateKey,omitempty"`
	PrivateKeyPassphrase string `json:"privateKeyPassphrase,omitempty"`
	EnablePassword       string `json:"enablePassword,omitempty"`
}

// Result is what a collector reports for a Job.
type Result struct {
	RunID string `json:"runId"`
	// Outputs holds the raw output of each template command, in order.
	// It is empty when the run failed before the commands completed.
	Outputs      []string      `json:"outputs,omitempty"`
	FailureClass failure.Class `json:"failureClass,omitempty"`
	Message      string        `json:"message,omitempty"`
	Steps        []Step        `json:"steps"`
	// CredentialUsed names the credential that logged in.
	CredentialUsed string `json:"credentialUsed,omitempty"`
	// Log is the run's log, line by line.
	Log []LogLine `json:"log,omitempty"`
	// HostKey is the device's SSH host key as seen in this run.
	HostKey    string    `json:"hostKey,omitempty"`
	StartedAt  time.Time `json:"startedAt"`
	FinishedAt time.Time `json:"finishedAt"`
}

// OK reports whether the run succeeded.
func (r *Result) OK() bool { return r.FailureClass == "" }

// LogLine is one line of a run's log.
type LogLine struct {
	At      time.Time `json:"at"`
	Level   string    `json:"level"` // info, warn or error
	Message string    `json:"message"`
}

// Step is one timed phase of a run, shown in the run trace.
type Step struct {
	Name     string   `json:"name"`
	Duration Duration `json:"durationMs"`
	OK       bool     `json:"ok"`
	Detail   string   `json:"detail,omitempty"`
}

// Duration marshals as integer milliseconds.
type Duration time.Duration

// MarshalJSON implements json.Marshaler.
func (d Duration) MarshalJSON() ([]byte, error) {
	return []byte(strconv.FormatInt(time.Duration(d).Milliseconds(), 10)), nil
}

// UnmarshalJSON implements json.Unmarshaler.
func (d *Duration) UnmarshalJSON(b []byte) error {
	ms, err := strconv.ParseInt(string(b), 10, 64)
	if err != nil {
		return err
	}
	*d = Duration(time.Duration(ms) * time.Millisecond)
	return nil
}
