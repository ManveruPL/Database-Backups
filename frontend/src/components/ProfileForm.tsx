import { AlertTriangle, CheckCircle2, Loader2, PlugZap, Save, X, XCircle } from 'lucide-react'
import { useState } from 'react'
import { parseIntSafe } from '../lib/format'
import { api, models } from '../lib/wails'
import { ProfileFormDestSection } from './ProfileFormDestSection'
import { ProfileFormRetentionSection } from './ProfileFormRetentionSection'
import { ProfileFormSSHSection } from './ProfileFormSSHSection'

type ProfileFormProps = {
  initial?: models.Profile | null
  onSaved: () => void
  onCancel: () => void
}

function buildDefaultProfile(): models.Profile {
  return models.Profile.createFrom({
    id: '',
    name: '',
    enabled: true,
    dbEngine: 'mysql',
    dbHost: '127.0.0.1',
    dbPort: 3306,
    dbName: '',
    dbUser: '',
    hasDbPassword: false,
    transferMode: 'ssh_stream',
    sshHost: '',
    sshPort: 22,
    sshUser: '',
    sshAuthType: 'password',
    hasSshPassword: false,
    sshKeyPath: '',
    hasSshKeyPassphrase: false,
    sshHostKeyFingerprint: '',
    sshRemoteTmp: '',
    localDest: '',
    gzipLevel: 3,
    dumpRoutines: false,
    dumpTriggers: true,
    dumpEvents: false,
    cronExpr: '0 3 * * *',
    runMissedOnStartup: true,
    autoCleanup: true,
    retentionMode: 'days',
    retentionDays: 30,
    retentionCount: 0,
    retentionMinKeep: 1,
    sizeChangeWarnPercent: 20,
    timeoutSeconds: 1800,
    createdAt: '',
    updatedAt: '',
  })
}

