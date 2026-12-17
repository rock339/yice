import * as React from 'react'
import { useNavigate } from 'react-router-dom'
import { useQueryClient } from '@tanstack/react-query'
import { api, ApiError, setCsrfToken, setUnauthorizedHandler } from '@/lib/api'
import type { AuthMe, LoginResponse, Session, SetupStatus, User } from '@/lib/types'

type Phase = 'loading' | 'ready' | 'error'

export interface AuthNotice {
  message: string
  variant: 'success' | 'warning'
}

interface AuthState {
  phase: Phase
  initialized: boolean
  user: User | null
  session: Session | null
  error: unknown
  notice: AuthNotice | null
  setupTokenFile: string | null
}

interface AuthContextValue extends AuthState {
  retry: () => void
  onAuthenticated: (resp: AuthMe | LoginResponse) => void
  updateUser: (user: User) => void
  clearSession: (opts?: { redirectToLogin?: boolean; notice?: AuthNotice | null }) => void
  markUninitialized: (setupTokenFile?: string) => void
  logout: () => Promise<void>
}

const AuthContext = React.createContext<AuthContextValue | null>(null)

const initialState: AuthState = {
  phase: 'loading',
  initialized: false,
  user: null,
  session: null,
  error: null,
  notice: null,
  setupTokenFile: null,
}

export function AuthProvider({ children }: { children: React.ReactNode }) {
  const navigate = useNavigate()
  const queryClient = useQueryClient()
  const [state, setState] = React.useState<AuthState>(initialState)

  const bootstrap = React.useCallback(async () => {
    setState({ ...initialState, phase: 'loading' })
    try {
      const status = await api<SetupStatus>('GET', '/api/v1/setup/status', undefined, { skipAuthRedirect: true })
      if (!status.initialized) {
        setCsrfToken('')
        setState({ ...initialState, phase: 'ready' })
        return
      }
      try {
        const me = await api<AuthMe>('GET', '/api/v1/auth/me', undefined, { skipAuthRedirect: true })
        setCsrfToken(me.csrf_token ?? '')
        setState({
          ...initialState,
          phase: 'ready',
          initialized: true,
          user: me.user,
          session: me.session ?? null,
        })
      } catch (err) {
        if (
          err instanceof ApiError &&
          (err.status === 401 || err.code === 'session_revoked' || err.code === 'account_disabled')
        ) {
          setCsrfToken('')
          setState({ ...initialState, phase: 'ready', initialized: true })
          return
        }
        if (err instanceof ApiError && err.code === 'setup_required') {
          setCsrfToken('')
          setState({ ...initialState, phase: 'ready' })
          return
        }
        setState({ ...initialState, phase: 'error', initialized: true, error: err })
      }
    } catch (err) {
      setState({ ...initialState, phase: 'error', error: err })
    }
  }, [])

  React.useEffect(() => {
    void bootstrap()
  }, [bootstrap])

  React.useEffect(() => {
    setUnauthorizedHandler(() => {
      setCsrfToken('')
      setState((prev) => ({ ...prev, phase: 'ready', user: null, session: null, error: null, notice: null }))
      navigate('/login', { replace: true })
    })
    return () => setUnauthorizedHandler(null)
  }, [navigate])

  const onAuthenticated = React.useCallback(
    (resp: AuthMe | LoginResponse) => {
      queryClient.clear()
      setCsrfToken(resp.csrf_token ?? '')
      setState({
        ...initialState,
        phase: 'ready',
        initialized: true,
        user: resp.user,
        session: resp.session ?? null,
      })
    },
    [queryClient],
  )

  const updateUser = React.useCallback((user: User) => {
    setState((prev) => ({ ...prev, user }))
  }, [])

  const clearSession = React.useCallback(
    (opts?: { redirectToLogin?: boolean; notice?: AuthNotice | null }) => {
      setCsrfToken('')
      setState((prev) => ({
        ...prev,
        phase: 'ready',
        user: null,
        session: null,
        error: null,
        notice: opts?.notice ?? null,
        setupTokenFile: null,
      }))
      if (opts?.redirectToLogin !== false) {
        navigate('/login', { replace: true })
      }
    },
    [navigate],
  )

  const markUninitialized = React.useCallback((setupTokenFile?: string) => {
    setCsrfToken('')
    setState({
      ...initialState,
      phase: 'ready',
      setupTokenFile: setupTokenFile ?? null,
    })
  }, [])

  const logout = React.useCallback(async () => {
    try {
      await api('POST', '/api/v1/auth/logout')
    } catch {
      // 会话可能已失效；本地状态仍需清理。
    }
    clearSession()
  }, [clearSession])

  const value = React.useMemo<AuthContextValue>(
    () => ({
      ...state,
      retry: () => void bootstrap(),
      onAuthenticated,
      updateUser,
      clearSession,
      markUninitialized,
      logout,
    }),
    [state, bootstrap, onAuthenticated, updateUser, clearSession, markUninitialized, logout],
  )

  return <AuthContext.Provider value={value}>{children}</AuthContext.Provider>
}

export function useAuth(): AuthContextValue {
  const ctx = React.useContext(AuthContext)
  if (!ctx) throw new Error('useAuth must be used within AuthProvider')
  return ctx
}
