import * as React from 'react'
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { Loader2 } from 'lucide-react'
import { PageHeader } from '@/components/page-header'
import { ErrorState, LoadingState } from '@/components/states'
import { Alert } from '@/components/ui/alert'
import { Button } from '@/components/ui/button'
import { Card, CardContent, CardHeader, CardTitle } from '@/components/ui/card'
import { Field } from '@/components/ui/field'
import { Input } from '@/components/ui/input'
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@/components/ui/select'
import { Table, TableBody, TableCell, TableHead, TableRow } from '@/components/ui/table'
import { api, errorText, fieldError } from '@/lib/api'
import type { SettingsView } from '@/lib/types'

interface SettingsFormState {
  baseUrl: string
  smtpHost: string
  smtpPort: string
  smtpTlsMode: string
  smtpUsername: string
  smtpPassword: string
  smtpFromAddress: string
  smtpFromName: string
  smtpEnabled: boolean
  smtpClearPassword: boolean
  barkDefault: string
  backupDir: string
  backupRetention: string
  testSmtpTo: string
}

interface Notice {
  kind: 'ok' | 'error'
  text: string
}

function toForm(s: SettingsView): SettingsFormState {
  return {
    baseUrl: s.instance.base_url,
    smtpHost: s.smtp.host,
    smtpPort: String(s.smtp.port),
    smtpTlsMode: s.smtp.tls_mode || 'starttls',
    smtpUsername: s.smtp.username,
    smtpPassword: '',
    smtpFromAddress: s.smtp.from_address,
    smtpFromName: s.smtp.from_name,
    smtpEnabled: s.smtp.enabled,
    smtpClearPassword: false,
    barkDefault: s.bark.default_server_url,
    backupDir: s.backup.dir,
    backupRetention: String(s.backup.retention),
    testSmtpTo: '',
  }
}

interface SettingsPayload {
  instance: { base_url: string }
  smtp: {
    host: string
    port: number
    tls_mode: string
    username: string
    password: string
    clear_password: boolean
    from_address: string
    from_name: string
    enabled: boolean
  }
  bark: { default_server_url: string }
  backup: { dir: string; retention: number }
}

