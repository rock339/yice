package api

import (
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"

	"yice/internal/backup"
	"yice/internal/reminder"
	"yice/internal/store"
)

func (s *Server) handleAdminOverview(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	epoch, _ := s.Store.ProjectionEpoch(ctx)
	failed, missed, pending, _ := s.Store.ReminderStats(ctx)
	var dbSize int64
	if info, err := os.Stat(s.Store.Path); err == nil {
		dbSize = info.Size()
	}
	overview := map[string]any{
		"version": Version, "db_size_bytes": dbSize, "projection_epoch": epoch,
		"reminder_stats": map[string]any{"failed": failed, "missed": missed, "pending": pending},
		"startup":        s.Startup,
	}
	if s.SchedulerStats != nil {
		last, errStr, count := s.SchedulerStats()
		hb := ""
		if !last.IsZero() {
			hb = last.UTC().Format(time.RFC3339)
		}
		overview["scheduler"] = map[string]any{"last_heartbeat": hb, "last_error": errStr, "last_count": count}
	}
	bundles, _ := backup.List(s.Store.BackupDir(ctx))
	if len(bundles) > 0 {
		overview["last_backup"] = bundles[0]
	} else {
		overview["last_backup"] = nil
	}
	logs, _ := s.Store.ListAudit(ctx, store.AuditFilter{Limit: 10})
	overview["recent_audit"] = logs
	writeJSON(w, http.StatusOK, overview)
}

func (s *Server) handleAdminListUsers(w http.ResponseWriter, r *http.Request) {
	owner, err := s.Store.GetOwner(r.Context())
	if err != nil {
		writeStoreErr(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"users": []*store.User{owner}})
}

func (s *Server) handleAdminPatchUser(w http.ResponseWriter, r *http.Request) {
	info := authFrom(r)
	id := r.PathValue("id")
	if id != info.User.ID {
		writeError(w, r, http.StatusNotFound, "not_found", "v1 is single-owner", nil)
		return
	}
	var req struct {
		Email *string `json:"email"`
	}
	if err := decodeJSONBody(w, r, &req, 64<<10); err != nil {
		handleDecodeError(w, r, err)
		return
	}
	if req.Email == nil {
		validationFailed(w, r, "email", "email is required")
		return
	}
	u, err := s.Store.UpdateOwnerEmail(r.Context(), id, *req.Email)
	if err != nil {
		if errors.Is(err, store.ErrConflict) {
			writeError(w, r, http.StatusConflict, "email_taken", "email is already in use", nil)
			return
		}
		writeStoreErr(w, r, err)
		return
	}
	s.audit(r, info, "user.email_updated", "user", id, "success", "", "")
	writeJSON(w, http.StatusOK, map[string]any{"user": u})
}

func (s *Server) handleAdminSendReset(w http.ResponseWriter, r *http.Request) {
	info := authFrom(r)
	id := r.PathValue("id")
	if id != info.User.ID {
		writeError(w, r, http.StatusNotFound, "not_found", "v1 is single-owner", nil)
		return
	}
	owner, err := s.Store.GetUserByID(r.Context(), id)
	if err != nil {
		writeStoreErr(w, r, err)
		return
	}
	if owner.Email == nil || *owner.Email == "" {
		writeError(w, r, http.StatusBadRequest, "invalid_request", "owner has no email address", nil)
		return
	}
	raw, expiresAt, err := s.Store.CreateRecoveryToken(r.Context(), id, store.RecoveryTokenTTL)
	if err != nil {
		writeStoreErr(w, r, err)
		return
	}
	link := s.Store.BaseURL(r.Context()) + "/admin/login?token=" + raw
	s.audit(r, info, "user.reset_requested", "user", id, "success", "", "")
	if !s.Store.SMTPConfigured(r.Context()) {
		writeJSON(w, http.StatusOK, map[string]any{
			"accepted": true, "smtp_configured": false, "expires_at": expiresAt,
			"cli_hint": "yice admin reset-password --username " + owner.Username,
		})
		return
	}
	ch := &reminder.SMTPChannel{Store: s.Store}
	_, _, err = ch.Send(r.Context(), reminder.Message{
		ToEmail: *owner.Email, JobID: "test", Title: "一册密码重置",
		Body: fmt.Sprintf("重置链接 15 分钟内有效：\n\n%s\n\n如非本人操作请忽略。", link),
	})
	if err != nil {
		s.Logger.Printf("request_id=%s method=%s path=%s smtp_error: %v", requestIDFrom(r), r.Method, r.URL.Path, err)
		writeError(w, r, http.StatusBadGateway, "smtp_error", "SMTP send failed; verify SMTP settings and server logs with request_id", map[string]any{"retryable": true})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"accepted": true, "smtp_configured": true, "expires_at": expiresAt})
}

