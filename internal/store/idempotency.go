package store

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

type IdempotencyRecord struct {
	RequestHash string
	Status      int
	Body        string
}

// GetIdempotency returns a cached response for an unexpired idempotency key.
func (s *Store) GetIdempotency(ctx context.Context, ownerID, key, route string) (*IdempotencyRecord, error) {
	var r IdempotencyRecord
	var expires string
	err := s.DB.QueryRowContext(ctx, `SELECT request_hash,response_status,response_body,expires_at FROM yice_idempotency
		WHERE owner_id=? AND key=? AND route=?`, ownerID, key, route).Scan(&r.RequestHash, &r.Status, &r.Body, &expires)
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

// PutIdempotency stores a response for replay (default retention 30 days).
func (s *Store) PutIdempotency(ctx context.Context, ownerID, key, route, requestHash string, status int, body []byte, ttl time.Duration) error {
	if ttl <= 0 {
		ttl = 30 * 24 * time.Hour
	}
	now := time.Now().UTC()
	_, err := s.DB.ExecContext(ctx, `INSERT INTO yice_idempotency(owner_id,key,route,request_hash,response_status,response_body,expires_at)
		VALUES(?,?,?,?,?,?,?)
		ON CONFLICT(owner_id,key,route) DO UPDATE SET request_hash=excluded.request_hash, response_status=excluded.response_status,
		  response_body=excluded.response_body, expires_at=excluded.expires_at`,
		ownerID, key, route, requestHash, status, string(body), now.Add(ttl).Format(time.RFC3339))
	return err
}

// PurgeExpiredIdempotency deletes expired replay records.
func (s *Store) PurgeExpiredIdempotency(ctx context.Context) (int64, error) {
	res, err := s.DB.ExecContext(ctx, `DELETE FROM yice_idempotency WHERE expires_at <= ?`, Now())
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}
