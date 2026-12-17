import * as React from 'react'
import { useNavigate } from 'react-router-dom'
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { Loader2 } from 'lucide-react'
import { PageHeader } from '@/components/page-header'
import { ErrorState, EmptyState, LoadingState } from '@/components/states'
import { Alert } from '@/components/ui/alert'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from '@/components/ui/card'
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from '@/components/ui/dialog'
import { Field } from '@/components/ui/field'
import { Input } from '@/components/ui/input'
import { Table, TableBody, TableCell, TableHead, TableRow } from '@/components/ui/table'
import { useAuth } from '@/auth/AuthProvider'
import { api, ApiError, errorMessage, errorText, fieldError } from '@/lib/api'
import { fmtTime } from '@/lib/format'
import type { DeleteResponse, DisableResponse, SendResetResponse, User, UsersResponse } from '@/lib/types'

interface Notice {
  kind: 'ok' | 'warn' | 'error'
  text: string
}

export function UsersPage() {
  const auth = useAuth()
  const navigate = useNavigate()
  const queryClient = useQueryClient()
  const [notice, setNotice] = React.useState<Notice | null>(null)

  const usersQuery = useQuery({
    queryKey: ['admin-users'],
    queryFn: () => api<UsersResponse>('GET', '/api/v1/admin/users'),
  })
  const owner = usersQuery.data?.users?.[0]

  const [email, setEmail] = React.useState('')
  React.useEffect(() => {
    if (owner) setEmail(owner.email ?? '')
  }, [owner?.id, owner?.email])

  const emailMutation = useMutation({
    mutationFn: (value: string) =>
      api<{ user: User }>('PATCH', `/api/v1/admin/users/${encodeURIComponent(owner?.id ?? '')}`, { email: value }),
    onSuccess: (res) => {
      auth.updateUser(res.user)
      setNotice({ kind: 'ok', text: '邮箱已更新。' })
      void queryClient.invalidateQueries({ queryKey: ['admin-users'] })
    },
    onError: (err) => {
      const isField = fieldError(err, 'email') || (err instanceof ApiError && err.code === 'email_taken')
      if (!isField) setNotice({ kind: 'error', text: errorText(err) })
    },
  })

  const resetMutation = useMutation({
    mutationFn: () =>
      api<SendResetResponse>('POST', `/api/v1/admin/users/${encodeURIComponent(owner?.id ?? '')}/send-reset`),
    onSuccess: (r) => {
      if (r.smtp_configured) {
        setNotice({ kind: 'ok', text: `重置邮件已发送，${fmtTime(r.expires_at)} 过期。` })
      } else {
        setNotice({
          kind: 'warn',
          text: `未配置 SMTP：请在宿主机执行 ${r.cli_hint ?? `yice admin reset-password --username ${owner?.username ?? ''}`}`,
        })
      }
    },
    onError: (err) => setNotice({ kind: 'error', text: `发送重置邮件失败：${errorText(err)}` }),
  })

  const [disableOpen, setDisableOpen] = React.useState(false)
  const [disablePassword, setDisablePassword] = React.useState('')
  const disableMutation = useMutation({
    mutationFn: (password: string) =>
      api<DisableResponse>('POST', `/api/v1/admin/users/${encodeURIComponent(owner?.id ?? '')}/disable`, { password }),
    onSuccess: (r) => {
      setDisableOpen(false)
      setDisablePassword('')
      auth.clearSession({
        notice: { message: `账户已停用。宿主机执行：${r.enable_hint}`, variant: 'warning' },
      })
    },
  })

  const [deleteOpen, setDeleteOpen] = React.useState(false)
  const [deletePassword, setDeletePassword] = React.useState('')
  const [deleteUsername, setDeleteUsername] = React.useState('')
  const deleteMutation = useMutation({
    mutationFn: (payload: { password: string; username: string }) =>
      api<DeleteResponse>('DELETE', `/api/v1/admin/users/${encodeURIComponent(owner?.id ?? '')}`, payload),
    onSuccess: (r) => {
      setDeleteOpen(false)
      auth.markUninitialized(r.setup_token_file)
      navigate('/setup', { replace: true })
    },
  })

  const emailErr =
    fieldError(emailMutation.error, 'email') ??
    (emailMutation.error instanceof ApiError && emailMutation.error.code === 'email_taken'
      ? errorMessage(emailMutation.error)
      : null)

  const disableErr = disableMutation.error
  const disablePasswordErr =
    fieldError(disableErr, 'password') ??
    (disableErr instanceof ApiError && disableErr.code === 'invalid_password' ? errorMessage(disableErr) : null)
  const disableGeneralErr = disableErr && !disablePasswordErr ? errorText(disableErr) : null

  const deleteErr = deleteMutation.error
  const deletePasswordErr =
    fieldError(deleteErr, 'password') ??
    (deleteErr instanceof ApiError && deleteErr.code === 'invalid_password' ? errorMessage(deleteErr) : null)
  const deleteUsernameErr =
    fieldError(deleteErr, 'username') ??
    (deleteErr instanceof ApiError && deleteErr.code === 'username_mismatch' ? errorMessage(deleteErr) : null)
  const deleteGeneralErr = deleteErr && !deletePasswordErr && !deleteUsernameErr ? errorText(deleteErr) : null

  const openDisable = () => {
    disableMutation.reset()
    setDisablePassword('')
    setDisableOpen(true)
  }

  const openDelete = () => {
    deleteMutation.reset()
    setDeletePassword('')
    setDeleteUsername('')
    setDeleteOpen(true)
  }

  return (
    <>
      <PageHeader title="用户" description="v1 为单 owner 实例，不提供注册、邀请或添加成员。" />

      {notice ? (
        <Alert
          variant={notice.kind === 'ok' ? 'success' : notice.kind === 'warn' ? 'warning' : 'error'}
          role={notice.kind === 'error' ? 'alert' : 'status'}
        >
          <span className="break-all">{notice.text}</span>
        </Alert>
      ) : null}

      {usersQuery.isPending ? (
        <LoadingState />
      ) : usersQuery.isError ? (
        <ErrorState error={usersQuery.error} onRetry={() => void usersQuery.refetch()} />
      ) : !owner ? (
        <EmptyState title="未找到 owner" description="当前实例没有可管理的 owner 账户。" />
      ) : (
        <>
          <Card>
            <CardHeader>
              <CardTitle>Owner</CardTitle>
            </CardHeader>
            <CardContent>
              <Table>
                <TableBody>
                  <TableRow>
                    <TableHead scope="row" className="w-32 font-normal">
                      用户名
                    </TableHead>
                    <TableCell>{owner.username}</TableCell>
                  </TableRow>
                  <TableRow>
                    <TableHead scope="row" className="w-32 font-normal">
                      邮箱
                    </TableHead>
                    <TableCell>{owner.email || '—'}</TableCell>
                  </TableRow>
                  <TableRow>
                    <TableHead scope="row" className="w-32 font-normal">
                      角色
                    </TableHead>
                    <TableCell>{owner.role}</TableCell>
                  </TableRow>
                  <TableRow>
                    <TableHead scope="row" className="w-32 font-normal">
                      状态
                    </TableHead>
                    <TableCell>
                      <Badge variant={owner.status === 'active' ? 'ok' : 'danger'}>
                        {owner.status === 'active' ? '正常' : '已停用'}
                      </Badge>
                    </TableCell>
                  </TableRow>
                  <TableRow>
                    <TableHead scope="row" className="w-32 font-normal">
                      创建时间
                    </TableHead>
                    <TableCell className="tabular-nums">{fmtTime(owner.created_at)}</TableCell>
                  </TableRow>
                  <TableRow>
                    <TableHead scope="row" className="w-32 font-normal">
                      最近改密
                    </TableHead>
                    <TableCell className="tabular-nums">{fmtTime(owner.password_changed_at)}</TableCell>
                  </TableRow>
                  <TableRow>
                    <TableHead scope="row" className="w-32 font-normal">
                      停用时间
                    </TableHead>
                    <TableCell className="tabular-nums">{fmtTime(owner.disabled_at)}</TableCell>
                  </TableRow>
                </TableBody>
              </Table>
            </CardContent>
          </Card>

          <Card>
            <CardHeader>
              <CardTitle>修改邮箱</CardTitle>
            </CardHeader>
            <CardContent>
              <form
                className="flex flex-wrap items-end gap-3"
                onSubmit={(e) => {
                  e.preventDefault()
                  setNotice(null)
                  emailMutation.mutate(email.trim())
                }}
                noValidate
              >
                <Field id="owner-email" label="新邮箱" error={emailErr} className="min-w-[220px] flex-1">
                  <Input
                    id="owner-email"
                    type="email"
                    autoComplete="email"
                    value={email}
                    onChange={(e) => setEmail(e.target.value)}
                    aria-invalid={emailErr ? true : undefined}
                    aria-describedby={emailErr ? 'owner-email-error' : undefined}
                  />
                </Field>
                <Button type="submit" disabled={emailMutation.isPending}>
                  {emailMutation.isPending ? (
                    <Loader2 className="animate-spin motion-reduce:animate-none" aria-hidden />
                  ) : null}
                  {emailMutation.isPending ? '保存中…' : '保存邮箱'}
                </Button>
              </form>
            </CardContent>
          </Card>

          <Card>
            <CardHeader>
              <CardTitle>密码重置</CardTitle>
              <CardDescription>配置 SMTP 时发送 15 分钟重置链接；未配置时仅显示宿主机命令。</CardDescription>
            </CardHeader>
            <CardContent>
              <Button
                variant="outline"
                onClick={() => {
                  setNotice(null)
                  resetMutation.mutate()
                }}
                disabled={resetMutation.isPending}
              >
                {resetMutation.isPending ? (
                  <Loader2 className="animate-spin motion-reduce:animate-none" aria-hidden />
                ) : null}
                {resetMutation.isPending ? '发送中…' : '发送重置邮件'}
              </Button>
            </CardContent>
          </Card>

          <Card className="border-danger">
            <CardHeader>
              <CardTitle>停用账户</CardTitle>
              <CardDescription>
                立即吊销全部会话与 token，登录被拒绝；仅宿主机 CLI 可重新启用（yice admin enable --username{' '}
                {owner.username}）。
              </CardDescription>
            </CardHeader>
            <CardContent>
              <Button variant="danger" onClick={openDisable}>
                停用账户…
              </Button>
            </CardContent>
          </Card>

          <Card className="border-danger">
            <CardHeader>
              <CardTitle>删除账户</CardTitle>
              <CardDescription>
                删除会清理全部业务数据、设置与账号并返回未初始化状态；历史备份不会自动删除。需输入密码并输入用户名确认。
              </CardDescription>
            </CardHeader>
            <CardContent>
              <Button variant="danger" onClick={openDelete}>
                永久删除账户…
              </Button>
            </CardContent>
          </Card>

          <Dialog
            open={disableOpen}
            onOpenChange={(open) => {
              setDisableOpen(open)
              if (!open) {
                setDisablePassword('')
                disableMutation.reset()
              }
            }}
          >
            <DialogContent>
              <form
                className="flex flex-col gap-4"
                onSubmit={(e) => {
                  e.preventDefault()
                  disableMutation.mutate(disablePassword)
                }}
                noValidate
              >
                <DialogHeader>
                  <DialogTitle>停用账户</DialogTitle>
                  <DialogDescription>
                    确认停用唯一 owner 账户？此操作会立即吊销全部会话与 API token，且仅宿主机 CLI 可重新启用。
                  </DialogDescription>
                </DialogHeader>
                {disableGeneralErr ? (
                  <Alert variant="error" role="alert">
                    {disableGeneralErr}
                  </Alert>
                ) : null}
                <Field id="disable-password" label="重新输入密码" error={disablePasswordErr}>
                  <Input
                    id="disable-password"
                    type="password"
                    autoComplete="current-password"
                    autoFocus
                    value={disablePassword}
                    onChange={(e) => setDisablePassword(e.target.value)}
                    aria-invalid={disablePasswordErr ? true : undefined}
                    aria-describedby={disablePasswordErr ? 'disable-password-error' : undefined}
                  />
                </Field>
                <DialogFooter>
                  <Button variant="outline" onClick={() => setDisableOpen(false)}>
                    取消
                  </Button>
                  <Button type="submit" variant="danger" disabled={disableMutation.isPending}>
                    {disableMutation.isPending ? (
                      <Loader2 className="animate-spin motion-reduce:animate-none" aria-hidden />
                    ) : null}
                    {disableMutation.isPending ? '停用中…' : '确认停用'}
                  </Button>
                </DialogFooter>
              </form>
            </DialogContent>
          </Dialog>

          <Dialog
            open={deleteOpen}
            onOpenChange={(open) => {
              setDeleteOpen(open)
              if (!open) {
                setDeletePassword('')
                setDeleteUsername('')
                deleteMutation.reset()
              }
            }}
          >
            <DialogContent>
              <form
                className="flex flex-col gap-4"
                onSubmit={(e) => {
                  e.preventDefault()
                  deleteMutation.mutate({ password: deletePassword, username: deleteUsername.trim() })
                }}
                noValidate
              >
                <DialogHeader>
                  <DialogTitle>永久删除账户</DialogTitle>
                  <DialogDescription>
                    确认永久删除账户及其全部数据？此操作不可恢复。删除后实例回到未初始化状态，需要重新使用 setup token。
                  </DialogDescription>
                </DialogHeader>
                {deleteGeneralErr ? (
                  <Alert variant="error" role="alert">
                    {deleteGeneralErr}
                  </Alert>
                ) : null}
                <Field id="delete-password" label="密码" error={deletePasswordErr}>
                  <Input
                    id="delete-password"
                    type="password"
                    autoComplete="current-password"
                    autoFocus
                    value={deletePassword}
                    onChange={(e) => setDeletePassword(e.target.value)}
                    aria-invalid={deletePasswordErr ? true : undefined}
                    aria-describedby={deletePasswordErr ? 'delete-password-error' : undefined}
                  />
                </Field>
                <Field id="delete-username" label={`输入用户名 ${owner.username}`} error={deleteUsernameErr}>
                  <Input
                    id="delete-username"
                    autoComplete="off"
                    value={deleteUsername}
                    onChange={(e) => setDeleteUsername(e.target.value)}
                    aria-invalid={deleteUsernameErr ? true : undefined}
                    aria-describedby={deleteUsernameErr ? 'delete-username-error' : undefined}
                  />
                </Field>
                <DialogFooter>
                  <Button variant="outline" onClick={() => setDeleteOpen(false)}>
                    取消
                  </Button>
                  <Button type="submit" variant="danger" disabled={deleteMutation.isPending}>
                    {deleteMutation.isPending ? (
                      <Loader2 className="animate-spin motion-reduce:animate-none" aria-hidden />
                    ) : null}
                    {deleteMutation.isPending ? '删除中…' : '永久删除账户'}
                  </Button>
                </DialogFooter>
              </form>
            </DialogContent>
          </Dialog>
        </>
      )}
    </>
  )
}
