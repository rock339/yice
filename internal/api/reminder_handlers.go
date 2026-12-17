package api

import (
	"errors"
	"net/http"
	"strings"

	"yice/internal/reminder"
	"yice/internal/store"
)

func (s *Server) handleListReminders(w http.ResponseWriter, r *http.Request) {
	info := authFrom(r)
	rems, err := s.Store.ListReminders(r.Context(), info.User.ID, r.URL.Query().Get("item_id"), r.URL.Query().Get("include_deleted") == "1")
	if err != nil {
		writeStoreErr(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"reminders": rems})
}

func (s *Server) handleCreateReminder(w http.ResponseWriter, r *http.Request) {
	info := authFrom(r)
	var in store.Reminder
	if err := decodeJSONBody(w, r, &in, 128<<10); err != nil {
		handleDecodeError(w, r, err)
		return
	}
	out, err := s.Store.CreateReminder(r.Context(), info.User.ID, &in)
	if err != nil {
		writeStoreErr(w, r, err)
		return
	}
	s.audit(r, info, "reminder.created", "reminder", out.ID, "success", "", "")
	writeJSON(w, http.StatusCreated, out)
}

func (s *Server) handleGetReminder(w http.ResponseWriter, r *http.Request) {
	info := authFrom(r)
	out, err := s.Store.GetReminder(r.Context(), info.User.ID, r.PathValue("id"))
	if err != nil {
		writeStoreErr(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) handlePutReminder(w http.ResponseWriter, r *http.Request) {
	info := authFrom(r)
	id := r.PathValue("id")
	rev, err := parseIfMatchRev(r)
	if err != nil {
		handleDecodeError(w, r, err)
		return
	}
	var in store.Reminder
	if err := decodeJSONBody(w, r, &in, 128<<10); err != nil {
		handleDecodeError(w, r, err)
		return
	}
	out, err := s.Store.UpdateReminder(r.Context(), info.User.ID, id, rev, &in)
	if err != nil {
		if errors.Is(err, store.ErrVersionConflict) {
			cur, _ := s.Store.GetReminder(r.Context(), info.User.ID, id)
			if s.conflict(w, r, err, cur) {
				return
			}
		}
		writeStoreErr(w, r, err)
		return
	}
	s.audit(r, info, "reminder.updated", "reminder", out.ID, "success", "", "")
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) handleDeleteReminder(w http.ResponseWriter, r *http.Request) {
	info := authFrom(r)
	id := r.PathValue("id")
	var rev int64
	if r.Header.Get("If-Match") != "" {
		var err error
		rev, err = parseIfMatchRev(r)
		if err != nil {
			handleDecodeError(w, r, err)
			return
		}
	}
	out, err := s.Store.DeleteReminder(r.Context(), info.User.ID, id, rev)
	if err != nil {
		writeStoreErr(w, r, err)
		return
	}
	s.audit(r, info, "reminder.deleted", "reminder", id, "success", "", "")
	writeJSON(w, http.StatusOK, map[string]any{"deleted": true, "item": out})
}

// ---- Notification channels ----

func (s *Server) handleGetNotificationChannels(w http.ResponseWriter, r *http.Request) {
	info := authFrom(r)
	cfg, err := s.Store.GetSMTP(r.Context())
	if err != nil {
		writeStoreErr(w, r, err)
		return
	}
	devices, err := s.Store.ListBarkDevices(r.Context(), info.User.ID)
	if err != nil {
		writeStoreErr(w, r, err)
		return
	}
	settings, err := s.Store.GetUserSettings(r.Context(), info.User.ID)
	if err != nil {
		writeStoreErr(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"smtp": map[string]any{
			"configured": s.Store.SMTPConfigured(r.Context()),
			"enabled":    cfg.Enabled, "from_address": cfg.FromAddress, "password_set": cfg.PasswordSet,
		},
		"bark_devices":  devices,
		"user_settings": settings,
	})
}

func (s *Server) handlePutUserSettings(w http.ResponseWriter, r *http.Request) {
	info := authFrom(r)
	existing, err := s.Store.GetUserSettings(r.Context(), info.User.ID)
	if err != nil {
		writeStoreErr(w, r, err)
		return
	}
	in := *existing
	if err := decodeJSONBody(w, r, &in, 64<<10); err != nil {
		handleDecodeError(w, r, err)
		return
	}
	in.OwnerID = info.User.ID
	out, err := s.Store.SaveUserSettings(r.Context(), &in)
	if err != nil {
		writeStoreErr(w, r, err)
		return
	}
	s.audit(r, info, "notification.settings_updated", "user", info.User.ID, "success", "", "")
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) handleCreateBarkDevice(w http.ResponseWriter, r *http.Request) {
	info := authFrom(r)
	var req struct {
		Label     string `json:"label"`
		ServerURL string `json:"server_url"`
		DeviceKey string `json:"device_key"`
		Enabled   *bool  `json:"enabled"`
	}
	if err := decodeJSONBody(w, r, &req, 64<<10); err != nil {
		handleDecodeError(w, r, err)
		return
	}
	enabled := true
	if req.Enabled != nil {
		enabled = *req.Enabled
	}
	out, err := s.Store.CreateBarkDevice(r.Context(), info.User.ID, req.Label, req.ServerURL, req.DeviceKey, enabled)
	if err != nil {
		writeStoreErr(w, r, err)
		return
	}
	s.audit(r, info, "bark.created", "bark_device", out.ID, "success", "", out.Label)
	writeJSON(w, http.StatusCreated, out)
}

func (s *Server) handleUpdateBarkDevice(w http.ResponseWriter, r *http.Request) {
	info := authFrom(r)
	var req struct {
		Label     *string `json:"label"`
		ServerURL *string `json:"server_url"`
		DeviceKey *string `json:"device_key"`
		Enabled   *bool   `json:"enabled"`
	}
	if err := decodeJSONBody(w, r, &req, 64<<10); err != nil {
		handleDecodeError(w, r, err)
		return
	}
	out, err := s.Store.UpdateBarkDevice(r.Context(), info.User.ID, r.PathValue("id"), req.Label, req.ServerURL, req.DeviceKey, req.Enabled)
	if err != nil {
		writeStoreErr(w, r, err)
		return
	}
	s.audit(r, info, "bark.updated", "bark_device", out.ID, "success", "", "")
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) handleDeleteBarkDevice(w http.ResponseWriter, r *http.Request) {
	info := authFrom(r)
	id := r.PathValue("id")
	if err := s.Store.DeleteBarkDevice(r.Context(), info.User.ID, id); err != nil {
		writeStoreErr(w, r, err)
		return
	}
	s.audit(r, info, "bark.deleted", "bark_device", id, "success", "", "")
	writeJSON(w, http.StatusOK, map[string]any{"deleted": true, "id": id})
}

func (s *Server) handleTestBarkDevice(w http.ResponseWriter, r *http.Request) {
	info := authFrom(r)
	dev, err := s.Store.GetBarkDevice(r.Context(), info.User.ID, r.PathValue("id"))
	if err != nil {
		writeStoreErr(w, r, err)
		return
	}
	if strings.TrimSpace(dev.DeviceKey) == "" {
		validationFailed(w, r, "device_key", "bark device key is missing")
		return
	}
	ch := &reminder.BarkChannel{Store: s.Store}
	if err := ch.SendTest(r.Context(), dev); err != nil {
		s.Logger.Printf("request_id=%s method=%s path=%s bark_test_failed: %v", requestIDFrom(r), r.Method, r.URL.Path, err)
		writeError(w, r, http.StatusBadGateway, "bark_test_failed", "Bark test failed; verify device key/server URL and server logs with request_id", map[string]any{"retryable": true})
		return
	}
	s.audit(r, info, "bark.tested", "bark_device", dev.ID, "success", "", "")
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}
