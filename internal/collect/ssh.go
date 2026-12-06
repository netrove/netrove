package collect

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"strconv"
	"strings"
	"syscall"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/netrove/netrove/internal/failure"
	"github.com/netrove/netrove/internal/templates"
)

// Run executes job over SSH and always returns a Result; failures are
// classified in Result.FailureClass rather than returned as errors.
func Run(ctx context.Context, job Job) *Result {
	return RunWithProgress(ctx, job, nil)
}

// Progress is a snapshot of a run in progress.
type Progress struct {
	// Current is the step in progress, empty between steps.
	Current string `json:"current,omitempty"`
	// Steps are the steps finished so far.
	Steps []Step `json:"steps"`
	// Log is the whole log so far.
	Log []LogLine `json:"log,omitempty"`
}

// RunWithProgress is Run, calling progress (when not nil) as each step
// starts and finishes. progress must return quickly.
func RunWithProgress(ctx context.Context, job Job, progress func(Progress)) *Result {
	r := &runner{job: job, res: &Result{RunID: job.RunID, StartedAt: time.Now().UTC(), Steps: []Step{}}, progress: progress}
	r.run(ctx)
	r.res.FinishedAt = time.Now().UTC()
	return r.res
}

type runner struct {
	job         Job
	res         *Result
	tpl         *templates.Template
	progress    func(Progress)
	current     string
	hostKeyNote string
}

// begin reports that a step started.
func (r *runner) begin(name string) {
	r.current = name
	r.report()
}

func (r *runner) report() {
	if r.progress != nil {
		r.progress(Progress{Current: r.current, Steps: append([]Step(nil), r.res.Steps...), Log: append([]LogLine(nil), r.res.Log...)})
	}
}

// logf adds a line to the run's log. Secrets never reach it: commands are
// logged, but passwords sent to prompts are not.
func (r *runner) logf(level, format string, args ...any) {
	r.res.Log = append(r.res.Log, LogLine{At: time.Now().UTC(), Level: level, Message: fmt.Sprintf(format, args...)})
}

// fail records the failure of a step.
func (r *runner) fail(class failure.Class, format string, args ...any) {
	if r.res.FailureClass == "" {
		r.res.FailureClass = class
		r.res.Message = fmt.Sprintf(format, args...)
		r.logf("error", "backup failed: %s: %s", class, r.res.Message)
	}
}

func (r *runner) step(name string, start time.Time, ok bool, detail string) {
	d := time.Since(start)
	r.res.Steps = append(r.res.Steps, Step{Name: name, Duration: Duration(d), OK: ok, Detail: detail})
	if detail != "" {
		detail = ": " + detail
	}
	if ok {
		r.logf("info", "step %q done in %s%s", name, d.Round(time.Millisecond), detail)
	} else {
		r.logf("error", "step %q failed after %s%s", name, d.Round(time.Millisecond), detail)
	}
	r.current = ""
	r.report()
}

func (r *runner) run(ctx context.Context) {
	tpl, err := templates.Parse([]byte(r.job.TemplateYAML), "job")
	if err != nil {
		r.fail(failure.Internal, "template %s is invalid: %v", r.job.Template, err)
		return
	}
	r.tpl = tpl
	r.logf("info", "backing up %s at %s with template %s (connect timeout %s, command timeout %s)",
		r.job.Device, r.job.Address, r.job.Template, time.Duration(r.job.ConnectTimeout), time.Duration(r.job.CommandTimeout))
	if len(r.job.Credentials) == 0 {
		r.fail(failure.AuthFailed, "the access profile has no credentials")
		return
	}
	protocols := r.job.Protocols
	if len(protocols) == 0 {
		protocols = []string{ProtocolSSH}
	}
	for i, proto := range protocols {
		if i > 0 {
			r.logf("warn", "%s did not connect (%s: %s); falling back to %s", protocolName(protocols[i-1]), r.res.FailureClass, r.res.Message, protocolName(proto))
			r.res.FailureClass, r.res.Message = "", ""
		}
		switch proto {
		case ProtocolSSH:
			r.runSSH(ctx)
		case ProtocolTelnet:
			r.runTelnet(ctx)
		default:
			r.fail(failure.Internal, "unknown protocol %q", proto)
			return
		}
		// Fall back only when the protocol itself was unavailable, never
		// after a login was refused or a command failed.
		if r.res.CredentialUsed != "" || !fallbackClass(r.res.FailureClass) {
			break
		}
	}
	if r.res.FailureClass == "" {
		r.logf("info", "collected %d command outputs", len(r.res.Outputs))
	}
}

