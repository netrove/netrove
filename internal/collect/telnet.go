package collect

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"net"
	"regexp"
	"strconv"
	"sync"
	"time"

	"github.com/netrove/netrove/internal/failure"
)

// Telnet protocol bytes (RFC 854 and friends).
const (
	tnIAC  = 255
	tnDONT = 254
	tnDO   = 253
	tnWONT = 252
	tnWILL = 251
	tnSB   = 250
	tnSE   = 240

	optEcho  = 1
	optSGA   = 3
	optTType = 24
	optNAWS  = 31
)

// telnetConn strips Telnet commands from what the device sends, answers
// option negotiation, and escapes what we send. It agrees to the device
// echoing and suppressing go-ahead, reports a VT100 terminal 500 columns
// wide with no fixed height, and refuses every other option.
type telnetConn struct {
	c net.Conn
	r *bufio.Reader

	wmu     sync.Mutex
	replied map[[2]byte]bool
}

func newTelnetConn(c net.Conn) *telnetConn {
	return &telnetConn{c: c, r: bufio.NewReader(c), replied: map[[2]byte]bool{}}
}

// Read returns device output without Telnet commands. It blocks for the
// first byte only, then returns what is already buffered.
func (t *telnetConn) Read(p []byte) (int, error) {
	n := 0
	for n < len(p) {
		if n > 0 && t.r.Buffered() == 0 {
			break
		}
		b, err := t.r.ReadByte()
		if err != nil {
			return n, err
		}
		switch b {
		case tnIAC:
			data, isData, err := t.command()
			if err != nil {
				return n, err
			}
			if isData {
				p[n] = data
				n++
			}
		case 0: // CR NUL means a bare carriage return
		default:
			p[n] = b
			n++
		}
	}
	return n, nil
}

// command handles the bytes after an IAC. An escaped 0xFF is data.
func (t *telnetConn) command() (byte, bool, error) {
	cmd, err := t.r.ReadByte()
	if err != nil {
		return 0, false, err
	}
	switch cmd {
	case tnIAC:
		return tnIAC, true, nil
	case tnDO, tnDONT, tnWILL, tnWONT:
		opt, err := t.r.ReadByte()
		if err != nil {
			return 0, false, err
		}
		return 0, false, t.negotiate(cmd, opt)
	case tnSB:
		var body []byte
		for {
			b, err := t.r.ReadByte()
			if err != nil {
				return 0, false, err
			}
			if b == tnIAC {
				next, err := t.r.ReadByte()
				if err != nil {
					return 0, false, err
				}
				if next == tnSE {
					break
				}
				b = next
			}
			body = append(body, b)
		}
		// TTYPE SEND: answer with our terminal type.
		if len(body) >= 2 && body[0] == optTType && body[1] == 1 {
			return 0, false, t.raw(append(append([]byte{tnIAC, tnSB, optTType, 0}, "VT100"...), tnIAC, tnSE))
		}
	}
	return 0, false, nil // NOP, GA and the like
}

func (t *telnetConn) negotiate(cmd, opt byte) error {
	var reply byte
	switch cmd {
	case tnWILL:
		reply = tnDONT
		if opt == optEcho || opt == optSGA {
			reply = tnDO
		}
	case tnDO:
		reply = tnWONT
		if opt == optSGA || opt == optTType || opt == optNAWS {
			reply = tnWILL
		}
	default:
		return nil // DONT and WONT need no answer
	}
	// Answer each request once, so two endpoints cannot loop.
	key := [2]byte{cmd, opt}
	if t.replied[key] {
		return nil
	}
	t.replied[key] = true
	if err := t.raw([]byte{tnIAC, reply, opt}); err != nil {
		return err
	}
	if cmd == tnDO && opt == optNAWS {
		// 500 columns (0x01F4), height 0 meaning "no fixed height".
		return t.raw([]byte{tnIAC, tnSB, optNAWS, 0x01, 0xF4, 0, 0, tnIAC, tnSE})
	}
	return nil
}

func (t *telnetConn) raw(b []byte) error {
	t.wmu.Lock()
	defer t.wmu.Unlock()
	_, err := t.c.Write(b)
	return err
}

// Write sends text, escaping 0xFF and ending lines with CR LF.
func (t *telnetConn) Write(p []byte) (int, error) {
	out := make([]byte, 0, len(p)+8)
	for _, b := range p {
		switch b {
		case tnIAC:
			out = append(out, tnIAC, tnIAC)
		case '\n':
			out = append(out, '\r', '\n')
		default:
			out = append(out, b)
		}
	}
	if err := t.raw(out); err != nil {
		return 0, err
	}
	return len(p), nil
}

