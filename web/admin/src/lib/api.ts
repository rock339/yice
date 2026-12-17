export interface ApiErrorDetails {
  field?: string
  request_id?: string
  retryable?: boolean
  retry_after_sec?: number
  [key: string]: unknown
}

export class ApiError extends Error {
  status: number
  code: string
  details: ApiErrorDetails | null
  requestId: string

  constructor(status: number, code: string, message: string, details: ApiErrorDetails | null, requestId: string) {
    super(message)
    this.name = 'ApiError'
    this.status = status
    this.code = code
    this.details = details
    this.requestId = requestId
  }
}

let csrfToken = ''

export function setCsrfToken(token: string) {
  csrfToken = token
}

type UnauthorizedHandler = () => void
let unauthorizedHandler: UnauthorizedHandler | null = null

export function setUnauthorizedHandler(handler: UnauthorizedHandler | null) {
  unauthorizedHandler = handler
}

const AUTH_ENDPOINTS = [
  '/api/v1/auth/login',
  '/api/v1/setup',
  '/api/v1/auth/password/forgot',
  '/api/v1/auth/password/reset',
]

interface RequestOptions {
  skipAuthRedirect?: boolean
}

export async function api<T>(method: string, path: string, body?: unknown, opts: RequestOptions = {}): Promise<T> {
  const headers: Record<string, string> = {}
  const unsafe = !['GET', 'HEAD', 'OPTIONS'].includes(method.toUpperCase())
  if (body !== undefined) headers['Content-Type'] = 'application/json'
  if (unsafe && csrfToken) headers['X-CSRF-Token'] = csrfToken

  const init: RequestInit = { method, credentials: 'same-origin', headers }
  if (body !== undefined) init.body = JSON.stringify(body)

  let res: Response
  try {
    res = await fetch(path, init)
  } catch {
    throw new ApiError(0, 'network_error', '无法连接服务端，请检查网络或服务是否正在运行。', null, '')
  }

  const text = await res.text()
  let data: unknown = null
  if (text) {
    try {
      data = JSON.parse(text)
    } catch {
      data = null
    }
  }

  if (!res.ok) {
    const envelope =
      data && typeof data === 'object' && 'error' in data
        ? (data as { error?: { code?: unknown; message?: unknown; details?: unknown; request_id?: unknown } }).error
        : null
    const code = typeof envelope?.code === 'string' ? envelope.code : `http_${res.status}`
    const message = typeof envelope?.message === 'string' ? envelope.message : `请求失败 (${res.status})`
    const details =
      envelope?.details && typeof envelope.details === 'object' ? (envelope.details as ApiErrorDetails) : null
    const requestId =
      typeof envelope?.request_id === 'string' ? envelope.request_id : (res.headers.get('X-Request-ID') ?? '')

    const err = new ApiError(res.status, code, message, details, requestId)
    const isAuthEndpoint = AUTH_ENDPOINTS.some((p) => path.startsWith(p))
    if (
      !opts.skipAuthRedirect &&
      !isAuthEndpoint &&
      (res.status === 401 || code === 'session_revoked' || code === 'account_disabled')
    ) {
      unauthorizedHandler?.()
    }
    throw err
  }

  return data as T
}

export function errorMessage(error: unknown): string {
  if (error instanceof Error) return error.message
  return String(error)
}

export function errorText(error: unknown): string {
  const message = errorMessage(error)
  const requestId = error instanceof ApiError ? error.requestId : ''
  return requestId ? `${message}（request_id: ${requestId}）` : message
}

export function fieldError(error: unknown, ...fields: string[]): string | null {
  if (!(error instanceof ApiError)) return null
  const field = error.details?.field
  if (typeof field === 'string' && fields.includes(field)) return error.message
  return null
}
