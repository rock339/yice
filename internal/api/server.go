package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"mime"
	"net"
	"net/http"
	"net/url"
	"runtime/debug"
	"strconv"
	"strings"
	"sync"
	"time"

	"yice/internal/auth"
	"yice/internal/store"
	"yice/internal/version"
)

const Version = version.Version

type SchedulerStatsFunc func() (time.Time, string, int)

type StartupInfo struct {
	ListenAddr string `json:"listen_addr"`
	DataDir    string `json:"data_dir"`
	DBPath     string `json:"db_path"`
	AdminPath  string `json:"admin_path"`
	ConfigFile string `json:"config_file,omitempty"`
}

type Server struct {
	Store          *store.Store
	Logger         *log.Logger
	CookieSecure   bool
	AdminHandler   http.Handler
	Startup        StartupInfo
	SchedulerStats SchedulerStatsFunc

	rateMu  sync.Mutex
	ipFails map[string]*ipFailure
}

type ipFailure struct {
	count     int
	firstAt   time.Time
	lockUntil time.Time
}

func New(st *store.Store, logger *log.Logger) *Server {
	if logger == nil {
		logger = log.Default()
	}
	return &Server{Store: st, Logger: logger, ipFails: map[string]*ipFailure{}}
}

type ctxKey string

const (
	ctxRequestID ctxKey = "request_id"
	ctxAuth      ctxKey = "auth"
	ctxLogger    ctxKey = "logger"
)

func loggerForRequest(r *http.Request) *log.Logger {
	if v, ok := r.Context().Value(ctxLogger).(*log.Logger); ok && v != nil {
		return v
	}
	return log.Default()
}

type AuthInfo struct {
	User      *store.User
	Session   *store.Session
	Token     *store.APIToken
	ViaToken  bool
	ViaCookie bool
	SessionID string
	CSRFToken string
	IP        string
	UserAgent string
}

func requestIDFrom(r *http.Request) string {
	if v, ok := r.Context().Value(ctxRequestID).(string); ok {
		return v
	}
	return ""
}

func authFrom(r *http.Request) *AuthInfo {
	if v, ok := r.Context().Value(ctxAuth).(*AuthInfo); ok {
		return v
	}
	return nil
}

func clientIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

type errorEnvelope struct {
	Error errorBody `json:"error"`
}

type errorBody struct {
	Code      string `json:"code"`
	Message   string `json:"message"`
	Details   any    `json:"details,omitempty"`
	RequestID string `json:"request_id,omitempty"`
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	if v == nil {
		return
	}
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(v)
}

func writeError(w http.ResponseWriter, r *http.Request, status int, code, message string, details any) {
	writeJSON(w, status, errorEnvelope{Error: errorBody{
		Code: code, Message: message, Details: details, RequestID: requestIDFrom(r),
	}})
}

func validationFailed(w http.ResponseWriter, r *http.Request, field, message string) {
	details := map[string]any{}
	if field != "" {
		details["field"] = field
	}
	writeError(w, r, http.StatusBadRequest, "validation_failed", message, details)
}

func storeInvalidMessage(err error) string {
	msg := err.Error()
	if errors.Is(err, store.ErrInvalid) {
		if trimmed := strings.TrimPrefix(msg, store.ErrInvalid.Error()+": "); trimmed != msg {
			return trimmed
		}
	}
	return msg
}