func (s *Server) handleAdminDisableUser(w http.ResponseWriter, r *http.Request) {
	info := authFrom(r)
	id := r.PathValue("id")
	if id != info.User.ID {
		writeError(w, r, http.StatusNotFound, "not_found", "v1 is single-owner", nil)
		return
	}
	var req struct {
		Password string `json:"password"`
	}
	if err := decodeJSONBody(w, r, &req, 64<<10); err != nil {
		handleDecodeError(w, r, err)
		return
	}
	if err := s.Store.VerifyUserPassword(r.Context(), id, req.Password); err != nil {
		s.audit(r, info, "user.disable", "user", id, "denied", "invalid_password", "")
		writeError(w, r, http.StatusBadRequest, "invalid_password", "password is incorrect", nil)
		return
	}
	u, err := s.Store.SetOwnerDisabled(r.Context(), id, true, "admin_disabled")
	if err != nil {
		writeStoreErr(w, r, err)
		return
	}
	s.clearSessionCookie(w, r)
	s.audit(r, info, "user.disabled", "user", id, "success", "", "")
	writeJSON(w, http.StatusOK, map[string]any{"disabled": true, "user": u, "enable_hint": "yice admin enable --username " + u.Username})
}

func (s *Server) handleAdminDeleteUser(w http.ResponseWriter, r *http.Request) {
	info := authFrom(r)
	id := r.PathValue("id")
	if id != info.User.ID {
		writeError(w, r, http.StatusNotFound, "not_found", "v1 is single-owner", nil)
		return
	}
	var req struct {
		Password string `json:"password"`
		Username string `json:"username"`
	}
	if err := decodeJSONBody(w, r, &req, 64<<10); err != nil {
		handleDecodeError(w, r, err)
		return
	}
	if req.Username != info.User.Username {
		writeError(w, r, http.StatusBadRequest, "username_mismatch", "username does not match; type the username to confirm deletion", nil)
		return
	}
	if err := s.Store.VerifyUserPassword(r.Context(), id, req.Password); err != nil {
		writeError(w, r, http.StatusBadRequest, "invalid_password", "password is incorrect", nil)
		return
	}
	raw, err := s.Store.DeleteOwnerAccount(r.Context(), id)
	if err != nil {
		writeStoreErr(w, r, err)
		return
	}
	_ = s.Store.WriteSetupTokenFile(raw)
	s.clearSessionCookie(w, r)
	writeJSON(w, http.StatusOK, map[string]any{
		"deleted": true, "setup_required": true, "setup_token_file": s.Store.SetupTokenPath(),
	})
}

func (s *Server) handleAdminListSessions(w http.ResponseWriter, r *http.Request) {
	limit, err := queryInt(r, "limit", 200)
	if err != nil {
		handleDecodeError(w, r, err)
		return
	}
	sessions, err := s.Store.ListSessions(r.Context(), "", store.SessionFilter{
		Status: r.URL.Query().Get("status"), ClientKind: r.URL.Query().Get("client_kind"), Limit: limit,
	})
	if err != nil {
		writeStoreErr(w, r, err)
		return
	}
	info := authFrom(r)
	for _, sess := range sessions {
		if sess.ID == info.SessionID {
			sess.Current = true
		}
		sess.CSRFToken = ""
	}
	writeJSON(w, http.StatusOK, map[string]any{"sessions": sessions})
}

