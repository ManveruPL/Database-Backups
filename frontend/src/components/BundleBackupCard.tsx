import { Download, Upload } from 'lucide-react'
import { useState } from 'react'
import { api } from '../lib/wails'

type BundleBackupCardProps = {
  onNotify: (kind: 'success' | 'error', msg: string) => void
  onProfilesChanged: () => void
}

export function BundleBackupCard({ onNotify, onProfilesChanged }: BundleBackupCardProps) {
  const [exportPass, setExportPass] = useState('')
  const [importPass, setImportPass] = useState('')
  const [overwriteImport, setOverwriteImport] = useState(false)
  const [busyBundle, setBusyBundle] = useState(false)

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

  return (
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
  )
}
