package store

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/base64"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"yice/internal/auth"
)

var (
	ErrSessionRevoked  = errors.New("session revoked")
	ErrAccountDisabled = errors.New("account disabled")
	ErrAccountLocked   = errors.New("account locked")
)

const (
	MinPasswordLen = 10
	MaxPasswordLen = 256

	WebSessionIdle      = 12 * time.Hour
	WebSessionAbsolute  = 24 * time.Hour
	NativeSessionIdle   = 30 * 24 * time.Hour
	NativeSessionMax    = 90 * 24 * time.Hour
	SetupTokenTTL       = 24 * time.Hour
	RecoveryTokenTTL    = 15 * time.Minute
	APITokenDefaultDays = 90
	APITokenMaxDays     = 365
)

type User struct {
	ID                string  `json:"id"`
	Username          string  `json:"username"`
	Email             *string `json:"email"`
	PasswordHash      string  `json:"-"`
	Role              string  `json:"role"`
	Status            string  `json:"status"`
	CreatedAt         string  `json:"created_at"`
	UpdatedAt         string  `json:"updated_at"`
	PasswordChangedAt string  `json:"password_changed_at"`
	DisabledAt        *string `json:"disabled_at,omitempty"`
	FailedAttempts    int     `json:"-"`
	LockedUntil       *string `json:"-"`
}

type Session struct {
	ID           string  `json:"id"`
	UserID       string  `json:"user_id"`
	Username     string  `json:"username,omitempty"`
	UserEmail    string  `json:"user_email,omitempty"`
	ClientKind   string  `json:"client_kind"`
	DeviceName   string  `json:"device_name"`
	UserAgent    string  `json:"user_agent"`
	IP           string  `json:"ip"`
	CSRFToken    string  `json:"csrf_token,omitempty"`
	CreatedAt    string  `json:"created_at"`
	LastSeenAt   string  `json:"last_seen_at"`
	ExpiresAt    string  `json:"expires_at"`
	RevokedAt    *string `json:"revoked_at"`
	RevokeReason string  `json:"revoke_reason"`
	Current      bool    `json:"current,omitempty"`
}

type APIToken struct {
	ID          string  `json:"id"`
	UserID      string  `json:"user_id"`
	Name        string  `json:"name"`
	TokenPrefix string  `json:"token_prefix"`
	Scopes      string  `json:"scopes"`
	CreatedAt   string  `json:"created_at"`
	LastSeenAt  *string `json:"last_seen_at"`
	ExpiresAt   *string `json:"expires_at"`
	RevokedAt   *string `json:"revoked_at"`
}

func normalizeUsername(u string) (string, error) {
	u = strings.TrimSpace(u)
	if len(u) < 2 || len(u) > 64 || strings.ContainsAny(u, " \t\r\n/@") {
		return "", invalidField("username", "username must be 2..64 chars without spaces")
	}
	return u, nil
}

func normalizeEmail(email string) (string, error) {
	email = strings.ToLower(strings.TrimSpace(email))
	if len(email) < 3 || len(email) > 254 || strings.ContainsAny(email, " \t\r\n") {
		return "", invalidField("email", "invalid email")
	}
	at := strings.IndexByte(email, '@')
	if at <= 0 || at == len(email)-1 || !strings.Contains(email[at+1:], ".") {
		return "", invalidField("email", "invalid email")
	}
	return email, nil
}

func validatePassword(pw string) error {
	if len(pw) < MinPasswordLen || len(pw) > MaxPasswordLen {
		return invalidField("password", "password must be %d..%d characters", MinPasswordLen, MaxPasswordLen)
	}
	return nil
}

// ---- Instance / setup ----

func (s *Store) IsInitialized(ctx context.Context) (bool, error) {
	if v := s.initState.Load(); v != 0 {
		return v == 2, nil
	}
	var owner sql.NullString
	err := s.DB.QueryRowContext(ctx, `SELECT owner_id FROM yice_instance WHERE id=1`).Scan(&owner)
	if errors.Is(err, sql.ErrNoRows) {
		s.initState.Store(1)
		return false, nil
	}
	if err != nil {
		return false, err
	}
	initialized := owner.Valid && owner.String != ""
	if initialized {
		s.initState.Store(2)
	} else {
		s.initState.Store(1)
	}
	return initialized, nil
}

func (s *Store) ProjectionEpoch(ctx context.Context) (int64, error) {
	var epoch int64
	err := s.DB.QueryRowContext(ctx, `SELECT projection_epoch FROM yice_instance WHERE id=1`).Scan(&epoch)
	return epoch, err
}

func bumpProjectionEpochTx(tx *sql.Tx) (int64, error) {
	if _, err := tx.Exec(`UPDATE yice_instance SET projection_epoch=projection_epoch+1 WHERE id=1`); err != nil {
		return 0, err
	}
	var epoch int64
	err := tx.QueryRow(`SELECT projection_epoch FROM yice_instance WHERE id=1`).Scan(&epoch)
	return epoch, err
}

func (s *Store) SetupTokenPath() string {
	return filepath.Join(s.Dir, "setup-token")
}

func (s *Store) WriteSetupTokenFile(raw string) error {
	if s.Path == ":memory:" {
		return nil
	}
	return os.WriteFile(s.SetupTokenPath(), []byte(raw+"\n"), 0o600)
}

func (s *Store) RemoveSetupTokenFile() {
	if s.Path != ":memory:" {
		_ = os.Remove(s.SetupTokenPath())
	}
}