func (s *Server) handleAdminRevokeSession(w http.ResponseWriter, r *http.Request) {
	info := authFrom(r)
	id := r.PathValue("id")
	if _, err := s.Store.RevokeSession(r.Context(), id, "", "admin_revoked"); err != nil {
		writeStoreErr(w, r, err)
		return
	}
	if id == info.SessionID {
		s.clearSessionCookie(w, r)
	}
	s.audit(r, info, "admin.session_revoked", "session", id, "success", "", "")
	writeJSON(w, http.StatusOK, map[string]any{"revoked": true})
}

func (s *Server) handleAdminRevokeOtherSessions(w http.ResponseWriter, r *http.Request) {
	info := authFrom(r)
	if err := s.Store.RevokeOtherSessions(r.Context(), info.User.ID, info.SessionID); err != nil {
		writeStoreErr(w, r, err)
		return
	}
	s.audit(r, info, "admin.sessions_revoked_others", "user", info.User.ID, "success", "", "")
	writeJSON(w, http.StatusOK, map[string]any{"revoked": true})
}

func (s *Server) handleAdminListTokens(w http.ResponseWriter, r *http.Request) {
	tokens, err := s.Store.ListAPITokens(r.Context(), "")
	if err != nil {
		writeStoreErr(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"tokens": tokens})
}

func (s *Server) handleAdminRevokeToken(w http.ResponseWriter, r *http.Request) {
	info := authFrom(r)
	id := r.PathValue("id")
	if _, err := s.Store.RevokeAPIToken(r.Context(), id, ""); err != nil {
		writeStoreErr(w, r, err)
		return
	}
	s.audit(r, info, "admin.token_revoked", "token", id, "success", "", "")
	writeJSON(w, http.StatusOK, map[string]any{"revoked": true})
}

func (s *Server) settingsView(r *http.Request) map[string]any {
	ctx := r.Context()
	cfg, _ := s.Store.GetSMTP(ctx)
	return map[string]any{
		"instance": map[string]any{
			"base_url": s.Store.BaseURL(ctx),
		},
		"smtp": map[string]any{
			"host": cfg.Host, "port": cfg.Port, "tls_mode": cfg.TLSMode, "username": cfg.Username,
			"password_set": cfg.PasswordSet, "from_address": cfg.FromAddress, "from_name": cfg.FromName,
			"enabled": cfg.Enabled, "updated_at": cfg.UpdatedAt,
		},
		"bark": map[string]any{
			"default_server_url": s.Store.GetRuntime(ctx, store.RuntimeBarkDefaultURL, store.DefaultBarkServerURL),
		},
		"backup": map[string]any{
			"dir": s.Store.BackupDir(ctx), "retention": s.Store.BackupRetention(ctx),
		},
		"startup": s.Startup,
	}
}

func (s *Server) handleAdminGetSettings(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.settingsView(r))
}

