import * as React from 'react'
import { useLocation, useNavigate, useSearchParams } from 'react-router-dom'
import { useMutation } from '@tanstack/react-query'
import { Loader2 } from 'lucide-react'
import { AuthLayout } from '@/components/auth-layout'
import { Alert } from '@/components/ui/alert'
import { Button } from '@/components/ui/button'
import { Field } from '@/components/ui/field'
import { Input } from '@/components/ui/input'
import { useAuth, type AuthNotice } from '@/auth/AuthProvider'
import { api, ApiError, errorMessage, fieldError } from '@/lib/api'
import type { LoginResponse } from '@/lib/types'

function LoginForm({ notice }: { notice?: AuthNotice }) {
  const auth = useAuth()
  const navigate = useNavigate()
  const [login, setLogin] = React.useState('')
  const [password, setPassword] = React.useState('')
  const [view, setView] = React.useState<'login' | 'forgot'>('login')

  const loginMutation = useMutation({
    mutationFn: (payload: { login: string; password: string }) =>
      api<LoginResponse>('POST', '/api/v1/auth/login', payload, { skipAuthRedirect: true }),
    onSuccess: (resp) => {
      auth.onAuthenticated(resp)
      navigate('/', { replace: true })
    },
  })

  if (view === 'forgot') {
    return <ForgotForm onBack={() => setView('login')} />
  }

  const err = loginMutation.error
  const loginErr = fieldError(err, 'login', 'username', 'email')
  const passwordErr = fieldError(err, 'password')
  const generalErr = err && !loginErr && !passwordErr ? errorMessage(err) : null

  const onSubmit = (e: React.FormEvent) => {
    e.preventDefault()
    loginMutation.mutate({ login: login.trim(), password })
  }

  return (
    <AuthLayout title="一册 · 管理后台" hint="使用用户名或邮箱登录">
      <form className="flex flex-col gap-4" onSubmit={onSubmit} noValidate>
        {notice ? (
          <Alert variant={notice.variant === 'warning' ? 'warning' : 'success'} role="status">
            {notice.message}
          </Alert>
        ) : null}
        {generalErr ? (
          <Alert variant="error" role="alert">
            {generalErr}
          </Alert>
        ) : null}
        <Field id="login-login" label="用户名或邮箱" error={loginErr}>
          <Input
            id="login-login"
            autoComplete="username"
            autoFocus
            value={login}
            onChange={(e) => setLogin(e.target.value)}
            aria-invalid={loginErr ? true : undefined}
            aria-describedby={loginErr ? 'login-login-error' : undefined}
          />
        </Field>
        <Field id="login-password" label="密码" error={passwordErr}>
          <Input
            id="login-password"
            type="password"
            autoComplete="current-password"
            value={password}
            onChange={(e) => setPassword(e.target.value)}
            aria-invalid={passwordErr ? true : undefined}
            aria-describedby={passwordErr ? 'login-password-error' : undefined}
          />
        </Field>
        <Button type="submit" className="w-full" disabled={loginMutation.isPending}>
          {loginMutation.isPending ? <Loader2 className="animate-spin motion-reduce:animate-none" aria-hidden /> : null}
          {loginMutation.isPending ? '登录中…' : '登录'}
        </Button>
        <div>
          <Button variant="link" size="sm" className="px-0" onClick={() => setView('forgot')}>
            忘记密码？
          </Button>
        </div>
      </form>
    </AuthLayout>
  )
}

