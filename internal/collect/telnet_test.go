package collect

import (
	"bytes"
	"errors"
	"io"
	"net"
	"testing"
	"time"
)

func TestTelnetNegotiation(t *testing.T) {
	client, server := net.Pipe()
	defer client.Close()
	defer server.Close()
	tc := newTelnetConn(client)

	got := make(chan []byte, 1)
	go func() {
		// The client's answers, read while the device keeps talking.
		buf := make([]byte, 0, 64)
		b := make([]byte, 64)
		_ = server.SetReadDeadline(time.Now().Add(2 * time.Second))
		for len(buf) < 3+3+3+9+3+11 {
			n, err := server.Read(b)
			if err != nil {
				break
			}
			buf = append(buf, b[:n]...)
		}
		got <- buf
	}()
	go func() {
		_, _ = server.Write([]byte{
			tnIAC, tnWILL, optEcho, tnIAC, tnWILL, 5, // echo accepted, status refused
			tnIAC, tnDO, optNAWS, tnIAC, tnDO, 39, // NAWS accepted, new-environ refused
			tnIAC, tnSB, optTType, 1, tnIAC, tnSE, // terminal type, please
			'a', tnIAC, tnIAC, 'b', '\r', 0, 'c',
		})
	}()
	data := make([]byte, 0, 8)
	b := make([]byte, 16)
	for len(data) < 5 {
		n, err := tc.Read(b)
		if err != nil && !errors.Is(err, io.EOF) {
			t.Fatal(err)
		}
		data = append(data, b[:n]...)
	}
	if string(data) != "a\xffb\rc" {
		t.Fatalf("data = %q", data)
	}
	want := []byte{
		tnIAC, tnDO, optEcho, tnIAC, tnDONT, 5,
		tnIAC, tnWILL, optNAWS, tnIAC, tnSB, optNAWS, 0x01, 0xF4, 0, 0, tnIAC, tnSE,
		tnIAC, tnWONT, 39,
		tnIAC, tnSB, optTType, 0, 'V', 'T', '1', '0', '0', tnIAC, tnSE,
	}
	if r := <-got; !bytes.Equal(r, want) {
		t.Fatalf("replies\n got %v\nwant %v", r, want)
	}

	go func() { _, _ = tc.Write([]byte("x\xffy\n")) }()
	_ = server.SetReadDeadline(time.Now().Add(2 * time.Second))
	out := make([]byte, 6)
	if _, err := io.ReadFull(server, out); err != nil || string(out) != "x\xff\xffy\r\n" {
		t.Fatalf("sent %q %v", out, err)
	}
}