// fallbackClass reports failures that mean a protocol is not available on
// the device, so the next protocol may still work.
func fallbackClass(c failure.Class) bool {
	return c == failure.Unreachable || c == failure.ConnectTimeout || c == failure.SSHNegotiation
}

func protocolName(p string) string {
	if p == ProtocolTelnet {
		return "Telnet"
	}
	return "SSH"
}

func (r *runner) runSSH(ctx context.Context) {
	client, cred := r.connect(ctx)
	if client == nil {
		return
	}
	defer func() {
		_ = client.Close()
		r.logf("info", "disconnected")
	}()
	r.res.CredentialUsed = cred.Name
	r.shell(ctx, client, cred)
}

func (r *runner) timeouts() (connect, command time.Duration) {
	connect, command = time.Duration(r.job.ConnectTimeout), time.Duration(r.job.CommandTimeout)
	if connect <= 0 {
		connect = 15 * time.Second
	}
	if command <= 0 {
		command = 2 * time.Minute
	}
	return
}

// connect dials and authenticates, trying each credential in order.
func (r *runner) connect(ctx context.Context) (*ssh.Client, Credential) {
	connectTimeout, _ := r.timeouts()
	addr := net.JoinHostPort(r.job.Address, strconv.Itoa(r.job.Port))

	start := time.Now()
	r.begin("connect")
	r.logf("info", "using SSH on port %d", r.job.Port)
	var authFailures []string
	for i, cred := range r.job.Credentials {
		r.logf("info", "connecting to %s", addr)
		dialStart := time.Now()
		conn, err := (&net.Dialer{Timeout: connectTimeout}).DialContext(ctx, "tcp", addr)
		if err != nil {
			class, msg := classifyDial(err, "SSH")
			r.step("connect", start, false, msg)
			r.fail(class, "%s: %s", addr, msg)
			return nil, Credential{}
		}
		cfg, err := r.clientConfig(cred, connectTimeout)
		if err != nil {
			_ = conn.Close()
			authFailures = append(authFailures, fmt.Sprintf("%s: %v", cred.Name, err))
			continue
		}
		r.logf("info", "TCP connected in %s; trying credential %d of %d: %s (user %s, %s)",
			time.Since(dialStart).Round(time.Millisecond), i+1, len(r.job.Credentials), cred.Name, cred.Username, authKinds(cred))
		_ = conn.SetDeadline(time.Now().Add(connectTimeout))
		c, chans, reqs, err := ssh.NewClientConn(conn, addr, cfg)
		if err != nil {
			_ = conn.Close()
			if isAuthError(err) {
				r.logf("warn", "credential %s was rejected by the device", cred.Name)
				authFailures = append(authFailures, fmt.Sprintf("%s (user %s): rejected", cred.Name, cred.Username))
				continue
			}
			class, msg := classifyHandshake(err)
			r.step("connect", start, false, msg)
			r.fail(class, "%s", msg)
			return nil, Credential{}
		}
		_ = conn.SetDeadline(time.Time{})
		r.logf("info", "SSH session established: server %q, host key %s", string(c.ServerVersion()), r.hostKeyNote)
		r.step("connect", start, true, fmt.Sprintf("logged in as %s with credential %s", cred.Username, cred.Name))
		return ssh.NewClient(c, chans, reqs), cred
	}
	r.step("connect", start, false, "authentication failed")
	r.fail(failure.AuthFailed, "every credential was rejected: %s", strings.Join(authFailures, "; "))
	return nil, Credential{}
}