// Login prompts most devices print on Telnet.
var (
	telnetUserRE = regexp.MustCompile(`(?i)(user ?name|login|user)\s*:\s*$`)
	telnetPassRE = regexp.MustCompile(`(?i)pass(word|code)?\s*:\s*$`)
)

// errLoginRejected means the device refused the credential.
var errLoginRejected = errors.New("login rejected")

func (r *runner) runTelnet(ctx context.Context) {
	connectTimeout, _ := r.timeouts()
	port := r.job.Port
	if r.job.TelnetPort != 0 {
		port = r.job.TelnetPort
	}
	addr := net.JoinHostPort(r.job.Address, strconv.Itoa(port))
	start := time.Now()
	r.begin("login")
	r.logf("warn", "using Telnet on port %d; Telnet sends usernames and passwords unencrypted", port)

	var rejected []string
	for i, cred := range r.job.Credentials {
		r.logf("info", "connecting to %s", addr)
		dialStart := time.Now()
		conn, err := (&net.Dialer{Timeout: connectTimeout}).DialContext(ctx, "tcp", addr)
		if err != nil {
			class, msg := classifyDial(err, "Telnet")
			r.step("login", start, false, msg)
			r.fail(class, "%s: %s", addr, msg)
			return
		}
		r.logf("info", "TCP connected in %s; trying credential %d of %d: %s (user %s)",
			time.Since(dialStart).Round(time.Millisecond), i+1, len(r.job.Credentials), cred.Name, cred.Username)
		tc := newTelnetConn(conn)
		term := newTerminal(tc, tc)
		text, err := r.telnetLogin(ctx, term, cred, connectTimeout)
		if errors.Is(err, errLoginRejected) {
			_ = conn.Close()
			r.logf("warn", "credential %s was rejected by the device", cred.Name)
			rejected = append(rejected, fmt.Sprintf("%s (user %s): rejected", cred.Name, cred.Username))
			continue
		}
		if err != nil {
			_ = conn.Close()
			r.promptFailure("login", start, text, err)
			return
		}
		r.res.CredentialUsed = cred.Name
		r.step("login", start, true, fmt.Sprintf("logged in over Telnet as %s with credential %s; prompt: %s", cred.Username, cred.Name, lastLine(text)))
		r.interact(ctx, term, cred, text)
		_ = conn.Close()
		r.logf("info", "disconnected")
		return
	}
	r.step("login", start, false, "authentication failed")
	r.fail(failure.AuthFailed, "every credential was rejected: %s", joinOr(rejected))
}

// telnetLogin answers the username and password prompts until the shell
// prompt appears. A second request for either means the login failed.
func (r *runner) telnetLogin(ctx context.Context, term *terminal, cred Credential, timeout time.Duration) (string, error) {
	sentUser, sentPass := false, false
	for {
		text, which, err := term.waitFor(ctx, timeout, r.tpl.Prompt(), telnetUserRE, telnetPassRE)
		if err != nil {
			if sentPass && errors.Is(err, errClosed) {
				return text, errLoginRejected
			}
			if !sentUser && !sentPass && errors.Is(err, context.DeadlineExceeded) {
				r.logf("error", "no login prompt; the last line was %q", lastLine(text))
			}
			return text, err
		}
		switch which {
		case 0:
			if !sentUser && !sentPass {
				r.logf("info", "the device did not ask for a login")
			}
			return text, nil
		case 1:
			if sentUser {
				return text, errLoginRejected
			}
			r.logf("info", "device asked for a username (%q); sending %s", lastLine(text), cred.Username)
			if err := term.send(cred.Username); err != nil {
				return text, err
			}
			sentUser = true
		case 2:
			if sentPass {
				return text, errLoginRejected
			}
			if cred.Password == "" {
				r.logf("warn", "device asked for a password, but credential %s has none", cred.Name)
				return text, errLoginRejected
			}
			r.logf("info", "device asked for a password; sending the one from credential %s", cred.Name)
			if err := term.send(cred.Password); err != nil {
				return text, err
			}
			sentPass = true
		}
	}
}

func joinOr(s []string) string {
	if len(s) == 0 {
		return "no credential has a password"
	}
	out := s[0]
	for _, x := range s[1:] {
		out += "; " + x
	}
	return out
}
