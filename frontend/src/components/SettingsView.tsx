import { Download, FileSearch, Loader2, Save, Upload } from 'lucide-react'
import { useEffect, useState } from 'react'
import { parseIntSafe } from '../lib/format'
import { api, models } from '../lib/wails'

type SettingsViewProps = {
  onNotify: (kind: 'success' | 'error', msg: string) => void
  onProfilesChanged: () => void
}

export function SettingsView({ onNotify, onProfilesChanged }: SettingsViewProps) {
  const [settings, setSettings] = useState<models.AppSettings>(() =>
    models.AppSettings.createFrom({
      maxConcurrentJobs: 3,
      minFreeDiskGb: 20,
      hardStopOnLowDisk: false,
      mysqldumpPath: '',
      startMinimized: false,
      startOnLogin: false,
    }),
  )
  const [loading, setLoading] = useState(true)
  const [saving, setSaving] = useState(false)
  const [exportPass, setExportPass] = useState('')
  const [importPass, setImportPass] = useState('')
  const [overwriteImport, setOverwriteImport] = useState(false)
  const [busyBundle, setBusyBundle] = useState(false)

  useEffect(() => {
    let active = true
    api
      .getSettings()
      .then((cfg) => {
        if (active) setSettings(models.AppSettings.createFrom(cfg))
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

  const update = <K extends keyof models.AppSettings>(key: K, value: models.AppSettings[K]) => {
    setSettings((prev) => models.AppSettings.createFrom({ ...prev, [key]: value }))
  }

  const handleSave = async (e: React.FormEvent) => {
    e.preventDefault()
    setSaving(true)
    try {
      await api.saveSettings(settings)
      onNotify('success', 'Settings saved and scheduler reloaded.')
    } catch (err) {
      onNotify('error', err instanceof Error ? err.message : String(err))
    } finally {
      setSaving(false)
    }
  }

  const handlePickDump = async () => {
    try {
      const picked = await api.pickFile('Select mysqldump / mariadb-dump executable')
      if (picked) update('mysqldumpPath', picked)
    } catch (err) {
      onNotify('error', err instanceof Error ? err.message : String(err))
    }
  }

  const handleExport = async () => {
    if (!exportPass) {
      onNotify('error', 'Enter a passphrase before exporting profiles.')
      return
    }
    setBusyBundle(true)
    try {
      const savedPath = await api.exportProfilesDialog(exportPass)
      if (savedPath) {
        setExportPass('')
        onNotify('success', `Exported encrypted profile bundle to ${savedPath}`)
      }
    } catch (err) {
      onNotify('error', err instanceof Error ? err.message : String(err))
    } finally {
      setBusyBundle(false)
    }
  }

  const handleImport = async () => {
    if (!importPass) {
      onNotify('error', 'Enter the bundle passphrase before importing.')
      return
    }
    setBusyBundle(true)
    try {
      const res = await api.importProfilesDialog(importPass, overwriteImport)
      if (res) {
        setImportPass('')
        onProfilesChanged()
        onNotify(
          'success',
          `Import complete: ${res.imported} imported, ${res.updated} updated, ${res.skipped} skipped.`,
        )
      }
    } catch (err) {
      onNotify('error', err instanceof Error ? err.message : String(err))
    } finally {
      setBusyBundle(false)
    }
  }

  if (loading) {
    return (
      <div className="rounded-xl border border-slate-800 bg-slate-900/70 p-8 text-center text-sm text-slate-400">
        Loading settings…
      </div>
    )
  }

  return (
    <div className="space-y-6">
      <form
        onSubmit={handleSave}
        className="space-y-5 rounded-2xl border border-slate-800 bg-slate-900/70 p-6"
      >
        <div>
          <h2 className="text-lg font-semibold text-slate-100">Application Settings</h2>
          <p className="text-xs text-slate-400">
            Configure concurrency, disk-space guards, local dump tools, and background tray
            behavior.
          </p>
        </div>

        <div className="grid gap-4 sm:grid-cols-2">
          <div>
            <label
              htmlFor="settings-concurrency"
              className="mb-1 block text-xs font-medium text-slate-300"
            >
              Max Concurrent Backups
            </label>
            <input
              id="settings-concurrency"
              type="number"
              min={1}
              max={16}
              value={settings.maxConcurrentJobs}
              onChange={(e) =>
                update(
                  'maxConcurrentJobs',
                  parseIntSafe(e.target.value, settings.maxConcurrentJobs, 1, 16),
                )
              }
              className="w-full rounded-lg border border-slate-700 bg-slate-950 px-3 py-2 text-sm text-slate-100 outline-none focus:border-emerald-500"
            />
          </div>
          <div>
            <label
              htmlFor="settings-min-disk"
              className="mb-1 block text-xs font-medium text-slate-300"
            >
              Minimum Free Disk Space Warning (GiB)
            </label>
            <input
              id="settings-min-disk"
              type="number"
              min={0}
              value={settings.minFreeDiskGb}
              onChange={(e) =>
                update(
                  'minFreeDiskGb',
                  parseIntSafe(e.target.value, settings.minFreeDiskGb, 0, 1_000_000),
                )
              }
              className="w-full rounded-lg border border-slate-700 bg-slate-950 px-3 py-2 text-sm text-slate-100 outline-none focus:border-emerald-500"
            />
          </div>
        </div>

        <div>
          <label
            htmlFor="settings-mysqldump-path"
            className="mb-1 block text-xs font-medium text-slate-300"
          >
            Local mysqldump / mariadb-dump Override (Direct mode)
          </label>
          <div className="flex gap-2">
            <input
              id="settings-mysqldump-path"
              type="text"
              value={settings.mysqldumpPath}
              onChange={(e) => update('mysqldumpPath', e.target.value)}
              placeholder="Auto-detect from system PATH"
              className="flex-1 rounded-lg border border-slate-700 bg-slate-950 px-3 py-2 font-mono text-xs text-slate-100 outline-none focus:border-emerald-500"
            />
            <button
              type="button"
              onClick={handlePickDump}
              className="inline-flex items-center gap-1.5 rounded-lg border border-slate-700 bg-slate-800 px-3 py-2 text-xs font-medium text-slate-200 hover:bg-slate-700"
            >
              <FileSearch className="h-3.5 w-3.5" />
              Browse
            </button>
          </div>
        </div>

        <div className="space-y-2.5 text-sm text-slate-300">
          <label className="flex items-center gap-2.5">
            <input
              type="checkbox"
              checked={settings.hardStopOnLowDisk}
              onChange={(e) => update('hardStopOnLowDisk', e.target.checked)}
            />
            <span>
              Hard-stop backups when free space drops below threshold (instead of warning)
            </span>
          </label>
          <label className="flex items-center gap-2.5">
            <input
              type="checkbox"
              checked={settings.startMinimized}
              onChange={(e) => update('startMinimized', e.target.checked)}
            />
            <span>Start minimized to system tray</span>
          </label>
          <label className="flex items-center gap-2.5">
            <input
              type="checkbox"
              checked={settings.startOnLogin}
              onChange={(e) => update('startOnLogin', e.target.checked)}
            />
            <span>Start automatically on OS login (launches minimized to tray)</span>
          </label>
        </div>

        <div className="flex justify-end border-t border-slate-800 pt-4">
          <button
            type="submit"
            disabled={saving}
            className="inline-flex items-center gap-2 rounded-lg bg-emerald-500 px-4 py-2 text-sm font-semibold text-slate-950 transition hover:bg-emerald-400 disabled:opacity-50"
          >
            {saving ? <Loader2 className="h-4 w-4 animate-spin" /> : <Save className="h-4 w-4" />}
            Save Settings
          </button>
        </div>
      </form>

      {/* Encrypted Profile Export / Import */}
      <div className="space-y-4 rounded-2xl border border-slate-800 bg-slate-900/70 p-6">
        <div>
          <h3 className="text-base font-semibold text-slate-100">
            Encrypted Profile Backup &amp; Restore
          </h3>
          <p className="text-xs text-slate-400">
            Export all site profiles and credentials to a portable Argon2id + AES-256-GCM bundle
            (store it alongside backups on your 4 TB drive).
          </p>
        </div>

        <div className="grid gap-4 md:grid-cols-2">
          <div className="space-y-2.5 rounded-xl border border-slate-800 bg-slate-950/40 p-4">
            <label
              htmlFor="export-passphrase"
              className="block text-xs font-semibold uppercase tracking-wide text-slate-300"
            >
              Export Bundle
            </label>
            <input
              id="export-passphrase"
              type="password"
              value={exportPass}
              onChange={(e) => setExportPass(e.target.value)}
              placeholder="Choose strong export passphrase"
              className="w-full rounded-lg border border-slate-700 bg-slate-950 px-3 py-2 text-sm text-slate-100 outline-none focus:border-emerald-500"
            />
            <button
              type="button"
              disabled={busyBundle}
              onClick={handleExport}
              className="inline-flex items-center gap-2 rounded-lg border border-emerald-500/40 bg-emerald-500/15 px-3.5 py-2 text-xs font-semibold text-emerald-300 transition hover:bg-emerald-500/25 disabled:opacity-50"
            >
              <Download className="h-4 w-4" />
              Export Profiles…
            </button>
          </div>

          <div className="space-y-2.5 rounded-xl border border-slate-800 bg-slate-950/40 p-4">
            <label
              htmlFor="import-passphrase"
              className="block text-xs font-semibold uppercase tracking-wide text-slate-300"
            >
              Import Bundle
            </label>
            <input
              id="import-passphrase"
              type="password"
              value={importPass}
              onChange={(e) => setImportPass(e.target.value)}
              placeholder="Bundle decryption passphrase"
              className="w-full rounded-lg border border-slate-700 bg-slate-950 px-3 py-2 text-sm text-slate-100 outline-none focus:border-sky-500"
            />
            <label className="flex items-center gap-2 text-xs text-slate-400">
              <input
                type="checkbox"
                checked={overwriteImport}
                onChange={(e) => setOverwriteImport(e.target.checked)}
              />
              Overwrite existing profiles with the same name
            </label>
            <button
              type="button"
              disabled={busyBundle}
              onClick={handleImport}
              className="inline-flex items-center gap-2 rounded-lg border border-sky-500/40 bg-sky-500/15 px-3.5 py-2 text-xs font-semibold text-sky-300 transition hover:bg-sky-500/25 disabled:opacity-50"
            >
              <Upload className="h-4 w-4" />
              Import Profiles…
            </button>
          </div>
        </div>
      </div>
    </div>
  )
}
