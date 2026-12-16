package api

import (
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"

	"yice/internal/reminder"
	"yice/internal/store"
)

func (s *Server) handleSetupStatus(w http.ResponseWriter, r *http.Request) {
	initialized, err := s.Store.IsInitialized(r.Context())
	if err != nil {
		writeStoreErr(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"initialized": initialized, "setup_required": !initialized, "version": Version,
		"instance_name": "一册",
	})
}

func (s *Server) handleSetup(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Token      string `json:"token"`
		Username   string `json:"username"`
		Email      string `json:"email"`
		Password   string `json:"password"`
		ClientKind string `json:"client_kind"`
		DeviceName string `json:"device_name"`
	}
	if err := decodeJSONBody(w, r, &req, 64<<10); err != nil {
		handleDecodeError(w, r, err)
		return
	}
	user, err := s.Store.SetupOwner(r.Context(), req.Token, req.Username, req.Email, req.Password)
	if err != nil {
		switch {
		case errors.Is(err, store.ErrConflict):
			writeError(w, r, http.StatusConflict, "already_initialized", "owner account already exists", nil)
		case errors.Is(err, store.ErrUnauthorized):
			s.audit(r, nil, "setup.failed", "instance", "1", "failure", "invalid_setup_token", "")
			writeError(w, r, http.StatusBadRequest, "invalid_setup_token", "setup token is invalid, used, or expired", nil)
		case errors.Is(err, store.ErrInvalid):
			writeError(w, r, http.StatusBadRequest, "invalid_request", err.Error(), nil)
		default:
			writeStoreErr(w, r, err)
		}
		return
	}
	s.Store.RemoveSetupTokenFile()
	if req.ClientKind == "" {
		req.ClientKind = store.ClientWeb
	}
	raw, sess, err := s.Store.CreateSession(r.Context(), user.ID, req.ClientKind, req.DeviceName, r.UserAgent(), clientIP(r), 0)
	if err != nil {
		writeStoreErr(w, r, err)
		return
	}
	resp := map[string]any{"user": user, "session": sess, "csrf_token": sess.CSRFToken}
	if req.ClientKind == store.ClientWeb {
		if exp, err := time.Parse(time.RFC3339, sess.ExpiresAt); err == nil {
			s.setSessionCookie(w, r, raw, exp)
		}
	} else {
		resp["token"] = raw
	}
	s.audit(r, &AuthInfo{User: user}, "setup.completed", "instance", "1", "success", "", "")
	writeJSON(w, http.StatusCreated, resp)
}

