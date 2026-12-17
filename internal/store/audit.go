package store

import (
	"context"
	"database/sql"
	"strings"
	"time"
)

type AuditFilter struct {
	Action     string
	ActorID    string
	TargetType string
	Result     string
	From       string
	To         string
	BeforeID   int64
	Limit      int
}

func (s *Store) AddAudit(ctx context.Context, e AuditLog) error {
	if e.ActorType == "" {
		e.ActorType = "system"
	}
	if e.Result == "" {
		e.Result = "success"
	}
	if len([]rune(e.Detail)) > 200 {
		r := []rune(e.Detail)
		e.Detail = string(r[:200])
	}
	_, err := s.DB.ExecContext(ctx, `INSERT INTO yice_audit_log(actor_type,actor_id,action,target_type,target_id,result,reason_code,ip,user_agent,detail,created_at)
		VALUES(?,?,?,?,?,?,?,?,?,?,?)`,
		e.ActorType, e.ActorID, e.Action, e.TargetType, e.TargetID, e.Result, e.ReasonCode, e.IP, e.UserAgent, e.Detail, Now())
	return err
}

func (s *Store) ListAudit(ctx context.Context, f AuditFilter) ([]*AuditLog, error) {
	if f.Limit <= 0 || f.Limit > 500 {
		f.Limit = 50
	}
	q := `SELECT id,actor_type,actor_id,action,target_type,target_id,result,reason_code,ip,user_agent,detail,created_at FROM yice_audit_log WHERE 1=1`
	args := []any{}
	if f.Action != "" {
		q += ` AND action=?`
		args = append(args, f.Action)
	}
	if f.ActorID != "" {
		q += ` AND actor_id=?`
		args = append(args, f.ActorID)
	}
	if f.TargetType != "" {
		q += ` AND target_type=?`
		args = append(args, f.TargetType)
	}
	if f.Result != "" {
		q += ` AND result=?`
		args = append(args, f.Result)
	}
	if f.From != "" {
		q += ` AND created_at>=?`
		args = append(args, f.From)
	}
	if f.To != "" {
		q += ` AND created_at<=?`
		args = append(args, f.To)
	}
	if f.BeforeID > 0 {
		q += ` AND id<?`
		args = append(args, f.BeforeID)
	}
	q += ` ORDER BY id DESC LIMIT ?`
	args = append(args, f.Limit)
	rows, err := s.DB.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []*AuditLog{}
	for rows.Next() {
		var a AuditLog
		if err := rows.Scan(&a.ID, &a.ActorType, &a.ActorID, &a.Action, &a.TargetType, &a.TargetID, &a.Result,
			&a.ReasonCode, &a.IP, &a.UserAgent, &a.Detail, &a.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, &a)
	}
	return out, rows.Err()
}

// ListAuditSince returns audit entries with id > afterID in ascending order.
func (s *Store) ListAuditAsc(ctx context.Context, f AuditFilter) ([]*AuditLog, error) {
	if f.Limit <= 0 || f.Limit > 100000 {
		f.Limit = 100000
	}
	q := `SELECT id,actor_type,actor_id,action,target_type,target_id,result,reason_code,ip,user_agent,detail,created_at FROM yice_audit_log WHERE 1=1`
	args := []any{}
	if f.Action != "" {
		q += ` AND action=?`
		args = append(args, f.Action)
	}
	if f.ActorID != "" {
		q += ` AND actor_id=?`
		args = append(args, f.ActorID)
	}
	if f.TargetType != "" {
		q += ` AND target_type=?`
		args = append(args, f.TargetType)
	}
	if f.Result != "" {
		q += ` AND result=?`
		args = append(args, f.Result)
	}
	if f.From != "" {
		q += ` AND created_at>=?`
		args = append(args, f.From)
	}
	if f.To != "" {
		q += ` AND created_at<=?`
		args = append(args, f.To)
	}
	q += ` ORDER BY id ASC LIMIT ?`
	args = append(args, f.Limit)
	rows, err := s.DB.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []*AuditLog{}
	for rows.Next() {
		var a AuditLog
		if err := rows.Scan(&a.ID, &a.ActorType, &a.ActorID, &a.Action, &a.TargetType, &a.TargetID, &a.Result,
			&a.ReasonCode, &a.IP, &a.UserAgent, &a.Detail, &a.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, &a)
	}
	return out, rows.Err()
}

// PurgeAudit removes audit rows older than the retention window (default 180d).
func (s *Store) PurgeAudit(ctx context.Context, retention time.Duration) (int64, error) {
	if retention <= 0 {
		retention = 180 * 24 * time.Hour
	}
	cutoff := time.Now().UTC().Add(-retention).Format(time.RFC3339)
	res, err := s.DB.ExecContext(ctx, `DELETE FROM yice_audit_log WHERE created_at < ?`, cutoff)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

func scanNull(s sql.NullString) *string {
	if s.Valid {
		return &s.String
	}
	return nil
}

func trimTo(s string, n int) string {
	s = strings.TrimSpace(s)
	if len([]rune(s)) > n {
		return string([]rune(s)[:n])
	}
	return s
}
