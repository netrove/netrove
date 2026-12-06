package nodes

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/netrove/netrove/internal/store"
	"github.com/netrove/netrove/internal/store/storetest"
	"github.com/netrove/netrove/internal/validate"
)

func TestJoinRegisterAuthenticateDelete(t *testing.T) {
	storetest.ForEachMigrated(t, func(t *testing.T, db *store.DB) {
		ctx := context.Background()
		s := New(db)
		clock := time.Date(2026, 6, 1, 0, 0, 0, 0, time.UTC)
		s.now = func() time.Time { return clock }

		var v *validate.Errors
		if _, _, err := s.CreateJoinToken(ctx, "Bad Pool", time.Hour, "admin"); !errors.As(err, &v) {
			t.Fatalf("bad pool: %v", err)
		}
		tok, jt, err := s.CreateJoinToken(ctx, "dc-east", time.Hour, "admin")
		if err != nil || jt.NodePool != "dc-east" || len(tok) < 40 {
			t.Fatalf("CreateJoinToken: %v %+v", err, jt)
		}
		if _, _, err := s.Register(ctx, tok, BuiltinName, "", ""); !errors.As(err, &v) {
			t.Fatalf("reserved name: %v", err)
		}
		c, ctok, err := s.Register(ctx, tok, "east-1", "0.1.0", "10.1.1.1")
		if err != nil || c.NodePool != "dc-east" {
			t.Fatalf("Register: %v %+v", err, c)
		}
		if _, _, err := s.Register(ctx, tok, "east-2", "", ""); !errors.Is(err, ErrBadJoinToken) {
			t.Fatalf("reused join token: %v", err)
		}
		tok2, _, _ := s.CreateJoinToken(ctx, "dc-east", time.Hour, "admin")
		if _, _, err := s.Register(ctx, tok2, "east-1", "", ""); !errors.Is(err, ErrExists) {
			t.Fatalf("duplicate name: %v", err)
		}
		clock = clock.Add(2 * time.Hour)
		if _, _, err := s.Register(ctx, tok2, "east-2", "", ""); !errors.Is(err, ErrBadJoinToken) {
			t.Fatalf("expired join token: %v", err)
		}

		got, err := s.Authenticate(ctx, ctok, "0.1.1", "10.1.1.2")
		if err != nil || got.Name != "east-1" || got.Version != "0.1.1" || !got.Online(clock) {
			t.Fatalf("Authenticate: %v %+v", err, got)
		}
		if _, err := s.Authenticate(ctx, "nrvc_nope", "", ""); !errors.Is(err, ErrUnauthenticated) {
			t.Fatalf("unknown token: %v", err)
		}
		list, _ := s.List(ctx)
		if len(list) != 1 || list[0].Address != "10.1.1.2" {
			t.Fatalf("List: %+v", list)
		}
		if err := s.Delete(ctx, "east-1"); err != nil {
			t.Fatal(err)
		}
		if _, err := s.Authenticate(ctx, ctok, "", ""); !errors.Is(err, ErrUnauthenticated) {
			t.Fatalf("deleted collector still authenticates: %v", err)
		}
		if err := s.Delete(ctx, "east-1"); !errors.Is(err, ErrNotFound) {
			t.Fatalf("delete twice: %v", err)
		}
	})
}
