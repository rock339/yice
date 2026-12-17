package store

import (
	"encoding/json"
	"fmt"
	"strings"
)

const (
	TypeTodo         = "todo"
	TypeMemo         = "memo"
	TypeDiary        = "diary"
	TypeEvent        = "event"
	TypeLedgerEntry  = "ledger_entry"
	TypeSubscription = "subscription"
)

var AllTypes = []string{TypeTodo, TypeMemo, TypeDiary, TypeEvent, TypeLedgerEntry, TypeSubscription}

func IsValidType(t string) bool {
	for _, x := range AllTypes {
		if x == t {
			return true
		}
	}
	return false
}

const (
	InstanceID = 1

	StatusActive   = "active"
	StatusDisabled = "disabled"

	ClientIOS   = "ios"
	ClientMacOS = "macos"
	ClientWeb   = "web"

	ChannelMaskSMTP = 1 << 0
	ChannelMaskBark = 1 << 1

	JobPending  = "pending"
	JobSending  = "sending"
	JobDone     = "done"
	JobPartial  = "partial"
	JobFailed   = "failed"
	JobMissed   = "missed"
	JobCanceled = "canceled"

	TimeShapeDate    = "date"
	TimeShapeInstant = "instant"

	AnchorDue      = "due"
	AnchorPlan     = "plan"
	AnchorOccurred = "occurred"
	AnchorDerived  = "derived"

	OccurrenceStateNormal = "normal"

	// MaxAmountMinor bounds monetary amounts so summary aggregation cannot
	// overflow int64 (10^15 minor units).
	MaxAmountMinor int64 = 1_000_000_000_000_000
)

// BydayList marshals as a JSON array but accepts either an array or comma string.
type BydayList []string

func (b *BydayList) UnmarshalJSON(data []byte) error {
	var arr []string
	if err := json.Unmarshal(data, &arr); err == nil {
		*b = arr
		return nil
	}
	var s string
	if err := json.Unmarshal(data, &s); err == nil {
		s = strings.TrimSpace(s)
		if s == "" {
			*b = nil
			return nil
		}
		parts := strings.Split(s, ",")
		out := make([]string, 0, len(parts))
		for _, p := range parts {
			p = strings.ToUpper(strings.TrimSpace(p))
			if p != "" {
				out = append(out, p)
			}
		}
		*b = out
		return nil
	}
	return fmt.Errorf("%w: byday must be array or comma string", ErrInvalid)
}

type RecurrenceRule struct {
	Freq              string    `json:"freq"`
	Interval          int       `json:"interval"`
	Byday             BydayList `json:"byday,omitempty"`
	Count             *int      `json:"count,omitempty"`
	Until             *string   `json:"until,omitempty"`
	TZ                string    `json:"tz"`
	InvalidDatePolicy string    `json:"invalid_date_policy"`
}

type ItemCommon struct {
	ID        string   `json:"id"`
	OwnerID   string   `json:"-"`
	Type      string   `json:"type"`
	Title     string   `json:"title"`
	BodyMD    string   `json:"body_md"`
	TagIDs    []string `json:"tag_ids"`
	CreatedAt string   `json:"created_at"`
	UpdatedAt string   `json:"updated_at"`
	DeletedAt *string  `json:"deleted_at,omitempty"`
	Rev       int64    `json:"rev"`
}

type Todo struct {
	ItemCommon
	ListID      *string         `json:"list_id"`
	Status      string          `json:"status"`
	DueDate     *string         `json:"due_date"`
	DueAt       *string         `json:"due_at"`
	DueTZ       string          `json:"due_tz"`
	Priority    int             `json:"priority"`
	CompletedAt *string         `json:"completed_at"`
	Recurrence  *RecurrenceRule `json:"recurrence,omitempty"`
}

type Memo struct {
	ItemCommon
}

type Diary struct {
	ItemCommon
	DiaryDate string `json:"diary_date"`
}

type Event struct {
	ItemCommon
	StartsAt   *string         `json:"starts_at"`
	EndsAt     *string         `json:"ends_at"`
	StartDate  *string         `json:"start_date"`
	EndDate    *string         `json:"end_date"`
	AllDay     bool            `json:"all_day"`
	TZ         string          `json:"tz"`
	Location   string          `json:"location"`
	Recurrence *RecurrenceRule `json:"recurrence,omitempty"`
}

