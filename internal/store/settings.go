package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"yice/internal/auth"
)

const (
	RuntimeBaseURL          = "base_url"
	RuntimeBackupDir        = "backup_dir"
	RuntimeBackupRetention  = "backup_retention"
	RuntimeBarkDefaultURL   = "bark_default_server_url"
	RuntimePublicAccessNote = "public_access_note"

	DefaultBaseURL         = "http://localhost:8080"
	DefaultBackupRetention = 7
	DefaultBarkServerURL   = "https://api.day.app"
)

func (s *Store) GetRuntime(ctx context.Context, key, def string) string {
	var v string
	err := s.DB.QueryRowContext(ctx, `SELECT value FROM yice_runtime_settings WHERE key=?`, key).Scan(&v)
	if err != nil || v == "" {
		return def
	}
	return v
}

func (s *Store) SetRuntime(ctx context.Context, values map[string]string) error {
	now := Now()
	return s.Tx(ctx, func(tx *sql.Tx) error {
		for k, v := range values {
			if _, err := tx.Exec(`INSERT INTO yice_runtime_settings(key,value,updated_at) VALUES(?,?,?)
				ON CONFLICT(key) DO UPDATE SET value=excluded.value, updated_at=excluded.updated_at`, k, v, now); err != nil {
				return err
			}
		}
		return nil
	})
}

func (s *Store) BaseURL(ctx context.Context) string {
	return strings.TrimRight(s.GetRuntime(ctx, RuntimeBaseURL, DefaultBaseURL), "/")
}

func (s *Store) BackupDir(ctx context.Context) string {
	dir := s.GetRuntime(ctx, RuntimeBackupDir, "")
	if dir == "" {
		return filepathJoin(s.Dir, "backups")
	}
	return dir
}

func filepathJoin(dir, name string) string {
	if dir == "." || dir == "" {
		return name
	}
	return strings.TrimRight(dir, "/") + "/" + name
}

func (s *Store) BackupRetention(ctx context.Context) int {
	raw := s.GetRuntime(ctx, RuntimeBackupRetention, "")
	var n int
	if _, err := fmt.Sscanf(raw, "%d", &n); err != nil || n < 1 {
		return DefaultBackupRetention
	}
	return n
}

// ---- SMTP ----

func (s *Store) GetSMTP(ctx context.Context) (*SMTPConfig, error) {
	var c SMTPConfig
	var enc string
	var enabled int
	err := s.DB.QueryRowContext(ctx, `SELECT host,port,tls_mode,username,password_enc,from_address,from_name,enabled,updated_at
		FROM yice_smtp_settings WHERE id=1`).
		Scan(&c.Host, &c.Port, &c.TLSMode, &c.Username, &enc, &c.FromAddress, &c.FromName, &enabled, &c.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return &SMTPConfig{Port: 587, TLSMode: "starttls", UpdatedAt: Now()}, nil
	}
	if err != nil {
		return nil, err
	}
	c.PasswordSet = enc != ""
	if enc != "" {
		if pw, err := s.DecryptSecret(enc); err == nil {
			c.Password = pw
		}
	}
	c.Enabled = enabled != 0
	return &c, nil
}