func (s *Server) handleAdminPutSettings(w http.ResponseWriter, r *http.Request) {
	info := authFrom(r)
	var req struct {
		Instance *struct {
			BaseURL *string `json:"base_url"`
		} `json:"instance"`
		SMTP *struct {
			Host          *string `json:"host"`
			Port          *int    `json:"port"`
			TLSMode       *string `json:"tls_mode"`
			Username      *string `json:"username"`
			Password      *string `json:"password"`
			ClearPassword *bool   `json:"clear_password"`
			FromAddress   *string `json:"from_address"`
			FromName      *string `json:"from_name"`
			Enabled       *bool   `json:"enabled"`
		} `json:"smtp"`
		Bark *struct {
			DefaultServerURL *string `json:"default_server_url"`
		} `json:"bark"`
		Backup *struct {
			Dir       *string `json:"dir"`
			Retention *int    `json:"retention"`
		} `json:"backup"`
	}
	if err := decodeJSONBody(w, r, &req, 128<<10); err != nil {
		handleDecodeError(w, r, err)
		return
	}
	runtime := map[string]string{}
	changed := []string{}
	if req.Instance != nil && req.Instance.BaseURL != nil {
		b := strings.TrimRight(strings.TrimSpace(*req.Instance.BaseURL), "/")
		if b == "" {
			b = store.DefaultBaseURL
		}
		ok, _ := urlIsHTTP(b)
		if !ok {
			validationFailed(w, r, "instance.base_url", "instance.base_url must be http(s) URL")
			return
		}
		runtime[store.RuntimeBaseURL] = b
		changed = append(changed, "base_url")
	}
	if req.Bark != nil && req.Bark.DefaultServerURL != nil {
		b := strings.TrimRight(strings.TrimSpace(*req.Bark.DefaultServerURL), "/")
		ok, _ := urlIsHTTP(b)
		if !ok {
			validationFailed(w, r, "bark.default_server_url", "bark.default_server_url must be http(s) URL")
			return
		}
		runtime[store.RuntimeBarkDefaultURL] = b
		changed = append(changed, "bark.default_server_url")
	}
	if req.Backup != nil {
		if req.Backup.Dir != nil {
			dir := strings.TrimSpace(*req.Backup.Dir)
			if dir == "" {
				dir = s.Store.BackupDir(r.Context())
			}
			runtime[store.RuntimeBackupDir] = dir
			changed = append(changed, "backup.dir")
		}
		if req.Backup.Retention != nil {
			if *req.Backup.Retention < 1 || *req.Backup.Retention > 365 {
				validationFailed(w, r, "backup.retention", "backup.retention must be 1..365")
				return
			}
			runtime[store.RuntimeBackupRetention] = strconv.Itoa(*req.Backup.Retention)
			changed = append(changed, "backup.retention")
		}
	}
	if len(runtime) > 0 {
		if err := s.Store.SetRuntime(r.Context(), runtime); err != nil {
			writeStoreErr(w, r, err)
			return
		}
	}
	if req.SMTP != nil {
		cur, err := s.Store.GetSMTP(r.Context())
		if err != nil {
			writeStoreErr(w, r, err)
			return
		}
		next := *cur
		if req.SMTP.Host != nil {
			next.Host = *req.SMTP.Host
		}
		if req.SMTP.Port != nil {
			next.Port = *req.SMTP.Port
		}
		if req.SMTP.TLSMode != nil {
			next.TLSMode = *req.SMTP.TLSMode
		}
		if req.SMTP.Username != nil {
			next.Username = *req.SMTP.Username
		}
		if req.SMTP.FromAddress != nil {
			next.FromAddress = *req.SMTP.FromAddress
		}
		if req.SMTP.FromName != nil {
			next.FromName = *req.SMTP.FromName
		}
		if req.SMTP.Enabled != nil {
			next.Enabled = *req.SMTP.Enabled
		}
		var newPassword *string
		if req.SMTP.ClearPassword != nil && *req.SMTP.ClearPassword {
			empty := ""
			newPassword = &empty
			changed = append(changed, "smtp.password")
		} else if req.SMTP.Password != nil && *req.SMTP.Password != "" {
			newPassword = req.SMTP.Password
			changed = append(changed, "smtp.password")
		}
		if _, err := s.Store.SaveSMTP(r.Context(), next, newPassword); err != nil {
			writeStoreErr(w, r, err)
			return
		}
		changed = append(changed, "smtp")
	}
	if len(changed) == 0 {
		writeError(w, r, http.StatusBadRequest, "invalid_request", "no settings provided", nil)
		return
	}
	s.audit(r, info, "settings.updated", "settings", "", "success", "", strings.Join(changed, ","))
	writeJSON(w, http.StatusOK, s.settingsView(r))
}