type LedgerEntry struct {
	ItemCommon
	OccurredDate   string  `json:"occurred_date"`
	Direction      string  `json:"direction"`
	AmountMinor    int64   `json:"amount_minor"`
	Currency       string  `json:"currency"`
	AccountID      *string `json:"account_id"`
	ToAccountID    *string `json:"to_account_id"`
	CategoryID     *string `json:"category_id"`
	SubscriptionID *string `json:"subscription_id"`
	PeriodKey      *string `json:"period_key"`
	VoidedAt       *string `json:"voided_at"`
}

type SubscriptionTerm struct {
	ID             string `json:"id"`
	SubscriptionID string `json:"subscription_id,omitempty"`
	EffectiveFrom  string `json:"effective_from"`
	AmountMinor    int64  `json:"amount_minor"`
	Currency       string `json:"currency"`
	Freq           string `json:"freq"`
	Interval       int    `json:"interval"`
	BillingDay     *int   `json:"billing_day"`
	MonthEndPolicy string `json:"month_end_policy"`
	TZ             string `json:"tz"`
	Rev            int64  `json:"rev,omitempty"`
}

type Subscription struct {
	ItemCommon
	Status      string             `json:"status"`
	StartDate   string             `json:"start_date"`
	EndDate     *string            `json:"end_date"`
	TZ          string             `json:"tz"`
	AccountID   *string            `json:"account_id"`
	CategoryID  *string            `json:"category_id"`
	Terms       []SubscriptionTerm `json:"terms"`
	CurrentTerm *SubscriptionTerm  `json:"current_term,omitempty"`
}

type List struct {
	ID         string  `json:"id"`
	OwnerID    string  `json:"-"`
	Name       string  `json:"name"`
	Position   int     `json:"position"`
	ArchivedAt *string `json:"archived_at"`
	Rev        int64   `json:"rev"`
}

type Account struct {
	ID                  string  `json:"id"`
	OwnerID             string  `json:"-"`
	Name                string  `json:"name"`
	Kind                string  `json:"kind"`
	Currency            string  `json:"currency"`
	OpeningBalanceMinor int64   `json:"opening_balance_minor"`
	ArchivedAt          *string `json:"archived_at"`
	Rev                 int64   `json:"rev"`
}

type Category struct {
	ID         string  `json:"id"`
	OwnerID    string  `json:"-"`
	Name       string  `json:"name"`
	Direction  string  `json:"direction"`
	ParentID   *string `json:"parent_id"`
	ArchivedAt *string `json:"archived_at"`
	Rev        int64   `json:"rev"`
}

type Tag struct {
	ID         string  `json:"id"`
	OwnerID    string  `json:"-"`
	Name       string  `json:"name"`
	ArchivedAt *string `json:"archived_at"`
	Rev        int64   `json:"rev"`
}

type Reminder struct {
	ID           string  `json:"id"`
	OwnerID      string  `json:"-"`
	ItemID       string  `json:"item_id"`
	TriggerType  string  `json:"trigger_type"` // relative | clock
	Anchor       string  `json:"anchor"`       // start | end | due
	OffsetSec    int64   `json:"offset_sec"`
	TimeOfDay    *string `json:"time_of_day"`
	ChannelsMask int     `json:"channels_mask"`
	Enabled      bool    `json:"enabled"`
	CreatedAt    string  `json:"created_at"`
	UpdatedAt    string  `json:"updated_at"`
	DeletedAt    *string `json:"deleted_at,omitempty"`
	Rev          int64   `json:"rev"`
}

type ReminderJob struct {
	ID              string  `json:"id"`
	OwnerID         string  `json:"-"`
	ReminderID      string  `json:"reminder_id"`
	ItemID          string  `json:"item_id"`
	OccurrenceKey   string  `json:"occurrence_key"`
	ScheduledAt     string  `json:"scheduled_at"`
	Timezone        string  `json:"timezone"`
	Status          string  `json:"status"`
	Attempts        int     `json:"attempts"`
	NextAttemptAt   string  `json:"next_attempt_at"`
	FiredAt         *string `json:"fired_at"`
	LastErrorCode   string  `json:"last_error_code"`
	CreatedAt       string  `json:"created_at"`
	UpdatedAt       string  `json:"updated_at"`
	scheduledAtMs   int64
	nextAttemptAtMs int64
	firedAtMs       *int64
}