func authKinds(c Credential) string {
	var k []string
	if c.PrivateKey != "" {
		k = append(k, "key")
	}
	if c.Password != "" {
		k = append(k, "password")
	}
	if len(k) == 0 {
		return "no secret"
	}
	return strings.Join(k, " and ")
}

func (r *runner) clientConfig(cred Credential, timeout time.Duration) (*ssh.ClientConfig, error) {
	var auths []ssh.AuthMethod
	if cred.PrivateKey != "" {
		var signer ssh.Signer
		var err error
		if cred.PrivateKeyPassphrase != "" {
			signer, err = ssh.ParsePrivateKeyWithPassphrase([]byte(cred.PrivateKey), []byte(cred.PrivateKeyPassphrase))
		} else {
			signer, err = ssh.ParsePrivateKey([]byte(cred.PrivateKey))
		}
		if err != nil {
			return nil, fmt.Errorf("cannot read the private key: %w", err)
		}
		auths = append(auths, ssh.PublicKeys(signer))
	}
	if cred.Password != "" {
		pw := cred.Password
		auths = append(auths, ssh.Password(pw), ssh.KeyboardInteractive(func(_, _ string, questions []string, _ []bool) ([]string, error) {
			answers := make([]string, len(questions))
			for i := range answers {
				answers[i] = pw
			}
			return answers, nil
		}))
	}
	cfg := &ssh.ClientConfig{
		User:            cred.Username,
		Auth:            auths,
		Timeout:         timeout,
		HostKeyCallback: r.checkHostKey,
		ClientVersion:   "SSH-2.0-Netrove",
	}
	if r.job.LegacyAlgorithms {
		cfg.KeyExchanges = append(ssh.SupportedAlgorithms().KeyExchanges, ssh.InsecureAlgorithms().KeyExchanges...)
		cfg.Ciphers = append(ssh.SupportedAlgorithms().Ciphers, ssh.InsecureAlgorithms().Ciphers...)
		cfg.MACs = append(ssh.SupportedAlgorithms().MACs, ssh.InsecureAlgorithms().MACs...)
		cfg.HostKeyAlgorithms = append(ssh.SupportedAlgorithms().HostKeys, ssh.InsecureAlgorithms().HostKeys...)
	}
	return cfg, nil
}

var errHostKeyChanged = errors.New("host key changed")

// checkHostKey trusts the key on first use and then requires the same key.
func (r *runner) checkHostKey(_ string, _ net.Addr, key ssh.PublicKey) error {
	seen := strings.TrimSpace(string(ssh.MarshalAuthorizedKey(key)))
	r.res.HostKey = seen
	fp := ssh.FingerprintSHA256(key)
	switch {
	case r.job.HostKey == "":
		r.hostKeyNote = fp + " (first contact, now trusted)"
	case r.job.HostKey != seen:
		r.logf("error", "host key %s %s differs from the trusted key; refusing to connect", key.Type(), fp)
		return errHostKeyChanged
	default:
		r.hostKeyNote = fp + " (matches the trusted key)"
	}
	return nil
}

func isAuthError(err error) bool {
	return strings.Contains(err.Error(), "unable to authenticate") || strings.Contains(err.Error(), "no supported methods remain")
}

func classifyDial(err error, proto string) (failure.Class, string) {
	var ne net.Error
	switch {
	case errors.As(err, &ne) && ne.Timeout():
		return failure.ConnectTimeout, "TCP connection timed out"
	case errors.Is(err, syscall.ECONNREFUSED):
		return failure.Unreachable, "connection refused; is " + proto + " enabled on this port?"
	case errors.Is(err, syscall.EHOSTUNREACH), errors.Is(err, syscall.ENETUNREACH):
		return failure.Unreachable, "no route to host"
	}
	var dnsErr *net.DNSError
	if errors.As(err, &dnsErr) {
		return failure.Unreachable, "cannot resolve " + dnsErr.Name
	}
	return failure.Unreachable, err.Error()
}

