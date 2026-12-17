package store

const schemaSQL = `
CREATE TABLE IF NOT EXISTS yice_schema_migrations (
  version INTEGER PRIMARY KEY,
  applied_at TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS yice_instance (
  id INTEGER PRIMARY KEY CHECK(id=1),
  owner_id TEXT,
  initialized_at TEXT,
  projection_epoch INTEGER NOT NULL DEFAULT 0
);

CREATE TABLE IF NOT EXISTS yice_setup_tokens (
  id TEXT PRIMARY KEY,
  token_hash TEXT NOT NULL UNIQUE,
  expires_at TEXT NOT NULL,
  used_at TEXT,
  created_at TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS yice_users (
  id TEXT PRIMARY KEY,
  username TEXT NOT NULL UNIQUE COLLATE NOCASE,
  email TEXT UNIQUE COLLATE NOCASE,
  password_hash TEXT NOT NULL,
  role TEXT NOT NULL DEFAULT 'owner' CHECK(role IN ('owner')),
  status TEXT NOT NULL DEFAULT 'active' CHECK(status IN ('active','disabled')),
  created_at TEXT NOT NULL,
  updated_at TEXT NOT NULL,
  password_changed_at TEXT NOT NULL,
  disabled_at TEXT,
  failed_attempts INTEGER NOT NULL DEFAULT 0,
  locked_until TEXT
);

CREATE TABLE IF NOT EXISTS yice_sessions (
  id TEXT PRIMARY KEY,
  user_id TEXT NOT NULL REFERENCES yice_users(id) ON DELETE CASCADE,
  token_hash TEXT NOT NULL UNIQUE,
  client_kind TEXT NOT NULL DEFAULT 'web' CHECK(client_kind IN ('ios','macos','web')),
  device_name TEXT NOT NULL DEFAULT '',
  user_agent TEXT NOT NULL DEFAULT '',
  ip TEXT NOT NULL DEFAULT '',
  csrf_token TEXT NOT NULL DEFAULT '',
  created_at TEXT NOT NULL,
  last_seen_at TEXT NOT NULL,
  expires_at TEXT NOT NULL,
  revoked_at TEXT,
  revoke_reason TEXT NOT NULL DEFAULT ''
);
CREATE INDEX IF NOT EXISTS idx_sessions_user ON yice_sessions(user_id);

CREATE TABLE IF NOT EXISTS yice_recovery_tokens (
  id TEXT PRIMARY KEY,
  user_id TEXT NOT NULL REFERENCES yice_users(id) ON DELETE CASCADE,
  token_hash TEXT NOT NULL UNIQUE,
  expires_at TEXT NOT NULL,
  used_at TEXT,
  created_at TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS yice_api_tokens (
  id TEXT PRIMARY KEY,
  user_id TEXT NOT NULL REFERENCES yice_users(id) ON DELETE CASCADE,
  name TEXT NOT NULL,
  token_prefix TEXT NOT NULL,
  token_hash TEXT NOT NULL UNIQUE,
  scopes TEXT NOT NULL DEFAULT 'write' CHECK(scopes IN ('read','write')),
  created_at TEXT NOT NULL,
  last_seen_at TEXT,
  expires_at TEXT,
  revoked_at TEXT
);
CREATE INDEX IF NOT EXISTS idx_api_tokens_user ON yice_api_tokens(user_id);

CREATE TABLE IF NOT EXISTS yice_runtime_settings (
  key TEXT PRIMARY KEY,
  value TEXT NOT NULL,
  updated_at TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS yice_smtp_settings (
  id INTEGER PRIMARY KEY CHECK(id=1),
  host TEXT NOT NULL DEFAULT '',
  port INTEGER NOT NULL DEFAULT 587,
  tls_mode TEXT NOT NULL DEFAULT 'starttls' CHECK(tls_mode IN ('none','starttls','tls')),
  username TEXT NOT NULL DEFAULT '',
  password_enc TEXT NOT NULL DEFAULT '',
  from_address TEXT NOT NULL DEFAULT '',
  from_name TEXT NOT NULL DEFAULT '',
  enabled INTEGER NOT NULL DEFAULT 0,
  updated_at TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS yice_bark_devices (
  id TEXT PRIMARY KEY,
  owner_id TEXT NOT NULL REFERENCES yice_users(id) ON DELETE CASCADE,
  label TEXT NOT NULL DEFAULT '',
  server_url TEXT NOT NULL,
  device_key_enc TEXT NOT NULL,
  enabled INTEGER NOT NULL DEFAULT 1,
  last_ok_at TEXT,
  last_error_code TEXT NOT NULL DEFAULT '',
  created_at TEXT NOT NULL,
  updated_at TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS yice_user_settings (
  owner_id TEXT PRIMARY KEY REFERENCES yice_users(id) ON DELETE CASCADE,
  timezone TEXT NOT NULL DEFAULT 'Asia/Shanghai',
  locale TEXT NOT NULL DEFAULT 'zh-CN',
  notify_email TEXT NOT NULL DEFAULT '',
  quiet_hours_enabled INTEGER NOT NULL DEFAULT 0,
  quiet_start_min INTEGER NOT NULL DEFAULT 1320,
  quiet_end_min INTEGER NOT NULL DEFAULT 480,
  default_channels_mask INTEGER NOT NULL DEFAULT 3,
  include_content INTEGER NOT NULL DEFAULT 0,
  updated_at TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS yice_lists (
  id TEXT PRIMARY KEY,
  owner_id TEXT NOT NULL REFERENCES yice_users(id) ON DELETE CASCADE,
  name TEXT NOT NULL,
  position INTEGER NOT NULL DEFAULT 0,
  archived_at TEXT,
  rev INTEGER NOT NULL DEFAULT 1
);

CREATE TABLE IF NOT EXISTS yice_accounts (
  id TEXT PRIMARY KEY,
  owner_id TEXT NOT NULL REFERENCES yice_users(id) ON DELETE CASCADE,
  name TEXT NOT NULL,
  kind TEXT NOT NULL DEFAULT '',
  currency TEXT NOT NULL DEFAULT 'CNY',
  opening_balance_minor INTEGER NOT NULL DEFAULT 0,
  archived_at TEXT,
  rev INTEGER NOT NULL DEFAULT 1
);

CREATE TABLE IF NOT EXISTS yice_categories (
  id TEXT PRIMARY KEY,
  owner_id TEXT NOT NULL REFERENCES yice_users(id) ON DELETE CASCADE,
  name TEXT NOT NULL,
  direction TEXT NOT NULL CHECK(direction IN ('expense','income')),
  parent_id TEXT,
  archived_at TEXT,
  rev INTEGER NOT NULL DEFAULT 1
);

CREATE TABLE IF NOT EXISTS yice_tags (
  id TEXT PRIMARY KEY,
  owner_id TEXT NOT NULL REFERENCES yice_users(id) ON DELETE CASCADE,
  name TEXT NOT NULL,
  archived_at TEXT,
  rev INTEGER NOT NULL DEFAULT 1
);

CREATE TABLE IF NOT EXISTS yice_items (
  id TEXT PRIMARY KEY,
  owner_id TEXT NOT NULL REFERENCES yice_users(id) ON DELETE CASCADE,
  type TEXT NOT NULL CHECK(type IN ('todo','memo','diary','event','ledger_entry','subscription')),
  title TEXT NOT NULL DEFAULT '',
  body_md TEXT NOT NULL DEFAULT '',
  created_at TEXT NOT NULL,
  updated_at TEXT NOT NULL,
  deleted_at TEXT,
  rev INTEGER NOT NULL DEFAULT 1
);
CREATE INDEX IF NOT EXISTS idx_items_owner ON yice_items(owner_id, deleted_at);

CREATE TABLE IF NOT EXISTS yice_item_tags (
  item_id TEXT NOT NULL REFERENCES yice_items(id) ON DELETE CASCADE,
  tag_id TEXT NOT NULL REFERENCES yice_tags(id) ON DELETE CASCADE,
  PRIMARY KEY(item_id, tag_id)
);

CREATE TABLE IF NOT EXISTS yice_todos (
  item_id TEXT PRIMARY KEY REFERENCES yice_items(id) ON DELETE CASCADE,
  list_id TEXT,
  status TEXT NOT NULL DEFAULT 'open' CHECK(status IN ('open','done','canceled')),
  due_date TEXT,
  due_at INTEGER,
  due_tz TEXT NOT NULL DEFAULT 'Asia/Shanghai',
  priority INTEGER NOT NULL DEFAULT 0 CHECK(priority BETWEEN 0 AND 3),
  completed_at INTEGER
);

CREATE TABLE IF NOT EXISTS yice_diaries (
  item_id TEXT PRIMARY KEY REFERENCES yice_items(id) ON DELETE CASCADE,
  owner_id TEXT NOT NULL REFERENCES yice_users(id) ON DELETE CASCADE,
  diary_date TEXT NOT NULL,
  UNIQUE(owner_id, diary_date)
);

CREATE TABLE IF NOT EXISTS yice_events (
  item_id TEXT PRIMARY KEY REFERENCES yice_items(id) ON DELETE CASCADE,
  starts_at INTEGER,
  ends_at INTEGER,
  start_date TEXT,
  end_date TEXT,
  all_day INTEGER NOT NULL DEFAULT 0,
  tz TEXT NOT NULL DEFAULT 'Asia/Shanghai',
  location TEXT NOT NULL DEFAULT ''
);

CREATE TABLE IF NOT EXISTS yice_ledger_entries (
  item_id TEXT PRIMARY KEY REFERENCES yice_items(id) ON DELETE CASCADE,
  occurred_date TEXT NOT NULL,
  direction TEXT NOT NULL CHECK(direction IN ('expense','income')),
  amount_minor INTEGER NOT NULL CHECK(amount_minor >= 0),
  currency TEXT NOT NULL DEFAULT 'CNY',
  account_id TEXT,
  to_account_id TEXT,
  category_id TEXT,
  subscription_id TEXT,
  period_key TEXT,
  voided_at TEXT
);
CREATE UNIQUE INDEX IF NOT EXISTS idx_ledger_settlement ON yice_ledger_entries(subscription_id, period_key)
  WHERE subscription_id IS NOT NULL AND period_key IS NOT NULL AND voided_at IS NULL;
CREATE INDEX IF NOT EXISTS idx_ledger_date ON yice_ledger_entries(occurred_date);

CREATE TABLE IF NOT EXISTS yice_subscriptions (
  item_id TEXT PRIMARY KEY REFERENCES yice_items(id) ON DELETE CASCADE,
  status TEXT NOT NULL DEFAULT 'active' CHECK(status IN ('active','paused','ended')),
  start_date TEXT NOT NULL,
  end_date TEXT,
  tz TEXT NOT NULL DEFAULT 'Asia/Shanghai',
  account_id TEXT,
  category_id TEXT
);

CREATE TABLE IF NOT EXISTS yice_subscription_terms (
  id TEXT PRIMARY KEY,
  subscription_id TEXT NOT NULL REFERENCES yice_subscriptions(item_id) ON DELETE CASCADE,
  effective_from TEXT NOT NULL,
  amount_minor INTEGER NOT NULL CHECK(amount_minor >= 0),
  currency TEXT NOT NULL DEFAULT 'CNY',
  freq TEXT NOT NULL CHECK(freq IN ('DAILY','WEEKLY','MONTHLY','YEARLY')),
  interval INTEGER NOT NULL DEFAULT 1 CHECK(interval >= 1),
  billing_day INTEGER,
  month_end_policy TEXT NOT NULL DEFAULT 'clamp' CHECK(month_end_policy IN ('clamp','skip')),
  tz TEXT NOT NULL DEFAULT 'Asia/Shanghai',
  rev INTEGER NOT NULL DEFAULT 1,
  UNIQUE(subscription_id, effective_from)
);

CREATE TABLE IF NOT EXISTS yice_recurrence_rules (
  item_id TEXT PRIMARY KEY REFERENCES yice_items(id) ON DELETE CASCADE,
  freq TEXT NOT NULL CHECK(freq IN ('DAILY','WEEKLY','MONTHLY','YEARLY')),
  interval INTEGER NOT NULL DEFAULT 1 CHECK(interval >= 1),
  byday TEXT NOT NULL DEFAULT '',
  count INTEGER,
  until TEXT,
  tz TEXT NOT NULL DEFAULT 'Asia/Shanghai',
  invalid_date_policy TEXT NOT NULL DEFAULT 'skip' CHECK(invalid_date_policy IN ('skip','clamp')),
  rev INTEGER NOT NULL DEFAULT 1
);

CREATE TABLE IF NOT EXISTS yice_recurrence_exceptions (
  item_id TEXT NOT NULL REFERENCES yice_items(id) ON DELETE CASCADE,
  occurrence_key TEXT NOT NULL,
  action TEXT NOT NULL CHECK(action IN ('skip','override')),
  override_starts_at INTEGER,
  override_ends_at INTEGER,
  override_start_date TEXT,
  override_end_date TEXT,
  rev INTEGER NOT NULL DEFAULT 1,
  PRIMARY KEY(item_id, occurrence_key)
);

CREATE TABLE IF NOT EXISTS yice_todo_completions (
  item_id TEXT NOT NULL REFERENCES yice_items(id) ON DELETE CASCADE,
  occurrence_key TEXT NOT NULL,
  completed_at INTEGER NOT NULL,
  rev INTEGER NOT NULL DEFAULT 1,
  PRIMARY KEY(item_id, occurrence_key)
);

CREATE TABLE IF NOT EXISTS yice_change_log (
  seq INTEGER PRIMARY KEY AUTOINCREMENT,
  owner_id TEXT NOT NULL,
  entity_kind TEXT NOT NULL,
  entity_id TEXT NOT NULL,
  rev INTEGER NOT NULL,
  op TEXT NOT NULL CHECK(op IN ('upsert','delete')),
  changed_at TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_change_owner_seq ON yice_change_log(owner_id, seq);

CREATE TABLE IF NOT EXISTS yice_idempotency (
  owner_id TEXT NOT NULL,
  key TEXT NOT NULL,
  route TEXT NOT NULL,
  request_hash TEXT NOT NULL,
  response_status INTEGER NOT NULL,
  response_body TEXT NOT NULL,
  expires_at TEXT NOT NULL,
  status TEXT NOT NULL DEFAULT 'completed',
  PRIMARY KEY(owner_id, key, route)
);

CREATE TABLE IF NOT EXISTS yice_audit_log (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  actor_type TEXT NOT NULL CHECK(actor_type IN ('user','token','system','cli')),
  actor_id TEXT NOT NULL DEFAULT '',
  action TEXT NOT NULL,
  target_type TEXT NOT NULL DEFAULT '',
  target_id TEXT NOT NULL DEFAULT '',
  result TEXT NOT NULL DEFAULT 'success' CHECK(result IN ('success','failure','denied')),
  reason_code TEXT NOT NULL DEFAULT '',
  ip TEXT NOT NULL DEFAULT '',
  user_agent TEXT NOT NULL DEFAULT '',
  detail TEXT NOT NULL DEFAULT '',
  created_at TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_audit_created ON yice_audit_log(created_at);
CREATE INDEX IF NOT EXISTS idx_audit_action ON yice_audit_log(action, created_at);
CREATE INDEX IF NOT EXISTS idx_audit_actor ON yice_audit_log(actor_id, created_at);

CREATE TABLE IF NOT EXISTS yice_occurrences (
  occurrence_key TEXT PRIMARY KEY,
  owner_id TEXT NOT NULL REFERENCES yice_users(id) ON DELETE CASCADE,
  item_id TEXT NOT NULL REFERENCES yice_items(id) ON DELETE CASCADE,
  type TEXT NOT NULL,
  anchor_kind TEXT NOT NULL,
  time_shape TEXT NOT NULL CHECK(time_shape IN ('date','instant')),
  start_date TEXT,
  end_date TEXT,
  starts_at INTEGER,
  ends_at INTEGER,
  tz TEXT NOT NULL,
  state TEXT NOT NULL DEFAULT 'normal',
  source_rev INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_occ_owner_starts ON yice_occurrences(owner_id, starts_at);
CREATE INDEX IF NOT EXISTS idx_occ_owner_dates ON yice_occurrences(owner_id, start_date);

CREATE TABLE IF NOT EXISTS yice_reminders (
  id TEXT PRIMARY KEY,
  owner_id TEXT NOT NULL REFERENCES yice_users(id) ON DELETE CASCADE,
  item_id TEXT NOT NULL REFERENCES yice_items(id) ON DELETE CASCADE,
  trigger_type TEXT NOT NULL CHECK(trigger_type IN ('relative','clock')),
  anchor TEXT NOT NULL DEFAULT 'start' CHECK(anchor IN ('start','end','due')),
  offset_sec INTEGER NOT NULL DEFAULT 0,
  time_of_day TEXT,
  channels_mask INTEGER NOT NULL DEFAULT 0,
  enabled INTEGER NOT NULL DEFAULT 1,
  created_at TEXT NOT NULL,
  updated_at TEXT NOT NULL,
  deleted_at TEXT,
  rev INTEGER NOT NULL DEFAULT 1
);
CREATE INDEX IF NOT EXISTS idx_reminders_owner ON yice_reminders(owner_id);
CREATE INDEX IF NOT EXISTS idx_reminders_item ON yice_reminders(item_id);

CREATE TABLE IF NOT EXISTS yice_reminder_jobs (
  id TEXT PRIMARY KEY,
  owner_id TEXT NOT NULL REFERENCES yice_users(id) ON DELETE CASCADE,
  reminder_id TEXT NOT NULL REFERENCES yice_reminders(id) ON DELETE CASCADE,
  item_id TEXT NOT NULL,
  occurrence_key TEXT NOT NULL,
  scheduled_at INTEGER NOT NULL,
  timezone TEXT NOT NULL,
  status TEXT NOT NULL DEFAULT 'pending' CHECK(status IN ('pending','sending','done','partial','failed','missed','canceled')),
  attempts INTEGER NOT NULL DEFAULT 0,
  next_attempt_at INTEGER NOT NULL,
  fired_at INTEGER,
  last_error_code TEXT NOT NULL DEFAULT '',
  created_at TEXT NOT NULL,
  updated_at TEXT NOT NULL,
  UNIQUE(reminder_id, occurrence_key)
);
CREATE INDEX IF NOT EXISTS idx_jobs_due ON yice_reminder_jobs(status, next_attempt_at);

CREATE TABLE IF NOT EXISTS yice_reminder_deliveries (
  id TEXT PRIMARY KEY,
  job_id TEXT NOT NULL REFERENCES yice_reminder_jobs(id) ON DELETE CASCADE,
  channel TEXT NOT NULL CHECK(channel IN ('smtp','bark')),
  target_id TEXT NOT NULL,
  attempt_no INTEGER NOT NULL,
  attempted_at INTEGER NOT NULL,
  status TEXT NOT NULL CHECK(status IN ('sent','failed')),
  provider_message_id TEXT NOT NULL DEFAULT '',
  error_code TEXT NOT NULL DEFAULT '',
  UNIQUE(job_id, channel, target_id, attempt_no)
);

CREATE TABLE IF NOT EXISTS yice_attachments (
  id TEXT PRIMARY KEY,
  owner_id TEXT NOT NULL REFERENCES yice_users(id) ON DELETE CASCADE,
  item_id TEXT NOT NULL REFERENCES yice_items(id) ON DELETE CASCADE,
  kind TEXT NOT NULL DEFAULT 'image' CHECK(kind IN ('image')),
  file_name TEXT NOT NULL,
  mime TEXT NOT NULL,
  size_bytes INTEGER NOT NULL,
  sha256 TEXT NOT NULL,
  storage_key TEXT NOT NULL,
  width INTEGER,
  height INTEGER,
  created_at TEXT NOT NULL,
  deleted_at TEXT,
  rev INTEGER NOT NULL DEFAULT 1
);
`
