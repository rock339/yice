import * as React from 'react'
import { BrowserRouter, Navigate, Route, Routes } from 'react-router-dom'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { AuthProvider, useAuth } from '@/auth/AuthProvider'
import { AppShell } from '@/components/app-shell'
import { ErrorState, LoadingState } from '@/components/states'
import { SetupPage } from '@/features/auth/SetupPage'
import { LoginPage } from '@/features/auth/LoginPage'
import { OverviewPage } from '@/features/overview/OverviewPage'
import { UsersPage } from '@/features/users/UsersPage'
import { SessionsPage } from '@/features/sessions/SessionsPage'
import { SettingsPage } from '@/features/settings/SettingsPage'
import { AuditPage } from '@/features/audit/AuditPage'
import { ApiError } from '@/lib/api'

const queryClient = new QueryClient({
  defaultOptions: {
    queries: {
      refetchOnWindowFocus: false,
      retry: (failureCount, error) => {
        if (error instanceof ApiError && error.status >= 400 && error.status < 500) return false
        return failureCount < 1
      },
    },
  },
})

function FullPageStatus({ children }: { children: React.ReactNode }) {
  return (
    <div className="flex min-h-screen items-center justify-center p-4">
      <div className="w-full max-w-lg">{children}</div>
    </div>
  )
}

function SetupRoute() {
  const auth = useAuth()
  if (auth.phase === 'loading') {
    return (
      <FullPageStatus>
        <LoadingState label="正在加载实例状态…" />
      </FullPageStatus>
    )
  }
  if (auth.phase === 'error') {
    return (
      <FullPageStatus>
        <ErrorState error={auth.error} onRetry={auth.retry} />
      </FullPageStatus>
    )
  }
  if (auth.initialized && auth.user) return <Navigate to="/" replace />
  if (auth.initialized) return <Navigate to="/login" replace />
  return <SetupPage setupTokenFile={auth.setupTokenFile ?? undefined} />
}

function LoginRoute() {
  const auth = useAuth()
  if (auth.phase === 'loading') {
    return (
      <FullPageStatus>
        <LoadingState label="正在加载实例状态…" />
      </FullPageStatus>
    )
  }
  if (auth.phase === 'error') {
    return (
      <FullPageStatus>
        <ErrorState error={auth.error} onRetry={auth.retry} />
      </FullPageStatus>
    )
  }
  if (!auth.initialized) return <Navigate to="/setup" replace />
  if (auth.user) return <Navigate to="/" replace />
  return <LoginPage />
}

function ProtectedLayout() {
  const auth = useAuth()
  if (auth.phase === 'loading') {
    return (
      <FullPageStatus>
        <LoadingState label="正在加载实例状态…" />
      </FullPageStatus>
    )
  }
  if (auth.phase === 'error') {
    return (
      <FullPageStatus>
        <ErrorState error={auth.error} onRetry={auth.retry} />
      </FullPageStatus>
    )
  }
  if (!auth.initialized) return <Navigate to="/setup" replace />
  if (!auth.user) return <Navigate to="/login" replace />
  return <AppShell />
}

export function App() {
  return (
    <QueryClientProvider client={queryClient}>
      <BrowserRouter basename="/admin">
        <AuthProvider>
          <Routes>
            <Route path="/setup" element={<SetupRoute />} />
            <Route path="/login" element={<LoginRoute />} />
            <Route element={<ProtectedLayout />}>
              <Route index element={<OverviewPage />} />
              <Route path="/users" element={<UsersPage />} />
              <Route path="/sessions" element={<SessionsPage />} />
              <Route path="/settings" element={<SettingsPage />} />
              <Route path="/audit" element={<AuditPage />} />
            </Route>
            <Route path="*" element={<Navigate to="/" replace />} />
          </Routes>
        </AuthProvider>
      </BrowserRouter>
    </QueryClientProvider>
  )
}