func randomToken(nbytes int) (string, error) {
	b := make([]byte, nbytes)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}

// EnsureSetupToken creates a setup token only when no owner exists.
// If a valid unused token already exists it returns created=false.
func (s *Store) EnsureSetupToken(ctx context.Context, ttl time.Duration) (string, bool, error) {
	initialized, err := s.IsInitialized(ctx)
	if err != nil {
		return "", false, err
	}
	if initialized {
		return "", false, nil
	}
	now := Now()
	var exists int
	if err := s.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM yice_setup_tokens WHERE used_at IS NULL AND expires_at > ?`, now).Scan(&exists); err != nil {
		return "", false, err
	}
	if exists > 0 {
		return "", false, nil
	}
	raw, err := s.CreateSetupToken(ctx, ttl)
	if err != nil {
		return "", false, err
	}
	return raw, true, nil
}

// CreateSetupToken regenerates a setup token (only before initialization).
func (s *Store) CreateSetupToken(ctx context.Context, ttl time.Duration) (string, error) {
	initialized, err := s.IsInitialized(ctx)
	if err != nil {
		return "", err
	}
	if initialized {
		return "", fmt.Errorf("%w: instance already initialized", ErrConflict)
	}
	raw, err := randomToken(32)
	if err != nil {
		return "", err
	}
	now := time.Now().UTC()
	err = s.Tx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.Exec(`UPDATE yice_setup_tokens SET used_at=? WHERE used_at IS NULL`, now.Format(time.RFC3339)); err != nil {
			return err
		}
		_, err := tx.Exec(`INSERT INTO yice_setup_tokens(id,token_hash,expires_at,created_at) VALUES(?,?,?,?)`,
			auth.NewUUIDv7(), auth.HashToken(raw), now.Add(ttl).Format(time.RFC3339), now.Format(time.RFC3339))
		return err
	})
	if err != nil {
		return "", err
	}
	return raw, nil
}

// SetupOwner performs first-run initialization and creates the single owner.
func (s *Store) SetupOwner(ctx context.Context, rawToken, username, email, password string) (*User, error) {
	if initialized, err := s.IsInitialized(ctx); err != nil {
		return nil, err
	} else if initialized {
		return nil, fmt.Errorf("%w: instance already initialized", ErrConflict)
	}
	username, err := normalizeUsername(username)
	if err != nil {
		return nil, err
	}
	var emailPtr *string
	if strings.TrimSpace(email) != "" {
		e, err := normalizeEmail(email)
		if err != nil {
			return nil, err
		}
		emailPtr = &e
	}
	if err := validatePassword(password); err != nil {
		return nil, err
	}
	hash, err := auth.HashPassword(password)
	if err != nil {
		return nil, err
	}
	now := Now()
	u := &User{
		ID: auth.NewUUIDv7(), Username: username, Email: emailPtr, PasswordHash: hash,
		Role: "owner", Status: StatusActive, CreatedAt: now, UpdatedAt: now, PasswordChangedAt: now,
	}
	err = s.Tx(ctx, func(tx *sql.Tx) error {
		initialized, err := instanceInitializedTx(tx)
		if err != nil {
			return err
		}
		if initialized {
			return fmt.Errorf("%w: instance already initialized", ErrConflict)
		}
		var tokenID, expiresAt string
		var usedAt sql.NullString
		err = tx.QueryRow(`SELECT id,expires_at,used_at FROM yice_setup_tokens WHERE token_hash=?`, auth.HashToken(rawToken)).
			Scan(&tokenID, &expiresAt, &usedAt)
		if errors.Is(err, sql.ErrNoRows) {
			return fmt.Errorf("%w: invalid setup token", ErrUnauthorized)
		}
		if err != nil {
			return err
		}
		if usedAt.Valid || expiresAt <= now {
			return fmt.Errorf("%w: setup token expired or used", ErrUnauthorized)
		}
		_, err = tx.Exec(`INSERT INTO yice_users(id,username,email,password_hash,role,status,created_at,updated_at,password_changed_at)
			VALUES(?,?,?,?,?,?,?,?,?)`, u.ID, u.Username, u.Email, u.PasswordHash, u.Role, u.Status, u.CreatedAt, u.UpdatedAt, u.PasswordChangedAt)
		if err != nil {
			return err
		}
		if _, err := tx.Exec(`UPDATE yice_instance SET owner_id=?, initialized_at=? WHERE id=1`, u.ID, now); err != nil {
			return err
		}
		if _, err := tx.Exec(`UPDATE yice_setup_tokens SET used_at=? WHERE id=?`, now, tokenID); err != nil {
			return err
		}
		_, err = tx.Exec(`INSERT OR IGNORE INTO yice_user_settings(owner_id,notify_email,updated_at) VALUES(?,?,?)`, u.ID, ptrString(u.Email), now)
		return err
	})
	if err != nil {
		return nil, err
	}
	s.initState.Store(2)
	return u, nil
}

func ptrString(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}

func instanceInitializedTx(tx *sql.Tx) (bool, error) {
	var owner sql.NullString
	err := tx.QueryRow(`SELECT owner_id FROM yice_instance WHERE id=1`).Scan(&owner)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return owner.Valid && owner.String != "", nil
}

// ---- Users ----

const userCols = `id,username,email,password_hash,role,status,created_at,updated_at,password_changed_at,disabled_at,failed_attempts,locked_until`

func scanUser(sc interface{ Scan(dest ...any) error }) (*User, error) {
	var u User
	var email, disabled, locked sql.NullString
	err := sc.Scan(&u.ID, &u.Username, &email, &u.PasswordHash, &u.Role, &u.Status,
		&u.CreatedAt, &u.UpdatedAt, &u.PasswordChangedAt, &disabled, &u.FailedAttempts, &locked)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	if email.Valid {
		u.Email = &email.String
	}
	if disabled.Valid {
		u.DisabledAt = &disabled.String
	}
	if locked.Valid {
		u.LockedUntil = &locked.String
	}
	return &u, nil
}

func (s *Store) GetUserByID(ctx context.Context, id string) (*User, error) {
	return scanUser(s.DB.QueryRowContext(ctx, `SELECT `+userCols+` FROM yice_users WHERE id=?`, id))
}

func (s *Store) GetUserByUsername(ctx context.Context, username string) (*User, error) {
	return scanUser(s.DB.QueryRowContext(ctx, `SELECT `+userCols+` FROM yice_users WHERE username=?`, strings.TrimSpace(username)))
}

func (s *Store) GetUserByEmail(ctx context.Context, email string) (*User, error) {
	return scanUser(s.DB.QueryRowContext(ctx, `SELECT `+userCols+` FROM yice_users WHERE email=?`, strings.ToLower(strings.TrimSpace(email))))
}

func (s *Store) GetOwner(ctx context.Context) (*User, error) {
	var ownerID string
	err := s.DB.QueryRowContext(ctx, `SELECT owner_id FROM yice_instance WHERE id=1`).Scan(&ownerID)
	if errors.Is(err, sql.ErrNoRows) || ownerID == "" {
		return nil, ErrSetupRequired
	}
	if err != nil {
		return nil, err
	}
	return s.GetUserByID(ctx, ownerID)
}

func (s *Store) findUserByLogin(ctx context.Context, login string) (*User, error) {
	login = strings.TrimSpace(login)
	if login == "" {
		return nil, ErrNotFound
	}
	if strings.Contains(login, "@") {
		u, err := s.GetUserByEmail(ctx, login)
		if err == nil {
			return u, nil
		}
		if !errors.Is(err, ErrNotFound) {
			return nil, err
		}
	}
	return s.GetUserByUsername(ctx, login)
}

// VerifyUserPassword checks a password without modifying lockout counters.
func (s *Store) VerifyUserPassword(ctx context.Context, userID, password string) error {
	u, err := s.GetUserByID(ctx, userID)
	if err != nil {
		return err
	}
	if u.PasswordHash == "" || auth.VerifyPassword(u.PasswordHash, password) != nil {
		return fmt.Errorf("%w: password is incorrect", ErrUnauthorized)
	}
	return nil
}

// Authenticate verifies username/email + password with per-account lockout.
func (s *Store) Authenticate(ctx context.Context, login, password string) (*User, error) {
	u, err := s.findUserByLogin(ctx, login)
	if errors.Is(err, ErrNotFound) {
		// Burn comparable time to avoid account enumeration.
		_ = auth.VerifyPassword("$argon2id$v=19$m=19456,t=2,p=1$AAAAAAAAAAAAAAAAAAAAAA$AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA", password)
		return nil, ErrUnauthorized
	}
	if err != nil {
		return nil, err
	}
	now := time.Now().UTC()
	if u.LockedUntil != nil {
		if until, err := time.Parse(time.RFC3339, *u.LockedUntil); err == nil && until.After(now) {
			return nil, ErrAccountLocked
		}
	}
	verified := u.PasswordHash != "" && auth.VerifyPassword(u.PasswordHash, password) == nil
	if !verified {
		attempts := u.FailedAttempts + 1
		var lockedUntil sql.NullString
		if attempts >= 5 {
			// exponential backoff: 5m, 10m, 20m ... capped at 1h
			exp := attempts - 5
			if exp > 4 {
				exp = 4
			}
			d := 5 * time.Minute * time.Duration(1<<exp)
			if d > time.Hour {
				d = time.Hour
			}
			lockedUntil = sql.NullString{String: now.Add(d).Format(time.RFC3339), Valid: true}
		}
		_, _ = s.DB.ExecContext(ctx, `UPDATE yice_users SET failed_attempts=?, locked_until=?, updated_at=? WHERE id=?`,
			attempts, lockedUntil, now.Format(time.RFC3339), u.ID)
		return nil, ErrUnauthorized
	}
	if u.Status != StatusActive {
		return nil, ErrAccountDisabled
	}
	_, _ = s.DB.ExecContext(ctx, `UPDATE yice_users SET failed_attempts=0, locked_until=NULL, updated_at=? WHERE id=?`, now.Format(time.RFC3339), u.ID)
	u.FailedAttempts = 0
	u.LockedUntil = nil
	return u, nil
}

// ChangePassword re-validates the current password, revokes other sessions and
// unused recovery tokens, and rotates the current session token. API tokens are
// intentionally left intact per v0.4.
func (s *Store) ChangePassword(ctx context.Context, userID, currentPassword, newPassword, keepSessionID string) (string, error) {
	if err := validatePassword(newPassword); err != nil {
		return "", err
	}
	u, err := s.GetUserByID(ctx, userID)
	if err != nil {
		return "", err
	}
	if u.PasswordHash == "" || auth.VerifyPassword(u.PasswordHash, currentPassword) != nil {
		return "", fmt.Errorf("%w: current password is incorrect", ErrUnauthorized)
	}
	hash, err := auth.HashPassword(newPassword)
	if err != nil {
		return "", err
	}
	now := time.Now().UTC().Format(time.RFC3339)
	var rotated string
	err = s.Tx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.Exec(`UPDATE yice_users SET password_hash=?, password_changed_at=?, updated_at=? WHERE id=?`, hash, now, now, userID); err != nil {
			return err
		}
		if _, err := tx.Exec(`UPDATE yice_sessions SET revoked_at=?, revoke_reason='password_changed' WHERE user_id=? AND revoked_at IS NULL AND id<>?`, now, userID, keepSessionID); err != nil {
			return err
		}
		if _, err := tx.Exec(`UPDATE yice_recovery_tokens SET used_at=? WHERE user_id=? AND used_at IS NULL`, now, userID); err != nil {
			return err
		}
		if keepSessionID != "" {
			raw, err := randomToken(32)
			if err != nil {
				return err
			}
			if _, err := tx.Exec(`UPDATE yice_sessions SET token_hash=? WHERE id=? AND user_id=?`, auth.HashToken(raw), keepSessionID, userID); err != nil {
				return err
			}
			rotated = raw
		}
		return nil
	})
	if err != nil {
		return "", err
	}
	return rotated, nil
}

// CreateRecoveryToken issues a 15-minute single-use password reset token.
func (s *Store) CreateRecoveryToken(ctx context.Context, userID string, ttl time.Duration) (string, string, error) {
	if _, err := s.GetUserByID(ctx, userID); err != nil {
		return "", "", err
	}
	raw, err := randomToken(32)
	if err != nil {
		return "", "", err
	}
	now := time.Now().UTC()
	expires := now.Add(ttl).Format(time.RFC3339)
	_, err = s.DB.ExecContext(ctx, `INSERT INTO yice_recovery_tokens(id,user_id,token_hash,expires_at,created_at) VALUES(?,?,?,?,?)`,
		auth.NewUUIDv7(), userID, auth.HashToken(raw), expires, now.Format(time.RFC3339))
	if err != nil {
		return "", "", err
	}
	return raw, expires, nil
}

// ResetPasswordWithToken consumes a recovery token, sets a new password and
// revokes all sessions and API tokens.
func (s *Store) ResetPasswordWithToken(ctx context.Context, rawToken, newPassword string) (*User, error) {
	if err := validatePassword(newPassword); err != nil {
		return nil, err
	}
	hash, err := auth.HashPassword(newPassword)
	if err != nil {
		return nil, err
	}
	now := Now()
	var userID string
	err = s.Tx(ctx, func(tx *sql.Tx) error {
		var id, expiresAt string
		var usedAt sql.NullString
		err := tx.QueryRow(`SELECT id,user_id,expires_at,used_at FROM yice_recovery_tokens WHERE token_hash=?`, auth.HashToken(rawToken)).
			Scan(&id, &userID, &expiresAt, &usedAt)
		if errors.Is(err, sql.ErrNoRows) {
			return fmt.Errorf("%w: invalid recovery token", ErrUnauthorized)
		}
		if err != nil {
			return err
		}
		if usedAt.Valid || expiresAt <= now {
			return fmt.Errorf("%w: recovery token expired or used", ErrUnauthorized)
		}
		if _, err := tx.Exec(`UPDATE yice_recovery_tokens SET used_at=? WHERE id=?`, now, id); err != nil {
			return err
		}
		if _, err := tx.Exec(`UPDATE yice_users SET password_hash=?, password_changed_at=?, updated_at=?, failed_attempts=0, locked_until=NULL WHERE id=?`, hash, now, now, userID); err != nil {
			return err
		}
		if _, err := tx.Exec(`UPDATE yice_sessions SET revoked_at=?, revoke_reason='password_reset' WHERE user_id=? AND revoked_at IS NULL`, now, userID); err != nil {
			return err
		}
		if _, err := tx.Exec(`UPDATE yice_api_tokens SET revoked_at=? WHERE user_id=? AND revoked_at IS NULL`, now, userID); err != nil {
			return err
		}
		_, err = tx.Exec(`UPDATE yice_recovery_tokens SET used_at=? WHERE user_id=? AND used_at IS NULL`, now, userID)
		return err
	})
	if err != nil {
		return nil, err
	}
	return s.GetUserByID(ctx, userID)
}

// ResetPasswordDirect is the host-side CLI fallback (yice admin reset-password).
func (s *Store) ResetPasswordDirect(ctx context.Context, login, newPassword string) (*User, error) {
	if err := validatePassword(newPassword); err != nil {
		return nil, err
	}
	u, err := s.findUserByLogin(ctx, login)
	if err != nil {
		return nil, err
	}
	hash, err := auth.HashPassword(newPassword)
	if err != nil {
		return nil, err
	}
	now := Now()
	err = s.Tx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.Exec(`UPDATE yice_users SET password_hash=?, password_changed_at=?, updated_at=?, failed_attempts=0, locked_until=NULL WHERE id=?`, hash, now, now, u.ID); err != nil {
			return err
		}
		if _, err := tx.Exec(`UPDATE yice_sessions SET revoked_at=?, revoke_reason='password_reset' WHERE user_id=? AND revoked_at IS NULL`, now, u.ID); err != nil {
			return err
		}
		if _, err := tx.Exec(`UPDATE yice_api_tokens SET revoked_at=? WHERE user_id=? AND revoked_at IS NULL`, now, u.ID); err != nil {
			return err
		}
		_, err := tx.Exec(`UPDATE yice_recovery_tokens SET used_at=? WHERE user_id=? AND used_at IS NULL`, now, u.ID)
		return err
	})
	if err != nil {
		return nil, err
	}
	return s.GetUserByID(ctx, u.ID)
}

func (s *Store) UpdateOwnerEmail(ctx context.Context, userID, email string) (*User, error) {
	var emailPtr *string
	if strings.TrimSpace(email) != "" {
		e, err := normalizeEmail(email)
		if err != nil {
			return nil, err
		}
		emailPtr = &e
	}
	now := Now()
	res, err := s.DB.ExecContext(ctx, `UPDATE yice_users SET email=?, updated_at=? WHERE id=?`, emailPtr, now, userID)
	if err != nil {
		if strings.Contains(strings.ToLower(err.Error()), "unique") {
			return nil, fmt.Errorf("%w: email already in use", ErrConflict)
		}
		return nil, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return nil, ErrNotFound
	}
	return s.GetUserByID(ctx, userID)
}

// SetOwnerDisabled disables the owner (admin requires password re-check at API layer).
func (s *Store) SetOwnerDisabled(ctx context.Context, userID string, disabled bool, reason string) (*User, error) {
	now := Now()
	err := s.Tx(ctx, func(tx *sql.Tx) error {
		if disabled {
			if _, err := tx.Exec(`UPDATE yice_users SET status='disabled', disabled_at=?, updated_at=? WHERE id=?`, now, now, userID); err != nil {
				return err
			}
			if reason == "" {
				reason = "disabled"
			}
			if _, err := tx.Exec(`UPDATE yice_sessions SET revoked_at=?, revoke_reason=? WHERE user_id=? AND revoked_at IS NULL`, now, reason, userID); err != nil {
				return err
			}
			if _, err := tx.Exec(`UPDATE yice_api_tokens SET revoked_at=? WHERE user_id=? AND revoked_at IS NULL`, now, userID); err != nil {
				return err
			}
		} else {
			if _, err := tx.Exec(`UPDATE yice_users SET status='active', disabled_at=NULL, updated_at=?, failed_attempts=0, locked_until=NULL WHERE id=?`, now, userID); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return s.GetUserByID(ctx, userID)
}

// DeleteOwnerAccount clears all instance data, the owner, settings, change log,
// idempotency records and audit history, keeps one content-free audit event and
// regenerates a setup token, returning the instance to setup-required state.
func (s *Store) DeleteOwnerAccount(ctx context.Context, userID string) (string, error) {
	raw, err := randomToken(32)
	if err != nil {
		return "", err
	}
	now := Now()
	err = s.Tx(ctx, func(tx *sql.Tx) error {
		for _, q := range []string{
			`DELETE FROM yice_occurrences`, `DELETE FROM yice_reminder_jobs`, `DELETE FROM yice_reminders`,
			`DELETE FROM yice_attachments`, `DELETE FROM yice_change_log`, `DELETE FROM yice_idempotency`,
			`DELETE FROM yice_item_tags`, `DELETE FROM yice_recurrence_exceptions`, `DELETE FROM yice_todo_completions`,
			`DELETE FROM yice_recurrence_rules`, `DELETE FROM yice_subscription_terms`, `DELETE FROM yice_ledger_entries`,
			`DELETE FROM yice_todos`, `DELETE FROM yice_diaries`, `DELETE FROM yice_events`, `DELETE FROM yice_subscriptions`,
			`DELETE FROM yice_items`, `DELETE FROM yice_lists`, `DELETE FROM yice_accounts`, `DELETE FROM yice_categories`,
			`DELETE FROM yice_tags`, `DELETE FROM yice_bark_devices`, `DELETE FROM yice_user_settings`,
			`DELETE FROM yice_sessions`, `DELETE FROM yice_api_tokens`, `DELETE FROM yice_recovery_tokens`,
			`DELETE FROM yice_setup_tokens`, `DELETE FROM yice_audit_log`, `DELETE FROM yice_runtime_settings`,
		} {
			if _, err := tx.Exec(q); err != nil {
				return err
			}
		}
		if _, err := tx.Exec(`UPDATE yice_smtp_settings SET host='', port=587, tls_mode='starttls', username='', password_enc='', from_address='', from_name='', enabled=0, updated_at=? WHERE id=1`, now); err != nil {
			return err
		}
		if _, err := tx.Exec(`DELETE FROM yice_users WHERE id=?`, userID); err != nil {
			return err
		}
		if _, err := tx.Exec(`UPDATE yice_instance SET owner_id=NULL, initialized_at=NULL, projection_epoch=0 WHERE id=1`); err != nil {
			return err
		}
		_, err := tx.Exec(`INSERT INTO yice_setup_tokens(id,token_hash,expires_at,created_at) VALUES(?,?,?,?)`,
			auth.NewUUIDv7(), auth.HashToken(raw), time.Now().UTC().Add(SetupTokenTTL).Format(time.RFC3339), now)
		if err != nil {
			return err
		}
		_, err = tx.Exec(`INSERT INTO yice_audit_log(actor_type,actor_id,action,target_type,target_id,result,detail,created_at)
			VALUES('system','','account_deleted','user',?,'success','',?)`, userID, now)
		return err
	})
	if err != nil {
		return "", err
	}
	s.initState.Store(1)
	_ = os.RemoveAll(s.AttachmentsDir())
	return raw, nil
}

// ---- Sessions ----

func sessionWindow(kind string) (idle, absolute time.Duration) {
	if kind == ClientIOS || kind == ClientMacOS {
		return NativeSessionIdle, NativeSessionMax
	}
	return WebSessionIdle, WebSessionAbsolute
}

// CreateSession issues an opaque session token. Only the hash is stored.
func (s *Store) CreateSession(ctx context.Context, userID, clientKind, deviceName, ua, ip string, ttl time.Duration) (string, *Session, error) {
	if clientKind != ClientIOS && clientKind != ClientMacOS && clientKind != ClientWeb {
		clientKind = ClientWeb
	}
	idle, abs := sessionWindow(clientKind)
	if ttl > 0 {
		idle = ttl
		if abs < idle {
			abs = idle
		}
	}
	raw, err := randomToken(32)
	if err != nil {
		return "", nil, err
	}
	csrf, err := randomToken(24)
	if err != nil {
		return "", nil, err
	}
	now := time.Now().UTC().Truncate(time.Second)
	expires := now.Add(idle)
	if maxExp := now.Add(abs); expires.After(maxExp) {
		expires = maxExp
	}
	sess := &Session{
		ID: auth.NewUUIDv7(), UserID: userID, ClientKind: clientKind,
		DeviceName: truncate(deviceName, 120), UserAgent: truncate(ua, 300), IP: truncate(ip, 100),
		CSRFToken: csrf, CreatedAt: now.Format(time.RFC3339), LastSeenAt: now.Format(time.RFC3339),
		ExpiresAt: expires.Format(time.RFC3339),
	}
	_, err = s.DB.ExecContext(ctx, `INSERT INTO yice_sessions(id,user_id,token_hash,client_kind,device_name,user_agent,ip,csrf_token,created_at,last_seen_at,expires_at)
		VALUES(?,?,?,?,?,?,?,?,?,?,?)`,
		sess.ID, sess.UserID, auth.HashToken(raw), sess.ClientKind, sess.DeviceName, sess.UserAgent, sess.IP, sess.CSRFToken,
		sess.CreatedAt, sess.LastSeenAt, sess.ExpiresAt)
	if err != nil {
		return "", nil, err
	}
	return raw, sess, nil
}

const sessionCols = `s.id,s.user_id,COALESCE(u.username,''),COALESCE(u.email,''),s.client_kind,s.device_name,s.user_agent,s.ip,s.csrf_token,s.created_at,s.last_seen_at,s.expires_at,s.revoked_at,s.revoke_reason`

const sessionAuthCols = sessionCols + `,u.role,u.status,u.created_at,u.updated_at,u.password_changed_at,u.disabled_at,u.failed_attempts,u.locked_until,u.password_hash`

func scanSession(sc interface{ Scan(dest ...any) error }) (*Session, error) {
	var sess Session
	var revoked sql.NullString
	err := sc.Scan(&sess.ID, &sess.UserID, &sess.Username, &sess.UserEmail, &sess.ClientKind, &sess.DeviceName,
		&sess.UserAgent, &sess.IP, &sess.CSRFToken, &sess.CreatedAt, &sess.LastSeenAt, &sess.ExpiresAt, &revoked, &sess.RevokeReason)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	if revoked.Valid {
		sess.RevokedAt = &revoked.String
	}
	return &sess, nil
}

// AuthenticateSession validates a session token, enforces status/expiry and
// slides the session expiry within the absolute cap. Session and user fields
// are loaded in one query to avoid a second lookup per authenticated request.
func (s *Store) AuthenticateSession(ctx context.Context, rawToken string) (*Session, *User, error) {
	now := time.Now().UTC()
	var sess Session
	var revoked, disabled, locked sql.NullString
	var u User
	err := s.DB.QueryRowContext(ctx, `SELECT `+sessionAuthCols+` FROM yice_sessions s JOIN yice_users u ON u.id=s.user_id WHERE s.token_hash=?`, auth.HashToken(rawToken)).
		Scan(&sess.ID, &sess.UserID, &sess.Username, &sess.UserEmail, &sess.ClientKind, &sess.DeviceName,
			&sess.UserAgent, &sess.IP, &sess.CSRFToken, &sess.CreatedAt, &sess.LastSeenAt, &sess.ExpiresAt, &revoked, &sess.RevokeReason,
			&u.Role, &u.Status, &u.CreatedAt, &u.UpdatedAt, &u.PasswordChangedAt, &disabled, &u.FailedAttempts, &locked, &u.PasswordHash)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, nil, ErrUnauthorized
		}
		return nil, nil, err
	}
	if revoked.Valid {
		sess.RevokedAt = &revoked.String
	}
	if disabled.Valid {
		u.DisabledAt = &disabled.String
	}
	if locked.Valid {
		u.LockedUntil = &locked.String
	}
	u.ID = sess.UserID
	u.Username = sess.Username
	if sess.UserEmail != "" {
		email := sess.UserEmail
		u.Email = &email
	}
	if sess.RevokedAt != nil {
		return nil, nil, ErrSessionRevoked
	}
	if exp, err := time.Parse(time.RFC3339, sess.ExpiresAt); err != nil || !exp.After(now) {
		return nil, nil, ErrUnauthorized
	}
	if u.Status != StatusActive {
		return nil, nil, ErrAccountDisabled
	}
	// Slide expiry and touch last_seen_at.
	idle, abs := sessionWindow(sess.ClientKind)
	created, _ := time.Parse(time.RFC3339, sess.CreatedAt)
	newExp := now.Add(idle)
	if maxExp := created.Add(abs); newExp.After(maxExp) {
		newExp = maxExp
	}
	newExpS := newExp.Format(time.RFC3339)
	lastSeen, _ := time.Parse(time.RFC3339, sess.LastSeenAt)
	// Throttle sliding-expiry/last_seen writes to at most once per minute so
	// authenticated reads do not take the write lock on every request.
	if lastSeen.IsZero() || now.Sub(lastSeen) >= time.Minute {
		_, _ = s.execRetry(ctx, `UPDATE yice_sessions SET last_seen_at=?, expires_at=? WHERE id=?`, now.Format(time.RFC3339), newExpS, sess.ID)
		sess.LastSeenAt = now.Format(time.RFC3339)
		sess.ExpiresAt = newExpS
	}
	return &sess, &u, nil
}

type SessionFilter struct {
	Status     string // active|expired|revoked
	ClientKind string
	Limit      int
}

func (s *Store) ListSessions(ctx context.Context, userID string, f SessionFilter) ([]*Session, error) {
	if f.Limit <= 0 {
		f.Limit = 200
	}
	if f.Limit > 500 {
		f.Limit = 500
	}
	q := `SELECT ` + sessionCols + ` FROM yice_sessions s JOIN yice_users u ON u.id=s.user_id WHERE 1=1`
	args := []any{}
	if userID != "" {
		q += ` AND s.user_id=?`
		args = append(args, userID)
	}
	if f.ClientKind != "" {
		q += ` AND s.client_kind=?`
		args = append(args, f.ClientKind)
	}
	now := Now()
	switch f.Status {
	case "active":
		q += ` AND s.revoked_at IS NULL AND s.expires_at > ?`
		args = append(args, now)
	case "expired":
		q += ` AND s.revoked_at IS NULL AND s.expires_at <= ?`
		args = append(args, now)
	case "revoked":
		q += ` AND s.revoked_at IS NOT NULL`
	}
	q += ` ORDER BY s.created_at DESC, s.id DESC LIMIT ?`
	args = append(args, f.Limit)
	rows, err := s.DB.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []*Session{}
	for rows.Next() {
		sess, err := scanSession(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, sess)
	}
	return out, rows.Err()
}

func (s *Store) GetSession(ctx context.Context, id string) (*Session, error) {
	return scanSession(s.DB.QueryRowContext(ctx, `SELECT `+sessionCols+` FROM yice_sessions s JOIN yice_users u ON u.id=s.user_id WHERE s.id=?`, id))
}

func (s *Store) RevokeSession(ctx context.Context, id, restrictUserID, reason string) (*Session, error) {
	sess, err := s.GetSession(ctx, id)
	if err != nil {
		return nil, err
	}
	if restrictUserID != "" && sess.UserID != restrictUserID {
		return nil, ErrNotFound
	}
	if sess.RevokedAt == nil {
		now := Now()
		if reason == "" {
			reason = "revoked"
		}
		if _, err := s.DB.ExecContext(ctx, `UPDATE yice_sessions SET revoked_at=?, revoke_reason=? WHERE id=?`, now, reason, id); err != nil {
			return nil, err
		}
		sess.RevokedAt = &now
		sess.RevokeReason = reason
	}
	return sess, nil
}

func (s *Store) RevokeOtherSessions(ctx context.Context, userID, keepSessionID string) error {
	now := Now()
	_, err := s.DB.ExecContext(ctx, `UPDATE yice_sessions SET revoked_at=?, revoke_reason='revoked_others'
		WHERE user_id=? AND revoked_at IS NULL AND id<>?`, now, userID, keepSessionID)
	return err
}

// ---- API tokens ----

func (s *Store) CreateAPIToken(ctx context.Context, userID, name, scopes string, expiresInDays int) (string, *APIToken, error) {
	name = strings.TrimSpace(name)
	if name == "" || len(name) > 120 {
		return "", nil, invalidField("name", "token name is required (max 120 chars)")
	}
	scopes = strings.ToLower(strings.TrimSpace(scopes))
	if scopes == "" {
		scopes = "write"
	}
	if scopes != "read" && scopes != "write" {
		return "", nil, invalidField("scopes", "scopes must be read or write")
	}
	if expiresInDays == 0 {
		expiresInDays = APITokenDefaultDays
	}
	if expiresInDays < 1 || expiresInDays > APITokenMaxDays {
		return "", nil, invalidField("expires_in_days", "expires_in_days must be 1..%d", APITokenMaxDays)
	}
	raw, err := randomToken(32)
	if err != nil {
		return "", nil, err
	}
	raw = "yice_pat_" + raw
	now := time.Now().UTC()
	tok := &APIToken{
		ID: auth.NewUUIDv7(), UserID: userID, Name: name,
		TokenPrefix: raw[:len("yice_pat_")+6], Scopes: scopes,
		CreatedAt: now.Format(time.RFC3339),
	}
	exp := now.AddDate(0, 0, expiresInDays).Format(time.RFC3339)
	tok.ExpiresAt = &exp
	_, err = s.DB.ExecContext(ctx, `INSERT INTO yice_api_tokens(id,user_id,name,token_prefix,token_hash,scopes,created_at,expires_at)
		VALUES(?,?,?,?,?,?,?,?)`, tok.ID, tok.UserID, tok.Name, tok.TokenPrefix, auth.HashToken(raw), tok.Scopes, tok.CreatedAt, tok.ExpiresAt)
	if err != nil {
		return "", nil, err
	}
	return raw, tok, nil
}

const apiTokenCols = `id,user_id,name,token_prefix,scopes,created_at,last_seen_at,expires_at,revoked_at`

func scanAPIToken(sc interface{ Scan(dest ...any) error }) (*APIToken, error) {
	var t APIToken
	var last, exp, rev sql.NullString
	err := sc.Scan(&t.ID, &t.UserID, &t.Name, &t.TokenPrefix, &t.Scopes, &t.CreatedAt, &last, &exp, &rev)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	if last.Valid {
		t.LastSeenAt = &last.String
	}
	if exp.Valid {
		t.ExpiresAt = &exp.String
	}
	if rev.Valid {
		t.RevokedAt = &rev.String
	}
	return &t, nil
}

func (s *Store) AuthenticateAPIToken(ctx context.Context, raw string) (*APIToken, *User, error) {
	var tok APIToken
	var last, exp, rev sql.NullString
	var u User
	var email, disabled, locked sql.NullString
	err := s.DB.QueryRowContext(ctx, `SELECT t.id,t.user_id,t.name,t.token_prefix,t.scopes,t.created_at,t.last_seen_at,t.expires_at,t.revoked_at,
		u.id,u.username,u.email,u.password_hash,u.role,u.status,u.created_at,u.updated_at,u.password_changed_at,u.disabled_at,u.failed_attempts,u.locked_until
		FROM yice_api_tokens t JOIN yice_users u ON u.id=t.user_id WHERE t.token_hash=?`, auth.HashToken(raw)).
		Scan(&tok.ID, &tok.UserID, &tok.Name, &tok.TokenPrefix, &tok.Scopes, &tok.CreatedAt, &last, &exp, &rev,
			&u.ID, &u.Username, &email, &u.PasswordHash, &u.Role, &u.Status, &u.CreatedAt, &u.UpdatedAt, &u.PasswordChangedAt, &disabled, &u.FailedAttempts, &locked)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, nil, ErrUnauthorized
		}
		return nil, nil, err
	}
	if last.Valid {
		tok.LastSeenAt = &last.String
	}
	if exp.Valid {
		tok.ExpiresAt = &exp.String
	}
	if rev.Valid {
		tok.RevokedAt = &rev.String
	}
	if email.Valid {
		e := email.String
		u.Email = &e
	}
	if disabled.Valid {
		u.DisabledAt = &disabled.String
	}
	if locked.Valid {
		u.LockedUntil = &locked.String
	}
	now := time.Now().UTC().Format(time.RFC3339)
	if tok.RevokedAt != nil || tok.ExpiresAt == nil || *tok.ExpiresAt <= now {
		return nil, nil, ErrUnauthorized
	}
	if u.Status != StatusActive {
		return nil, nil, ErrAccountDisabled
	}
	touch := true
	if tok.LastSeenAt != nil {
		if last, err := time.Parse(time.RFC3339, *tok.LastSeenAt); err == nil && time.Since(last) < time.Minute {
			touch = false
		}
	}
	if touch {
		_, _ = s.execRetry(ctx, `UPDATE yice_api_tokens SET last_seen_at=? WHERE id=?`, now, tok.ID)
		tok.LastSeenAt = &now
	}
	return &tok, &u, nil
}

func (s *Store) ListAPITokens(ctx context.Context, userID string) ([]*APIToken, error) {
	q := `SELECT ` + apiTokenCols + ` FROM yice_api_tokens`
	args := []any{}
	if userID != "" {
		q += ` WHERE user_id=?`
		args = append(args, userID)
	}
	q += ` ORDER BY created_at DESC, id DESC`
	rows, err := s.DB.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []*APIToken{}
	for rows.Next() {
		tok, err := scanAPIToken(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, tok)
	}
	return out, rows.Err()
}

func (s *Store) RevokeAPIToken(ctx context.Context, id, restrictUserID string) (*APIToken, error) {
	tok, err := scanAPIToken(s.DB.QueryRowContext(ctx, `SELECT `+apiTokenCols+` FROM yice_api_tokens WHERE id=?`, id))
	if err != nil {
		return nil, err
	}
	if restrictUserID != "" && tok.UserID != restrictUserID {
		return nil, ErrNotFound
	}
	if tok.RevokedAt == nil {
		now := Now()
		if _, err := s.DB.ExecContext(ctx, `UPDATE yice_api_tokens SET revoked_at=? WHERE id=?`, now, id); err != nil {
			return nil, err
		}
		tok.RevokedAt = &now
	}
	return tok, nil
}

// RevokeAllAuth revokes all sessions and API tokens (used after backup restore).
func (s *Store) RevokeAllAuth(ctx context.Context) error {
	now := Now()
	return s.Tx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `UPDATE yice_sessions SET revoked_at=?, revoke_reason='restore' WHERE revoked_at IS NULL`, now); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, `UPDATE yice_api_tokens SET revoked_at=? WHERE revoked_at IS NULL`, now)
		return err
	})
}

// BackupSQLiteTo writes a consistent SQLite snapshot using VACUUM INTO.
func (s *Store) BackupSQLiteTo(ctx context.Context, destPath string) error {
	_, err := s.DB.ExecContext(ctx, `VACUUM INTO ?`, destPath)
	return err
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	for n > 0 && (s[n]&0xC0) == 0x80 {
		n--
	}
	return s[:n]
}
