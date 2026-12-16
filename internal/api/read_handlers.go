package api

import (
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"yice/internal/reminder"
	"yice/internal/store"
)

func parseRFC3339Param(s string) (time.Time, error) {
	if t, err := time.Parse(time.RFC3339, s); err == nil {
		return t.UTC(), nil
	}
	if t, err := time.Parse("2006-01-02", s); err == nil {
		return t.UTC(), nil
	}
	return time.Time{}, badRequest("invalid timestamp: " + s)
}

func (s *Server) handleCalendarOccurrences(w http.ResponseWriter, r *http.Request) {
	info := authFrom(r)
	fromStr := r.URL.Query().Get("from")
	toStr := r.URL.Query().Get("to")
	if fromStr == "" || toStr == "" {
		writeError(w, r, http.StatusBadRequest, "invalid_request", "from and to are required (RFC3339)", nil)
		return
	}
	from, err := parseRFC3339Param(fromStr)
	if err != nil {
		handleDecodeError(w, r, err)
		return
	}
	to, err := parseRFC3339Param(toStr)
	if err != nil {
		handleDecodeError(w, r, err)
		return
	}
	tz := r.URL.Query().Get("tz")
	var layers []string
	if raw := r.URL.Query().Get("layers"); raw != "" {
		for _, p := range strings.Split(raw, ",") {
			if p = strings.TrimSpace(p); p != "" {
				layers = append(layers, p)
			}
		}
	}
	occ, err := s.Store.QueryOccurrences(r.Context(), info.User.ID, from.UnixMilli(), to.UnixMilli(), tz, layers)
	if err != nil {
		if errors.Is(err, store.ErrInvalid) {
			writeError(w, r, http.StatusBadRequest, "invalid_request", err.Error(), nil)
			return
		}
		writeStoreErr(w, r, err)
		return
	}
	epoch, _ := s.Store.ProjectionEpoch(r.Context())
	writeJSON(w, http.StatusOK, map[string]any{
		"from": from.Format(time.RFC3339), "to": to.Format(time.RFC3339),
		"tz": tz, "projection_epoch": epoch, "occurrences": occ,
	})
}