func writeStoreErr(w http.ResponseWriter, r *http.Request, err error) {
	var ve *store.ValidationError
	if errors.As(err, &ve) {
		validationFailed(w, r, ve.Field, ve.Reason)
		return
	}
	switch {
	case errors.Is(err, store.ErrNotFound):
		writeError(w, r, http.StatusNotFound, "not_found", "resource not found", nil)
	case errors.Is(err, store.ErrUnsupportedRecurrence):
		writeError(w, r, http.StatusBadRequest, "unsupported_recurrence", storeInvalidMessage(err), nil)
	case errors.Is(err, store.ErrInvalid):
		writeError(w, r, http.StatusBadRequest, "invalid_request", storeInvalidMessage(err), nil)
	case errors.Is(err, store.ErrVersionConflict):
		writeError(w, r, http.StatusConflict, "version_conflict", "If-Match rev is outdated", nil)
	case errors.Is(err, store.ErrDiaryDateTaken):
		writeError(w, r, http.StatusConflict, "diary_date_taken", "a diary already exists for that date", nil)
	case errors.Is(err, store.ErrOccurrenceSettled):
		writeError(w, r, http.StatusConflict, "occurrence_already_settled", "this subscription period is already settled", nil)
	case errors.Is(err, store.ErrCursorExpired):
		writeError(w, r, http.StatusConflict, "cursor_expired", "cursor is no longer valid; resync_required via /sync/bootstrap", map[string]any{
			"resync_required": true, "bootstrap": "/api/v1/sync/bootstrap",
		})
	case errors.Is(err, store.ErrSetupRequired):
		writeError(w, r, http.StatusForbidden, "setup_required", "instance is not initialized", nil)
	case errors.Is(err, store.ErrSessionRevoked):
		writeError(w, r, http.StatusUnauthorized, "session_revoked", "session has been revoked", nil)
	case errors.Is(err, store.ErrAccountDisabled):
		writeError(w, r, http.StatusForbidden, "account_disabled", "account is disabled", nil)
	case errors.Is(err, store.ErrAccountLocked):
		writeError(w, r, http.StatusTooManyRequests, "account_locked", "too many failed attempts; try later", nil)
	case errors.Is(err, store.ErrConflict):
		writeError(w, r, http.StatusConflict, "conflict", storeInvalidMessage(err), nil)
	case errors.Is(err, store.ErrUnauthorized):
		writeError(w, r, http.StatusUnauthorized, "unauthorized", "authentication required", nil)
	case errors.Is(err, store.ErrForbidden):
		writeError(w, r, http.StatusForbidden, "forbidden", "forbidden", nil)
	default:
		reqID := requestIDFrom(r)
		logger := loggerForRequest(r)
		if store.IsBusyError(err) {
			logger.Printf("request_id=%s method=%s path=%s database_busy: %v", reqID, r.Method, r.URL.Path, err)
			w.Header().Set("Retry-After", "1")
			writeError(w, r, http.StatusServiceUnavailable, "database_busy", "database is temporarily busy; retry after a short delay", map[string]any{"retryable": true})
			return
		}
		if store.IsConstraintError(err) {
			logger.Printf("request_id=%s method=%s path=%s constraint_violation: %v", reqID, r.Method, r.URL.Path, err)
			writeError(w, r, http.StatusConflict, "conflict", "request conflicts with existing data", map[string]any{"retryable": false})
			return
		}
		if store.IsStorageError(err) {
			logger.Printf("request_id=%s method=%s path=%s database_unavailable: %v", reqID, r.Method, r.URL.Path, err)
			w.Header().Set("Retry-After", "5")
			writeError(w, r, http.StatusServiceUnavailable, "database_unavailable", "database storage error; retry later or check server logs with request_id", map[string]any{"retryable": true})
			return
		}
		logger.Printf("request_id=%s method=%s path=%s internal_error: %v", reqID, r.Method, r.URL.Path, err)
		writeError(w, r, http.StatusInternalServerError, "internal_error", "internal server error; quote request_id when reporting this issue", map[string]any{"retryable": false})
	}
}

type apiError struct {
	status  int
	code    string
	message string
	details any
}

func (e *apiError) Error() string { return e.message }

func badRequest(msg string) *apiError {
	return &apiError{status: http.StatusBadRequest, code: "invalid_request", message: msg}
}

func invalidFieldRequest(field, msg string) *apiError {
	return &apiError{status: http.StatusBadRequest, code: "validation_failed", message: msg, details: map[string]any{"field": field}}
}

func jsonFieldName(field string) string {
	field = strings.TrimPrefix(field, "ItemCommon.")
	if field == "" {
		return "body"
	}
	return field
}

func requireJSONContentType(r *http.Request) error {
	ct := r.Header.Get("Content-Type")
	if ct == "" {
		return &apiError{status: http.StatusUnsupportedMediaType, code: "unsupported_media_type", message: "Content-Type must be application/json"}
	}
	mt, _, err := mime.ParseMediaType(ct)
	if err != nil || (mt != "application/json" && !strings.HasSuffix(mt, "+json")) {
		return &apiError{status: http.StatusUnsupportedMediaType, code: "unsupported_media_type", message: "Content-Type must be application/json"}
	}
	return nil
}

func decodeJSONBody(w http.ResponseWriter, r *http.Request, dst any, limit int64) error {
	if err := requireJSONContentType(r); err != nil {
		return err
	}
	if limit <= 0 {
		limit = 2 << 20
	}
	r.Body = http.MaxBytesReader(w, r.Body, limit)
	dec := json.NewDecoder(r.Body)
	if err := dec.Decode(dst); err != nil {
		var maxErr *http.MaxBytesError
		if errors.As(err, &maxErr) {
			return &apiError{status: http.StatusRequestEntityTooLarge, code: "payload_too_large", message: "request body too large"}
		}
		if errors.Is(err, io.EOF) {
			return badRequest("request body is required")
		}
		var typeErr *json.UnmarshalTypeError
		if errors.As(err, &typeErr) {
			field := jsonFieldName(typeErr.Field)
			return &apiError{
				status: http.StatusBadRequest, code: "invalid_json",
				message: "invalid value for field " + field,
				details: map[string]any{"field": field, "expected": typeErr.Type.String()},
			}
		}
		var syntaxErr *json.SyntaxError
		if errors.As(err, &syntaxErr) {
			return &apiError{
				status: http.StatusBadRequest, code: "invalid_json",
				message: fmt.Sprintf("invalid JSON body at byte offset %d", syntaxErr.Offset),
				details: map[string]any{"offset": syntaxErr.Offset},
			}
		}
		return &apiError{status: http.StatusBadRequest, code: "invalid_json", message: "invalid JSON body"}
	}
	var extra any
	if err := dec.Decode(&extra); !errors.Is(err, io.EOF) {
		return &apiError{status: http.StatusBadRequest, code: "invalid_json", message: "unexpected trailing data"}
	}
	return nil
}

