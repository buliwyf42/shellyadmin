package db

import (
	"database/sql"
	"fmt"
)

// GetAdminCredential returns the persisted operator login. ok is false when
// no row exists yet (the "not configured — boot into setup mode" state). The
// pass_hash is an argon2id PHC string, returned as stored.
func (db *DB) GetAdminCredential() (username, passHash string, ok bool, err error) {
	err = db.sql.QueryRow(
		`SELECT username, pass_hash FROM admin_credentials WHERE id = 1`,
	).Scan(&username, &passHash)
	if err == sql.ErrNoRows {
		return "", "", false, nil
	}
	if err != nil {
		return "", "", false, err
	}
	return username, passHash, true, nil
}

// SaveAdminCredential upserts the single operator row. passHash must already
// be an argon2id PHC string (services.HashPassword) — this layer stores it
// verbatim and has no crypto knowledge of its own.
func (db *DB) SaveAdminCredential(username, passHash string) error {
	_, err := db.sql.Exec(
		`INSERT INTO admin_credentials(id, username, pass_hash, updated_at)
		 VALUES (1, ?, ?, ?)
		 ON CONFLICT(id) DO UPDATE SET
			username = excluded.username,
			pass_hash = excluded.pass_hash,
			updated_at = excluded.updated_at`,
		username, passHash, now(),
	)
	return err
}

// ClearAdminCredential removes the operator row, returning the server to
// setup mode on the next boot. Backs the `shellyctl reset-auth` recovery
// subcommand. Idempotent — clearing an already-empty table is a no-op.
func (db *DB) ClearAdminCredential() error {
	_, err := db.sql.Exec(`DELETE FROM admin_credentials WHERE id = 1`)
	return err
}

// AuthResetCounts reports what ResetAuth removed.
type AuthResetCounts struct {
	Sessions, Tokens, TOTP, LoginState int64
}

// ResetAuth is the full recovery reset behind `shellyctl reset-auth`: the
// operator login plus everything that authenticates as it — server-side
// sessions, personal access tokens, the TOTP enrollment and the lockout
// counters — in one transaction. Clearing only the login row left every
// pre-reset cookie and PAT authorized (also in setup mode), and a re-setup
// under the same username still demanded the old second factor.
func (db *DB) ResetAuth() (AuthResetCounts, error) {
	var out AuthResetCounts
	tx, err := db.sql.Begin()
	if err != nil {
		return out, err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.Exec(`DELETE FROM admin_credentials WHERE id = 1`); err != nil {
		return out, err
	}
	for _, step := range []struct {
		table string
		count *int64
	}{
		{"sessions", &out.Sessions},
		{"personal_access_tokens", &out.Tokens},
		{"totp_state", &out.TOTP},
		{"login_state", &out.LoginState},
	} {
		res, err := tx.Exec(`DELETE FROM ` + step.table) // #nosec G202 — fixed table names
		if err != nil {
			return out, fmt.Errorf("clear %s: %w", step.table, err)
		}
		*step.count, _ = res.RowsAffected()
	}
	return out, tx.Commit()
}
