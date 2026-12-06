package secrets

import (
	"bytes"
	"errors"
	"strings"
	"testing"
)

func TestSealOpen(t *testing.T) {
	key := bytes.Repeat([]byte{7}, KeyLen)
	b, err := New(key)
	if err != nil {
		t.Fatal(err)
	}
	ct, err := b.Seal("s3cret", "credential:a:password")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(ct, "s3cret") {
		t.Fatal("ciphertext contains the plaintext")
	}
	if pt, err := b.Open(ct, "credential:a:password"); err != nil || pt != "s3cret" {
		t.Fatalf("Open = %q, %v", pt, err)
	}
	if _, err := b.Open(ct, "credential:b:password"); err == nil {
		t.Fatal("ciphertext opened under a different context")
	}
	other, _ := New(bytes.Repeat([]byte{8}, KeyLen))
	if _, err := other.Open(ct, "credential:a:password"); !errors.Is(err, ErrWrongKey) {
		t.Fatalf("wrong key: %v", err)
	}
}

func TestLoadOrCreateKey(t *testing.T) {
	dir := t.TempDir()
	k1, created, err := LoadOrCreateKey("", dir)
	if err != nil || !created || len(k1) != KeyLen {
		t.Fatalf("first load: %v %v", created, err)
	}
	k2, created, err := LoadOrCreateKey("", dir)
	if err != nil || created || !bytes.Equal(k1, k2) {
		t.Fatalf("second load: %v %v", created, err)
	}
	if _, _, err := LoadOrCreateKey("not base64!", dir); err == nil {
		t.Fatal("accepted an invalid NETROVE_MASTER_KEY")
	}
}
