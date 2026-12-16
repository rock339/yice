// Package reminder implements the v0.4 server-side scheduler.
//
// At-least-once delivery: jobs are leased (sending) with the lease stored in
// next_attempt_at; expired leases are reclaimed. SMTP uses deterministic
// Message-ID for dedup; Bark has no exactly-once guarantee.
package reminder

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net/http"
	"strings"
	"sync"
	"time"

	"yice/internal/store"
)

type Scheduler struct {
	Store      *store.Store
	Logger     *log.Logger
	Tick       time.Duration
	Lease      time.Duration
	Batch      int
	Now        func() time.Time
	HTTPClient *http.Client

	mu        sync.RWMutex
	lastTick  time.Time
	lastError string
	lastCount int
	smtp      *SMTPChannel
	bark      *BarkChannel
}

func New(st *store.Store, logger *log.Logger) *Scheduler {
	if logger == nil {
		logger = log.Default()
	}
	s := &Scheduler{
		Store: st, Logger: logger,
		Tick: 15 * time.Second, Lease: 5 * time.Minute, Batch: 20,
		Now: time.Now,
	}
	s.smtp = &SMTPChannel{Store: st}
	s.bark = &BarkChannel{Store: st}
	return s
}

func (s *Scheduler) now() time.Time {
	if s.Now != nil {
		return s.Now().UTC()
	}
	return time.Now().UTC()
}

func (s *Scheduler) Stats() (lastTick time.Time, lastError string, lastCount int) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.lastTick, s.lastError, s.lastCount
}

func (s *Scheduler) recordTick(n int, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.lastTick = s.now()
	s.lastCount = n
	if err != nil {
		s.lastError = err.Error()
	} else {
		s.lastError = ""
	}
}

// Run ticks until ctx is canceled. Startup performs missed/lease checks.
func (s *Scheduler) Run(ctx context.Context) {
	tick := s.Tick
	if tick <= 0 {
		tick = 15 * time.Second
	}
	s.runOnceLogged(ctx)
	t := time.NewTicker(tick)
	defer t.Stop()
	cleanup := time.NewTicker(6 * time.Hour)
	defer cleanup.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			s.runOnceLogged(ctx)
		case <-cleanup.C:
			_, _ = s.Store.PurgeAudit(ctx, 180*24*time.Hour)
			_, _ = s.Store.PurgeExpiredIdempotency(ctx)
		}
	}
}

func (s *Scheduler) runOnceLogged(ctx context.Context) {
	if _, err := s.TickOnce(ctx); err != nil && !errors.Is(err, context.Canceled) {
		s.Logger.Printf("reminder scheduler: %v", err)
	}
}

// TickOnce marks missed jobs, materializes 30-day rolling jobs, claims due jobs
// and dispatches them. Returns number of jobs processed.
func (s *Scheduler) TickOnce(ctx context.Context) (int, error) {
	nowMs := s.now().UnixMilli()
	if _, err := s.Store.MaterializeReminderJobs(ctx, nowMs); err != nil {
		s.recordTick(0, err)
		return 0, fmt.Errorf("materialize jobs: %w", err)
	}
	if _, err := s.Store.MarkMissedJobs(ctx, nowMs); err != nil {
		s.recordTick(0, err)
		return 0, fmt.Errorf("mark missed: %w", err)
	}
	lease := s.Lease
	if lease <= 0 {
		lease = 5 * time.Minute
	}
	batch := s.Batch
	if batch <= 0 {
		batch = 20
	}
	jobs, err := s.Store.ClaimReminderJobs(ctx, nowMs, lease, batch)
	if err != nil {
		s.recordTick(0, err)
		return 0, fmt.Errorf("claim jobs: %w", err)
	}
	for _, job := range jobs {
		s.dispatch(ctx, job, nowMs)
	}
	s.recordTick(len(jobs), nil)
	return len(jobs), nil
}

func itemTypeLabel(t string) string {
	switch t {
	case store.TypeTodo:
		return "待办提醒"
	case store.TypeEvent:
		return "日程提醒"
	case store.TypeSubscription:
		return "订阅提醒"
	}
	return "一册提醒"
}