// decodeOptionalJSONBody is like decodeJSONBody but treats an empty body
// (including chunked requests with unknown Content-Length) as valid.
func decodeOptionalJSONBody(w http.ResponseWriter, r *http.Request, dst any, limit int64) error {
	if limit <= 0 {
		limit = 2 << 20
	}
	r.Body = http.MaxBytesReader(w, r.Body, limit)
	dec := json.NewDecoder(r.Body)
	if err := dec.Decode(dst); err != nil {
		if errors.Is(err, io.EOF) {
			return nil
		}
		var maxErr *http.MaxBytesError
		if errors.As(err, &maxErr) {
			return &apiError{status: http.StatusRequestEntityTooLarge, code: "payload_too_large", message: "request body too large"}
		}
		var typeErr *json.UnmarshalTypeError
		if errors.As(err, &typeErr) {
			field := jsonFieldName(typeErr.Field)
			return &apiError{status: http.StatusBadRequest, code: "invalid_json", message: "invalid value for field " + field,
				details: map[string]any{"field": field, "expected": typeErr.Type.String()}}
		}
		return &apiError{status: http.StatusBadRequest, code: "invalid_json", message: "invalid JSON body"}
	}
	var extra any
	if err := dec.Decode(&extra); !errors.Is(err, io.EOF) {
		return &apiError{status: http.StatusBadRequest, code: "invalid_json", message: "unexpected trailing data"}
	}
	return nil
}

func handleDecodeError(w http.ResponseWriter, r *http.Request, err error) {
	var ae *apiError
	if errors.As(err, &ae) {
		writeError(w, r, ae.status, ae.code, ae.message, ae.details)
		return
	}
	loggerForRequest(r).Printf("request_id=%s method=%s path=%s decode_error: %v", requestIDFrom(r), r.Method, r.URL.Path, err)
	writeError(w, r, http.StatusBadRequest, "invalid_request", "invalid request", nil)
}

func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	s.registerRoutes(mux)
	if s.AdminHandler != nil {
		mux.Handle("GET /admin/", s.AdminHandler)
		mux.HandleFunc("GET /admin", func(w http.ResponseWriter, r *http.Request) {
			http.Redirect(w, r, "/admin/", http.StatusFound)
		})
	}
	return s.globalMiddleware(mux)
}

