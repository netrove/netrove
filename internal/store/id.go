package store

import (
	"crypto/rand"
	"encoding/hex"
	"time"
)

// NewID returns a random 128-bit identifier as 32 hex characters, the form
// every generated primary key uses.
func NewID() string {
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// NewSortableID returns an identifier like NewID whose first 12 hex
// characters are t in milliseconds, so IDs sort by creation time.
func NewSortableID(t time.Time) string {
	b := make([]byte, 16)
	ms := uint64(t.UnixMilli())
	for i := 5; i >= 0; i-- {
		b[i] = byte(ms)
		ms >>= 8
	}
	_, _ = rand.Read(b[6:])
	return hex.EncodeToString(b)
}
