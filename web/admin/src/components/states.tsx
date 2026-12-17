import * as React from 'react'
import { Inbox, Loader2, RefreshCw } from 'lucide-react'
import { Alert } from '@/components/ui/alert'
import { Button } from '@/components/ui/button'
import { ApiError, errorMessage } from '@/lib/api'
import { cn } from '@/lib/utils'

export function LoadingState({ label = '加载中…', className }: { label?: string; className?: string }) {
  return (
    <div
      role="status"
      aria-live="polite"
      className={cn(
        'flex items-center gap-3 rounded-ds border border-border bg-card px-4 py-6 text-sm text-muted-foreground',
        className,
      )}
    >
      <Loader2 className="size-4 animate-spin motion-reduce:animate-none" aria-hidden />
      <span>{label}</span>
    </div>
  )
}

export function ErrorState({
  error,
  onRetry,
  className,
}: {
  error: unknown
  onRetry?: () => void
  className?: string
}) {
  const message = errorMessage(error)
  const requestId = error instanceof ApiError ? error.requestId : ''
  return (
    <Alert variant="error" role="alert" className={className}>
      <div className="flex flex-1 flex-wrap items-center justify-between gap-3">
        <div className="min-w-0 space-y-1">
          <div className="font-medium">加载失败</div>
          <div className="break-words">{message}</div>
          {requestId ? <div className="break-all font-mono text-xs opacity-80">request_id: {requestId}</div> : null}
        </div>
        {onRetry ? (
          <Button variant="outline" size="sm" onClick={onRetry}>
            <RefreshCw aria-hidden />
            重试
          </Button>
        ) : null}
      </div>
    </Alert>
  )
}

export function EmptyState({
  title,
  description,
  action,
  className,
}: {
  title: string
  description?: string
  action?: React.ReactNode
  className?: string
}) {
  return (
    <div
      className={cn(
        'flex flex-col items-center justify-center gap-2 rounded-ds border border-dashed border-border bg-card px-4 py-8 text-center',
        className,
      )}
    >
      <Inbox className="size-5 text-muted-foreground" aria-hidden />
      <div className="text-sm font-medium text-foreground">{title}</div>
      {description ? <div className="max-w-md text-[13px] text-muted-foreground">{description}</div> : null}
      {action}
    </div>
  )
}
