import { Bell, CheckCircle2, Loader2, Save, Send, XCircle } from 'lucide-react'
import { useEffect, useState } from 'react'
import { parseIntSafe } from '../lib/format'
import { api, models } from '../lib/wails'

type NotificationsCardProps = {
  onNotify: (kind: 'success' | 'error', msg: string) => void
}

function defaultNotificationSettings(): models.NotificationSettings {
  return models.NotificationSettings.createFrom({
    enabled: false,
    notifyOnCancelled: false,
    notifyOnWarnings: true,
    smtpEnabled: false,
    smtpHost: '',
    smtpPort: 587,
    smtpSecurity: 'starttls',
    smtpUser: '',
    hasSmtpPassword: false,
    smtpFrom: '',
    smtpTo: '',
    googleChatEnabled: false,
    hasGoogleChatWebhook: false,
    slackEnabled: false,
    hasSlackWebhook: false,
  })
}

export function NotificationsCard({ onNotify }: NotificationsCardProps) {
  const [cfg, setCfg] = useState<models.NotificationSettings>(defaultNotificationSettings)
  const [smtpPassword, setSmtpPassword] = useState('')
  const [clearSmtpPassword, setClearSmtpPassword] = useState(false)
  const [gchatWebhook, setGchatWebhook] = useState('')
  const [clearGchatWebhook, setClearGchatWebhook] = useState(false)
  const [slackWebhook, setSlackWebhook] = useState('')
  const [clearSlackWebhook, setClearSlackWebhook] = useState(false)
  const [loading, setLoading] = useState(true)
  const [saving, setSaving] = useState(false)
  const [testingChannel, setTestingChannel] = useState<string | null>(null)
  const [testResults, setTestResults] = useState<models.NotificationChannelResult[]>([])

  useEffect(() => {
    let active = true
    api
      .getNotificationSettings()
      .then((loaded) => {
        if (active) setCfg(models.NotificationSettings.createFrom(loaded))
      })
      .catch((err) => {
        if (active) onNotify('error', err instanceof Error ? err.message : String(err))
      })
      .finally(() => {
        if (active) setLoading(false)
      })
    return () => {
      active = false
    }
  }, [onNotify])

  const update = <K extends keyof models.NotificationSettings>(
    key: K,
    value: models.NotificationSettings[K],
  ) => {
    setCfg((prev) => models.NotificationSettings.createFrom({ ...prev, [key]: value }))
  }

  const buildRequest = () => {
    const secrets: Record<string, string> = {}
    if (clearSmtpPassword) secrets.smtpPassword = ''
    else if (smtpPassword !== '') secrets.smtpPassword = smtpPassword

    if (clearGchatWebhook) secrets.googleChatWebhook = ''
    else if (gchatWebhook !== '') secrets.googleChatWebhook = gchatWebhook

    if (clearSlackWebhook) secrets.slackWebhook = ''
    else if (slackWebhook !== '') secrets.slackWebhook = slackWebhook

    return models.NotificationSaveRequest.createFrom({ settings: cfg, secrets })
  }

  const handleSave = async (e: React.FormEvent) => {
    e.preventDefault()
    setSaving(true)
    try {
      const saved = await api.saveNotificationSettings(buildRequest())
      setCfg(models.NotificationSettings.createFrom(saved))
      setSmtpPassword('')
      setClearSmtpPassword(false)
      setGchatWebhook('')
      setClearGchatWebhook(false)
      setSlackWebhook('')
      setClearSlackWebhook(false)
      onNotify('success', 'Notification settings saved.')
    } catch (err) {
      onNotify('error', err instanceof Error ? err.message : String(err))
    } finally {
      setSaving(false)
    }
  }

  const handleTest = async (channel: 'smtp' | 'google_chat' | 'slack') => {
    setTestingChannel(channel)
    setTestResults([])
    try {
      const results = await api.testNotification(buildRequest(), channel)
      setTestResults(results ?? [])
      const ok = results.length > 0 && results.every((r) => r.success)
      onNotify(
        ok ? 'success' : 'error',
        ok ? `Test alert sent via ${channel}.` : `Test alert failed for ${channel}.`,
      )
    } catch (err) {
      onNotify('error', err instanceof Error ? err.message : String(err))
    } finally {
      setTestingChannel(null)
    }
  }

  if (loading) {
    return (
      <div className="rounded-2xl border border-slate-800 bg-slate-900/70 p-6 text-center text-sm text-slate-400">
        Loading notification settings…
      </div>
    )
  }

  return (
    <form
      onSubmit={handleSave}
      className="space-y-5 rounded-2xl border border-slate-800 bg-slate-900/70 p-6"
    >
      <div className="flex flex-wrap items-center justify-between gap-3">
        <div className="flex items-center gap-2.5">
          <Bell className="h-5 w-5 text-amber-400" />
          <div>
            <h3 className="text-base font-semibold text-slate-100">Failure Notifications</h3>
            <p className="text-xs text-slate-400">
              Send alerts via SMTP email, Google Workspace Chat, or Slack when a backup fails.
            </p>
          </div>
        </div>
        <div className="flex flex-wrap gap-4 text-xs text-slate-300">
          <label className="flex items-center gap-2 font-medium">
            <input
              type="checkbox"
              checked={cfg.enabled}
              onChange={(e) => update('enabled', e.target.checked)}
            />
            Enable notifications
          </label>
          <label className="flex items-center gap-2">
            <input
              type="checkbox"
              checked={cfg.notifyOnCancelled}
              onChange={(e) => update('notifyOnCancelled', e.target.checked)}
            />
            Also notify on cancelled
          </label>
          <label className="flex items-center gap-2">
            <input
              type="checkbox"
              checked={cfg.notifyOnWarnings}
              onChange={(e) => update('notifyOnWarnings', e.target.checked)}
            />
            Also notify on warnings (size anomalies)
          </label>
        </div>
      </div>

      {/* SMTP Section */}
      <fieldset className="space-y-3 rounded-xl border border-slate-800 bg-slate-950/40 p-4">
        <legend className="px-2 text-xs font-semibold uppercase tracking-wider text-emerald-400">
          SMTP Email
        </legend>
        <div className="flex flex-wrap items-center justify-between gap-2">
          <label className="flex items-center gap-2 text-xs text-slate-300">
            <input
              type="checkbox"
              checked={cfg.smtpEnabled}
              onChange={(e) => update('smtpEnabled', e.target.checked)}
            />
            Send failure alerts via SMTP
          </label>
          <button
            type="button"
            disabled={testingChannel !== null}
            onClick={() => void handleTest('smtp')}
            className="inline-flex items-center gap-1.5 rounded-md border border-slate-700 bg-slate-800 px-2.5 py-1 text-xs font-medium text-slate-200 hover:bg-slate-700 disabled:opacity-50"
          >
            {testingChannel === 'smtp' ? (
              <Loader2 className="h-3.5 w-3.5 animate-spin" />
            ) : (
              <Send className="h-3.5 w-3.5" />
            )}
            Test SMTP
          </button>
        </div>

        <div className="grid gap-3 sm:grid-cols-4">
          <div className="sm:col-span-2">
            <label htmlFor="nt-smtp-host" className="mb-1 block text-xs font-medium text-slate-300">
              SMTP Host
            </label>
            <input
              id="nt-smtp-host"
              type="text"
              value={cfg.smtpHost}
              onChange={(e) => update('smtpHost', e.target.value)}
              placeholder="smtp.gmail.com"
              className="w-full rounded-lg border border-slate-700 bg-slate-950 px-3 py-2 text-sm text-slate-100 outline-none focus:border-emerald-500"
            />
          </div>
          <div>
            <label htmlFor="nt-smtp-port" className="mb-1 block text-xs font-medium text-slate-300">
              Port
            </label>
            <input
              id="nt-smtp-port"
              type="number"
              min={1}
              max={65535}
              value={cfg.smtpPort}
              onChange={(e) =>
                update('smtpPort', parseIntSafe(e.target.value, cfg.smtpPort, 1, 65535))
              }
              className="w-full rounded-lg border border-slate-700 bg-slate-950 px-3 py-2 text-sm text-slate-100 outline-none focus:border-emerald-500"
            />
          </div>
          <div>
            <label htmlFor="nt-smtp-sec" className="mb-1 block text-xs font-medium text-slate-300">
              Security
            </label>
            <select
              id="nt-smtp-sec"
              value={cfg.smtpSecurity}
              onChange={(e) => update('smtpSecurity', e.target.value)}
              className="w-full rounded-lg border border-slate-700 bg-slate-950 px-3 py-2 text-sm text-slate-100 outline-none focus:border-emerald-500"
            >
              <option value="starttls">STARTTLS (587)</option>
              <option value="tls">Implicit TLS (465)</option>
              <option value="none">None (Plain)</option>
            </select>
          </div>
        </div>

        <div className="grid gap-3 sm:grid-cols-2">
          <div>
            <label htmlFor="nt-smtp-user" className="mb-1 block text-xs font-medium text-slate-300">
              Username (optional)
            </label>
            <input
              id="nt-smtp-user"
              type="text"
              value={cfg.smtpUser}
              onChange={(e) => update('smtpUser', e.target.value)}
              placeholder="alerts@example.com"
              className="w-full rounded-lg border border-slate-700 bg-slate-950 px-3 py-2 text-sm text-slate-100 outline-none focus:border-emerald-500"
            />
          </div>
          <div>
            <label htmlFor="nt-smtp-pass" className="mb-1 block text-xs font-medium text-slate-300">
              Password {cfg.hasSmtpPassword ? '(saved)' : ''}
            </label>
            <input
              id="nt-smtp-pass"
              type="password"
              value={smtpPassword}
              onChange={(e) => {
                setSmtpPassword(e.target.value)
                setClearSmtpPassword(false)
              }}
              placeholder={cfg.hasSmtpPassword ? 'Leave blank to keep' : 'App password'}
              className="w-full rounded-lg border border-slate-700 bg-slate-950 px-3 py-2 text-sm text-slate-100 outline-none focus:border-emerald-500"
            />
            {cfg.hasSmtpPassword ? (
              <label className="mt-1 flex items-center gap-1.5 text-[11px] text-slate-400">
                <input
                  type="checkbox"
                  checked={clearSmtpPassword}
                  onChange={(e) => setClearSmtpPassword(e.target.checked)}
                />
                Clear saved SMTP password
              </label>
            ) : null}
          </div>
        </div>

        <div className="grid gap-3 sm:grid-cols-2">
          <div>
            <label htmlFor="nt-smtp-from" className="mb-1 block text-xs font-medium text-slate-300">
              From Address
            </label>
            <input
              id="nt-smtp-from"
              type="email"
              value={cfg.smtpFrom}
              onChange={(e) => update('smtpFrom', e.target.value)}
              placeholder="backups@example.com"
              className="w-full rounded-lg border border-slate-700 bg-slate-950 px-3 py-2 text-sm text-slate-100 outline-none focus:border-emerald-500"
            />
          </div>
          <div>
            <label htmlFor="nt-smtp-to" className="mb-1 block text-xs font-medium text-slate-300">
              Recipients (comma-separated)
            </label>
            <input
              id="nt-smtp-to"
              type="text"
              value={cfg.smtpTo}
              onChange={(e) => update('smtpTo', e.target.value)}
              placeholder="ops@example.com, admin@example.com"
              className="w-full rounded-lg border border-slate-700 bg-slate-950 px-3 py-2 text-sm text-slate-100 outline-none focus:border-emerald-500"
            />
          </div>
        </div>
      </fieldset>

      {/* Google Workspace Chat & Slack */}
      <div className="grid gap-4 md:grid-cols-2">
        <fieldset className="space-y-3 rounded-xl border border-slate-800 bg-slate-950/40 p-4">
          <legend className="px-2 text-xs font-semibold uppercase tracking-wider text-sky-400">
            Google Workspace Chat
          </legend>
          <div className="flex items-center justify-between gap-2">
            <label className="flex items-center gap-2 text-xs text-slate-300">
              <input
                type="checkbox"
                checked={cfg.googleChatEnabled}
                onChange={(e) => update('googleChatEnabled', e.target.checked)}
              />
              Enable Google Chat webhook
            </label>
            <button
              type="button"
              disabled={testingChannel !== null}
              onClick={() => void handleTest('google_chat')}
              className="inline-flex items-center gap-1.5 rounded-md border border-slate-700 bg-slate-800 px-2.5 py-1 text-xs font-medium text-slate-200 hover:bg-slate-700 disabled:opacity-50"
            >
              {testingChannel === 'google_chat' ? (
                <Loader2 className="h-3.5 w-3.5 animate-spin" />
              ) : (
                <Send className="h-3.5 w-3.5" />
              )}
              Test Chat
            </button>
          </div>
          <div>
            <label htmlFor="nt-gchat-url" className="mb-1 block text-xs font-medium text-slate-300">
              Webhook URL {cfg.hasGoogleChatWebhook ? '(saved)' : ''}
            </label>
            <input
              id="nt-gchat-url"
              type="password"
              value={gchatWebhook}
              onChange={(e) => {
                setGchatWebhook(e.target.value)
                setClearGchatWebhook(false)
              }}
              placeholder={
                cfg.hasGoogleChatWebhook
                  ? 'Leave blank to keep saved URL'
                  : 'https://chat.googleapis.com/v1/spaces/…'
              }
              className="w-full rounded-lg border border-slate-700 bg-slate-950 px-3 py-2 font-mono text-xs text-slate-100 outline-none focus:border-sky-500"
            />
            {cfg.hasGoogleChatWebhook ? (
              <label className="mt-1 flex items-center gap-1.5 text-[11px] text-slate-400">
                <input
                  type="checkbox"
                  checked={clearGchatWebhook}
                  onChange={(e) => setClearGchatWebhook(e.target.checked)}
                />
                Clear saved webhook URL
              </label>
            ) : null}
          </div>
        </fieldset>

        <fieldset className="space-y-3 rounded-xl border border-slate-800 bg-slate-950/40 p-4">
          <legend className="px-2 text-xs font-semibold uppercase tracking-wider text-violet-400">
            Slack
          </legend>
          <div className="flex items-center justify-between gap-2">
            <label className="flex items-center gap-2 text-xs text-slate-300">
              <input
                type="checkbox"
                checked={cfg.slackEnabled}
                onChange={(e) => update('slackEnabled', e.target.checked)}
              />
              Enable Slack webhook
            </label>
            <button
              type="button"
              disabled={testingChannel !== null}
              onClick={() => void handleTest('slack')}
              className="inline-flex items-center gap-1.5 rounded-md border border-slate-700 bg-slate-800 px-2.5 py-1 text-xs font-medium text-slate-200 hover:bg-slate-700 disabled:opacity-50"
            >
              {testingChannel === 'slack' ? (
                <Loader2 className="h-3.5 w-3.5 animate-spin" />
              ) : (
                <Send className="h-3.5 w-3.5" />
              )}
              Test Slack
            </button>
          </div>
          <div>
            <label htmlFor="nt-slack-url" className="mb-1 block text-xs font-medium text-slate-300">
              Webhook URL {cfg.hasSlackWebhook ? '(saved)' : ''}
            </label>
            <input
              id="nt-slack-url"
              type="password"
              value={slackWebhook}
              onChange={(e) => {
                setSlackWebhook(e.target.value)
                setClearSlackWebhook(false)
              }}
              placeholder={
                cfg.hasSlackWebhook
                  ? 'Leave blank to keep saved URL'
                  : 'https://hooks.slack.com/services/…'
              }
              className="w-full rounded-lg border border-slate-700 bg-slate-950 px-3 py-2 font-mono text-xs text-slate-100 outline-none focus:border-violet-500"
            />
            {cfg.hasSlackWebhook ? (
              <label className="mt-1 flex items-center gap-1.5 text-[11px] text-slate-400">
                <input
                  type="checkbox"
                  checked={clearSlackWebhook}
                  onChange={(e) => setClearSlackWebhook(e.target.checked)}
                />
                Clear saved webhook URL
              </label>
            ) : null}
          </div>
        </fieldset>
      </div>

      {testResults.length > 0 ? (
        <div className="space-y-1.5 rounded-xl border border-slate-800 bg-slate-950 p-3 text-xs">
          {testResults.map((res) => (
            <div key={res.channel} className="flex items-center gap-2">
              {res.success ? (
                <CheckCircle2 className="h-4 w-4 shrink-0 text-emerald-400" />
              ) : (
                <XCircle className="h-4 w-4 shrink-0 text-rose-400" />
              )}
              <span className="font-mono font-semibold text-slate-200">{res.channel}</span>
              <span className={res.success ? 'text-slate-300' : 'text-rose-300'}>
                {res.message}
              </span>
            </div>
          ))}
        </div>
      ) : null}

      <div className="flex justify-end border-t border-slate-800 pt-4">
        <button
          type="submit"
          disabled={saving}
          className="inline-flex items-center gap-2 rounded-lg bg-emerald-500 px-4 py-2 text-sm font-semibold text-slate-950 transition hover:bg-emerald-400 disabled:opacity-50"
        >
          {saving ? <Loader2 className="h-4 w-4 animate-spin" /> : <Save className="h-4 w-4" />}
          Save Notifications
        </button>
      </div>
    </form>
  )
}
