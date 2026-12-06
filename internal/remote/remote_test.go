package remote

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestCertificatePinning(t *testing.T) {
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"name":"c1","nodePool":"p","token":"nrvc_x"}`))
	}))
	defer srv.Close()
	sum := sha256.Sum256(srv.Certificate().Raw)
	pin := hex.EncodeToString(sum[:])

	id, err := Register(context.Background(), srv.URL, "nrvj_x", "c1", pin, false)
	if err != nil || id.Token != "nrvc_x" || id.CACertSHA256 != pin {
		t.Fatalf("pinned register: %+v %v", id, err)
	}
	_, err = Register(context.Background(), srv.URL, "nrvj_x", "c1", strings.Repeat("ab", 32), false)
	if err == nil || !strings.Contains(err.Error(), "does not match the pinned") {
		t.Fatalf("wrong pin: %v", err)
	}
	if _, err := Register(context.Background(), srv.URL, "nrvj_x", "c1", "", false); err == nil {
		t.Fatal("an unverified self-signed certificate was accepted")
	}
}
