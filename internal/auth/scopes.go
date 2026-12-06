package auth

import (
	"context"
	"database/sql"
	"strings"
)

// UserScopes returns the scopes assigned to a user, sorted.
func (s *Service) UserScopes(ctx context.Context, userID string) ([]string, error) {
	rows, err := s.db.QueryContext(ctx, s.db.Rebind("SELECT scope FROM user_scopes WHERE user_id = ? ORDER BY scope"), userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []string{}
	for rows.Next() {
		var n string
		if err := rows.Scan(&n); err != nil {
			return nil, err
		}
		out = append(out, n)
	}
	return out, rows.Err()
}

// AllUserScopes returns every user's scopes by user ID.
func (s *Service) AllUserScopes(ctx context.Context) (map[string][]string, error) {
	rows, err := s.db.QueryContext(ctx, "SELECT user_id, scope FROM user_scopes ORDER BY scope")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string][]string{}
	for rows.Next() {
		var id, n string
		if err := rows.Scan(&id, &n); err != nil {
			return nil, err
		}
		out[id] = append(out[id], n)
	}
	return out, rows.Err()
}

// SetDeviceAccess sets which devices a user sees: every device, or those
// of scopes. The caller checks that the scopes exist and that the user is
// not an admin.
func (s *Service) SetDeviceAccess(ctx context.Context, username string, allDevices bool, scopes []string) error {
	return s.db.InTx(ctx, func(tx *sql.Tx) error {
		var id string
		err := tx.QueryRowContext(ctx, s.db.Rebind("SELECT id FROM users WHERE username = ?"), strings.ToLower(username)).Scan(&id)
		if err == sql.ErrNoRows {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, s.db.Rebind("UPDATE users SET all_devices = ? WHERE id = ?"), allDevices, id); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, s.db.Rebind("DELETE FROM user_scopes WHERE user_id = ?"), id); err != nil {
			return err
		}
		seen := map[string]bool{}
		for _, sc := range scopes {
			if seen[sc] {
				continue
			}
			seen[sc] = true
			if _, err := tx.ExecContext(ctx, s.db.Rebind("INSERT INTO user_scopes (user_id, scope) VALUES (?, ?)"), id, sc); err != nil {
				return err
			}
		}
		return nil
	})
}
