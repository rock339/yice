import * as React from 'react'
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { Loader2, RefreshCw } from 'lucide-react'
import { PageHeader } from '@/components/page-header'
import { ErrorState, EmptyState, LoadingState } from '@/components/states'
import { Alert } from '@/components/ui/alert'
import {
  AlertDialog,
  AlertDialogAction,
  AlertDialogCancel,
  AlertDialogContent,
  AlertDialogDescription,
  AlertDialogFooter,
  AlertDialogHeader,
  AlertDialogTitle,
} from '@/components/ui/alert-dialog'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Card, CardContent, CardHeader, CardTitle } from '@/components/ui/card'
import { Field } from '@/components/ui/field'
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@/components/ui/select'
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table'
import { useAuth } from '@/auth/AuthProvider'
import { api, errorText } from '@/lib/api'
import { fmtTime } from '@/lib/format'
import type { APIToken, SessionsResponse, TokensResponse } from '@/lib/types'

interface Notice {
  kind: 'ok' | 'error'
  text: string
}

type Confirm =
  | { kind: 'others' }
  | { kind: 'session'; id: string; label: string; current: boolean }
  | { kind: 'token'; id: string; label: string }

function StateBadge({ state }: { state: 'active' | 'expired' | 'revoked' }) {
  if (state === 'active') return <Badge variant="ok">有效</Badge>
  if (state === 'expired') return <Badge variant="warn">已过期</Badge>
  return <Badge variant="danger">已吊销</Badge>
}

function sessionState(s: { revoked_at: string | null; expires_at: string }): 'active' | 'expired' | 'revoked' {
  if (s.revoked_at) return 'revoked'
  if (new Date(s.expires_at).getTime() <= Date.now()) return 'expired'
  return 'active'
}

function tokenState(t: APIToken): 'active' | 'expired' | 'revoked' {
  if (t.revoked_at) return 'revoked'
  if (t.expires_at && new Date(t.expires_at).getTime() <= Date.now()) return 'expired'
  return 'active'
}