function ForgotForm({ onBack }: { onBack: () => void }) {
  const [email, setEmail] = React.useState('')
  const mutation = useMutation({
    mutationFn: (value: string) =>
      api<{ ok: boolean }>('POST', '/api/v1/auth/password/forgot', { email: value }, { skipAuthRedirect: true }),
  })

  const err = mutation.error
  const emailErr = fieldError(err, 'email')
  const generalErr = err && !emailErr ? errorMessage(err) : null

  const onSubmit = (e: React.FormEvent) => {
    e.preventDefault()
    mutation.mutate(email.trim())
  }

  return (
    <AuthLayout
      title="找回密码"
      hint="提交邮箱后，已配置 SMTP 时会发送 15 分钟有效的一次性重置链接；未配置时请在宿主机执行 yice admin reset-password。"
    >
      <form className="flex flex-col gap-4" onSubmit={onSubmit} noValidate>
        {mutation.isSuccess ? (
          <Alert variant="success" role="status">
            已受理。如账户存在且已配置 SMTP，重置邮件会尽快送达。
          </Alert>
        ) : null}
        {generalErr ? (
          <Alert variant="error" role="alert">
            {generalErr}
          </Alert>
        ) : null}
        <Field id="forgot-email" label="邮箱" error={emailErr}>
          <Input
            id="forgot-email"
            type="email"
            autoComplete="email"
            autoFocus
            value={email}
            onChange={(e) => setEmail(e.target.value)}
            aria-invalid={emailErr ? true : undefined}
            aria-describedby={emailErr ? 'forgot-email-error' : undefined}
          />
        </Field>
        <Button type="submit" className="w-full" disabled={mutation.isPending}>
          {mutation.isPending ? <Loader2 className="animate-spin motion-reduce:animate-none" aria-hidden /> : null}
          {mutation.isPending ? '发送中…' : '发送重置链接'}
        </Button>
        <div>
          <Button variant="link" size="sm" className="px-0" onClick={onBack}>
            返回登录
          </Button>
        </div>
      </form>
    </AuthLayout>
  )
}

function ResetForm({ initialToken }: { initialToken: string }) {
  const navigate = useNavigate()
  const [token, setToken] = React.useState(initialToken)
  const [newPassword, setNewPassword] = React.useState('')
  const mutation = useMutation({
    mutationFn: (payload: { token: string; new_password: string }) =>
      api<{ ok: boolean }>('POST', '/api/v1/auth/password/reset', payload, { skipAuthRedirect: true }),
    onSuccess: () => {
      const notice: AuthNotice = { message: '密码已重置，请使用新密码登录。', variant: 'success' }
      navigate('/login', { replace: true, state: { notice } })
    },
  })

  const err = mutation.error
  const tokenErr =
    fieldError(err, 'token') ?? (err instanceof ApiError && err.code === 'invalid_token' ? err.message : null)
  const passwordErr =
    fieldError(err, 'new_password') ?? (err instanceof ApiError && err.code === 'invalid_password' ? err.message : null)
  const generalErr = err && !tokenErr && !passwordErr ? errorMessage(err) : null

  const onSubmit = (e: React.FormEvent) => {
    e.preventDefault()
    mutation.mutate({ token: token.trim(), new_password: newPassword })
  }

  return (
    <AuthLayout title="重置密码" hint="设置新密码后，所有现有会话与 API token 都会被吊销。">
      <form className="flex flex-col gap-4" onSubmit={onSubmit} noValidate>
        {generalErr ? (
          <Alert variant="error" role="alert">
            {generalErr}
          </Alert>
        ) : null}
        <Field id="reset-token" label="一次性令牌" error={tokenErr}>
          <Input
            id="reset-token"
            className="font-mono"
            autoComplete="off"
            value={token}
            onChange={(e) => setToken(e.target.value)}
            aria-invalid={tokenErr ? true : undefined}
            aria-describedby={tokenErr ? 'reset-token-error' : undefined}
          />
        </Field>
        <Field id="reset-password" label="新密码" error={passwordErr} hint="至少 10 位">
          <Input
            id="reset-password"
            type="password"
            autoComplete="new-password"
            value={newPassword}
            onChange={(e) => setNewPassword(e.target.value)}
            aria-invalid={passwordErr ? true : undefined}
            aria-describedby={passwordErr ? 'reset-password-error' : 'reset-password-hint'}
          />
        </Field>
        <Button type="submit" className="w-full" disabled={mutation.isPending}>
          {mutation.isPending ? <Loader2 className="animate-spin motion-reduce:animate-none" aria-hidden /> : null}
          {mutation.isPending ? '提交中…' : '设置新密码'}
        </Button>
        <div>
          <Button variant="link" size="sm" className="px-0" onClick={() => navigate('/login', { replace: true })}>
            返回登录
          </Button>
        </div>
      </form>
    </AuthLayout>
  )
}

export function LoginPage() {
  const auth = useAuth()
  const location = useLocation()
  const [searchParams] = useSearchParams()
  const tokenParam = searchParams.get('token')
  const state = location.state as { notice?: AuthNotice } | null

  if (tokenParam) {
    return <ResetForm initialToken={tokenParam} />
  }
  return <LoginForm notice={auth.notice ?? state?.notice} />
}