export function SettingsPage() {
  const queryClient = useQueryClient()
  const [notice, setNotice] = React.useState<Notice | null>(null)
  const [form, setForm] = React.useState<SettingsFormState | null>(null)
  const [clientErrors, setClientErrors] = React.useState<Record<string, string>>({})

  const query = useQuery({
    queryKey: ['admin-settings'],
    queryFn: () => api<SettingsView>('GET', '/api/v1/admin/settings'),
    refetchOnWindowFocus: false,
  })

  React.useEffect(() => {
    if (query.data) setForm(toForm(query.data))
  }, [query.data])

  function update<K extends keyof SettingsFormState>(key: K, value: SettingsFormState[K]) {
    setForm((prev) => (prev ? { ...prev, [key]: value } : prev))
  }

  const saveMutation = useMutation({
    mutationFn: (payload: SettingsPayload) => api<SettingsView>('PUT', '/api/v1/admin/settings', payload),
    onSuccess: (updated) => {
      queryClient.setQueryData(['admin-settings'], updated)
      setForm(toForm(updated))
      setClientErrors({})
      setNotice({ kind: 'ok', text: '设置已保存。' })
    },
  })

  const testSmtpMutation = useMutation({
    mutationFn: (to: string) => api<{ ok: boolean }>('POST', '/api/v1/admin/settings/test-smtp', { to }),
    onSuccess: () => setNotice({ kind: 'ok', text: '测试邮件已发送。' }),
    onError: (err) => setNotice({ kind: 'error', text: `测试 SMTP 失败：${errorText(err)}` }),
  })

  const testBarkMutation = useMutation({
    mutationFn: () => api<{ ok: boolean }>('POST', '/api/v1/admin/settings/test-bark', {}),
    onSuccess: () => setNotice({ kind: 'ok', text: 'Bark 测试已发送。' }),
    onError: (err) => setNotice({ kind: 'error', text: `测试 Bark 失败：${errorText(err)}` }),
  })

  const settings = query.data

  if (query.isPending) {
    return (
      <>
        <PageHeader title="设置" description="运行时设置与只读启动配置。" />
        <LoadingState />
      </>
    )
  }

  if (query.isError) {
    return (
      <>
        <PageHeader title="设置" description="运行时设置与只读启动配置。" />
        <ErrorState error={query.error} onRetry={() => void query.refetch()} />
      </>
    )
  }

  if (!form || !settings) {
    return (
      <>
        <PageHeader title="设置" description="运行时设置与只读启动配置。" />
        <LoadingState />
      </>
    )
  }

  const saveErr = saveMutation.error
  const baseUrlErr = fieldError(saveErr, 'instance.base_url')
  const barkErr = fieldError(saveErr, 'bark.default_server_url')
  const portErr = fieldError(saveErr, 'smtp.port') ?? clientErrors.smtpPort ?? null
  const tlsErr = fieldError(saveErr, 'smtp.tls_mode')
  const smtpErr = fieldError(saveErr, 'smtp')
  const retentionErr = fieldError(saveErr, 'backup.retention') ?? clientErrors.backupRetention ?? null
  const hasFieldErr = !!(baseUrlErr || barkErr || portErr || tlsErr || smtpErr || retentionErr)
  const generalSaveErr = saveErr && !hasFieldErr ? errorText(saveErr) : null
  const startup = settings.startup

  const onSubmit = (e: React.FormEvent) => {
    e.preventDefault()
    const errs: Record<string, string> = {}
    const port = form.smtpPort.trim()
    if (!/^\d+$/.test(port) || Number(port) < 1 || Number(port) > 65535) {
      errs.smtpPort = '端口必须是 1–65535 的整数'
    }
    const retention = form.backupRetention.trim()
    if (!/^\d+$/.test(retention) || Number(retention) < 1 || Number(retention) > 365) {
      errs.backupRetention = '保留份数必须是 1–365 的整数'
    }
    if (Object.keys(errs).length > 0) {
      setClientErrors(errs)
      return
    }
    setClientErrors({})
    setNotice(null)
    saveMutation.mutate({
      instance: { base_url: form.baseUrl.trim() },
      smtp: {
        host: form.smtpHost.trim(),
        port: Number(port),
        tls_mode: form.smtpTlsMode,
        username: form.smtpUsername.trim(),
        password: form.smtpPassword,
        clear_password: form.smtpClearPassword,
        from_address: form.smtpFromAddress.trim(),
        from_name: form.smtpFromName.trim(),
        enabled: form.smtpEnabled,
      },
      bark: { default_server_url: form.barkDefault.trim() },
      backup: { dir: form.backupDir.trim(), retention: Number(retention) },
    })
  }

  return (
    <>
      <PageHeader
        title="设置"
        description="运行时设置（SMTP、Bark 默认地址、重置基础 URL、备份目录/保留数）与只读启动配置。"
      />

      {notice ? (
        <Alert variant={notice.kind === 'ok' ? 'success' : 'error'} role={notice.kind === 'ok' ? 'status' : 'alert'}>
          <span className="break-all">{notice.text}</span>
        </Alert>
      ) : null}
      {generalSaveErr ? (
        <Alert variant="error" role="alert">
          <span className="break-all">{generalSaveErr}</span>
        </Alert>
      ) : null}

      <form className="flex flex-col gap-4" onSubmit={onSubmit} noValidate>
        <Card>
          <CardHeader>
            <CardTitle>实例与导出</CardTitle>
          </CardHeader>
          <CardContent>
            <Field id="settings-base-url" label="重置链接基础 URL（base_url）" error={baseUrlErr}>
              <Input
                id="settings-base-url"
                type="url"
                inputMode="url"
                value={form.baseUrl}
                onChange={(e) => update('baseUrl', e.target.value)}
                aria-invalid={baseUrlErr ? true : undefined}
                aria-describedby={baseUrlErr ? 'settings-base-url-error' : undefined}
              />
            </Field>
          </CardContent>
        </Card>

        <Card>
          <CardHeader>
            <CardTitle>SMTP 邮件通道</CardTitle>
          </CardHeader>
          <CardContent className="flex flex-col gap-4">
            <div className="grid gap-4 sm:grid-cols-2">
              <Field id="settings-smtp-host" label="主机">
                <Input
                  id="settings-smtp-host"
                  value={form.smtpHost}
                  onChange={(e) => update('smtpHost', e.target.value)}
                />
              </Field>
              <Field id="settings-smtp-port" label="端口" error={portErr}>
                <Input
                  id="settings-smtp-port"
                  type="number"
                  inputMode="numeric"
                  value={form.smtpPort}
                  onChange={(e) => update('smtpPort', e.target.value)}
                  aria-invalid={portErr ? true : undefined}
                  aria-describedby={portErr ? 'settings-smtp-port-error' : undefined}
                />
              </Field>
              <Field id="settings-smtp-tls" label="TLS" error={tlsErr}>
                <Select value={form.smtpTlsMode} onValueChange={(v) => update('smtpTlsMode', v)}>
                  <SelectTrigger id="settings-smtp-tls" aria-label="TLS 模式">
                    <SelectValue />
                  </SelectTrigger>
                  <SelectContent>
                    <SelectItem value="starttls">STARTTLS</SelectItem>
                    <SelectItem value="tls">TLS</SelectItem>
                    <SelectItem value="none">none</SelectItem>
                  </SelectContent>
                </Select>
              </Field>
              <Field id="settings-smtp-username" label="用户名">
                <Input
                  id="settings-smtp-username"
                  autoComplete="off"
                  value={form.smtpUsername}
                  onChange={(e) => update('smtpUsername', e.target.value)}
                />
              </Field>
              <Field
                id="settings-smtp-password"
                label="密码"
                hint={settings.smtp.password_set ? '已设置；留空保持不变，密钥不会回显。' : '未设置'}
              >
                <Input
                  id="settings-smtp-password"
                  type="password"
                  autoComplete="new-password"
                  placeholder={settings.smtp.password_set ? '已设置，留空保持不变' : '未设置'}
                  value={form.smtpPassword}
                  onChange={(e) => update('smtpPassword', e.target.value)}
                />
              </Field>
              <Field id="settings-smtp-from-address" label="发件人地址">
                <Input
                  id="settings-smtp-from-address"
                  type="email"
                  value={form.smtpFromAddress}
                  onChange={(e) => update('smtpFromAddress', e.target.value)}
                />
              </Field>
              <Field id="settings-smtp-from-name" label="发件人名称">
                <Input
                  id="settings-smtp-from-name"
                  value={form.smtpFromName}
                  onChange={(e) => update('smtpFromName', e.target.value)}
                />
              </Field>
            </div>
            <div className="flex flex-col">
              <label
                htmlFor="settings-smtp-enabled"
                className="flex min-h-11 items-center gap-2 text-sm text-foreground"
              >
                <input
                  id="settings-smtp-enabled"
                  type="checkbox"
                  className="size-5"
                  checked={form.smtpEnabled}
                  onChange={(e) => update('smtpEnabled', e.target.checked)}
                />
                启用 SMTP
              </label>
              <label
                htmlFor="settings-smtp-clear"
                className="flex min-h-11 items-center gap-2 text-sm text-foreground"
              >
                <input
                  id="settings-smtp-clear"
                  type="checkbox"
                  className="size-5"
                  checked={form.smtpClearPassword}
                  onChange={(e) => update('smtpClearPassword', e.target.checked)}
                />
                清除已保存的 SMTP 密码
              </label>
            </div>
            {smtpErr ? (
              <Alert variant="error" role="alert">
                {smtpErr}
              </Alert>
            ) : null}
            <div className="flex flex-wrap items-end gap-3">
              <Field id="settings-test-smtp-to" label="测试收件人（可选）" className="min-w-[220px] flex-1">
                <Input
                  id="settings-test-smtp-to"
                  type="email"
                  placeholder="默认使用通知邮箱"
                  value={form.testSmtpTo}
                  onChange={(e) => update('testSmtpTo', e.target.value)}
                />
              </Field>
              <Button
                variant="outline"
                disabled={testSmtpMutation.isPending}
                onClick={() => {
                  setNotice(null)
                  testSmtpMutation.mutate(form.testSmtpTo.trim())
                }}
              >
                {testSmtpMutation.isPending ? (
                  <Loader2 className="animate-spin motion-reduce:animate-none" aria-hidden />
                ) : null}
                {testSmtpMutation.isPending ? '测试中…' : '测试 SMTP'}
              </Button>
            </div>
          </CardContent>
        </Card>

        <Card>
          <CardHeader>
            <CardTitle>Bark 默认策略</CardTitle>
          </CardHeader>
          <CardContent className="flex flex-col gap-4">
            <Field id="settings-bark-default" label="默认 Bark 服务地址" error={barkErr}>
              <Input
                id="settings-bark-default"
                type="url"
                inputMode="url"
                value={form.barkDefault}
                onChange={(e) => update('barkDefault', e.target.value)}
                aria-invalid={barkErr ? true : undefined}
                aria-describedby={barkErr ? 'settings-bark-default-error' : undefined}
              />
            </Field>
            <div>
              <Button
                variant="outline"
                disabled={testBarkMutation.isPending}
                onClick={() => {
                  setNotice(null)
                  testBarkMutation.mutate()
                }}
              >
                {testBarkMutation.isPending ? (
                  <Loader2 className="animate-spin motion-reduce:animate-none" aria-hidden />
                ) : null}
                {testBarkMutation.isPending ? '测试中…' : '测试 Bark（首个启用设备）'}
              </Button>
            </div>
          </CardContent>
        </Card>

        <Card>
          <CardHeader>
            <CardTitle>备份</CardTitle>
          </CardHeader>
          <CardContent>
            <div className="grid gap-4 sm:grid-cols-2">
              <Field id="settings-backup-dir" label="备份目录">
                <Input
                  id="settings-backup-dir"
                  value={form.backupDir}
                  onChange={(e) => update('backupDir', e.target.value)}
                />
              </Field>
              <Field id="settings-backup-retention" label="保留份数" error={retentionErr}>
                <Input
                  id="settings-backup-retention"
                  type="number"
                  inputMode="numeric"
                  value={form.backupRetention}
                  onChange={(e) => update('backupRetention', e.target.value)}
                  aria-invalid={retentionErr ? true : undefined}
                  aria-describedby={retentionErr ? 'settings-backup-retention-error' : undefined}
                />
              </Field>
            </div>
          </CardContent>
        </Card>

        <div className="flex flex-wrap gap-3">
          <Button type="submit" disabled={saveMutation.isPending}>
            {saveMutation.isPending ? <Loader2 className="animate-spin motion-reduce:animate-none" aria-hidden /> : null}
            {saveMutation.isPending ? '保存中…' : '保存设置'}
          </Button>
          <Button
            variant="outline"
            onClick={() => {
              setNotice(null)
              setClientErrors({})
              saveMutation.reset()
              void query.refetch()
            }}
          >
            重新加载
          </Button>
        </div>

        <Card>
          <CardHeader>
            <CardTitle>启动配置（只读）</CardTitle>
          </CardHeader>
          <CardContent>
            <Table>
              <TableBody>
                <TableRow>
                  <TableHead scope="row" className="w-32 font-normal">
                    监听地址
                  </TableHead>
                  <TableCell className="font-mono text-xs">{startup.listen_addr || '—'}</TableCell>
                </TableRow>
                <TableRow>
                  <TableHead scope="row" className="w-32 font-normal">
                    数据目录
                  </TableHead>
                  <TableCell className="break-all font-mono text-xs">{startup.data_dir || '—'}</TableCell>
                </TableRow>
                <TableRow>
                  <TableHead scope="row" className="w-32 font-normal">
                    数据库
                  </TableHead>
                  <TableCell className="break-all font-mono text-xs">{startup.db_path || '—'}</TableCell>
                </TableRow>
                <TableRow>
                  <TableHead scope="row" className="w-32 font-normal">
                    管理后台
                  </TableHead>
                  <TableCell className="font-mono text-xs">{startup.admin_path || '/admin'}</TableCell>
                </TableRow>
              </TableBody>
            </Table>
          </CardContent>
        </Card>
      </form>
    </>
  )
}