func (s *Server) handleSearch(w http.ResponseWriter, r *http.Request) {
	info := authFrom(r)
	q := r.URL.Query()
	limit, err := queryInt(r, "limit", 20)
	if err != nil {
		handleDecodeError(w, r, err)
		return
	}
	offset, err := queryInt(r, "offset", 0)
	if err != nil {
		handleDecodeError(w, r, err)
		return
	}
	f := store.SearchQuery{
		Q: q.Get("q"), From: q.Get("from"), To: q.Get("to"), TagID: q.Get("tag"),
		Status: q.Get("status"), Direction: q.Get("direction"), Limit: limit, Offset: offset,
	}
	if raw := q.Get("types"); raw != "" {
		for _, p := range strings.Split(raw, ",") {
			if p = strings.TrimSpace(p); p != "" {
				f.Types = append(f.Types, p)
			}
		}
	}
	if v := q.Get("amount_min"); v != "" {
		n, err := strconv.ParseInt(v, 10, 64)
		if err != nil {
			writeError(w, r, http.StatusBadRequest, "invalid_request", "invalid amount_min", nil)
			return
		}
		f.AmountMin = &n
	}
	if v := q.Get("amount_max"); v != "" {
		n, err := strconv.ParseInt(v, 10, 64)
		if err != nil {
			writeError(w, r, http.StatusBadRequest, "invalid_request", "invalid amount_max", nil)
			return
		}
		f.AmountMax = &n
	}
	res, err := s.Store.Search(r.Context(), info.User.ID, f)
	if err != nil {
		writeStoreErr(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleSyncBootstrap(w http.ResponseWriter, r *http.Request) {
	info := authFrom(r)
	res, err := s.Store.SyncBootstrap(r.Context(), info.User.ID)
	if err != nil {
		writeStoreErr(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleSyncPull(w http.ResponseWriter, r *http.Request) {
	info := authFrom(r)
	cursor := int64(0)
	if v := r.URL.Query().Get("cursor"); v != "" {
		n, err := strconv.ParseInt(v, 10, 64)
		if err != nil || n < 0 {
			writeError(w, r, http.StatusBadRequest, "invalid_request", "invalid cursor", nil)
			return
		}
		cursor = n
	}
	limit, err := queryInt(r, "limit", 200)
	if err != nil {
		handleDecodeError(w, r, err)
		return
	}
	changes, next, hasMore, epoch, err := s.Store.SyncPull(r.Context(), info.User.ID, cursor, limit)
	if err != nil {
		writeStoreErr(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"cursor": next, "next_cursor": next, "has_more": hasMore,
		"projection_epoch": epoch, "changes": changes,
	})
}

func (s *Server) handleSyncPush(w http.ResponseWriter, r *http.Request) {
	info := authFrom(r)
	s.handleMutations(w, r, info, "sync.push")
}

func (s *Server) handleBatch(w http.ResponseWriter, r *http.Request) {
	info := authFrom(r)
	s.handleMutations(w, r, info, "batch")
}

func (s *Server) handleMutations(w http.ResponseWriter, r *http.Request, info *AuthInfo, action string) {
	var req struct {
		Mutations []store.Mutation `json:"mutations"`
		// Accept legacy "changes" key too for clarity? v0.4 uses mutations.
	}
	if err := decodeJSONBody(w, r, &req, 8<<20); err != nil {
		handleDecodeError(w, r, err)
		return
	}
	if len(req.Mutations) > 500 {
		writeError(w, r, http.StatusBadRequest, "invalid_request", "batch too large (max 500 mutations)", nil)
		return
	}
	results, epoch, err := s.Store.SyncPush(r.Context(), info.User.ID, req.Mutations)
	if err != nil {
		writeStoreErr(w, r, err)
		return
	}
	s.audit(r, info, action, "sync", "", "success", "", fmt.Sprintf("%d mutations", len(req.Mutations)))
	writeJSON(w, http.StatusOK, map[string]any{"projection_epoch": epoch, "results": results})
}

// ---- quick input parse ----

type quickCandidate struct {
	Type          string         `json:"type"`
	Confidence    float64        `json:"confidence"`
	Fields        map[string]any `json:"fields"`
	Missing       []string       `json:"missing"`
	RemainingText string         `json:"remaining_text"`
}

type quickResult struct {
	ParserVersion string           `json:"parser_version"`
	Candidates    []quickCandidate `json:"candidates"`
}

func (s *Server) handleQuickInputParse(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Text string `json:"text"`
		Now  string `json:"now"`
		TZ   string `json:"tz"`
	}
	if err := decodeJSONBody(w, r, &req, 64<<10); err != nil {
		handleDecodeError(w, r, err)
		return
	}
	if strings.TrimSpace(req.Text) == "" {
		writeError(w, r, http.StatusBadRequest, "invalid_request", "text is required", nil)
		return
	}
	if req.Now == "" {
		writeError(w, r, http.StatusBadRequest, "invalid_request", "now is required (RFC3339 from client)", nil)
		return
	}
	now, err := time.Parse(time.RFC3339, req.Now)
	if err != nil {
		writeError(w, r, http.StatusBadRequest, "invalid_request", "now must be RFC3339", nil)
		return
	}
	if req.TZ == "" {
		req.TZ = "Asia/Shanghai"
	}
	if _, err := time.LoadLocation(req.TZ); err != nil {
		writeError(w, r, http.StatusBadRequest, "invalid_request", "invalid tz", nil)
		return
	}
	res := parseQuickInput(req.Text, now, req.TZ)
	writeJSON(w, http.StatusOK, res)
}

// sendResetEmail is shared by forgot-password and admin send-reset.
func (s *Server) sendResetEmail(r *http.Request, to, token string) error {
	if !s.Store.SMTPConfigured(r.Context()) {
		return errors.New("smtp is not configured")
	}
	link := s.Store.BaseURL(r.Context()) + "/admin/login?token=" + token
	ch := &reminder.SMTPChannel{Store: s.Store}
	_, _, err := ch.Send(r.Context(), reminder.Message{
		ToEmail: to, JobID: "test", Title: "一册密码重置",
		Body: fmt.Sprintf("重置链接 15 分钟内有效：\n\n%s\n\n如非本人操作请忽略。", link),
	})
	return err
}