export function SessionsPage() {
  const auth = useAuth()
  const queryClient = useQueryClient()
  const [notice, setNotice] = React.useState<Notice | null>(null)
  const [statusFilter, setStatusFilter] = React.useState('all')
  const [clientFilter, setClientFilter] = React.useState('all')
  const [confirm, setConfirm] = React.useState<Confirm | null>(null)

  const sessionsQuery = useQuery({
    queryKey: ['admin-sessions', statusFilter, clientFilter],
    queryFn: () => {
      const q = new URLSearchParams()
      if (statusFilter !== 'all') q.set('status', statusFilter)
      if (clientFilter !== 'all') q.set('client_kind', clientFilter)
      const qs = q.toString()
      return api<SessionsResponse>('GET', `/api/v1/admin/sessions${qs ? `?${qs}` : ''}`)
    },
  })

  const tokensQuery = useQuery({
    queryKey: ['admin-tokens'],
    queryFn: () => api<TokensResponse>('GET', '/api/v1/admin/tokens'),
  })

  const revokeOthers = useMutation({
    mutationFn: () => api<{ revoked: boolean }>('POST', '/api/v1/admin/sessions/revoke-others'),
    onSuccess: () => {
      setNotice({ kind: 'ok', text: '已吊销其他会话。' })
      void queryClient.invalidateQueries({ queryKey: ['admin-sessions'] })
    },
    onError: (err) => setNotice({ kind: 'error', text: `吊销其他会话失败：${errorText(err)}` }),
  })

  const revokeSession = useMutation({
    mutationFn: (vars: { id: string; current: boolean }) =>
      api<{ revoked: boolean }>('DELETE', `/api/v1/admin/sessions/${encodeURIComponent(vars.id)}`),
    onSuccess: (_res, vars) => {
      if (vars.current || vars.id === auth.session?.id) {
        auth.clearSession()
        return
      }
      setNotice({ kind: 'ok', text: '会话已吊销。' })
      void queryClient.invalidateQueries({ queryKey: ['admin-sessions'] })
    },
    onError: (err) => setNotice({ kind: 'error', text: `吊销会话失败：${errorText(err)}` }),
  })

  const revokeToken = useMutation({
    mutationFn: (id: string) => api<{ revoked: boolean }>('DELETE', `/api/v1/admin/tokens/${encodeURIComponent(id)}`),
    onSuccess: () => {
      setNotice({ kind: 'ok', text: 'token 已吊销。' })
      void queryClient.invalidateQueries({ queryKey: ['admin-tokens'] })
    },
    onError: (err) => setNotice({ kind: 'error', text: `吊销 token 失败：${errorText(err)}` }),
  })

  const confirmAction = () => {
    if (!confirm) return
    const current = confirm
    setConfirm(null)
    if (current.kind === 'others') revokeOthers.mutate()
    else if (current.kind === 'session') revokeSession.mutate({ id: current.id, current: current.current })
    else revokeToken.mutate(current.id)
  }

  const sessions = sessionsQuery.data?.sessions ?? []
  const tokens = tokensQuery.data?.tokens ?? []

  return (
    <>
      <PageHeader
        title="会话与令牌"
        description="全部登录会话与 API token；吊销立即生效。"
        actions={
          <Button
            variant="outline"
            onClick={() => {
              void sessionsQuery.refetch()
              void tokensQuery.refetch()
            }}
          >
            <RefreshCw aria-hidden />
            刷新
          </Button>
        }
      />

      {notice ? (
        <Alert variant={notice.kind === 'ok' ? 'success' : 'error'} role={notice.kind === 'ok' ? 'status' : 'alert'}>
          <span className="break-all">{notice.text}</span>
        </Alert>
      ) : null}

      <Card className="p-4">
        <div className="flex flex-wrap items-end gap-3">
          <Field id="sessions-status" label="会话状态" className="w-44">
            <Select value={statusFilter} onValueChange={setStatusFilter}>
              <SelectTrigger id="sessions-status" aria-label="会话状态">
                <SelectValue />
              </SelectTrigger>
              <SelectContent>
                <SelectItem value="all">全部</SelectItem>
                <SelectItem value="active">有效</SelectItem>
                <SelectItem value="expired">已过期</SelectItem>
                <SelectItem value="revoked">已吊销</SelectItem>
              </SelectContent>
            </Select>
          </Field>
          <Field id="sessions-client" label="客户端" className="w-44">
            <Select value={clientFilter} onValueChange={setClientFilter}>
              <SelectTrigger id="sessions-client" aria-label="客户端">
                <SelectValue />
              </SelectTrigger>
              <SelectContent>
                <SelectItem value="all">全部</SelectItem>
                <SelectItem value="web">web</SelectItem>
                <SelectItem value="ios">ios</SelectItem>
                <SelectItem value="macos">macos</SelectItem>
              </SelectContent>
            </Select>
          </Field>
          <Button variant="outline" onClick={() => setConfirm({ kind: 'others' })} disabled={revokeOthers.isPending}>
            {revokeOthers.isPending ? <Loader2 className="animate-spin motion-reduce:animate-none" aria-hidden /> : null}
            退出其他设备
          </Button>
        </div>
      </Card>

      <Card>
        <CardHeader>
          <CardTitle>登录会话</CardTitle>
        </CardHeader>
        <CardContent>
          {sessionsQuery.isPending ? (
            <LoadingState />
          ) : sessionsQuery.isError ? (
            <ErrorState error={sessionsQuery.error} onRetry={() => void sessionsQuery.refetch()} />
          ) : sessions.length === 0 ? (
            <EmptyState title="暂无会话" description="当前筛选条件下没有登录会话。" />
          ) : (
            <Table>
              <TableHeader>
                <TableRow>
                  <TableHead>客户端</TableHead>
                  <TableHead>设备</TableHead>
                  <TableHead>IP</TableHead>
                  <TableHead>创建</TableHead>
                  <TableHead>最近活跃</TableHead>
                  <TableHead>到期</TableHead>
                  <TableHead>状态</TableHead>
                  <TableHead>操作</TableHead>
                </TableRow>
              </TableHeader>
              <TableBody>
                {sessions.map((s) => {
                  const state = sessionState(s)
                  const isCurrent = !!s.current || s.id === auth.session?.id
                  return (
                    <TableRow key={s.id}>
                      <TableCell>
                        <div className="flex flex-wrap items-center gap-1.5">
                          <span>{s.client_kind}</span>
                          {isCurrent ? <Badge variant="neutral">当前</Badge> : null}
                        </div>
                      </TableCell>
                      <TableCell className="max-w-[280px] whitespace-normal break-words">
                        <div>{s.device_name || '—'}</div>
                        {s.user_agent ? (
                          <div className="mt-0.5 text-xs text-muted-foreground">{s.user_agent.slice(0, 70)}</div>
                        ) : null}
                      </TableCell>
                      <TableCell className="font-mono text-xs">{s.ip || '—'}</TableCell>
                      <TableCell className="whitespace-nowrap tabular-nums">{fmtTime(s.created_at)}</TableCell>
                      <TableCell className="whitespace-nowrap tabular-nums">{fmtTime(s.last_seen_at)}</TableCell>
                      <TableCell className="whitespace-nowrap tabular-nums">{fmtTime(s.expires_at)}</TableCell>
                      <TableCell>
                        <StateBadge state={state} />
                      </TableCell>
                      <TableCell>
                        {state === 'active' ? (
                          <Button
                            variant="danger"
                            size="sm"
                            disabled={revokeSession.isPending}
                            onClick={() =>
                              setConfirm({
                                kind: 'session',
                                id: s.id,
                                current: isCurrent,
                                label: s.device_name || s.client_kind,
                              })
                            }
                          >
                            吊销
                          </Button>
                        ) : (
                          '—'
                        )}
                      </TableCell>
                    </TableRow>
                  )
                })}
              </TableBody>
            </Table>
          )}
        </CardContent>
      </Card>

      <Card>
        <CardHeader>
          <CardTitle>API token</CardTitle>
        </CardHeader>
        <CardContent>
          {tokensQuery.isPending ? (
            <LoadingState />
          ) : tokensQuery.isError ? (
            <ErrorState error={tokensQuery.error} onRetry={() => void tokensQuery.refetch()} />
          ) : tokens.length === 0 ? (
            <EmptyState title="暂无 token" description="尚未创建个人 API token。" />
          ) : (
            <Table>
              <TableHeader>
                <TableRow>
                  <TableHead>名称</TableHead>
                  <TableHead>前缀</TableHead>
                  <TableHead>范围</TableHead>
                  <TableHead>创建</TableHead>
                  <TableHead>最近使用</TableHead>
                  <TableHead>到期</TableHead>
                  <TableHead>状态</TableHead>
                  <TableHead>操作</TableHead>
                </TableRow>
              </TableHeader>
              <TableBody>
                {tokens.map((t) => {
                  const state = tokenState(t)
                  return (
                    <TableRow key={t.id}>
                      <TableCell className="break-words">{t.name}</TableCell>
                      <TableCell className="font-mono text-xs">{t.token_prefix}…</TableCell>
                      <TableCell>{t.scopes}</TableCell>
                      <TableCell className="whitespace-nowrap tabular-nums">{fmtTime(t.created_at)}</TableCell>
                      <TableCell className="whitespace-nowrap tabular-nums">{fmtTime(t.last_seen_at)}</TableCell>
                      <TableCell className="whitespace-nowrap tabular-nums">{fmtTime(t.expires_at)}</TableCell>
                      <TableCell>
                        <StateBadge state={state} />
                      </TableCell>
                      <TableCell>
                        {state === 'active' ? (
                          <Button
                            variant="danger"
                            size="sm"
                            disabled={revokeToken.isPending}
                            onClick={() => setConfirm({ kind: 'token', id: t.id, label: t.name })}
                          >
                            吊销
                          </Button>
                        ) : (
                          '—'
                        )}
                      </TableCell>
                    </TableRow>
                  )
                })}
              </TableBody>
            </Table>
          )}
        </CardContent>
      </Card>

      <AlertDialog
        open={!!confirm}
        onOpenChange={(open) => {
          if (!open) setConfirm(null)
        }}
      >
        <AlertDialogContent>
          <AlertDialogHeader>
            <AlertDialogTitle>
              {confirm?.kind === 'others'
                ? '退出其他设备'
                : confirm?.kind === 'session'
                  ? '吊销会话'
                  : '吊销 API token'}
            </AlertDialogTitle>
            <AlertDialogDescription>
              {confirm?.kind === 'others'
                ? '确认退出其他设备（吊销除当前会话外的全部会话）？'
                : confirm?.kind === 'session'
                  ? confirm.current
                    ? '这是当前会话；吊销后会立即退出登录。确认继续？'
                    : `确认吊销会话「${confirm.label}」？该设备的登录会立即失效。`
                  : `确认吊销 API token「${confirm?.label ?? ''}」？使用该 token 的客户端会立即失去访问权限。`}
            </AlertDialogDescription>
          </AlertDialogHeader>
          <AlertDialogFooter>
            <AlertDialogCancel>取消</AlertDialogCancel>
            <AlertDialogAction variant="danger" onClick={confirmAction}>
              确认吊销
            </AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>
    </>
  )
}
