import * as React from 'react'

export function AuthLayout({
  title,
  hint,
  children,
  footer,
}: {
  title: string
  hint?: string
  children: React.ReactNode
  footer?: React.ReactNode
}) {
  return (
    <div className="flex min-h-screen items-center justify-center p-4 sm:p-6">
      <div className="w-full max-w-[440px] rounded-ds border border-border bg-card p-6">
        <div className="mb-5 space-y-1.5">
          <div className="text-xs font-medium tracking-wide text-muted-foreground">一册 · 管理后台</div>
          <h1 className="text-xl font-semibold leading-tight text-foreground">{title}</h1>
          {hint ? <p className="text-[13px] text-muted-foreground">{hint}</p> : null}
        </div>
        {children}
        {footer ? <div className="mt-4">{footer}</div> : null}
      </div>
    </div>
  )
}