func (s *Server) registerRoutes(mux *http.ServeMux) {
	// Public
	mux.HandleFunc("GET /healthz", s.handleHealth)
	mux.HandleFunc("GET /api/v1/setup/status", s.handleSetupStatus)
	mux.HandleFunc("POST /api/v1/setup", s.handleSetup)
	mux.HandleFunc("POST /api/v1/auth/login", s.handleLogin)
	mux.HandleFunc("POST /api/v1/auth/password/forgot", s.handleForgotPassword)
	mux.HandleFunc("POST /api/v1/auth/password/reset", s.handleResetPassword)

	a := s.requireAuth
	sess := s.requireSession
	owner := s.requireOwnerSession
	idem := s.idempotent

	// Auth/account
	mux.HandleFunc("POST /api/v1/auth/logout", a(s.handleLogout))
	mux.HandleFunc("GET /api/v1/auth/me", a(s.handleMe))
	mux.HandleFunc("POST /api/v1/auth/password", sess(s.handleChangePassword))
	mux.HandleFunc("GET /api/v1/me/sessions", sess(s.handleListSessions))
	mux.HandleFunc("DELETE /api/v1/me/sessions/{id}", sess(s.handleRevokeSession))
	mux.HandleFunc("POST /api/v1/me/sessions/revoke-others", sess(s.handleRevokeOtherSessions))
	mux.HandleFunc("GET /api/v1/me/tokens", sess(s.handleListTokens))
	mux.HandleFunc("POST /api/v1/me/tokens", sess(s.handleCreateToken))
	mux.HandleFunc("DELETE /api/v1/me/tokens/{id}", sess(s.handleRevokeToken))

	// Resources (typed write endpoints; no generic /items)
	mux.HandleFunc("GET /api/v1/todos", a(s.handleListTodos))
	mux.HandleFunc("POST /api/v1/todos", a(idem(s.handleCreateTodo)))
	mux.HandleFunc("GET /api/v1/todos/{id}", a(s.handleGetTodo))
	mux.HandleFunc("PUT /api/v1/todos/{id}", a(s.handlePutTodo))
	mux.HandleFunc("DELETE /api/v1/todos/{id}", a(s.handleDeleteTodo))
	mux.HandleFunc("POST /api/v1/todos/{id}/complete", a(s.handleCompleteTodo))
	mux.HandleFunc("DELETE /api/v1/todos/{id}/complete", a(s.handleUncompleteTodo))
	mux.HandleFunc("POST /api/v1/todos/{id}/restore", a(s.handleRestoreItem))

	mux.HandleFunc("GET /api/v1/memos", a(s.handleListMemos))
	mux.HandleFunc("POST /api/v1/memos", a(idem(s.handleCreateMemo)))
	mux.HandleFunc("GET /api/v1/memos/{id}", a(s.handleGetMemo))
	mux.HandleFunc("PUT /api/v1/memos/{id}", a(s.handlePutMemo))
	mux.HandleFunc("DELETE /api/v1/memos/{id}", a(s.handleDeleteMemo))
	mux.HandleFunc("POST /api/v1/memos/{id}/restore", a(s.handleRestoreItem))

	mux.HandleFunc("GET /api/v1/diaries", a(s.handleListDiaries))
	mux.HandleFunc("POST /api/v1/diaries", a(idem(s.handleCreateDiary)))
	mux.HandleFunc("GET /api/v1/diaries/by-date/{date}", a(s.handleGetDiaryByDate))
	mux.HandleFunc("GET /api/v1/diaries/{id}", a(s.handleGetDiary))
	mux.HandleFunc("PUT /api/v1/diaries/{id}", a(s.handlePutDiary))
	mux.HandleFunc("DELETE /api/v1/diaries/{id}", a(s.handleDeleteDiary))
	mux.HandleFunc("POST /api/v1/diaries/{id}/restore", a(s.handleRestoreItem))

	mux.HandleFunc("GET /api/v1/events", a(s.handleListEvents))
	mux.HandleFunc("POST /api/v1/events", a(idem(s.handleCreateEvent)))
	mux.HandleFunc("GET /api/v1/events/{id}", a(s.handleGetEvent))
	mux.HandleFunc("PUT /api/v1/events/{id}", a(s.handlePutEvent))
	mux.HandleFunc("DELETE /api/v1/events/{id}", a(s.handleDeleteEvent))
	mux.HandleFunc("POST /api/v1/events/{id}/restore", a(s.handleRestoreItem))
	mux.HandleFunc("PUT /api/v1/events/{id}/occurrences/{key}", a(s.handleOverrideEventOccurrence))
	mux.HandleFunc("POST /api/v1/events/{id}/occurrences/{key}/skip", a(s.handleSkipOccurrence))
	mux.HandleFunc("DELETE /api/v1/events/{id}/occurrences/{key}/skip", a(s.handleDeleteException))
	mux.HandleFunc("DELETE /api/v1/events/{id}/exceptions/{key}", a(s.handleDeleteException))

	mux.HandleFunc("GET /api/v1/ledger/entries", a(s.handleListLedger))
	mux.HandleFunc("POST /api/v1/ledger/entries", a(idem(s.handleCreateLedger)))
	mux.HandleFunc("GET /api/v1/ledger/entries/{id}", a(s.handleGetLedger))
	mux.HandleFunc("PUT /api/v1/ledger/entries/{id}", a(s.handlePutLedger))
	mux.HandleFunc("DELETE /api/v1/ledger/entries/{id}", a(s.handleVoidLedger))
	mux.HandleFunc("POST /api/v1/ledger/entries/{id}/void", a(s.handleVoidLedger))
	mux.HandleFunc("POST /api/v1/ledger/entries/{id}/restore", a(s.handleRestoreItem))

	mux.HandleFunc("GET /api/v1/subscriptions", a(s.handleListSubscriptions))
	mux.HandleFunc("POST /api/v1/subscriptions", a(idem(s.handleCreateSubscription)))
	mux.HandleFunc("GET /api/v1/subscriptions/summary", a(s.handleSubscriptionSummary))
	mux.HandleFunc("GET /api/v1/subscriptions/{id}", a(s.handleGetSubscription))
	mux.HandleFunc("PUT /api/v1/subscriptions/{id}", a(s.handlePutSubscription))
	mux.HandleFunc("DELETE /api/v1/subscriptions/{id}", a(s.handleDeleteSubscription))
	mux.HandleFunc("POST /api/v1/subscriptions/{id}/restore", a(s.handleRestoreItem))
	mux.HandleFunc("GET /api/v1/subscriptions/{id}/terms", a(s.handleListTerms))
	mux.HandleFunc("POST /api/v1/subscriptions/{id}/terms", a(s.handleAddTerm))
	mux.HandleFunc("POST /api/v1/subscriptions/{id}/settle", a(s.handleSettleSubscription))
	mux.HandleFunc("POST /api/v1/subscriptions/{id}/occurrences/{key}/skip", a(s.handleSkipOccurrence))
	mux.HandleFunc("DELETE /api/v1/subscriptions/{id}/occurrences/{key}/skip", a(s.handleDeleteException))

	// Dictionaries
	s.registerDictRoutes(mux, a, idem)

	// Attachments
	mux.HandleFunc("GET /api/v1/attachments", a(s.handleListAttachments))
	mux.HandleFunc("POST /api/v1/attachments", a(s.handleUploadAttachment))
	mux.HandleFunc("GET /api/v1/attachments/{id}", a(s.handleGetAttachment))
	mux.HandleFunc("GET /api/v1/attachments/{id}/file", a(s.handleAttachmentFile))
	mux.HandleFunc("DELETE /api/v1/attachments/{id}", a(s.handleDeleteAttachment))

	// Reminders & notification channels
	mux.HandleFunc("GET /api/v1/me/reminders", a(s.handleListReminders))
	mux.HandleFunc("POST /api/v1/me/reminders", a(idem(s.handleCreateReminder)))
	mux.HandleFunc("GET /api/v1/me/reminders/{id}", a(s.handleGetReminder))
	mux.HandleFunc("PUT /api/v1/me/reminders/{id}", a(s.handlePutReminder))
	mux.HandleFunc("DELETE /api/v1/me/reminders/{id}", a(s.handleDeleteReminder))
	mux.HandleFunc("GET /api/v1/me/notification-channels", a(s.handleGetNotificationChannels))
	mux.HandleFunc("PUT /api/v1/me/notification-channels/settings", a(s.handlePutUserSettings))
	mux.HandleFunc("POST /api/v1/me/notification-channels/bark", a(s.handleCreateBarkDevice))
	mux.HandleFunc("PUT /api/v1/me/notification-channels/bark/{id}", a(s.handleUpdateBarkDevice))
	mux.HandleFunc("DELETE /api/v1/me/notification-channels/bark/{id}", a(s.handleDeleteBarkDevice))
	mux.HandleFunc("POST /api/v1/me/notification-channels/bark/{id}/test", a(s.handleTestBarkDevice))

	// Unified reads
	mux.HandleFunc("GET /api/v1/calendar/occurrences", a(s.handleCalendarOccurrences))
	mux.HandleFunc("GET /api/v1/search", a(s.handleSearch))
	mux.HandleFunc("POST /api/v1/quick-input/parse", a(s.handleQuickInputParse))
	mux.HandleFunc("GET /api/v1/sync/bootstrap", a(s.handleSyncBootstrap))
	mux.HandleFunc("GET /api/v1/sync/pull", a(s.handleSyncPull))
	mux.HandleFunc("POST /api/v1/sync/push", a(idem(s.handleSyncPush)))
	mux.HandleFunc("POST /api/v1/batch", a(idem(s.handleBatch)))
	mux.HandleFunc("GET /api/v1/export/json", a(s.handleExportJSON))
	mux.HandleFunc("GET /api/v1/export/ledger.csv", a(s.handleExportLedgerCSV))
	mux.HandleFunc("GET /api/v1/export/subscriptions.csv", a(s.handleExportSubscriptionsCSV))
	mux.HandleFunc("GET /api/v1/export/todos.csv", a(s.handleExportTodosCSV))
	mux.HandleFunc("GET /api/v1/export/ical", a(s.handleExportICAL))

	// Admin API (owner session only; API tokens forbidden)
	mux.HandleFunc("GET /api/v1/admin/overview", owner(s.handleAdminOverview))
	mux.HandleFunc("GET /api/v1/admin/users", owner(s.handleAdminListUsers))
	mux.HandleFunc("PATCH /api/v1/admin/users/{id}", owner(s.handleAdminPatchUser))
	mux.HandleFunc("POST /api/v1/admin/users/{id}/send-reset", owner(s.handleAdminSendReset))
	mux.HandleFunc("POST /api/v1/admin/users/{id}/disable", owner(s.handleAdminDisableUser))
	mux.HandleFunc("DELETE /api/v1/admin/users/{id}", owner(s.handleAdminDeleteUser))
	mux.HandleFunc("GET /api/v1/admin/sessions", owner(s.handleAdminListSessions))
	mux.HandleFunc("DELETE /api/v1/admin/sessions/{id}", owner(s.handleAdminRevokeSession))
	mux.HandleFunc("POST /api/v1/admin/sessions/revoke-others", owner(s.handleAdminRevokeOtherSessions))
	mux.HandleFunc("GET /api/v1/admin/tokens", owner(s.handleAdminListTokens))
	mux.HandleFunc("DELETE /api/v1/admin/tokens/{id}", owner(s.handleAdminRevokeToken))
	mux.HandleFunc("GET /api/v1/admin/settings", owner(s.handleAdminGetSettings))
	mux.HandleFunc("PUT /api/v1/admin/settings", owner(s.handleAdminPutSettings))
	mux.HandleFunc("POST /api/v1/admin/settings/test-smtp", owner(s.handleAdminTestSMTP))
	mux.HandleFunc("POST /api/v1/admin/settings/test-bark", owner(s.handleAdminTestBark))
	mux.HandleFunc("GET /api/v1/admin/audit", owner(s.handleAdminAudit))
	mux.HandleFunc("GET /api/v1/admin/audit/export", owner(s.handleAdminAuditExport))
	mux.HandleFunc("GET /api/v1/admin/backups", owner(s.handleAdminListBackups))
	mux.HandleFunc("POST /api/v1/admin/backups", owner(s.handleAdminCreateBackup))
}