// SaveSMTP updates SMTP settings. If newPassword is non-nil its value is
// encrypted (an empty value clears the stored password).
func (s *Store) SaveSMTP(ctx context.Context, c SMTPConfig, newPassword *string) (*SMTPConfig, error) {
	if c.Port == 0 {
		c.Port = 587
	}
	if c.Port < 1 || c.Port > 65535 {
		return nil, invalidField("smtp.port", "port must be 1..65535")
	}
	if c.TLSMode == "" {
		c.TLSMode = "starttls"
	}
	if c.TLSMode != "none" && c.TLSMode != "starttls" && c.TLSMode != "tls" {
		return nil, invalidField("smtp.tls_mode", "tls_mode must be none, starttls or tls")
	}
	c.Host = strings.TrimSpace(c.Host)
	c.Username = strings.TrimSpace(c.Username)
	c.FromAddress = strings.TrimSpace(c.FromAddress)
	c.FromName = strings.TrimSpace(c.FromName)
	if len(c.Host) > 255 || len(c.FromAddress) > 255 || len(c.FromName) > 120 || len(c.Username) > 255 {
		return nil, invalidField("smtp", "smtp field too long")
	}
	var encPtr *string
	if newPassword != nil {
		enc, err := s.EncryptSecret(*newPassword)
		if err != nil {
			return nil, err
		}
		encPtr = &enc
	}
	now := Now()
	if encPtr != nil {
		_, err := s.DB.ExecContext(ctx, `UPDATE yice_smtp_settings SET host=?,port=?,tls_mode=?,username=?,password_enc=?,from_address=?,from_name=?,enabled=?,updated_at=? WHERE id=1`,
			c.Host, c.Port, c.TLSMode, c.Username, *encPtr, c.FromAddress, c.FromName, boolInt(c.Enabled), now)
		if err != nil {
			return nil, err
		}
	} else {
		_, err := s.DB.ExecContext(ctx, `UPDATE yice_smtp_settings SET host=?,port=?,tls_mode=?,username=?,from_address=?,from_name=?,enabled=?,updated_at=? WHERE id=1`,
			c.Host, c.Port, c.TLSMode, c.Username, c.FromAddress, c.FromName, boolInt(c.Enabled), now)
		if err != nil {
			return nil, err
		}
	}
	return s.GetSMTP(ctx)
}

func (s *Store) SMTPConfigured(ctx context.Context) bool {
	c, err := s.GetSMTP(ctx)
	if err != nil {
		return false
	}
	return c.Enabled && strings.TrimSpace(c.Host) != "" && strings.TrimSpace(c.FromAddress) != ""
}

// ---- Bark devices ----