export function ProfileForm({ initial, onSaved, onCancel }: ProfileFormProps) {
  const [profile, setProfile] = useState<models.Profile>(() =>
    initial ? models.Profile.createFrom(initial) : buildDefaultProfile(),
  )
  const [dbPassword, setDbPassword] = useState('')
  const [sshPassword, setSshPassword] = useState('')
  const [sshKeyPassphrase, setSshKeyPassphrase] = useState('')
  const [clearDbPassword, setClearDbPassword] = useState(false)
  const [clearSshPassword, setClearSshPassword] = useState(false)
  const [saving, setSaving] = useState(false)
  const [testing, setTesting] = useState(false)
  const [error, setError] = useState('')
  const [testResult, setTestResult] = useState<models.ConnectionTestResult | null>(null)
  const [diskStatus, setDiskStatus] = useState<models.DiskStatus | null>(null)

  const update = <K extends keyof models.Profile>(key: K, value: models.Profile[K]) => {
    setProfile((prev) => models.Profile.createFrom({ ...prev, [key]: value }))
  }

  const buildRequest = () => {
    const secrets: Record<string, string> = {}
    if (clearDbPassword) secrets.dbPassword = ''
    else if (dbPassword !== '') secrets.dbPassword = dbPassword
    if (clearSshPassword) secrets.sshPassword = ''
    else if (sshPassword !== '') secrets.sshPassword = sshPassword
    if (sshKeyPassphrase !== '') secrets.sshKeyPassphrase = sshKeyPassphrase
    return models.ProfileSaveRequest.createFrom({ profile, secrets })
  }

  const handleSave = async (e: React.FormEvent) => {
    e.preventDefault()
    setSaving(true)
    setError('')
    try {
      await api.saveProfile(buildRequest())
      onSaved()
    } catch (err) {
      setError(err instanceof Error ? err.message : String(err))
    } finally {
      setSaving(false)
    }
  }

  const handleTest = async () => {
    setTesting(true)
    setError('')
    setTestResult(null)
    try {
      const res = await api.testConnection(buildRequest())
      setTestResult(res)
      if (res.hostKeyFp) update('sshHostKeyFingerprint', res.hostKeyFp)
    } catch (err) {
      setError(err instanceof Error ? err.message : String(err))
    } finally {
      setTesting(false)
    }
  }

  const handleResetHostKey = async () => {
    if (!profile.id) {
      update('sshHostKeyFingerprint', '')
      return
    }
    try {
      await api.resetHostKeyFingerprint(profile.id)
      update('sshHostKeyFingerprint', '')
    } catch (err) {
      setError(err instanceof Error ? err.message : String(err))
    }
  }

  const handlePickDest = async () => {
    try {
      const picked = await api.pickFolder('Select Local Backup Destination')
      if (picked) {
        update('localDest', picked)
        setDiskStatus(await api.checkDiskStatus(picked))
      }
    } catch (err) {
      setError(err instanceof Error ? err.message : String(err))
    }
  }

  const handlePickKey = async () => {
    try {
      const picked = await api.pickFile('Select SSH Private Key')
      if (picked) update('sshKeyPath', picked)
    } catch (err) {
      setError(err instanceof Error ? err.message : String(err))
    }
  }

  return (
    <div className="fixed inset-0 z-40 flex items-start justify-center overflow-y-auto bg-slate-950/80 p-4 backdrop-blur-sm sm:p-8">
      <form
        onSubmit={handleSave}
        className="w-full max-w-3xl rounded-2xl border border-slate-800 bg-slate-900 shadow-2xl"
      >
        <div className="flex items-center justify-between border-b border-slate-800 px-6 py-4">
          <div>
            <h2 className="text-lg font-semibold text-slate-100">
              {profile.id ? 'Edit Backup Profile' : 'New Backup Profile'}
            </h2>
            <p className="text-xs text-slate-400">
              Credentials are encrypted at rest with AES-256-GCM + OS Keychain.
            </p>
          </div>
          <button
            type="button"
            aria-label="Close profile editor"
            onClick={onCancel}
            className="rounded-lg p-1.5 text-slate-400 transition hover:bg-slate-800 hover:text-slate-100"
          >
            <X className="h-5 w-5" />
          </button>
        </div>

        <div className="space-y-6 p-6">
          {error ? (
            <div className="rounded-lg border border-rose-500/40 bg-rose-950/40 px-4 py-3 text-sm text-rose-200">
              {error}
            </div>
          ) : null}

          <div className="grid gap-4 sm:grid-cols-2">
            <div>
              <label htmlFor="pf-name" className="mb-1 block text-xs font-medium text-slate-300">
                Profile Name
              </label>
              <input
                id="pf-name"
                type="text"
                required
                value={profile.name}
                onChange={(e) => update('name', e.target.value)}
                placeholder="e.g. Production WordPress"
                className="w-full rounded-lg border border-slate-700 bg-slate-950 px-3 py-2 text-sm text-slate-100 outline-none focus:border-emerald-500"
              />
            </div>
            <div>
              <label htmlFor="pf-mode" className="mb-1 block text-xs font-medium text-slate-300">
                Transfer Mode
              </label>
              <select
                id="pf-mode"
                value={profile.transferMode}
                onChange={(e) => update('transferMode', e.target.value)}
                className="w-full rounded-lg border border-slate-700 bg-slate-950 px-3 py-2 text-sm text-slate-100 outline-none focus:border-emerald-500"
              >
                <option value="ssh_stream">
                  SSH Stream (Default — Fast &amp; Zero Remote Temp)
                </option>
                <option value="ssh_sftp">SSH Dump + SFTP (Fallback for Flaky Hosts)</option>
                <option value="direct">Direct MySQL (Local / VPN)</option>
              </select>
            </div>
          </div>

          <fieldset className="space-y-3 rounded-xl border border-slate-800 bg-slate-950/40 p-4">
            <legend className="px-2 text-xs font-semibold uppercase tracking-wider text-emerald-400">
              Database (MySQL / MariaDB)
            </legend>
            <div className="grid gap-3 sm:grid-cols-3">
              <div className="sm:col-span-2">
                <label
                  htmlFor="pf-db-host"
                  className="mb-1 block text-xs font-medium text-slate-300"
                >
                  Host
                </label>
                <input
                  id="pf-db-host"
                  type="text"
                  required
                  value={profile.dbHost}
                  onChange={(e) => update('dbHost', e.target.value)}
                  className="w-full rounded-lg border border-slate-700 bg-slate-950 px-3 py-2 text-sm text-slate-100 outline-none focus:border-emerald-500"
                />
              </div>
              <div>
                <label
                  htmlFor="pf-db-port"
                  className="mb-1 block text-xs font-medium text-slate-300"
                >
                  Port
                </label>
                <input
                  id="pf-db-port"
                  type="number"
                  min={1}
                  max={65535}
                  required
                  value={profile.dbPort}
                  onChange={(e) =>
                    update('dbPort', parseIntSafe(e.target.value, profile.dbPort, 1, 65535))
                  }
                  className="w-full rounded-lg border border-slate-700 bg-slate-950 px-3 py-2 text-sm text-slate-100 outline-none focus:border-emerald-500"
                />
              </div>
            </div>
            <div className="grid gap-3 sm:grid-cols-3">
              <div>
                <label
                  htmlFor="pf-db-name"
                  className="mb-1 block text-xs font-medium text-slate-300"
                >
                  Database Name
                </label>
                <input
                  id="pf-db-name"
                  type="text"
                  required
                  value={profile.dbName}
                  onChange={(e) => update('dbName', e.target.value)}
                  className="w-full rounded-lg border border-slate-700 bg-slate-950 px-3 py-2 text-sm text-slate-100 outline-none focus:border-emerald-500"
                />
              </div>
              <div>
                <label
                  htmlFor="pf-db-user"
                  className="mb-1 block text-xs font-medium text-slate-300"
                >
                  Username
                </label>
                <input
                  id="pf-db-user"
                  type="text"
                  required
                  value={profile.dbUser}
                  onChange={(e) => update('dbUser', e.target.value)}
                  className="w-full rounded-lg border border-slate-700 bg-slate-950 px-3 py-2 text-sm text-slate-100 outline-none focus:border-emerald-500"
                />
              </div>
              <div>
                <label
                  htmlFor="pf-db-pass"
                  className="mb-1 block text-xs font-medium text-slate-300"
                >
                  Password {profile.hasDbPassword ? '(saved)' : ''}
                </label>
                <input
                  id="pf-db-pass"
                  type="password"
                  value={dbPassword}
                  onChange={(e) => {
                    setDbPassword(e.target.value)
                    setClearDbPassword(false)
                  }}
                  placeholder={profile.hasDbPassword ? 'Leave blank to keep' : 'Enter password'}
                  className="w-full rounded-lg border border-slate-700 bg-slate-950 px-3 py-2 text-sm text-slate-100 outline-none focus:border-emerald-500"
                />
                {profile.hasDbPassword ? (
                  <label className="mt-1 flex items-center gap-1.5 text-[11px] text-slate-400">
                    <input
                      type="checkbox"
                      checked={clearDbPassword}
                      onChange={(e) => setClearDbPassword(e.target.checked)}
                    />
                    Clear saved password
                  </label>
                ) : null}
              </div>
            </div>
          </fieldset>

          {profile.transferMode !== 'direct' ? (
            <ProfileFormSSHSection
              profile={profile}
              sshPassword={sshPassword}
              sshKeyPassphrase={sshKeyPassphrase}
              clearSshPassword={clearSshPassword}
              onUpdate={update}
              onSshPasswordChange={(val) => {
                setSshPassword(val)
                setClearSshPassword(false)
              }}
              onSshKeyPassphraseChange={setSshKeyPassphrase}
              onClearSshPasswordChange={setClearSshPassword}
              onPickKey={handlePickKey}
              onResetHostKey={handleResetHostKey}
            />
          ) : null}

          <ProfileFormDestSection
            profile={profile}
            diskStatus={diskStatus}
            onUpdate={update}
            onPickDest={handlePickDest}
          />

          <ProfileFormRetentionSection profile={profile} onUpdate={update} />

          {testResult ? (
            <div className="space-y-2 rounded-xl border border-slate-800 bg-slate-950 p-4">
              <div className="flex items-center justify-between">
                <span className="text-xs font-semibold uppercase tracking-wider text-slate-300">
                  Connection Test Results
                </span>
                <span
                  className={`text-xs font-semibold ${testResult.success ? 'text-emerald-400' : 'text-rose-400'}`}
                >
                  {testResult.success ? 'ALL CHECKS PASSED' : 'FAILED'}
                </span>
              </div>
              <div className="space-y-1.5">
                {testResult.steps.map((step) => (
                  <div
                    key={step.name}
                    className="rounded-lg border border-slate-800/80 bg-slate-900/60 px-3 py-2 text-xs"
                  >
                    <div className="flex items-center gap-2">
                      {step.passed ? (
                        <CheckCircle2 className="h-4 w-4 shrink-0 text-emerald-400" />
                      ) : (
                        <XCircle className="h-4 w-4 shrink-0 text-rose-400" />
                      )}
                      <span className="font-mono font-semibold text-slate-200">{step.name}</span>
                      <span className="text-slate-300">{step.message}</span>
                    </div>
                    {step.warning ? (
                      <div className="mt-1 flex items-center gap-1.5 pl-6 text-amber-300">
                        <AlertTriangle className="h-3.5 w-3.5 shrink-0" />
                        <span>{step.warning}</span>
                      </div>
                    ) : null}
                  </div>
                ))}
              </div>
            </div>
          ) : null}
        </div>

        <div className="flex flex-wrap items-center justify-between gap-3 border-t border-slate-800 px-6 py-4">
          <button
            type="button"
            disabled={testing}
            onClick={handleTest}
            className="inline-flex items-center gap-2 rounded-lg border border-sky-500/40 bg-sky-500/10 px-4 py-2 text-sm font-medium text-sky-300 transition hover:bg-sky-500/20 disabled:opacity-50"
          >
            {testing ? (
              <Loader2 className="h-4 w-4 animate-spin" />
            ) : (
              <PlugZap className="h-4 w-4" />
            )}
            Test Connection
          </button>

          <div className="flex items-center gap-2">
            <button
              type="button"
              onClick={onCancel}
              className="rounded-lg border border-slate-700 px-4 py-2 text-sm font-medium text-slate-300 transition hover:bg-slate-800"
            >
              Cancel
            </button>
            <button
              type="submit"
              disabled={saving}
              className="inline-flex items-center gap-2 rounded-lg bg-emerald-500 px-4 py-2 text-sm font-semibold text-slate-950 transition hover:bg-emerald-400 disabled:opacity-50"
            >
              {saving ? <Loader2 className="h-4 w-4 animate-spin" /> : <Save className="h-4 w-4" />}
              Save Profile
            </button>
          </div>
        </div>
      </form>
    </div>
  )
}