func (s *Server) globalMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		reqID := auth.NewUUIDv7()
		ctx := context.WithValue(r.Context(), ctxRequestID, reqID)
		ctx = context.WithValue(ctx, ctxLogger, s.Logger)
		r = r.WithContext(ctx)
		w.Header().Set("X-Request-ID", reqID)
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("X-Frame-Options", "DENY")
		defer func() {
			if p := recover(); p != nil {
				s.Logger.Printf("request_id=%s method=%s path=%s panic: %v\n%s", reqID, r.Method, r.URL.Path, p, debug.Stack())
				writeError(w, r, http.StatusInternalServerError, "internal_error", "internal server error; quote request_id when reporting this issue", map[string]any{"retryable": false})
			}
		}()
		// All /api/v1/* endpoints except setup/status and setup require initialization.
		if strings.HasPrefix(r.URL.Path, "/api/v1/") &&
			r.URL.Path != "/api/v1/setup/status" && r.URL.Path != "/api/v1/setup" {
			initialized, err := s.Store.IsInitialized(r.Context())
			if err != nil {
				writeStoreErr(w, r, err)
				return
			}
			if !initialized {
				writeError(w, r, http.StatusForbidden, "setup_required", "instance is not initialized; open /admin/setup", nil)
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}

func extractBearer(r *http.Request) string {
	h := r.Header.Get("Authorization")
	if len(h) > 7 && strings.EqualFold(h[:7], "Bearer ") {
		return strings.TrimSpace(h[7:])
	}
	return ""
}

func (s *Server) authenticate(r *http.Request) (*AuthInfo, error) {
	ip := clientIP(r)
	ua := r.UserAgent()
	bearer := extractBearer(r)
	if bearer != "" {
		if strings.HasPrefix(bearer, "yice_pat_") {
			tok, user, err := s.Store.AuthenticateAPIToken(r.Context(), bearer)
			if err != nil {
				return nil, err
			}
			return &AuthInfo{User: user, Token: tok, ViaToken: true, IP: ip, UserAgent: ua}, nil
		}
		sess, user, err := s.Store.AuthenticateSession(r.Context(), bearer)
		if err != nil {
			return nil, err
		}
		return &AuthInfo{User: user, Session: sess, SessionID: sess.ID, CSRFToken: sess.CSRFToken, IP: ip, UserAgent: ua}, nil
	}
	cookie, err := r.Cookie("yice_session")
	if err != nil || cookie.Value == "" {
		return nil, store.ErrUnauthorized
	}
	sess, user, err := s.Store.AuthenticateSession(r.Context(), cookie.Value)
	if err != nil {
		return nil, err
	}
	return &AuthInfo{User: user, Session: sess, ViaCookie: true, SessionID: sess.ID, CSRFToken: sess.CSRFToken, IP: ip, UserAgent: ua}, nil
}

func (s *Server) requireAuth(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		info, err := s.authenticate(r)
		if err != nil {
			writeStoreErr(w, r, err)
			return
		}
		// API token scopes: read-only tokens cannot mutate; tokens cannot manage
		// account security/sessions/tokens/admin.
		if info.ViaToken {
			if isUnsafeMethod(r.Method) && info.Token.Scopes != "write" {
				s.audit(r, info, "auth.scope_denied", "api_token", info.Token.ID, "denied", "read_only_token", "")
				writeError(w, r, http.StatusForbidden, "forbidden", "API token has read-only scope", nil)
				return
			}
			p := r.URL.Path
			if strings.HasPrefix(p, "/api/v1/admin/") || strings.HasPrefix(p, "/api/v1/me/sessions") ||
				strings.HasPrefix(p, "/api/v1/me/tokens") || p == "/api/v1/auth/password" {
				writeError(w, r, http.StatusForbidden, "forbidden", "API tokens cannot access account security, session, token or admin endpoints", nil)
				return
			}
		}
		if info.ViaCookie && isUnsafeMethod(r.Method) {
			if !s.sameOrigin(r, r.Header.Get("Origin")) {
				writeError(w, r, http.StatusForbidden, "csrf_failed", "cross-origin request rejected", nil)
				return
			}
			csrf := r.Header.Get("X-CSRF-Token")
			if info.CSRFToken == "" || csrf == "" || csrf != info.CSRFToken {
				writeError(w, r, http.StatusForbidden, "csrf_failed", "missing or invalid X-CSRF-Token", nil)
				return
			}
		}
		r = r.WithContext(context.WithValue(r.Context(), ctxAuth, info))
		next(w, r)
	}
}

