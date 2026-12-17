import * as React from 'react'
import { Link } from 'react-router-dom'
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { Loader2, RefreshCw } from 'lucide-react'
import { PageHeader } from '@/components/page-header'
import { ResultBadge } from '@/components/result-badge'
import { ErrorState, EmptyState, LoadingState } from '@/components/states'
import { Alert } from '@/components/ui/alert'
import { Button } from '@/components/ui/button'
import { Card, CardContent, CardHeader, CardTitle } from '@/components/ui/card'
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table'
import { api, errorText } from '@/lib/api'
import { fmtBytes, fmtTime } from '@/lib/format'
import type { BackupBundle, Overview } from '@/lib/types'

interface Notice {
  kind: 'ok' | 'error'
  text: string
}

function StatCard({ label, value, sub }: { label: string; value: React.ReactNode; sub?: React.ReactNode }) {
  return (
    <Card className="p-4">
      <div className="text-xs text-muted-foreground">{label}</div>
      <div className="mt-1 break-words text-xl font-semibold tabular-nums text-foreground">{value}</div>
      {sub ? <div className="mt-1 break-words text-xs text-muted-foreground">{sub}</div> : null}
    </Card>
  )
}

export function OverviewPage() {
  const queryClient = useQueryClient()
  const [notice, setNotice] = React.useState<Notice | null>(null)

  const query = useQuery({
    queryKey: ['admin-overview'],
    queryFn: () => api<Overview>('GET', '/api/v1/admin/overview'),
  })

  const backup = useMutation({
    mutationFn: () => api<BackupBundle>('POST', '/api/v1/admin/backups'),
    onSuccess: (b) => {
      setNotice({ kind: 'ok', text: `备份已创建：${b.path}` })
      void queryClient.invalidateQueries({ queryKey: ['admin-overview'] })
      void queryClient.invalidateQueries({ queryKey: ['admin-audit'] })
    },
    onError: (err) => {
      setNotice({ kind: 'error', text: `备份失败：${errorText(err)}` })
    },
  })

  const data = query.data
  const sched = data?.scheduler
  const stats = data?.reminder_stats
  const lastBackup = data?.last_backup
  const audits = data?.recent_audit ?? []

  return (
    <>
      <PageHeader
        title="概览"
        description="实例状态、调度器心跳与最近备份"
        actions={
          <Button
            onClick={() => {
              setNotice(null)
              backup.mutate()
            }}
            disabled={backup.isPending}
          >
            {backup.isPending ? (
              <Loader2 className="animate-spin motion-reduce:animate-none" aria-hidden />
            ) : (
              <RefreshCw aria-hidden />
            )}
            {backup.isPending ? '备份中…' : '立即备份'}
          </Button>
        }
      />

      {notice ? (
        <Alert variant={notice.kind === 'ok' ? 'success' : 'error'} role={notice.kind === 'ok' ? 'status' : 'alert'}>
          <span className="break-all">{notice.text}</span>
        </Alert>
      ) : null}

      {query.isPending ? (
        <LoadingState />
      ) : query.isError ? (
        <ErrorState error={query.error} onRetry={() => void query.refetch()} />
      ) : data ? (
        <>
          <div className="grid gap-4 sm:grid-cols-2 lg:grid-cols-3">
            <StatCard
              label="版本"
              value={data.version}
              sub={<span className="tabular-nums">projection_epoch {data.projection_epoch}</span>}
            />
            <StatCard
              label="数据库大小"
              value={fmtBytes(data.db_size_bytes)}
              sub={<span className="break-all font-mono">{data.startup?.db_path || '—'}</span>}
            />
            <StatCard
              label="调度器心跳"
              value={fmtTime(sched?.last_heartbeat)}
              sub={
                sched?.last_error
                  ? `错误：${sched.last_error}`
                  : `最近处理 ${sched?.last_count ?? 0} 个任务`
              }
            />
            <StatCard
              label="通知任务"
              value={`失败 ${stats?.failed ?? 0} · 错过 ${stats?.missed ?? 0}`}
              sub={`待处理 ${stats?.pending ?? 0}`}
            />
            <StatCard
              label="最近备份"
              value={lastBackup ? fmtBytes(lastBackup.size) : '暂无'}
              sub={
                lastBackup
                  ? `${lastBackup.name} · ${fmtTime(lastBackup.mod_time)}`
                  : '可在设置中配置备份目录与保留数'
              }
            />
          </div>

          <Card>
            <CardHeader className="flex-row items-center justify-between gap-3">
              <CardTitle>最近审计</CardTitle>
              <Link to="/audit" className="inline-flex min-h-11 items-center text-[13px] text-primary underline-offset-4 hover:underline">
                查看全部
              </Link>
            </CardHeader>
            <CardContent>
              {audits.length === 0 ? (
                <EmptyState title="暂无审计记录" description="产生登录、设置或账户操作后，记录会显示在这里。" />
              ) : (
                <Table>
                  <TableHeader>
                    <TableRow>
                      <TableHead>时间</TableHead>
                      <TableHead>操作者</TableHead>
                      <TableHead>动作</TableHead>
                      <TableHead>结果</TableHead>
                      <TableHead>原因码</TableHead>
                    </TableRow>
                  </TableHeader>
                  <TableBody>
                    {audits.map((a) => (
                      <TableRow key={a.id}>
                        <TableCell className="whitespace-nowrap tabular-nums">{fmtTime(a.created_at)}</TableCell>
                        <TableCell className="whitespace-nowrap font-mono text-xs">
                          {a.actor_type}:{a.actor_id || '—'}
                        </TableCell>
                        <TableCell className="whitespace-nowrap font-mono text-xs">{a.action}</TableCell>
                        <TableCell>
                          <ResultBadge result={a.result} />
                        </TableCell>
                        <TableCell className="font-mono text-xs">{a.reason_code || '—'}</TableCell>
                      </TableRow>
                    ))}
                  </TableBody>
                </Table>
              )}
            </CardContent>
          </Card>
        </>
      ) : null}
    </>
  )
}