func (s *Server) handleAdminTestSMTP(w http.ResponseWriter, r *http.Request) {
	info := authFrom(r)
	var req struct {
		To string `json:"to"`
	}
	if err := decodeJSONBody(w, r, &req, 64<<10); err != nil {
		handleDecodeError(w, r, err)
		return
	}
	if strings.TrimSpace(req.To) == "" {
		var owner *store.User
		owner, _ = s.Store.GetUserByID(r.Context(), info.User.ID)
		if owner != nil && owner.Email != nil {
			req.To = *owner.Email
		}
	}
	ch := &reminder.SMTPChannel{Store: s.Store}
	if _, err := ch.SendTest(r.Context(), req.To); err != nil {
		s.Logger.Printf("request_id=%s method=%s path=%s smtp_test_failed: %v", requestIDFrom(r), r.Method, r.URL.Path, err)
		writeError(w, r, http.StatusBadGateway, "smtp_test_failed", "SMTP test failed; verify SMTP settings and server logs with request_id", map[string]any{"retryable": true})
		return
	}
	s.audit(r, info, "settings.smtp_tested", "settings", "", "success", "", "")
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleAdminTestBark(w http.ResponseWriter, r *http.Request) {
	info := authFrom(r)
	var req struct {
		DeviceID string `json:"device_id"`
	}
	if err := decodeJSONBody(w, r, &req, 64<<10); err != nil {
		handleDecodeError(w, r, err)
		return
	}
	var dev *store.BarkDevice
	if req.DeviceID != "" {
		var err error
		dev, err = s.Store.GetBarkDevice(r.Context(), info.User.ID, req.DeviceID)
		if err != nil {
			writeStoreErr(w, r, err)
			return
		}
	} else {
		devices, _ := s.Store.ListBarkDevices(r.Context(), info.User.ID)
		for _, d := range devices {
			if d.Enabled {
				dev = d
				break
			}
		}
	}
	if dev == nil {
		writeError(w, r, http.StatusBadRequest, "invalid_request", "no enabled bark device configured", nil)
		return
	}
	ch := &reminder.BarkChannel{Store: s.Store}
	if err := ch.SendTest(r.Context(), dev); err != nil {
		s.Logger.Printf("request_id=%s method=%s path=%s bark_test_failed: %v", requestIDFrom(r), r.Method, r.URL.Path, err)
		writeError(w, r, http.StatusBadGateway, "bark_test_failed", "Bark test failed; verify device key/server URL and server logs with request_id", map[string]any{"retryable": true})
		return
	}
	s.audit(r, info, "settings.bark_tested", "bark_device", dev.ID, "success", "", "")
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) auditFilterFromRequest(r *http.Request) (store.AuditFilter, error) {
	q := r.URL.Query()
	beforeID := int64(0)
	if v := q.Get("before_id"); v != "" {
		n, err := strconv.ParseInt(v, 10, 64)
		if err != nil || n < 0 {
			return store.AuditFilter{}, badRequest("invalid before_id")
		}
		beforeID = n
	}
	limit, err := queryInt(r, "limit", 50)
	if err != nil {
		return store.AuditFilter{}, err
	}
	return store.AuditFilter{
		Action: q.Get("action"), ActorID: q.Get("actor_id"), TargetType: q.Get("target_type"),
		Result: q.Get("result"), From: q.Get("from"), To: q.Get("to"), BeforeID: beforeID, Limit: limit,
	}, nil
}

func (s *Server) handleAdminAudit(w http.ResponseWriter, r *http.Request) {
	f, err := s.auditFilterFromRequest(r)
	if err != nil {
		handleDecodeError(w, r, err)
		return
	}
	logs, err := s.Store.ListAudit(r.Context(), f)
	if err != nil {
		writeStoreErr(w, r, err)
		return
	}
	next := int64(0)
	if len(logs) > 0 {
		next = logs[len(logs)-1].ID
	}
	writeJSON(w, http.StatusOK, map[string]any{"logs": logs, "next_before_id": next})
}

func (s *Server) handleAdminAuditExport(w http.ResponseWriter, r *http.Request) {
	info := authFrom(r)
	f, err := s.auditFilterFromRequest(r)
	if err != nil {
		handleDecodeError(w, r, err)
		return
	}
	f.BeforeID = 0
	f.Limit = 100000
	logs, err := s.Store.ListAuditAsc(r.Context(), f)
	if err != nil {
		writeStoreErr(w, r, err)
		return
	}
	format := strings.ToLower(r.URL.Query().Get("format"))
	if format == "" {
		format = "json"
	}
	if format != "csv" && format != "json" {
		validationFailed(w, r, "format", "format must be csv or json")
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	var writeErr error
	switch format {
	case "csv":
		w.Header().Set("Content-Type", "text/csv; charset=utf-8")
		w.Header().Set("Content-Disposition", `attachment; filename="yice-audit.csv"`)
		cw := csv.NewWriter(w)
		if err := cw.Write([]string{"id", "created_at", "actor_type", "actor_id", "action", "target_type", "target_id", "result", "reason_code", "ip", "user_agent", "detail"}); err != nil {
			writeErr = err
			break
		}
		for _, a := range logs {
			if err := cw.Write([]string{
				strconv.FormatInt(a.ID, 10), a.CreatedAt, a.ActorType, a.ActorID, a.Action,
				a.TargetType, a.TargetID, a.Result, a.ReasonCode, a.IP, a.UserAgent, a.Detail,
			}); err != nil {
				writeErr = err
				break
			}
		}
		cw.Flush()
		if writeErr == nil {
			writeErr = cw.Error()
		}
	case "json":
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.Header().Set("Content-Disposition", `attachment; filename="yice-audit.json"`)
		enc := json.NewEncoder(w)
		enc.SetIndent("", "  ")
		writeErr = enc.Encode(map[string]any{"exported_at": store.Now(), "logs": logs})
	}
	if writeErr != nil {
		s.Logger.Printf("request_id=%s method=%s path=%s audit export failed: %v", requestIDFrom(r), r.Method, r.URL.Path, writeErr)
		s.audit(r, info, "audit.exported", "audit", "", "failure", "export_failed", format)
		return
	}
	s.audit(r, info, "audit.exported", "audit", "", "success", "", format)
}

func (s *Server) handleAdminListBackups(w http.ResponseWriter, r *http.Request) {
	dir := s.Store.BackupDir(r.Context())
	bundles, err := backup.List(dir)
	if err != nil {
		writeStoreErr(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"dir": dir, "retention": s.Store.BackupRetention(r.Context()), "backups": bundles})
}

func (s *Server) handleAdminCreateBackup(w http.ResponseWriter, r *http.Request) {
	info := authFrom(r)
	b, err := backup.Create(r.Context(), s.Store, s.Store.BackupDir(r.Context()), s.Store.BackupRetention(r.Context()))
	if err != nil {
		s.Logger.Printf("request_id=%s method=%s path=%s backup_failed: %v", requestIDFrom(r), r.Method, r.URL.Path, err)
		writeError(w, r, http.StatusInternalServerError, "backup_failed", "backup failed; check server storage and logs with request_id", map[string]any{"retryable": false})
		return
	}
	s.audit(r, info, "backup.created", "instance", b.Name, "success", "", "")
	writeJSON(w, http.StatusCreated, b)
}

func urlIsHTTP(raw string) (bool, error) {
	s := strings.TrimSpace(raw)
	if !strings.HasPrefix(s, "http://") && !strings.HasPrefix(s, "https://") {
		return false, fmt.Errorf("invalid url")
	}
	rest := strings.TrimPrefix(strings.TrimPrefix(s, "http://"), "https://")
	if rest == "" || strings.HasPrefix(rest, "/") {
		return false, fmt.Errorf("invalid url")
	}
	return true, nil
}

var _ = io.Discard