func (s *Server) handleLogin(w http.ResponseWriter, r *http.Request) {
	ip := clientIP(r)
	if locked, retry := s.checkIPRate(ip); locked {
		writeError(w, r, http.StatusTooManyRequests, "rate_limited", "too many failed login attempts; try later", map[string]any{"retry_after_sec": retry})
		return
	}
	var req struct {
		Login      string `json:"login"`
		Username   string `json:"username"`
		Email      string `json:"email"`
		Password   string `json:"password"`
		ClientKind string `json:"client_kind"`
		DeviceName string `json:"device_name"`
	}
	if err := decodeJSONBody(w, r, &req, 64<<10); err != nil {
		handleDecodeError(w, r, err)
		return
	}
	login := req.Login
	if login == "" {
		login = req.Username
	}
	if login == "" {
		login = req.Email
	}
	user, err := s.Store.Authenticate(r.Context(), login, req.Password)
	if err != nil {
		switch {
		case errors.Is(err, store.ErrAccountLocked):
			s.audit(r, nil, "auth.login", "user", "", "failure", "account_locked", "")
			writeError(w, r, http.StatusTooManyRequests, "account_locked", "account temporarily locked after repeated failures", nil)
		case errors.Is(err, store.ErrAccountDisabled):
			s.recordIPFailure(ip)
			s.audit(r, nil, "auth.login", "user", "", "failure", "account_disabled", "")
			writeError(w, r, http.StatusForbidden, "account_disabled", "account is disabled", nil)
		default:
			s.recordIPFailure(ip)
			s.audit(r, nil, "auth.login", "user", "", "failure", "invalid_credentials", "")
			writeError(w, r, http.StatusUnauthorized, "invalid_credentials", "username or password is incorrect", nil)
		}
		return
	}
	s.clearIPFailures(ip)
	if req.ClientKind == "" {
		req.ClientKind = store.ClientWeb
	}
	raw, sess, err := s.Store.CreateSession(r.Context(), user.ID, req.ClientKind, req.DeviceName, r.UserAgent(), ip, 0)
	if err != nil {
		writeStoreErr(w, r, err)
		return
	}
	resp := map[string]any{"user": user, "session": sess, "csrf_token": sess.CSRFToken}
	if req.ClientKind == store.ClientWeb {
		if exp, err := time.Parse(time.RFC3339, sess.ExpiresAt); err == nil {
			s.setSessionCookie(w, r, raw, exp)
		}
	} else {
		resp["token"] = raw
	}
	s.audit(r, &AuthInfo{User: user}, "auth.login", "session", sess.ID, "success", "", "")
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) handleLogout(w http.ResponseWriter, r *http.Request) {
	info := authFrom(r)
	if info.SessionID != "" {
		_, _ = s.Store.RevokeSession(r.Context(), info.SessionID, info.User.ID, "logout")
	}
	s.clearSessionCookie(w, r)
	s.audit(r, info, "auth.logout", "session", info.SessionID, "success", "", "")
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleMe(w http.ResponseWriter, r *http.Request) {
	info := authFrom(r)
	authType := "session"
	sessionID := info.SessionID
	tokenID := ""
	scopes := ""
	if info.ViaToken {
		authType = "token"
		if info.Token != nil {
			tokenID = info.Token.ID
			scopes = info.Token.Scopes
		}
	}
	resp := map[string]any{
		"user": info.User,
		"auth": map[string]any{"type": authType, "session_id": sessionID, "token_id": tokenID, "scopes": scopes},
	}
	if info.Session != nil {
		resp["session"] = info.Session
		resp["csrf_token"] = info.Session.CSRFToken
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) handleChangePassword(w http.ResponseWriter, r *http.Request) {
	info := authFrom(r)
	var req struct {
		CurrentPassword string `json:"current_password"`
		NewPassword     string `json:"new_password"`
	}
	if err := decodeJSONBody(w, r, &req, 64<<10); err != nil {
		handleDecodeError(w, r, err)
		return
	}
	rotated, err := s.Store.ChangePassword(r.Context(), info.User.ID, req.CurrentPassword, req.NewPassword, info.SessionID)
	if err != nil {
		switch {
		case errors.Is(err, store.ErrUnauthorized):
			writeError(w, r, http.StatusBadRequest, "invalid_password", "current password is incorrect", nil)
		case errors.Is(err, store.ErrInvalid):
			writeError(w, r, http.StatusBadRequest, "invalid_password", err.Error(), nil)
		default:
			writeStoreErr(w, r, err)
		}
		return
	}
	resp := map[string]any{"ok": true}
	if rotated != "" {
		if sess, err := s.Store.GetSession(r.Context(), info.SessionID); err == nil {
			if exp, err := time.Parse(time.RFC3339, sess.ExpiresAt); err == nil {
				s.setSessionCookie(w, r, rotated, exp)
			}
		}
		resp["csrf_token"] = info.CSRFToken
		if info.ViaCookie {
			// cookie updated; raw token remains HttpOnly
		} else {
			resp["token"] = rotated
		}
	}
	s.audit(r, info, "auth.password_changed", "user", info.User.ID, "success", "", "")
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) handleForgotPassword(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Email string `json:"email"`
	}
	if err := decodeJSONBody(w, r, &req, 64<<10); err != nil {
		handleDecodeError(w, r, err)
		return
	}
	email := strings.TrimSpace(req.Email)
	if email != "" {
		if user, err := s.Store.GetUserByEmail(r.Context(), email); err == nil && user.Status == store.StatusActive {
			raw, _, err := s.Store.CreateRecoveryToken(r.Context(), user.ID, store.RecoveryTokenTTL)
			if err == nil {
				link := s.Store.BaseURL(r.Context()) + "/admin/login?token=" + url.QueryEscape(raw)
				s.audit(r, nil, "auth.password_reset_requested", "user", user.ID, "success", "", "")
				if s.Store.SMTPConfigured(r.Context()) {
					ch := &reminder.SMTPChannel{Store: s.Store}
					msg := reminder.Message{
						ToEmail: email, JobID: "test", Title: "一册密码重置",
						Body: fmt.Sprintf("重置链接 15 分钟内有效：\n\n%s\n\n如非本人操作请忽略。", link),
					}
					if _, _, sendErr := ch.Send(r.Context(), msg); sendErr != nil {
						s.Logger.Printf("password reset email failed: %v", sendErr)
					}
				}
			}
		}
	}
	writeJSON(w, http.StatusAccepted, map[string]any{"ok": true})
}

func (s *Server) handleResetPassword(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Token       string `json:"token"`
		NewPassword string `json:"new_password"`
	}
	if err := decodeJSONBody(w, r, &req, 64<<10); err != nil {
		handleDecodeError(w, r, err)
		return
	}
	user, err := s.Store.ResetPasswordWithToken(r.Context(), req.Token, req.NewPassword)
	if err != nil {
		switch {
		case errors.Is(err, store.ErrUnauthorized):
			writeError(w, r, http.StatusBadRequest, "invalid_token", "reset token is invalid, used, or expired", nil)
		case errors.Is(err, store.ErrInvalid):
			writeError(w, r, http.StatusBadRequest, "invalid_request", err.Error(), nil)
		default:
			writeStoreErr(w, r, err)
		}
		return
	}
	s.audit(r, &AuthInfo{User: user}, "auth.password_reset", "user", user.ID, "success", "", "")
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "username": user.Username})
}

