// Package fakedevice is an SSH server that behaves like a network device's
// CLI, for testing collectors without real hardware. It echoes input,
// prints a prompt, supports enable mode, paging and canned command output.
package fakedevice

import (
	"crypto/ed25519"
	"crypto/rand"
	"fmt"
	"io"
	"net"
	"strings"
	"sync"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"
)

// Device configures the fake device.
type Device struct {
	Hostname string
	// Users maps usernames to passwords.
	Users map[string]string
	// EnablePassword, when set, starts sessions in user mode (">") and
	// requires "enable" with this password to reach "#".
	EnablePassword string
	// Commands maps a command line to its output (lines separated by \n).
	Commands map[string]string
	// Paging prints a --More-- prompt every this many lines until
	// "terminal length 0" is sent. Zero disables paging.
	Paging int
	// Delay is added before every command's output.
	Delay time.Duration
	// Hang lists commands that never return a prompt.
	Hang map[string]bool
	// Banner is printed before the first prompt.
	Banner string
	// LegacyOnly offers only diffie-hellman-group1-sha1 key exchange.
	LegacyOnly bool
}

// Server is a running fake device.
type Server struct {
	Addr string
	Port int
	dev  Device
	ln   net.Listener
	cfg  *ssh.ServerConfig

	mu       sync.Mutex
	commands []string
}

// Start runs the device on 127.0.0.1 until the test ends.
func Start(t testing.TB, dev Device) *Server {
	t.Helper()
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	signer, err := ssh.NewSignerFromKey(priv)
	if err != nil {
		t.Fatal(err)
	}
	s := &Server{dev: dev}
	s.cfg = &ssh.ServerConfig{
		PasswordCallback: func(c ssh.ConnMetadata, pw []byte) (*ssh.Permissions, error) {
			if want, ok := dev.Users[c.User()]; ok && want == string(pw) {
				return nil, nil
			}
			return nil, fmt.Errorf("denied")
		},
		ServerVersion: "SSH-2.0-Cisco-1.25",
	}
	if dev.LegacyOnly {
		s.cfg.KeyExchanges = []string{"diffie-hellman-group1-sha1"}
	}
	s.cfg.AddHostKey(signer)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	s.ln = ln
	s.Addr = "127.0.0.1"
	s.Port = ln.Addr().(*net.TCPAddr).Port
	t.Cleanup(func() { _ = ln.Close() })
	go s.serve()
	return s
}

// Commands returns every command line the device received.
func (s *Server) Commands() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.commands...)
}

func (s *Server) serve() {
	for {
		conn, err := s.ln.Accept()
		if err != nil {
			return
		}
		go s.handle(conn)
	}
}

func (s *Server) handle(conn net.Conn) {
	defer conn.Close()
	_, chans, reqs, err := ssh.NewServerConn(conn, s.cfg)
	if err != nil {
		return
	}
	go ssh.DiscardRequests(reqs)
	for nc := range chans {
		if nc.ChannelType() != "session" {
			_ = nc.Reject(ssh.UnknownChannelType, "no")
			continue
		}
		ch, reqs, err := nc.Accept()
		if err != nil {
			return
		}
		go func() {
			for req := range reqs {
				_ = req.Reply(req.Type == "pty-req" || req.Type == "shell", nil)
				if req.Type == "shell" {
					go s.cli(ch)
				}
			}
		}()
	}
}

// cli emulates the command line on one session.
func (s *Server) cli(ch ssh.Channel) {
	defer ch.Close()
	privileged := s.dev.EnablePassword == ""
	paging := s.dev.Paging
	prompt := func() string {
		if privileged {
			return s.dev.Hostname + "#"
		}
		return s.dev.Hostname + ">"
	}
	if s.dev.Banner != "" {
		_, _ = io.WriteString(ch, s.dev.Banner+"\r\n")
	}
	_, _ = io.WriteString(ch, "\r\n"+prompt())
	lines := newLineReader(ch)
	for {
		line, ok := lines.next(ch)
		if !ok {
			return
		}
		cmd := strings.TrimSpace(line)
		s.mu.Lock()
		s.commands = append(s.commands, cmd)
		s.mu.Unlock()
		switch {
		case cmd == "":
		case cmd == "exit" || cmd == "quit":
			return
		case cmd == "enable":
			_, _ = io.WriteString(ch, "Password: ")
			pw, ok := lines.next(nil) // no echo for passwords
			if !ok {
				return
			}
			if strings.TrimSpace(pw) == s.dev.EnablePassword {
				privileged = true
			} else {
				_, _ = io.WriteString(ch, "\r\n% Bad secrets\r\n")
			}
		case strings.HasPrefix(cmd, "terminal length 0"):
			paging = 0
		case s.dev.Hang[cmd]:
			select {} //nolint:staticcheck // block forever, like a stuck device
		default:
			out, known := s.dev.Commands[cmd]
			if !known {
				out = "                 ^\n% Invalid input detected at '^' marker."
			}
			time.Sleep(s.dev.Delay)
			if !s.write(ch, lines, out, paging) {
				return
			}
		}
		_, _ = io.WriteString(ch, "\r\n"+prompt())
	}
}

// write prints output, pausing at a --More-- prompt every paging lines.
func (s *Server) write(ch ssh.Channel, lines *lineReader, out string, paging int) bool {
	for i, l := range strings.Split(out, "\n") {
		if paging > 0 && i > 0 && i%paging == 0 {
			_, _ = io.WriteString(ch, " --More-- ")
			if _, ok := lines.key(); !ok {
				return false
			}
			_, _ = io.WriteString(ch, "\b\b\b\b\b\b\b\b\b\b          \b\b\b\b\b\b\b\b\b\b")
		}
		_, _ = io.WriteString(ch, "\r\n"+l)
	}
	return true
}

type lineReader struct {
	r   io.Reader
	buf []byte
}

func newLineReader(r io.Reader) *lineReader { return &lineReader{r: r} }

// next reads a line, echoing it to echo when non-nil.
func (l *lineReader) next(echo io.Writer) (string, bool) {
	var line []byte
	for {
		b, ok := l.key()
		if !ok {
			return "", false
		}
		if b == '\r' || b == '\n' {
			if b == '\r' {
				l.skipLF()
			}
			return string(line), true
		}
		line = append(line, b)
		if echo != nil {
			_, _ = echo.Write([]byte{b})
		}
	}
}

func (l *lineReader) key() (byte, bool) {
	if len(l.buf) == 0 {
		b := make([]byte, 1024)
		n, err := l.r.Read(b)
		if err != nil || n == 0 {
			return 0, false
		}
		l.buf = b[:n]
	}
	c := l.buf[0]
	l.buf = l.buf[1:]
	return c, true
}

func (l *lineReader) skipLF() {
	if len(l.buf) > 0 && l.buf[0] == '\n' {
		l.buf = l.buf[1:]
	}
}
