package auth

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/netrove/netrove/internal/store"
	"github.com/netrove/netrove/internal/store/storetest"
	"github.com/netrove/netrove/internal/validate"
)

const goodPassword = "correct horse battery"

func TestPasswordHash(t *testing.T) {
	h, err := HashPassword(goodPassword)
	if err != nil {
		t.Fatal(err)
	}
	if ok, err := CheckPassword(h, goodPassword); !ok || err != nil {
		t.Fatalf("CheckPassword(right) = %v, %v", ok, err)
	}
	if ok, _ := CheckPassword(h, "wrong"); ok {
		t.Fatal("CheckPassword accepted a wrong password")
	}
	if _, err := CheckPassword("$bcrypt$nope", "x"); err == nil {
		t.Fatal("want error for unknown hash format")
	}
}

func TestRoles(t *testing.T) {
	if !Admin.Includes(Operator) || !Operator.Includes(Viewer) || Viewer.Includes(Operator) || Role("root").Includes(Viewer) {
		t.Fatal("role ordering is wrong")
	}
}

func TestSetupLoginAndTokens(t *testing.T) {
	storetest.ForEachMigrated(t, func(t *testing.T, db *store.DB) {
		ctx := context.Background()
		s := NewService(db)

		code, err := s.NewSetupCode(ctx)
		if err != nil || len(code) != 14 {
			t.Fatalf("NewSetupCode = %q, %v", code, err)
		}
		if _, _, _, err := s.CompleteSetup(ctx, "AAAA-BBBB-CCCC", "admin", goodPassword); !errors.Is(err, ErrBadSetupCode) {
			t.Fatalf("wrong code: err = %v", err)
		}
		_, _, _, err = s.CompleteSetup(ctx, strings.ToLower(code), "Admin", "short")
		var v *validate.Errors
		if !errors.As(err, &v) || v.Fields[0].Field != "password" {
			t.Fatalf("short password: err = %v", err)
		}
		admin, sess, exp, err := s.CompleteSetup(ctx, strings.ToLower(code), "Admin", goodPassword)
		if err != nil {
			t.Fatal(err)
		}
		if admin.Username != "admin" || admin.Role != Admin || time.Until(exp) < 11*time.Hour {
			t.Fatalf("setup result: %+v exp %v", admin, exp)
		}
		if _, _, _, err := s.CompleteSetup(ctx, code, "second", goodPassword); !errors.Is(err, ErrSetupDone) {
			t.Fatalf("second setup: err = %v", err)
		}
		if again, _ := s.NewSetupCode(ctx); again != "" {
			t.Fatal("setup code issued after setup completed")
		}

		p, err := s.Authenticate(ctx, sess)
		if err != nil || p.User.Username != "admin" || p.Kind != "session" {
			t.Fatalf("Authenticate(session) = %+v, %v", p, err)
		}
		for _, bad := range []string{"", "nrv_nope", "Bearer x"} {
			if _, err := s.Authenticate(ctx, bad); !errors.Is(err, ErrUnauthenticated) {
				t.Errorf("Authenticate(%q) err = %v", bad, err)
			}
		}

		if _, _, _, err := s.Login(ctx, "admin", "wrong password!"); !errors.Is(err, ErrInvalidCredentials) {
			t.Fatalf("wrong password: %v", err)
		}
		if _, _, _, err := s.Login(ctx, "ghost", goodPassword); !errors.Is(err, ErrInvalidCredentials) {
			t.Fatalf("unknown user: %v", err)
		}
		if _, _, _, err := s.Login(ctx, " ADMIN ", goodPassword); err != nil {
			t.Fatalf("login: %v", err)
		}

		secret, tok, err := s.CreateAPIToken(ctx, admin.ID, "ci", 30)
		if err != nil || !strings.HasPrefix(secret, TokenPrefix) || !strings.HasPrefix(secret, tok.Prefix) {
			t.Fatalf("CreateAPIToken = %q %+v %v", secret, tok, err)
		}
		list, err := s.ListAPITokens(ctx, admin.ID)
		if err != nil || len(list) != 1 || list[0].Name != "ci" || list[0].ExpiresAt == nil {
			t.Fatalf("ListAPITokens = %+v, %v", list, err)
		}
		if err := s.Revoke(ctx, "someone-else", tok.ID); !errors.Is(err, ErrNotFound) {
			t.Fatalf("revoking another user's token: %v", err)
		}
		if err := s.Revoke(ctx, admin.ID, tok.ID); err != nil {
			t.Fatal(err)
		}
		if _, err := s.Authenticate(ctx, secret); !errors.Is(err, ErrUnauthenticated) {
			t.Fatalf("revoked token still works: %v", err)
		}
	})
}