func (s *Store) ListBarkDevices(ctx context.Context, ownerID string) ([]*BarkDevice, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT id,owner_id,label,server_url,device_key_enc,enabled,last_ok_at,last_error_code,created_at,updated_at
		FROM yice_bark_devices WHERE owner_id=? ORDER BY created_at ASC, id ASC`, ownerID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []*BarkDevice{}
	for rows.Next() {
		d, err := s.scanBark(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

func (s *Store) scanBark(sc interface{ Scan(dest ...any) error }) (*BarkDevice, error) {
	var d BarkDevice
	var enc string
	var enabled int
	var lastOK sql.NullString
	err := sc.Scan(&d.ID, &d.OwnerID, &d.Label, &d.ServerURL, &enc, &enabled, &lastOK, &d.LastErrorCode, &d.CreatedAt, &d.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	d.DeviceKeySet = enc != ""
	if enc != "" {
		if key, err := s.DecryptSecret(enc); err == nil {
			d.DeviceKey = key
		}
	}
	d.Enabled = enabled != 0
	d.LastOKAt = scanNull(lastOK)
	return &d, nil
}

func (s *Store) GetBarkDevice(ctx context.Context, ownerID, id string) (*BarkDevice, error) {
	return s.scanBark(s.DB.QueryRowContext(ctx, `SELECT id,owner_id,label,server_url,device_key_enc,enabled,last_ok_at,last_error_code,created_at,updated_at
		FROM yice_bark_devices WHERE owner_id=? AND id=?`, ownerID, id))
}

func (s *Store) CreateBarkDevice(ctx context.Context, ownerID, label, serverURL, deviceKey string, enabled bool) (*BarkDevice, error) {
	serverURL = strings.TrimRight(strings.TrimSpace(serverURL), "/")
	if serverURL == "" {
		serverURL = strings.TrimRight(s.GetRuntime(ctx, RuntimeBarkDefaultURL, DefaultBarkServerURL), "/")
	}
	if !validHTTPURL(serverURL) {
		return nil, invalidField("server_url", "invalid server_url")
	}
	if strings.TrimSpace(deviceKey) == "" {
		return nil, invalidField("device_key", "device_key is required")
	}
	enc, err := s.EncryptSecret(strings.TrimSpace(deviceKey))
	if err != nil {
		return nil, err
	}
	now := Now()
	d := &BarkDevice{
		ID: auth.NewUUIDv7(), OwnerID: ownerID, Label: strings.TrimSpace(label), ServerURL: serverURL,
		Enabled: enabled, CreatedAt: now, UpdatedAt: now,
	}
	_, err = s.DB.ExecContext(ctx, `INSERT INTO yice_bark_devices(id,owner_id,label,server_url,device_key_enc,enabled,created_at,updated_at)
		VALUES(?,?,?,?,?,?,?,?)`, d.ID, d.OwnerID, truncTo(d.Label, 120), d.ServerURL, enc, boolInt(d.Enabled), d.CreatedAt, d.UpdatedAt)
	if err != nil {
		return nil, err
	}
	return s.GetBarkDevice(ctx, ownerID, d.ID)
}

func (s *Store) UpdateBarkDevice(ctx context.Context, ownerID, id string, label, serverURL *string, deviceKey *string, enabled *bool) (*BarkDevice, error) {
	d, err := s.GetBarkDevice(ctx, ownerID, id)
	if err != nil {
		return nil, err
	}
	if label != nil {
		d.Label = truncTo(*label, 120)
	}
	if serverURL != nil {
		u := strings.TrimRight(strings.TrimSpace(*serverURL), "/")
		if !validHTTPURL(u) {
			return nil, invalidField("server_url", "invalid server_url")
		}
		d.ServerURL = u
	}
	if enabled != nil {
		d.Enabled = *enabled
	}
	if deviceKey != nil {
		enc, err := s.EncryptSecret(strings.TrimSpace(*deviceKey))
		if err != nil {
			return nil, err
		}
		if _, err := s.DB.ExecContext(ctx, `UPDATE yice_bark_devices SET label=?,server_url=?,device_key_enc=?,enabled=?,updated_at=? WHERE owner_id=? AND id=?`,
			d.Label, d.ServerURL, enc, boolInt(d.Enabled), Now(), ownerID, id); err != nil {
			return nil, err
		}
	} else {
		if _, err := s.DB.ExecContext(ctx, `UPDATE yice_bark_devices SET label=?,server_url=?,enabled=?,updated_at=? WHERE owner_id=? AND id=?`,
			d.Label, d.ServerURL, boolInt(d.Enabled), Now(), ownerID, id); err != nil {
			return nil, err
		}
	}
	return s.GetBarkDevice(ctx, ownerID, id)
}

func (s *Store) DeleteBarkDevice(ctx context.Context, ownerID, id string) error {
	res, err := s.DB.ExecContext(ctx, `DELETE FROM yice_bark_devices WHERE owner_id=? AND id=?`, ownerID, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

func (s *Store) RecordBarkResult(ctx context.Context, ownerID, id string, ok bool, errCode string) {
	now := Now()
	if ok {
		_, _ = s.DB.ExecContext(ctx, `UPDATE yice_bark_devices SET last_ok_at=?, last_error_code='', updated_at=? WHERE owner_id=? AND id=?`, now, now, ownerID, id)
	} else {
		_, _ = s.DB.ExecContext(ctx, `UPDATE yice_bark_devices SET last_error_code=?, updated_at=? WHERE owner_id=? AND id=?`, errCode, now, ownerID, id)
	}
}

// ---- User settings ----

func defaultUserSettings(ownerID, notifyEmail string) *UserSettings {
	return &UserSettings{
		OwnerID: ownerID, Timezone: "Asia/Shanghai", Locale: "zh-CN", NotifyEmail: notifyEmail,
		QuietHoursEnabled: false, QuietStartMin: 22 * 60, QuietEndMin: 8 * 60,
		DefaultChannelsMask: ChannelMaskSMTP | ChannelMaskBark, IncludeContent: false, UpdatedAt: Now(),
	}
}

func (s *Store) GetUserSettings(ctx context.Context, ownerID string) (*UserSettings, error) {
	return s.getUserSettingsQuery(ctx, s.DB, ownerID)
}

func (s *Store) getUserSettingsQuery(ctx context.Context, q dbTX, ownerID string) (*UserSettings, error) {
	var u UserSettings
	var quiet, include int
	err := q.QueryRowContext(ctx, `SELECT owner_id,timezone,locale,notify_email,quiet_hours_enabled,quiet_start_min,quiet_end_min,default_channels_mask,include_content,updated_at
		FROM yice_user_settings WHERE owner_id=?`, ownerID).
		Scan(&u.OwnerID, &u.Timezone, &u.Locale, &u.NotifyEmail, &quiet, &u.QuietStartMin, &u.QuietEndMin, &u.DefaultChannelsMask, &include, &u.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		email := ""
		var usrEmail sql.NullString
		if e := q.QueryRowContext(ctx, `SELECT email FROM yice_users WHERE id=?`, ownerID).Scan(&usrEmail); e == nil {
			email = usrEmail.String
		}
		d := defaultUserSettings(ownerID, email)
		if _, err := q.ExecContext(ctx, `INSERT OR IGNORE INTO yice_user_settings(owner_id,timezone,locale,notify_email,quiet_hours_enabled,quiet_start_min,quiet_end_min,default_channels_mask,include_content,updated_at)
			VALUES(?,?,?,?,?,?,?,?,?,?)`, d.OwnerID, d.Timezone, d.Locale, d.NotifyEmail, boolInt(d.QuietHoursEnabled), d.QuietStartMin, d.QuietEndMin, d.DefaultChannelsMask, boolInt(d.IncludeContent), d.UpdatedAt); err != nil {
			return nil, err
		}
		return d, nil
	}
	if err != nil {
		return nil, err
	}
	u.QuietHoursEnabled = quiet != 0
	u.IncludeContent = include != 0
	return &u, nil
}

func (s *Store) SaveUserSettings(ctx context.Context, u *UserSettings) (*UserSettings, error) {
	if err := validateTZ(u.Timezone); err != nil {
		return nil, err
	}
	if u.QuietStartMin < 0 || u.QuietStartMin >= 24*60 || u.QuietEndMin < 0 || u.QuietEndMin >= 24*60 {
		return nil, invalidField("quiet_hours", "quiet hours minutes must be 0..1439")
	}
	if u.DefaultChannelsMask < 0 || u.DefaultChannelsMask > (ChannelMaskSMTP|ChannelMaskBark) {
		return nil, invalidField("default_channels_mask", "default_channels_mask invalid")
	}
	u.UpdatedAt = Now()
	_, err := s.DB.ExecContext(ctx, `INSERT INTO yice_user_settings(owner_id,timezone,locale,notify_email,quiet_hours_enabled,quiet_start_min,quiet_end_min,default_channels_mask,include_content,updated_at)
		VALUES(?,?,?,?,?,?,?,?,?,?)
		ON CONFLICT(owner_id) DO UPDATE SET timezone=excluded.timezone, locale=excluded.locale, notify_email=excluded.notify_email,
		  quiet_hours_enabled=excluded.quiet_hours_enabled, quiet_start_min=excluded.quiet_start_min, quiet_end_min=excluded.quiet_end_min,
		  default_channels_mask=excluded.default_channels_mask, include_content=excluded.include_content, updated_at=excluded.updated_at`,
		u.OwnerID, u.Timezone, u.Locale, u.NotifyEmail, boolInt(u.QuietHoursEnabled), u.QuietStartMin, u.QuietEndMin, u.DefaultChannelsMask, boolInt(u.IncludeContent), u.UpdatedAt)
	if err != nil {
		return nil, err
	}
	return s.GetUserSettings(ctx, u.OwnerID)
}

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

func truncTo(s string, n int) string {
	r := []rune(s)
	if len(r) > n {
		return string(r[:n])
	}
	return s
}

func validHTTPURL(raw string) bool {
	u, err := urlParse(raw)
	if err != nil || u.Host == "" {
		return false
	}
	return u.Scheme == "http" || u.Scheme == "https"
}

// Keep net/url import local helper to avoid name clashes.
func urlParse(raw string) (*parsedURL, error) {
	return parseURL(raw)
}

type parsedURL struct {
	Scheme string
	Host   string
}

func parseURL(raw string) (*parsedURL, error) {
	s := strings.TrimSpace(raw)
	i := strings.Index(s, "://")
	if i <= 0 {
		return nil, fmt.Errorf("missing scheme")
	}
	scheme := strings.ToLower(s[:i])
	rest := s[i+3:]
	host := rest
	if j := strings.IndexAny(rest, "/?#"); j >= 0 {
		host = rest[:j]
	}
	if host == "" {
		return nil, fmt.Errorf("missing host")
	}
	return &parsedURL{Scheme: scheme, Host: host}, nil
}

func (s *Store) runtimeUpdatedAt() string { return time.Now().UTC().Format(time.RFC3339) }