type ReminderDelivery struct {
	ID                string `json:"id"`
	JobID             string `json:"job_id"`
	Channel           string `json:"channel"`
	TargetID          string `json:"target_id"`
	AttemptNo         int    `json:"attempt_no"`
	AttemptedAt       string `json:"attempted_at"`
	Status            string `json:"status"`
	ProviderMessageID string `json:"provider_message_id"`
	ErrorCode         string `json:"error_code"`
	attemptedAtMs     int64
}

type Occurrence struct {
	OwnerID       string  `json:"-"`
	OccurrenceKey string  `json:"occurrence_key"`
	ItemID        string  `json:"item_id"`
	Type          string  `json:"type"`
	AnchorKind    string  `json:"anchor_kind"`
	TimeShape     string  `json:"time_shape"`
	StartDate     *string `json:"start_date"`
	EndDate       *string `json:"end_date"`
	StartsAt      *string `json:"starts_at"`
	EndsAt        *string `json:"ends_at"`
	TZ            string  `json:"tz"`
	State         string  `json:"state"`
	SourceRev     int64   `json:"source_rev"`
	Title         string  `json:"title,omitempty"`
	startsAtMs    *int64
	endsAtMs      *int64
}

type AuditLog struct {
	ID         int64  `json:"id"`
	ActorType  string `json:"actor_type"`
	ActorID    string `json:"actor_id"`
	Action     string `json:"action"`
	TargetType string `json:"target_type"`
	TargetID   string `json:"target_id"`
	Result     string `json:"result"`
	ReasonCode string `json:"reason_code"`
	IP         string `json:"ip"`
	UserAgent  string `json:"user_agent"`
	Detail     string `json:"detail"`
	CreatedAt  string `json:"created_at"`
}

type Attachment struct {
	ID         string  `json:"id"`
	OwnerID    string  `json:"-"`
	ItemID     string  `json:"item_id"`
	Kind       string  `json:"kind"`
	FileName   string  `json:"file_name"`
	Mime       string  `json:"mime"`
	SizeBytes  int64   `json:"size_bytes"`
	SHA256     string  `json:"sha256"`
	StorageKey string  `json:"storage_key"`
	Width      *int    `json:"width"`
	Height     *int    `json:"height"`
	CreatedAt  string  `json:"created_at"`
	DeletedAt  *string `json:"deleted_at,omitempty"`
	Rev        int64   `json:"rev"`
}

type SMTPConfig struct {
	Host        string `json:"host"`
	Port        int    `json:"port"`
	TLSMode     string `json:"tls_mode"`
	Username    string `json:"username"`
	Password    string `json:"-"` // decrypted in memory only
	PasswordSet bool   `json:"password_set"`
	FromAddress string `json:"from_address"`
	FromName    string `json:"from_name"`
	Enabled     bool   `json:"enabled"`
	UpdatedAt   string `json:"updated_at"`
}

type BarkDevice struct {
	ID            string  `json:"id"`
	OwnerID       string  `json:"-"`
	Label         string  `json:"label"`
	ServerURL     string  `json:"server_url"`
	DeviceKey     string  `json:"-"` // decrypted in memory only
	DeviceKeySet  bool    `json:"device_key_set"`
	Enabled       bool    `json:"enabled"`
	LastOKAt      *string `json:"last_ok_at"`
	LastErrorCode string  `json:"last_error_code"`
	CreatedAt     string  `json:"created_at"`
	UpdatedAt     string  `json:"updated_at"`
}

type UserSettings struct {
	OwnerID             string `json:"-"`
	Timezone            string `json:"timezone"`
	Locale              string `json:"locale"`
	NotifyEmail         string `json:"notify_email"`
	QuietHoursEnabled   bool   `json:"quiet_hours_enabled"`
	QuietStartMin       int    `json:"quiet_start_min"`
	QuietEndMin         int    `json:"quiet_end_min"`
	DefaultChannelsMask int    `json:"default_channels_mask"`
	IncludeContent      bool   `json:"include_content"`
	UpdatedAt           string `json:"updated_at"`
}