func (s *Server) handleListSessions(w http.ResponseWriter, r *http.Request) {
	info := authFrom(r)
	limit, err := queryInt(r, "limit", 200)
	if err != nil {
		handleDecodeError(w, r, err)
		return
	}
	sessions, err := s.Store.ListSessions(r.Context(), info.User.ID, store.SessionFilter{
		Status: r.URL.Query().Get("status"), ClientKind: r.URL.Query().Get("client_kind"), Limit: limit,
	})
	if err != nil {
		writeStoreErr(w, r, err)
		return
	}
	for _, sess := range sessions {
		if sess.ID == info.SessionID {
			sess.Current = true
		}
		sess.CSRFToken = ""
	}
	writeJSON(w, http.StatusOK, map[string]any{"sessions": sessions})
}

func (s *Server) handleRevokeSession(w http.ResponseWriter, r *http.Request) {
	info := authFrom(r)
	id := r.PathValue("id")
	sess, err := s.Store.RevokeSession(r.Context(), id, info.User.ID, "revoked")
	if err != nil {
		writeStoreErr(w, r, err)
		return
	}
	if id == info.SessionID {
		s.clearSessionCookie(w, r)
	}
	s.audit(r, info, "session.revoked", "session", id, "success", "", "")
	_ = sess
	writeJSON(w, http.StatusOK, map[string]any{"revoked": true})
}

func (s *Server) handleRevokeOtherSessions(w http.ResponseWriter, r *http.Request) {
	info := authFrom(r)
	if err := s.Store.RevokeOtherSessions(r.Context(), info.User.ID, info.SessionID); err != nil {
		writeStoreErr(w, r, err)
		return
	}
	s.audit(r, info, "session.revoked_others", "user", info.User.ID, "success", "", "")
	writeJSON(w, http.StatusOK, map[string]any{"revoked": true})
}

func (s *Server) handleListTokens(w http.ResponseWriter, r *http.Request) {
	info := authFrom(r)
	tokens, err := s.Store.ListAPITokens(r.Context(), info.User.ID)
	if err != nil {
		writeStoreErr(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"tokens": tokens})
}

func (s *Server) handleCreateToken(w http.ResponseWriter, r *http.Request) {
	info := authFrom(r)
	var req struct {
		Name          string `json:"name"`
		Scopes        string `json:"scopes"`
		ExpiresInDays int    `json:"expires_in_days"`
	}
	if err := decodeJSONBody(w, r, &req, 64<<10); err != nil {
		handleDecodeError(w, r, err)
		return
	}
	raw, tok, err := s.Store.CreateAPIToken(r.Context(), info.User.ID, req.Name, req.Scopes, req.ExpiresInDays)
	if err != nil {
		if errors.Is(err, store.ErrInvalid) {
			writeError(w, r, http.StatusBadRequest, "invalid_request", err.Error(), nil)
			return
		}
		writeStoreErr(w, r, err)
		return
	}
	s.audit(r, info, "token.created", "token", tok.ID, "success", "", tok.Name)
	writeJSON(w, http.StatusCreated, map[string]any{"token": tok, "secret": raw})
}

func (s *Server) handleRevokeToken(w http.ResponseWriter, r *http.Request) {
	info := authFrom(r)
	id := r.PathValue("id")
	if _, err := s.Store.RevokeAPIToken(r.Context(), id, info.User.ID); err != nil {
		writeStoreErr(w, r, err)
		return
	}
	s.audit(r, info, "token.revoked", "token", id, "success", "", "")
	writeJSON(w, http.StatusOK, map[string]any{"revoked": true})
}
