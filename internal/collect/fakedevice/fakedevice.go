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
	// Output, when set, produces command output instead of Commands; ok
	// false means an unknown command.
	Output func(cmd string) (string, bool)
	// OnCommand, when set, is called with every command line received.
	OnCommand func(cmd string)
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
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	s, err := Serve(ln, dev, nil)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

// Serve runs the device as an SSH server on ln until ln is closed. The host
// key is hostKey, or a new one when nil.
func Serve(ln net.Listener, dev Device, hostKey ssh.Signer) (*Server, error) {
	if hostKey == nil {
		_, priv, err := ed25519.GenerateKey(rand.Reader)
		if err != nil {
			return nil, err
		}
		if hostKey, err = ssh.NewSignerFromKey(priv); err != nil {
			return nil, err
		}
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
	s.cfg.AddHostKey(hostKey)
	s.ln = ln
	if a, ok := ln.Addr().(*net.TCPAddr); ok {
		s.Addr, s.Port = a.IP.String(), a.Port
	}
	go s.serve()
	return s, nil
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
					go func() {
						defer ch.Close()
						s.cli(ch)
					}()
				}
			}
		}()
	}
}

// cli emulates the command line on one session.
func (s *Server) cli(ch io.ReadWriter) {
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
		if s.dev.OnCommand != nil {
			s.dev.OnCommand(cmd)
		}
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
			if s.dev.Output != nil {
				out, known = s.dev.Output(cmd)
			}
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
func (s *Server) write(ch io.Writer, lines *lineReader, out string, paging int) bool {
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

// StartTelnet runs the device as a Telnet server on 127.0.0.1 until the
// test ends. See ServeTelnet.
func StartTelnet(t testing.TB, dev Device) *Server {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	return ServeTelnet(ln, dev)
}

// ServeTelnet runs the device as a Telnet server on ln until ln is closed.
// It negotiates options like Cisco IOS, then asks for a username and
// password (only a password when Users has one entry with an empty name),
// allowing three attempts per connection.
func ServeTelnet(ln net.Listener, dev Device) *Server {
	s := &Server{dev: dev, ln: ln}
	if a, ok := ln.Addr().(*net.TCPAddr); ok {
		s.Addr, s.Port = a.IP.String(), a.Port
	}
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go s.telnetSession(conn)
		}
	}()
	return s
}

func (s *Server) telnetSession(conn net.Conn) {
	defer conn.Close()
	// IAC WILL ECHO, IAC WILL SGA, IAC DO TTYPE, IAC DO NAWS
	_, _ = conn.Write([]byte{255, 251, 1, 255, 251, 3, 255, 253, 24, 255, 253, 31})
	tc := &telnetServerConn{c: conn}
	if s.dev.Banner != "" {
		_, _ = io.WriteString(tc, s.dev.Banner+"\r\n")
	}
	_, _ = io.WriteString(tc, "\r\nUser Access Verification\r\n")
	lines := newLineReader(tc)
	passwordOnly := len(s.dev.Users) == 1 && s.dev.Users[""] != ""
	for attempt := 0; attempt < 3; attempt++ {
		user := ""
		if !passwordOnly {
			_, _ = io.WriteString(tc, "\r\nUsername: ")
			u, ok := lines.next(tc)
			if !ok {
				return
			}
			user = strings.TrimSpace(u)
		}
		_, _ = io.WriteString(tc, "\r\nPassword: ")
		pw, ok := lines.next(nil)
		if !ok {
			return
		}
		if want, known := s.dev.Users[user]; known && want == strings.TrimSpace(pw) {
			s.cli(tc)
			return
		}
		_, _ = io.WriteString(tc, "\r\n% Authentication failed\r\n")
	}
}

// telnetServerConn drops the client's Telnet commands from its input.
type telnetServerConn struct {
	c  net.Conn
	sb bool // inside a subnegotiation
	st int  // bytes still to skip after IAC
}

func (t *telnetServerConn) Write(p []byte) (int, error) { return t.c.Write(p) }

func (t *telnetServerConn) Read(p []byte) (int, error) {
	for {
		buf := make([]byte, len(p))
		n, err := t.c.Read(buf)
		out := 0
		for i := 0; i < n; i++ {
			b := buf[i]
			switch {
			case t.st == 1: // byte after IAC
				t.st = 0
				switch b {
				case 250:
					t.sb = true
				case 240:
					t.sb = false
				case 251, 252, 253, 254:
					t.st = 2
				}
			case t.st == 2: // option byte
				t.st = 0
			case b == 255:
				t.st = 1
			case t.sb:
			default:
				p[out] = b
				out++
			}
		}
		if out > 0 || err != nil {
			return out, err
		}
	}
}