func TestExpiry(t *testing.T) {
	storetest.ForEachMigrated(t, func(t *testing.T, db *store.DB) {
		ctx := context.Background()
		s := NewService(db)
		u, err := s.CreateUser(ctx, "ops", goodPassword, Operator)
		if err != nil {
			t.Fatal(err)
		}
		secret, _, err := s.CreateAPIToken(ctx, u.ID, "short", 1)
		if err != nil {
			t.Fatal(err)
		}
		s.now = func() time.Time { return time.Now().Add(25 * time.Hour) }
		if _, err := s.Authenticate(ctx, secret); !errors.Is(err, ErrUnauthenticated) {
			t.Fatalf("expired token accepted: %v", err)
		}
		if n, err := s.PurgeExpired(ctx); err != nil || n != 1 {
			t.Fatalf("PurgeExpired = %d, %v", n, err)
		}
	})
}

func TestUserManagement(t *testing.T) {
	storetest.ForEachMigrated(t, func(t *testing.T, db *store.DB) {
		ctx := context.Background()
		s := NewService(db)
		admin, err := s.CreateUser(ctx, "admin", goodPassword, Admin)
		if err != nil {
			t.Fatal(err)
		}
		viewer, err := s.CreateUser(ctx, "viewer", goodPassword, Viewer)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := s.CreateUser(ctx, "viewer", goodPassword, Viewer); !errors.Is(err, ErrExists) {
			t.Fatalf("duplicate user: %v", err)
		}
		var v *validate.Errors
		if _, err := s.CreateUser(ctx, "Bad Name", "x", "root"); !errors.As(err, &v) || len(v.Fields) != 3 {
			t.Fatalf("want all three field errors at once, got %v", err)
		}
		asAdmin := Principal{User: admin}
		asViewer := Principal{User: viewer}

		demote := Viewer
		if _, err := s.UpdateUser(ctx, asAdmin, "admin", UserUpdate{Role: &demote}); !errors.Is(err, ErrLastAdmin) {
			t.Fatalf("demoting the last admin: %v", err)
		}
		if err := s.DeleteUser(ctx, "admin"); !errors.Is(err, ErrLastAdmin) {
			t.Fatalf("deleting the last admin: %v", err)
		}
		promote := Admin
		if _, err := s.UpdateUser(ctx, asViewer, "viewer", UserUpdate{Role: &promote}); !errors.Is(err, ErrForbidden) {
			t.Fatalf("viewer promoting self: %v", err)
		}
		newPW := "another long password"
		if _, err := s.UpdateUser(ctx, asViewer, "viewer", UserUpdate{Password: &newPW}); !errors.As(err, &v) {
			t.Fatalf("password change without current password: %v", err)
		}
		cur := goodPassword
		if _, err := s.UpdateUser(ctx, asViewer, "viewer", UserUpdate{Password: &newPW, CurrentPassword: &cur}); err != nil {
			t.Fatal(err)
		}
		if _, _, _, err := s.Login(ctx, "viewer", newPW); err != nil {
			t.Fatalf("login with new password: %v", err)
		}
		disabled := true
		if _, err := s.UpdateUser(ctx, asAdmin, "viewer", UserUpdate{Disabled: &disabled}); err != nil {
			t.Fatal(err)
		}
		if _, _, _, err := s.Login(ctx, "viewer", newPW); !errors.Is(err, ErrInvalidCredentials) {
			t.Fatalf("disabled user logged in: %v", err)
		}
		if err := s.DeleteUser(ctx, "viewer"); err != nil {
			t.Fatal(err)
		}
		users, err := s.ListUsers(ctx)
		if err != nil || len(users) != 1 {
			t.Fatalf("ListUsers = %+v, %v", users, err)
		}
	})
}

func TestFailureLimiter(t *testing.T) {
	now := time.Unix(1000, 0)
	l := NewFailureLimiter(3, time.Minute)
	l.now = func() time.Time { return now }
	for range 3 {
		if b, _ := l.Blocked("ip"); b {
			t.Fatal("blocked too early")
		}
		l.Fail("ip")
	}
	if b, wait := l.Blocked("ip"); !b || wait != time.Minute {
		t.Fatalf("Blocked = %v, %v", b, wait)
	}
	now = now.Add(61 * time.Second)
	if b, _ := l.Blocked("ip"); b {
		t.Fatal("still blocked after the window")
	}
	l.Fail("ip")
	l.Succeed("ip")
	if len(l.failures) != 0 {
		t.Fatal("Succeed did not clear failures")
	}
}
