export interface SetupStatus {
  initialized: boolean
  setup_required: boolean
  version: string
  instance_name: string
}

export interface User {
  id: string
  username: string
  email: string | null
  role: string
  status: string
  created_at: string
  updated_at: string
  password_changed_at: string
  disabled_at?: string | null
}

export interface Session {
  id: string
  user_id: string
  client_kind: string
  device_name: string
  user_agent: string
  ip: string
  created_at: string
  last_seen_at: string
  expires_at: string
  revoked_at: string | null
  revoke_reason: string
  current?: boolean
}

export interface APIToken {
  id: string
  user_id: string
  name: string
  token_prefix: string
  scopes: string
  created_at: string
  last_seen_at: string | null
  expires_at: string | null
  revoked_at: string | null
}

export interface AuthMe {
  user: User
  session?: Session
  csrf_token?: string
}

export interface LoginResponse {
  user: User
  session: Session
  csrf_token: string
  token?: string
}

export interface StartupInfo {
  listen_addr: string
  data_dir: string
  db_path: string
  admin_path: string
  config_file?: string
}

export interface SchedulerStats {
  last_heartbeat: string
  last_error: string
  last_count: number
}

export interface ReminderStats {
  failed: number
  missed: number
  pending: number
}

export interface BackupManifest {
  format: string
  schema_version: number
  program_version: string
  created_at: string
  checksum: string
  contains_credentials: boolean
  has_attachments: boolean
}

export interface BackupBundle {
  path: string
  name: string
  size: number
  mod_time: string
  manifest?: BackupManifest
}

export interface AuditLog {
  id: number
  actor_type: string
  actor_id: string
  action: string
  target_type: string
  target_id: string
  result: string
  reason_code: string
  ip: string
  user_agent: string
  detail: string
  created_at: string
}

export interface Overview {
  version: string
  db_size_bytes: number
  projection_epoch: number
  reminder_stats: ReminderStats
  startup: StartupInfo
  scheduler?: SchedulerStats
  last_backup: BackupBundle | null
  recent_audit: AuditLog[]
}

export interface SettingsView {
  instance: { base_url: string }
  smtp: {
    host: string
    port: number
    tls_mode: string
    username: string
    password_set: boolean
    from_address: string
    from_name: string
    enabled: boolean
    updated_at: string
  }
  bark: { default_server_url: string }
  backup: { dir: string; retention: number }
  startup: StartupInfo
}

export interface UsersResponse {
  users: User[]
}

export interface SessionsResponse {
  sessions: Session[]
}

export interface TokensResponse {
  tokens: APIToken[]
}

export interface AuditListResponse {
  logs: AuditLog[]
  next_before_id: number
}

export interface SendResetResponse {
  accepted: boolean
  smtp_configured: boolean
  expires_at: string
  cli_hint?: string
}

export interface DisableResponse {
  disabled: boolean
  user: User
  enable_hint: string
}

export interface DeleteResponse {
  deleted: boolean
  setup_required: boolean
  setup_token_file: string
}