func (s *Server) requireSession(next http.HandlerFunc) http.HandlerFunc {
	return s.requireAuth(func(w http.ResponseWriter, r *http.Request) {
		info := authFrom(r)
		if info == nil || info.ViaToken {
			writeError(w, r, http.StatusForbidden, "forbidden", "owner session required (API token not allowed)", nil)
			return
		}
		next(w, r)
	})
}

func (s *Server) requireOwnerSession(next http.HandlerFunc) http.HandlerFunc {
	return s.requireAuth(func(w http.ResponseWriter, r *http.Request) {
		info := authFrom(r)
		if info == nil || info.ViaToken || info.User.Role != "owner" {
			writeError(w, r, http.StatusForbidden, "forbidden", "owner session required", nil)
			return
		}
		next(w, r)
	})
}

func isUnsafeMethod(m string) bool {
	switch m {
	case http.MethodGet, http.MethodHead, http.MethodOptions:
		return false
	}
	return true
}

func (s *Server) sameOrigin(r *http.Request, origin string) bool {
	if origin == "" {
		return true
	}
	u, err := url.Parse(origin)
	if err != nil || u.Host == "" {
		return false
	}
	if strings.EqualFold(u.Host, r.Host) {
		return true
	}
	if base, err := url.Parse(s.Store.BaseURL(r.Context())); err == nil && strings.EqualFold(base.Host, u.Host) {
		return true
	}
	return false
}

