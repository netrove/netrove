package tlsutil

import (
	"crypto/x509"
	"testing"
)

func TestLoadCreatesAndReusesSelfSigned(t *testing.T) {
	dir := t.TempDir()
	cfg, self, err := Load("", "", dir)
	if err != nil {
		t.Fatal(err)
	}
	if !self {
		t.Fatal("want self-signed")
	}
	first := cfg.Certificates[0].Certificate[0]
	cfg2, _, err := Load("", "", dir)
	if err != nil {
		t.Fatal(err)
	}
	if string(cfg2.Certificates[0].Certificate[0]) != string(first) {
		t.Fatal("certificate was regenerated instead of reused")
	}
	leaf, err := x509.ParseCertificate(first)
	if err != nil {
		t.Fatal(err)
	}
	if err := leaf.VerifyHostname("localhost"); err != nil {
		t.Fatal(err)
	}
}

func TestLoadRequiresBothFiles(t *testing.T) {
	if _, _, err := Load("cert.pem", "", t.TempDir()); err == nil {
		t.Fatal("want error when only the certificate is given")
	}
}
