package store

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"
)

type IdempotencyRecord struct {
	RequestHash string
	Status      int
	Body        string
	State       string // processing | completed
}

// IdempotencyClaim is the result of atomically claiming an idempotency key
// before executing the business handler.
type IdempotencyClaim struct {
	Acquired            bool
	Processing          bool
	Existing            *IdempotencyRecord
	RequestHashMismatch bool
}

// GetIdempotency returns a cached response for an unexpired idempotency key.
func (s *Store) GetIdempotency(ctx context.Context, ownerID, key, route string) (*IdempotencyRecord, error) {
	var r IdempotencyRecord
	var expires string
	err := s.DB.QueryRowContext(ctx, `SELECT request_hash,response_status,response_body,expires_at,COALESCE(status,'completed') FROM yice_idempotency
		WHERE owner_id=? AND key=? AND route=?`, ownerID, key, route).Scan(&r.RequestHash, &r.Status, &r.Body, &expires, &r.State)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	if expires <= Now() {
		_, _ = s.DB.ExecContext(ctx, `DELETE FROM yice_idempotency WHERE owner_id=? AND key=? AND route=?`, ownerID, key, route)
		return nil, ErrNotFound
	}
	return &r, nil
}

// ClaimIdempotency atomically reserves (owner, key, route) in processing state
// using the table primary key. If another request already owns the key, it
// returns the existing completed record or Processing=true so the caller can
// wait for completion.
func (s *Store) ClaimIdempotency(ctx context.Context, ownerID, key, route, requestHash string, ttl time.Duration) (*IdempotencyClaim, error) {
	if ttl <= 0 {
		ttl = 5 * time.Minute
	}
	for attempt := 0; attempt < 2; attempt++ {
		now := time.Now().UTC()
		expires := now.Add(ttl).Format(time.RFC3339)
		_, err := s.DB.ExecContext(ctx, `INSERT INTO yice_idempotency(owner_id,key,route,request_hash,response_status,response_body,expires_at,status)
			VALUES(?,?,?,?,0,'',?,'processing')`, ownerID, key, route, requestHash, expires)
		if err == nil {
			return &IdempotencyClaim{Acquired: true}, nil
		}
		if !isUniqueConstraintErr(err) {
			return nil, err
		}
		var r IdempotencyRecord
		var existingHash, expiresAt, state string
		queryErr := s.DB.QueryRowContext(ctx, `SELECT request_hash,response_status,response_body,expires_at,COALESCE(status,'completed') FROM yice_idempotency
			WHERE owner_id=? AND key=? AND route=?`, ownerID, key, route).Scan(&r.RequestHash, &r.Status, &r.Body, &expiresAt, &state)
		if errors.Is(queryErr, sql.ErrNoRows) {
			continue
		}
		if queryErr != nil {
			return nil, queryErr
		}
		existingHash = r.RequestHash
		r.State = state
		if expiresAt <= Now() {
			if _, delErr := s.DB.ExecContext(ctx, `DELETE FROM yice_idempotency WHERE owner_id=? AND key=? AND route=? AND expires_at<=?`, ownerID, key, route, Now()); delErr != nil {
				return nil, delErr
			}
			continue
		}
		if existingHash != requestHash {
			return &IdempotencyClaim{RequestHashMismatch: true, Existing: &r}, nil
		}
		if r.State == "processing" {
			return &IdempotencyClaim{Processing: true, Existing: &r}, nil
		}
		return &IdempotencyClaim{Acquired: false, Existing: &r}, nil
	}
	// Two expired rows raced; one of the concurrent requests should have won.
	return nil, ErrConflict
}

// CompleteIdempotency transitions a processing claim to completed and stores the
// replayable response.
func (s *Store) CompleteIdempotency(ctx context.Context, ownerID, key, route, requestHash string, status int, body []byte, ttl time.Duration) error {
	if ttl <= 0 {
		ttl = 30 * 24 * time.Hour
	}
	now := time.Now().UTC()
	res, err := s.DB.ExecContext(ctx, `UPDATE yice_idempotency
		SET response_status=?, response_body=?, expires_at=?, status='completed'
		WHERE owner_id=? AND key=? AND route=? AND request_hash=? AND status='processing'`,
		status, string(body), now.Add(ttl).Format(time.RFC3339), ownerID, key, route, requestHash)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n == 0 {
		return ErrConflict
	}
	return nil
}

// ReleaseIdempotency removes an unfinished processing placeholder after a
// failed (non-2xx) request so the key can be retried.
func (s *Store) ReleaseIdempotency(ctx context.Context, ownerID, key, route, requestHash string) error {
	_, err := s.DB.ExecContext(ctx, `DELETE FROM yice_idempotency
		WHERE owner_id=? AND key=? AND route=? AND request_hash=? AND status='processing'`,
		ownerID, key, route, requestHash)
	return err
}

// PutIdempotency stores a completed response for replay (default retention 30 days).
func (s *Store) PutIdempotency(ctx context.Context, ownerID, key, route, requestHash string, status int, body []byte, ttl time.Duration) error {
	if ttl <= 0 {
		ttl = 30 * 24 * time.Hour
	}
	now := time.Now().UTC()
	_, err := s.DB.ExecContext(ctx, `INSERT INTO yice_idempotency(owner_id,key,route,request_hash,response_status,response_body,expires_at,status)
		VALUES(?,?,?,?,?,?,?,'completed')
		ON CONFLICT(owner_id,key,route) DO UPDATE SET request_hash=excluded.request_hash, response_status=excluded.response_status,
		  response_body=excluded.response_body, expires_at=excluded.expires_at, status='completed'`,
		ownerID, key, route, requestHash, status, string(body), now.Add(ttl).Format(time.RFC3339))
	return err
}

func isUniqueConstraintErr(err error) bool {
	if err == nil {
		return false
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "unique constraint") || strings.Contains(msg, "constraint failed")
}

// PurgeExpiredIdempotency deletes expired replay records.
func (s *Store) PurgeExpiredIdempotency(ctx context.Context) (int64, error) {
	res, err := s.DB.ExecContext(ctx, `DELETE FROM yice_idempotency WHERE expires_at <= ?`, Now())
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}