func classifyHandshake(err error) (failure.Class, string) {
	msg := err.Error()
	var ne net.Error
	switch {
	case errors.Is(err, errHostKeyChanged):
		return failure.SSHNegotiation, "the device's SSH host key changed since the last backup; if the device was replaced, reset its host key"
	case strings.Contains(msg, "no common algorithm"):
		return failure.SSHNegotiation, "no common SSH algorithm (" + msg + "); enable legacyAlgorithms in the access profile for old devices"
	case errors.As(err, &ne) && ne.Timeout(), errors.Is(err, os.ErrDeadlineExceeded):
		return failure.ConnectTimeout, "SSH handshake timed out"
	case errors.Is(err, syscall.ECONNRESET), strings.Contains(msg, "EOF"):
		return failure.Unreachable, "the device closed the connection during the SSH handshake; it may limit SSH sessions or source addresses"
	}
	return failure.SSHNegotiation, msg
}

// shell opens an interactive session and runs the template.
func (r *runner) shell(ctx context.Context, client *ssh.Client, cred Credential) {
	_, cmdTimeout := r.timeouts()
	start := time.Now()
	r.begin("open shell")
	sess, err := client.NewSession()
	if err != nil {
		r.step("open shell", start, false, err.Error())
		r.fail(failure.SSHNegotiation, "cannot open an SSH session: %v", err)
		return
	}
	defer sess.Close()
	modes := ssh.TerminalModes{ssh.ECHO: 1, ssh.TTY_OP_ISPEED: 115200, ssh.TTY_OP_OSPEED: 115200}
	if err := sess.RequestPty("vt100", 0, 511, modes); err != nil {
		r.step("open shell", start, false, err.Error())
		r.fail(failure.SSHNegotiation, "the device refused a terminal: %v", err)
		return
	}
	stdin, err := sess.StdinPipe()
	if err != nil {
		r.fail(failure.Internal, "%v", err)
		return
	}
	stdout, err := sess.StdoutPipe()
	if err != nil {
		r.fail(failure.Internal, "%v", err)
		return
	}
	if err := sess.Shell(); err != nil {
		r.step("open shell", start, false, err.Error())
		r.fail(failure.SSHNegotiation, "the device refused a shell: %v", err)
		return
	}
	term := newTerminal(stdout, stdin)
	r.logf("info", "shell opened; waiting for a prompt matching %q", r.tpl.Spec.Prompt)

	text, _, err := term.waitFor(ctx, cmdTimeout, r.tpl.Prompt())
	if err != nil {
		r.promptFailure("wait for prompt", start, text, err)
		return
	}
	r.step("wait for prompt", start, true, "prompt: "+lastLine(text))
	r.interact(ctx, term, cred, text)
}

// interact runs the template on a terminal that shows a prompt; text is
// the output that ended with that prompt.
func (r *runner) interact(ctx context.Context, term *terminal, cred Credential, text string) {
	_, cmdTimeout := r.timeouts()
	prompt := r.tpl.Prompt()

	if enable := r.tpl.EnableWhen(); enable != nil && enable.MatchString(lastLine(text)) {
		if !r.enable(ctx, term, cred, cmdTimeout) {
			return
		}
	}

	for _, cmd := range r.tpl.Spec.Setup {
		start := time.Now()
		r.begin(cmd)
		r.logf("info", "sending setup command: %s", cmd)
		if err := term.send(cmd); err != nil {
			r.fail(failure.Unreachable, "the connection dropped: %v", err)
			return
		}
		text, _, err := term.waitFor(ctx, cmdTimeout, prompt)
		if err != nil {
			r.promptFailure(cmd, start, text, err)
			return
		}
		r.step(cmd, start, true, "")
	}

	outputs := make([]string, 0, len(r.tpl.Spec.Commands))
	for _, cmd := range r.tpl.Spec.Commands {
		start := time.Now()
		r.begin(cmd.Run)
		r.logf("info", "sending command: %s", cmd.Run)
		pagesBefore := term.pages
		if err := term.send(cmd.Run); err != nil {
			r.fail(failure.Unreachable, "the connection dropped: %v", err)
			return
		}
		text, _, err := term.waitFor(ctx, cmdTimeout, prompt)
		if err != nil {
			r.promptFailure(cmd.Run, start, text, err)
			return
		}
		out := commandOutput(text)
		if class, match, bad := r.tpl.CheckError(out); bad {
			r.step(cmd.Run, start, false, match)
			r.fail(class, "%q failed: %s", cmd.Run, strings.TrimSpace(match))
			return
		}
		detail := fmt.Sprintf("%d bytes, %d lines", len(out), strings.Count(out, "\n")+1)
		if p := term.pages - pagesBefore; p > 0 {
			detail += fmt.Sprintf(", answered %d pager prompts", p)
		}
		r.step(cmd.Run, start, true, detail)
		outputs = append(outputs, out)
	}
	r.res.Outputs = outputs
	if r.tpl.Spec.Exit != "" {
		r.logf("info", "sending exit command: %s", r.tpl.Spec.Exit)
		_ = term.send(r.tpl.Spec.Exit)
	}
}

