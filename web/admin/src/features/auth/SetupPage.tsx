import * as React from 'react'
import { useNavigate } from 'react-router-dom'
import { useMutation } from '@tanstack/react-query'
import { Loader2 } from 'lucide-react'
import { AuthLayout } from '@/components/auth-layout'
import { Alert } from '@/components/ui/alert'
import { Button } from '@/components/ui/button'
import { Field } from '@/components/ui/field'
import { Input } from '@/components/ui/input'
import { useAuth } from '@/auth/AuthProvider'
import { api, ApiError, errorMessage, fieldError } from '@/lib/api'
import type { LoginResponse } from '@/lib/types'

interface SetupPayload {
  token: string
  username: string
  email: string
  password: string
}

export function SetupPage({ setupTokenFile }: { setupTokenFile?: string }) {
  const auth = useAuth()
  const navigate = useNavigate()
  const [token, setToken] = React.useState('')
  const [username, setUsername] = React.useState('')
  const [email, setEmail] = React.useState('')
  const [password, setPassword] = React.useState('')

  const mutation = useMutation({
    mutationFn: (payload: SetupPayload) =>
      api<LoginResponse>('POST', '/api/v1/setup', payload, { skipAuthRedirect: true }),
    onSuccess: (resp) => {
      auth.onAuthenticated(resp)
      navigate('/', { replace: true })
    },
  })

  const err = mutation.error
  const tokenErr =
    fieldError(err, 'token') ?? (err instanceof ApiError && err.code === 'invalid_setup_token' ? err.message : null)
  const usernameErr = fieldError(err, 'username')
  const emailErr = fieldError(err, 'email')
  const passwordErr =
    fieldError(err, 'password') ?? (err instanceof ApiError && err.code === 'invalid_password' ? err.message : null)
  const generalErr = err && !tokenErr && !usernameErr && !emailErr && !passwordErr ? errorMessage(err) : null

  const onSubmit = (e: React.FormEvent) => {
    e.preventDefault()
    mutation.mutate({ token: token.trim(), username: username.trim(), email: email.trim(), password })
  }

  return (
    <AuthLayout
      title="初始化一册"
      hint="凭服务端 setup-token 文件或启动日志中的一次性令牌创建唯一 owner，不设默认密码。"
    >
      <form className="flex flex-col gap-4" onSubmit={onSubmit} noValidate>
        {setupTokenFile ? (
          <Alert variant="warning" role="status">
            <div className="space-y-1">
              <div>账户已删除，实例回到未初始化状态。</div>
              <div className="break-all">
                新 setup token 写入：<span className="font-mono">{setupTokenFile}</span>
              </div>
            </div>
          </Alert>
        ) : null}
        {generalErr ? (
          <Alert variant="error" role="alert">
            {generalErr}
          </Alert>
        ) : null}
        <Field id="setup-token" label="Setup token" error={tokenErr}>
          <Input
            id="setup-token"
            className="font-mono"
            autoComplete="off"
            value={token}
            onChange={(e) => setToken(e.target.value)}
            aria-invalid={tokenErr ? true : undefined}
            aria-describedby={tokenErr ? 'setup-token-error' : undefined}
          />
        </Field>
        <Field id="setup-username" label="用户名" error={usernameErr}>
          <Input
            id="setup-username"
            autoComplete="username"
            value={username}
            onChange={(e) => setUsername(e.target.value)}
            aria-invalid={usernameErr ? true : undefined}
            aria-describedby={usernameErr ? 'setup-username-error' : undefined}
          />
        </Field>
        <Field id="setup-email" label="邮箱（可选）" error={emailErr}>
          <Input
            id="setup-email"
            type="email"
            autoComplete="email"
            value={email}
            onChange={(e) => setEmail(e.target.value)}
            aria-invalid={emailErr ? true : undefined}
            aria-describedby={emailErr ? 'setup-email-error' : undefined}
          />
        </Field>
        <Field id="setup-password" label="密码" error={passwordErr} hint="至少 10 位">
          <Input
            id="setup-password"
            type="password"
            autoComplete="new-password"
            value={password}
            onChange={(e) => setPassword(e.target.value)}
            aria-invalid={passwordErr ? true : undefined}
            aria-describedby={passwordErr ? 'setup-password-error' : 'setup-password-hint'}
          />
        </Field>
        <Button type="submit" className="w-full" disabled={mutation.isPending}>
          {mutation.isPending ? <Loader2 className="animate-spin motion-reduce:animate-none" aria-hidden /> : null}
          {mutation.isPending ? '创建中…' : '创建 Owner'}
        </Button>
      </form>
    </AuthLayout>
  )
}
