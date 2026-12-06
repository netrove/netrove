// Package failure defines the fixed set of reasons a backup can fail. Every
// failed run is classified into exactly one class, which drives retries,
// circuit breakers, metrics and the suggested fix shown to users.
package failure

// Class is a failure classification.
type Class string

// The failure classes. The set is part of the API; add to it with care.
const (
	Unreachable     Class = "UNREACHABLE"
	ConnectTimeout  Class = "CONNECT_TIMEOUT"
	SSHNegotiation  Class = "SSH_NEGOTIATION"
	AuthFailed      Class = "AUTH_FAILED"
	AuthzDenied     Class = "AUTHZ_DENIED"
	PromptTimeout   Class = "PROMPT_TIMEOUT"
	CommandRejected Class = "COMMAND_REJECTED"
	OutputInvalid   Class = "OUTPUT_INVALID"
	CircuitOpen     Class = "CIRCUIT_OPEN"
	OutputWrite     Class = "OUTPUT_WRITE"
	Internal        Class = "INTERNAL"
)

// Info describes how a class behaves and what to tell the user.
type Info struct {
	Retryable bool
	Advice    string
}

var classes = map[Class]Info{
	Unreachable:     {true, "Check routing and ACLs from the collector to the device, and whether the whole site is down."},
	ConnectTimeout:  {true, "Check device load and free VTY lines; raise the connect timeout in the access profile if the link is slow."},
	SSHNegotiation:  {false, "The SSH algorithms do not match or the host key changed. Enable legacy algorithms in the access profile for old devices."},
	AuthFailed:      {false, "The device rejected every credential in the access profile. Check the credentials and the AAA server."},
	AuthzDenied:     {false, "The user may log in but not run the backup commands. Check TACACS+ command authorization."},
	PromptTimeout:   {true, "The expected prompt never appeared. Check that the template matches the device, or its prompt pattern."},
	CommandRejected: {false, "The device does not accept a command from the template. Check the template and the device model."},
	OutputInvalid:   {true, "The output was empty, truncated or much smaller than before, so it was not saved. Check the device and retry."},
	CircuitOpen:     {false, "Backups are paused after repeated failures. Fix the cause, then reset the breaker or wait for the next probe."},
	OutputWrite:     {true, "Writing to an output failed. Check disk space, the remote repository and its credentials."},
	Internal:        {false, "Netrove hit an internal error. Please report it with the run ID."},
}

// Lookup returns the class's behavior. ok is false for unknown classes.
func Lookup(c Class) (Info, bool) {
	i, ok := classes[c]
	return i, ok
}

// Valid reports whether c is a known class.
func Valid(c Class) bool {
	_, ok := classes[c]
	return ok
}

// All returns every class.
func All() []Class {
	return []Class{Unreachable, ConnectTimeout, SSHNegotiation, AuthFailed, AuthzDenied, PromptTimeout,
		CommandRejected, OutputInvalid, CircuitOpen, OutputWrite, Internal}
}
