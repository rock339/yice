import * as React from 'react'
import { useInfiniteQuery } from '@tanstack/react-query'
import { Loader2 } from 'lucide-react'
import { PageHeader } from '@/components/page-header'
import { ResultBadge } from '@/components/result-badge'
import { ErrorState, EmptyState, LoadingState } from '@/components/states'
import { Alert } from '@/components/ui/alert'
import { Button } from '@/components/ui/button'
import { Card } from '@/components/ui/card'
import { Field } from '@/components/ui/field'
import { Input } from '@/components/ui/input'
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@/components/ui/select'
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table'
import { api, errorText } from '@/lib/api'
import { fmtTime } from '@/lib/format'
import type { AuditListResponse } from '@/lib/types'

interface AppliedFilters {
  action: string
  result: string
  actor: string
}

function buildFilterQuery(filters: { action: string; result: string; actor: string }): URLSearchParams {
  const q = new URLSearchParams()
  const action = filters.action.trim()
  const actor = filters.actor.trim()
  if (action) q.set('action', action)
  if (filters.result && filters.result !== 'all') q.set('result', filters.result)
  if (actor) q.set('actor_id', actor)
  return q
}

export function AuditPage() {
  const [actionInput, setActionInput] = React.useState('')
  const [resultInput, setResultInput] = React.useState('all')
  const [actorInput, setActorInput] = React.useState('')
  const [applied, setApplied] = React.useState<AppliedFilters>({ action: '', result: 'all', actor: '' })

  const query = useInfiniteQuery({
    queryKey: ['admin-audit', applied.action, applied.result, applied.actor],
    initialPageParam: 0,
    queryFn: ({ pageParam }) => {
      const q = buildFilterQuery(applied)
      q.set('limit', '50')
      if (pageParam) q.set('before_id', String(pageParam))
      return api<AuditListResponse>('GET', `/api/v1/admin/audit?${q.toString()}`)
    },
    getNextPageParam: (lastPage) =>
      lastPage.logs.length >= 50 && lastPage.next_before_id ? lastPage.next_before_id : undefined,
  })

  const logs = query.data?.pages.flatMap((page) => page.logs) ?? []

  const exportUrl = (format: 'csv' | 'json') => {
    const q = buildFilterQuery({ action: actionInput, result: resultInput, actor: actorInput })
    q.set('format', format)
    return `/api/v1/admin/audit/export?${q.toString()}`
  }

  const onFilterSubmit = (e: React.FormEvent) => {
    e.preventDefault()
    const next: AppliedFilters = { action: actionInput.trim(), result: resultInput, actor: actorInput.trim() }
    if (next.action === applied.action && next.result === applied.result && next.actor === applied.actor) {
      void query.refetch()
      return
    }
    setApplied(next)
  }

  return (
    <>
      <PageHeader
        title="审计"
        description="默认保留 180 天；detail 截断并脱敏，不含正文与密钥。"
        actions={
          <>
            <Button asChild variant="outline" size="sm">
              <a href={exportUrl('csv')}>导出 CSV</a>
            </Button>
            <Button asChild variant="outline" size="sm">
              <a href={exportUrl('json')}>导出 JSON</a>
            </Button>
          </>
        }
      />

      <Card className="p-4">
        <form className="flex flex-wrap items-end gap-3" onSubmit={onFilterSubmit} noValidate>
          <Field id="audit-action" label="动作" className="w-full sm:w-52">
            <Input
              id="audit-action"
              placeholder="如 auth.login"
              value={actionInput}
              onChange={(e) => setActionInput(e.target.value)}
            />
          </Field>
          <Field id="audit-result" label="结果" className="w-full sm:w-40">
            <Select value={resultInput} onValueChange={setResultInput}>
              <SelectTrigger id="audit-result" aria-label="结果">
                <SelectValue />
              </SelectTrigger>
              <SelectContent>
                <SelectItem value="all">全部</SelectItem>
                <SelectItem value="success">success</SelectItem>
                <SelectItem value="failure">failure</SelectItem>
                <SelectItem value="denied">denied</SelectItem>
              </SelectContent>
            </Select>
          </Field>
          <Field id="audit-actor" label="操作者 ID" className="w-full sm:w-48">
            <Input
              id="audit-actor"
              placeholder="usr_ / tok_"
              value={actorInput}
              onChange={(e) => setActorInput(e.target.value)}
            />
          </Field>
          <Button type="submit">筛选</Button>
        </form>
      </Card>

      {query.isPending ? (
        <LoadingState />
      ) : query.isError && logs.length === 0 ? (
        <ErrorState error={query.error} onRetry={() => void query.refetch()} />
      ) : (
        <Card className="p-4">
          <div className="flex flex-col gap-3">
            {logs.length === 0 ? (
              <EmptyState title="暂无审计记录" description="当前筛选条件下没有记录。" />
            ) : (
              <Table>
                <TableHeader>
                  <TableRow>
                    <TableHead>时间</TableHead>
                    <TableHead>操作者</TableHead>
                    <TableHead>动作</TableHead>
                    <TableHead>对象</TableHead>
                    <TableHead>结果</TableHead>
                    <TableHead>原因码</TableHead>
                    <TableHead>IP</TableHead>
                    <TableHead>详情</TableHead>
                  </TableRow>
                </TableHeader>
                <TableBody>
                  {logs.map((l) => (
                    <TableRow key={l.id}>
                      <TableCell className="whitespace-nowrap tabular-nums">{fmtTime(l.created_at)}</TableCell>
                      <TableCell className="whitespace-nowrap font-mono text-xs">
                        {l.actor_type}:{l.actor_id || '—'}
                      </TableCell>
                      <TableCell className="whitespace-nowrap font-mono text-xs">{l.action}</TableCell>
                      <TableCell className="max-w-[220px] whitespace-normal break-words">
                        {(l.target_type || '—') + (l.target_id ? `:${l.target_id}` : '')}
                      </TableCell>
                      <TableCell>
                        <ResultBadge result={l.result} />
                      </TableCell>
                      <TableCell className="whitespace-nowrap font-mono text-xs">{l.reason_code || '—'}</TableCell>
                      <TableCell className="whitespace-nowrap font-mono text-xs">{l.ip || '—'}</TableCell>
                      <TableCell className="max-w-[320px] whitespace-normal break-words">{l.detail || '—'}</TableCell>
                    </TableRow>
                  ))}
                </TableBody>
              </Table>
            )}

            {query.isFetchNextPageError ? (
              <Alert variant="error" role="alert">
                <div className="flex flex-1 flex-wrap items-center justify-between gap-3">
                  <span className="break-all">加载更早记录失败：{errorText(query.error)}</span>
                  <Button variant="outline" size="sm" onClick={() => void query.fetchNextPage()}>
                    重试
                  </Button>
                </div>
              </Alert>
            ) : null}

            {logs.length > 0 ? (
              <div className="flex items-center justify-between gap-3">
                {query.hasNextPage ? (
                  <Button
                    variant="outline"
                    onClick={() => void query.fetchNextPage()}
                    disabled={query.isFetchingNextPage}
                  >
                    {query.isFetchingNextPage ? (
                      <Loader2 className="animate-spin motion-reduce:animate-none" aria-hidden />
                    ) : null}
                    {query.isFetchingNextPage ? '加载中…' : '加载更早'}
                  </Button>
                ) : (
                  <span className="text-[13px] text-muted-foreground">已加载全部</span>
                )}
              </div>
            ) : null}
          </div>
        </Card>
      )}
    </>
  )
}