func (s *Server) setSessionCookie(w http.ResponseWriter, r *http.Request, raw string, expires time.Time) {
	maxAge := int(time.Until(expires).Seconds())
	if maxAge < 1 {
		maxAge = 1
	}
	http.SetCookie(w, &http.Cookie{
		Name: "yice_session", Value: raw, Path: "/", HttpOnly: true,
		Secure: s.CookieSecure || r.TLS != nil, SameSite: http.SameSiteLaxMode,
		Expires: expires.UTC(), MaxAge: maxAge,
	})
}

func (s *Server) clearSessionCookie(w http.ResponseWriter, r *http.Request) {
	http.SetCookie(w, &http.Cookie{
		Name: "yice_session", Value: "", Path: "/", HttpOnly: true,
		Secure: s.CookieSecure || r.TLS != nil, SameSite: http.SameSiteLaxMode,
		Expires: time.Unix(0, 0), MaxAge: -1,
	})
}

func (s *Server) audit(r *http.Request, info *AuthInfo, action, targetType, targetID, result, reason, detail string) {
	e := store.AuditLog{
		ActorType: "system", Action: action, TargetType: targetType, TargetID: targetID,
		Result: result, ReasonCode: reason, Detail: detail, IP: clientIP(r), UserAgent: r.UserAgent(),
	}
	if info != nil && info.User != nil {
		e.ActorID = info.User.ID
		if info.ViaToken {
			e.ActorType = "token"
			if info.Token != nil {
				e.ActorID = info.Token.ID
			}
		} else {
			e.ActorType = "user"
		}
	}
	if err := s.Store.AddAudit(r.Context(), e); err != nil {
		s.Logger.Printf("request_id=%s method=%s path=%s audit write failed: %v", requestIDFrom(r), r.Method, r.URL.Path, err)
	}
}

