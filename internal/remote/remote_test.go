package remote

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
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

func TestConnectionErrorsExplainWhatToCheck(t *testing.T) {
	srv := httptest.NewServer(http.NotFoundHandler())
	closed := srv.URL
	srv.Close()
	_, err := Register(context.Background(), closed, "nrvj_x", "c1", "", false)
	var ce *ConnError
	if !errors.As(err, &ce) || !strings.Contains(ce.Hint, "nothing accepts connections") || !strings.Contains(ce.Hint, "points at this host itself") {
		t.Fatalf("refused: %v", err)
	}
	if os.Getenv("HTTPS_PROXY") != "" || os.Getenv("https_proxy") != "" {
		t.Skip("name resolution goes through the HTTPS proxy")
	}
	_, err = Register(context.Background(), "https://netrove.invalid:8443", "nrvj_x", "c1", "", false)
	if !errors.As(err, &ce) || !strings.Contains(ce.Hint, "cannot resolve netrove.invalid") || strings.Contains(ce.Hint, "this host itself") {
		t.Fatalf("dns: %v", err)
	}
}