func (s *Scheduler) dispatch(ctx context.Context, job *store.ClaimedReminderJob, nowMs int64) {
	settings := job.Settings
	mask := job.Reminder.ChannelsMask
	if mask == 0 && settings != nil {
		mask = settings.DefaultChannelsMask
	}
	if mask == 0 {
		_ = s.Store.FinishJobAttempt(ctx, job.Job.ID, false, "no_channel", nowMs)
		return
	}
	includeContent := settings != nil && settings.IncludeContent
	title := itemTypeLabel(job.ItemType)
	body := job.Job.ScheduledAt
	if includeContent {
		if job.ItemTitle != "" {
			title = title + "：" + job.ItemTitle
		}
		body = job.ItemTitle
		if job.ItemBodyMD != "" {
			b := []rune(job.ItemBodyMD)
			if len(b) > 200 {
				b = b[:200]
			}
			body += "\n" + string(b)
		}
	}
	attemptNo := job.Job.Attempts
	nowStr := store.Now()
	anySent := false
	var errCodes []string
	attempted := 0

	// SMTP
	if mask&store.ChannelMaskSMTP != 0 {
		to := ""
		if settings != nil && settings.NotifyEmail != "" {
			to = settings.NotifyEmail
		} else if job.User != nil && job.User.Email != nil {
			to = *job.User.Email
		}
		targetID := to
		if targetID == "" {
			targetID = "smtp"
		}
		if job.SentKeys["smtp|"+targetID] {
			// already sent in previous attempt
		} else if to == "" || !s.smtp.Configured(ctx) {
			code := "smtp_not_configured"
			if to == "" {
				code = "no_notify_email"
			}
			errCodes = append(errCodes, code)
			attempted++
			_ = s.Store.RecordDelivery(ctx, &job.Job, "smtp", targetID, attemptNo, false, "", code, nowMs)
		} else {
			attempted++
			msg := Message{
				OwnerID: job.Job.OwnerID, JobID: job.Job.ID, ItemType: job.ItemType,
				Title: title, Body: body, ToEmail: to, AttemptNo: attemptNo, IncludeContent: includeContent,
			}
			providerID, errCode, err := s.smtp.Send(ctx, msg)
			ok := err == nil
			if ok {
				anySent = true
			} else {
				if errCode == "" {
					errCode = "smtp_error"
				}
				errCodes = append(errCodes, errCode)
			}
			_ = s.Store.RecordDelivery(ctx, &job.Job, "smtp", targetID, attemptNo, ok, providerID, errCode, nowMs)
		}
		_ = nowStr
	}

	// Bark (multi-device)
	if mask&store.ChannelMaskBark != 0 {
		devices, err := s.Store.ListBarkDevices(ctx, job.Job.OwnerID)
		if err != nil {
			errCodes = append(errCodes, "bark_error")
			attempted++
		} else {
			var enabled []*store.BarkDevice
			for _, d := range devices {
				if d.Enabled && d.DeviceKey != "" {
					enabled = append(enabled, d)
				}
			}
			if len(enabled) == 0 {
				errCodes = append(errCodes, "bark_not_configured")
				attempted++
				_ = s.Store.RecordDelivery(ctx, &job.Job, "bark", "bark", attemptNo, false, "", "bark_not_configured", nowMs)
			} else {
				for _, dev := range enabled {
					if job.SentKeys["bark|"+dev.ID] {
						continue
					}
					attempted++
					providerID, errCode, err := s.bark.Send(ctx, dev, title, body)
					ok := err == nil
					if ok {
						anySent = true
					} else {
						if errCode == "" {
							errCode = "bark_error"
						}
						errCodes = append(errCodes, errCode)
					}
					_ = s.Store.RecordDelivery(ctx, &job.Job, "bark", dev.ID, attemptNo, ok, providerID, errCode, nowMs)
				}
			}
		}
	}

	if attempted == 0 {
		// Everything already sent on a previous attempt.
		_ = s.Store.FinishJobAttempt(ctx, job.Job.ID, true, "", nowMs)
		return
	}
	if len(errCodes) == 0 {
		_ = s.Store.FinishJobAttempt(ctx, job.Job.ID, anySent, "", nowMs)
		return
	}
	errCode := strings.Join(errCodes, ",")
	if len(errCode) > 64 {
		errCode = errCode[:64]
	}
	_ = s.Store.FinishJobAttempt(ctx, job.Job.ID, anySent, errCode, nowMs)
}
