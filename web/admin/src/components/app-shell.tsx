import * as React from 'react'
import { NavLink, Outlet } from 'react-router-dom'
import { LayoutDashboard, ListChecks, LogOut, ScrollText, Settings, Users } from 'lucide-react'
import { Button } from '@/components/ui/button'
import { useAuth } from '@/auth/AuthProvider'
import { cn } from '@/lib/utils'

const NAV = [
  { to: '/', label: '概览', icon: LayoutDashboard, end: true },
  { to: '/users', label: '用户', icon: Users, end: false },
  { to: '/sessions', label: '会话与令牌', icon: ListChecks, end: false },
  { to: '/settings', label: '设置', icon: Settings, end: false },
  { to: '/audit', label: '审计', icon: ScrollText, end: false },
]

export function AppShell() {
  const auth = useAuth()
  const [loggingOut, setLoggingOut] = React.useState(false)

  const handleLogout = async () => {
    setLoggingOut(true)
    try {
      await auth.logout()
    } finally {
      setLoggingOut(false)
    }
  }

  return (
    <div className="min-h-screen md:grid md:grid-cols-[220px_minmax(0,1fr)]">
      <a
        href="#main-content"
        className="sr-only focus:not-sr-only focus:absolute focus:left-3 focus:top-3 focus:z-50 focus:inline-flex focus:min-h-11 focus:items-center focus:rounded-ds focus:border focus:border-border focus:bg-card focus:px-3"
      >
        跳到主要内容
      </a>
      <aside className="flex flex-col gap-2 border-b border-border bg-card p-3 md:sticky md:top-0 md:h-screen md:border-b-0 md:border-r">
        <div className="px-2 pb-1 pt-1 md:px-3 md:pb-3">
          <h1 className="text-lg font-semibold leading-tight text-foreground">一册</h1>
          <span className="text-xs text-muted-foreground">管理后台</span>
        </div>
        <nav aria-label="主导航" className="flex gap-1 overflow-x-auto pb-1 md:flex-col md:overflow-visible">
          {NAV.map((item) => {
            const Icon = item.icon
            return (
              <NavLink
                key={item.to}
                to={item.to}
                end={item.end}
                className={({ isActive }) =>
                  cn(
                    'inline-flex min-h-11 shrink-0 items-center gap-2 whitespace-nowrap rounded-ds px-3 text-sm text-muted-foreground hover:bg-secondary hover:text-foreground',
                    isActive && 'bg-secondary font-semibold text-foreground',
                  )
                }
              >
                <Icon className="size-4" aria-hidden />
                {item.label}
              </NavLink>
            )
          })}
        </nav>
        <div className="mt-1 flex items-center justify-between gap-2 border-t border-border pt-2 md:mt-auto md:flex-col md:items-stretch md:gap-2 md:pt-3">
          <div className="min-w-0 px-1 text-[13px] leading-snug text-muted-foreground md:px-3">
            <div className="break-words font-medium text-foreground">{auth.user?.username}</div>
            {auth.user?.email ? <div className="break-words">{auth.user.email}</div> : null}
          </div>
          <Button
            variant="outline"
            size="sm"
            onClick={() => void handleLogout()}
            disabled={loggingOut}
            className="shrink-0"
          >
            <LogOut aria-hidden />
            {loggingOut ? '退出中…' : '退出登录'}
          </Button>
        </div>
      </aside>
      <main id="main-content" tabIndex={-1} className="mx-auto w-full max-w-[1200px] p-4 pb-12 md:p-6">
        <div className="flex flex-col gap-4">
          <Outlet />
        </div>
      </main>
    </div>
  )
}