// idempotent wraps create/batch endpoints requiring Idempotency-Key and caches
// successful responses for 30 days (account + key + route + request hash).
// The key is atomically claimed in yice_idempotency (processing) before the
// business handler runs; concurrent duplicate requests wait for the completed
// result instead of executing the handler twice.
func (s *Server) idempotent(next http.HandlerFunc) http.HandlerFunc {
	const (
		processingTTL = 5 * time.Minute
		completedTTL  = 30 * 24 * time.Hour
		waitTimeout   = 10 * time.Second
	)
	return func(w http.ResponseWriter, r *http.Request) {
		info := authFrom(r)
		if info == nil || info.User == nil {
			writeError(w, r, http.StatusUnauthorized, "unauthorized", "authentication required", nil)
			return
		}
		key := strings.TrimSpace(r.Header.Get("Idempotency-Key"))
		if key == "" || len(key) > 200 {
			writeError(w, r, http.StatusBadRequest, "idempotency_key_required", "Idempotency-Key header is required for create and batch requests", nil)
			return
		}
		body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 12<<20))
		if err != nil {
			writeError(w, r, http.StatusRequestEntityTooLarge, "payload_too_large", "request body too large", nil)
			return
		}
		hash := store.SHA256Hex(body)
		route := r.Method + " " + r.URL.Path
		deadline := time.Now().Add(waitTimeout)
		for {
			claim, err := s.Store.ClaimIdempotency(r.Context(), info.User.ID, key, route, hash, processingTTL)
			if err != nil {
				writeStoreErr(w, r, err)
				return
			}
			if claim.RequestHashMismatch {
				writeError(w, r, http.StatusConflict, "idempotency_conflict", "Idempotency-Key reused with a different request body", nil)
				return
			}
			if claim.Acquired {
				break
			}
			if claim.Existing != nil && claim.Existing.RequestHash != hash {
				writeError(w, r, http.StatusConflict, "idempotency_conflict", "Idempotency-Key reused with a different request body", nil)
				return
			}
			if claim.Existing != nil && !claim.Processing && claim.Existing.State == "completed" {
				w.Header().Set("Content-Type", "application/json; charset=utf-8")
				w.Header().Set("X-Idempotency-Replayed", "true")
				w.WriteHeader(claim.Existing.Status)
				_, _ = io.WriteString(w, claim.Existing.Body)
				return
			}
			if time.Now().After(deadline) || r.Context().Err() != nil {
				writeError(w, r, http.StatusConflict, "conflict", "request with the same Idempotency-Key is still processing", nil)
				return
			}
			select {
			case <-r.Context().Done():
				return
			case <-time.After(20 * time.Millisecond):
			}
		}

		finished := false
		defer func() {
			if !finished {
				_ = s.Store.ReleaseIdempotency(context.Background(), info.User.ID, key, route, hash)
			}
		}()
		r.Body = io.NopCloser(bytes.NewReader(body))
		recw := &responseCapture{w: w, status: 200, buf: &bytes.Buffer{}}
		next(recw, r)
		if recw.status >= 200 && recw.status < 300 {
			if err := s.Store.CompleteIdempotency(r.Context(), info.User.ID, key, route, hash, recw.status, recw.buf.Bytes(), completedTTL); err != nil {
				s.Logger.Printf("request_id=%s idempotency complete failed: %v", requestIDFrom(r), err)
				_ = s.Store.ReleaseIdempotency(context.Background(), info.User.ID, key, route, hash)
			} else {
				finished = true
			}
		} else {
			_ = s.Store.ReleaseIdempotency(r.Context(), info.User.ID, key, route, hash)
			finished = true
		}
		recw.flush()
	}
}

type responseCapture struct {
	w      http.ResponseWriter
	status int
	buf    *bytes.Buffer
}

func (c *responseCapture) Header() http.Header { return c.w.Header() }
func (c *responseCapture) WriteHeader(status int) {
	c.status = status
}
func (c *responseCapture) Write(b []byte) (int, error) {
	if c.status == 0 {
		c.status = 200
	}
	return c.buf.Write(b)
}
func (c *responseCapture) flush() {
	c.w.WriteHeader(c.status)
	_, _ = c.w.Write(c.buf.Bytes())
}

func (s *Server) handleHealth(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"status": "ok", "version": Version})
}

// ---- login IP rate limit ----

func (s *Server) checkIPRate(ip string) (locked bool, retrySeconds int) {
	s.rateMu.Lock()
	defer s.rateMu.Unlock()
	st, ok := s.ipFails[ip]
	if !ok {
		return false, 0
	}
	now := time.Now()
	if now.Before(st.lockUntil) {
		return true, int(st.lockUntil.Sub(now).Seconds()) + 1
	}
	if now.Sub(st.firstAt) > 10*time.Minute {
		delete(s.ipFails, ip)
		return false, 0
	}
	return false, 0
}

func (s *Server) recordIPFailure(ip string) {
	s.rateMu.Lock()
	defer s.rateMu.Unlock()
	now := time.Now()
	st, ok := s.ipFails[ip]
	if !ok || now.Sub(st.firstAt) > 10*time.Minute {
		st = &ipFailure{firstAt: now}
		s.ipFails[ip] = st
	}
	st.count++
	if st.count >= 20 {
		st.lockUntil = now.Add(10 * time.Minute)
	}
}

func (s *Server) clearIPFailures(ip string) {
	s.rateMu.Lock()
	defer s.rateMu.Unlock()
	delete(s.ipFails, ip)
}

func parseIfMatchRev(r *http.Request) (int64, error) {
	raw := strings.TrimSpace(r.Header.Get("If-Match"))
	if raw == "" {
		return 0, &apiError{status: http.StatusBadRequest, code: "if_match_required", message: "If-Match header with rev is required"}
	}
	raw = strings.Trim(raw, `"`)
	rev, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || rev <= 0 {
		return 0, invalidFieldRequest("If-Match", "invalid If-Match rev")
	}
	return rev, nil
}

func queryInt(r *http.Request, key string, def int) (int, error) {
	v := r.URL.Query().Get(key)
	if v == "" {
		return def, nil
	}
	n, err := strconv.Atoi(v)
	if err != nil {
		return 0, invalidFieldRequest(key, "invalid "+key+": must be an integer")
	}
	return n, nil
}