func (r *runner) enable(ctx context.Context, term *terminal, cred Credential, timeout time.Duration) bool {
	start := time.Now()
	r.begin("enable")
	r.logf("info", "entering privileged mode: sending %q", r.tpl.Spec.Enable.Send)
	prompt := r.tpl.Prompt()
	if err := term.send(r.tpl.Spec.Enable.Send); err != nil {
		r.fail(failure.Unreachable, "the connection dropped: %v", err)
		return false
	}
	text, which, err := term.waitFor(ctx, timeout, prompt, r.tpl.EnablePasswordPrompt())
	if err != nil {
		r.promptFailure("enable", start, text, err)
		return false
	}
	sentPassword := which == 1
	if which == 1 {
		if cred.EnablePassword == "" {
			r.step("enable", start, false, "enable password requested")
			r.fail(failure.AuthFailed, "the device asked for an enable password, but credential %s has none", cred.Name)
			return false
		}
		r.logf("info", "device asked for the enable password; sending the one from credential %s", cred.Name)
		if err := term.send(cred.EnablePassword); err != nil {
			r.fail(failure.Unreachable, "the connection dropped: %v", err)
			return false
		}
		text, which, err = term.waitFor(ctx, timeout, prompt, r.tpl.EnablePasswordPrompt())
		if err != nil || which == 1 {
			r.step("enable", start, false, "enable password rejected")
			r.fail(failure.AuthFailed, "the device rejected the enable password of credential %s", cred.Name)
			return false
		}
	}
	if r.tpl.EnableWhen().MatchString(lastLine(text)) {
		r.step("enable", start, false, "still unprivileged: "+lastLine(text))
		if sentPassword {
			r.fail(failure.AuthFailed, "the device rejected the enable password of credential %s", cred.Name)
			return false
		}
		r.fail(failure.AuthFailed, "enable did not reach privileged mode (prompt %q)", lastLine(text))
		return false
	}
	r.step("enable", start, true, "prompt: "+lastLine(text))
	return true
}

func (r *runner) promptFailure(step string, start time.Time, text string, err error) {
	tail := lastLine(text)
	if len(tail) > 120 {
		tail = tail[len(tail)-120:]
	}
	switch {
	case errors.Is(err, errClosed):
		r.step(step, start, false, "connection closed")
		if class, match, bad := r.tpl.CheckError(text); bad {
			r.fail(class, "%s", strings.TrimSpace(match))
			return
		}
		r.fail(failure.Unreachable, "the device closed the session during %q", step)
	case errors.Is(err, context.DeadlineExceeded):
		r.step(step, start, false, "timed out; last line: "+tail)
		r.fail(failure.PromptTimeout, "no prompt matching %q after %q; the last line was %q. Check the template or raise commandTimeoutSeconds",
			r.tpl.Spec.Prompt, step, tail)
	case errors.Is(err, context.Canceled):
		r.step(step, start, false, "cancelled")
		r.fail(failure.Internal, "the run was cancelled")
	default:
		r.step(step, start, false, err.Error())
		r.fail(failure.Unreachable, "%s: %v", step, err)
	}
}
