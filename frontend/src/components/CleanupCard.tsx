import { Eye, Loader2, Trash2 } from 'lucide-react'
import { useState } from 'react'
import { formatBytes } from '../lib/format'
import { api, type models } from '../lib/wails'

type CleanupCardProps = {
  onNotify: (kind: 'success' | 'error', msg: string) => void
}

export function CleanupCard({ onNotify }: CleanupCardProps) {
  const [busy, setBusy] = useState(false)
  const [summary, setSummary] = useState<models.PruneSummary | null>(null)

  const handlePreview = async () => {
    setBusy(true)
    try {
      const res = await api.previewPrune('')
      setSummary(res)
    } catch (err) {
      onNotify('error', err instanceof Error ? err.message : String(err))
    } finally {
      setBusy(false)
    }
  }

  const handleCleanAll = async () => {
    setBusy(true)
    try {
      const res = await api.runPrune('')
      setSummary(res)
      onNotify(
        'success',
        `Cleanup finished: ${res.totalDeleted} deleted, ${res.totalMissing} missing, ${formatBytes(res.totalReclaimedBytes)} reclaimed.`,
      )
    } catch (err) {
      onNotify('error', err instanceof Error ? err.message : String(err))
    } finally {
      setBusy(false)
    }
  }

  const totalCandidates = summary
    ? summary.profiles.reduce((sum, p) => sum + (p.candidates?.length ?? 0), 0)
    : 0
  const skipped = summary ? summary.profiles.filter((p) => p.skipped) : []
  const errorProfiles = summary ? summary.profiles.filter((p) => (p.errors?.length ?? 0) > 0) : []

  return (
    <section className="space-y-4 rounded-2xl border border-slate-800 bg-slate-900/70 p-6">
      <div>
        <h2 className="text-lg font-semibold text-slate-100">Manual Cleanup Sweep</h2>
        <p className="text-xs text-slate-400">
          Preview or immediately delete expired backups across all profiles using each
          profile&apos;s retention rules. Unmounted drives are skipped safely.
        </p>
      </div>

      <div className="flex flex-wrap gap-2">
        <button
          type="button"
          disabled={busy}
          onClick={handlePreview}
          className="inline-flex items-center gap-1.5 rounded-lg border border-cyan-500/40 bg-cyan-500/10 px-4 py-2 text-sm font-medium text-cyan-200 transition hover:bg-cyan-500/20 disabled:opacity-50"
        >
          {busy ? <Loader2 className="h-4 w-4 animate-spin" /> : <Eye className="h-4 w-4" />}
          Preview Cleanup
        </button>
        <button
          type="button"
          disabled={busy}
          onClick={handleCleanAll}
          className="inline-flex items-center gap-1.5 rounded-lg bg-rose-600 px-4 py-2 text-sm font-semibold text-white transition hover:bg-rose-500 disabled:opacity-50"
        >
          {busy ? <Loader2 className="h-4 w-4 animate-spin" /> : <Trash2 className="h-4 w-4" />}
          Clean All Old Backups
        </button>
      </div>

      {summary ? (
        <div className="space-y-2 rounded-xl border border-slate-800 bg-slate-950/60 p-4 text-xs">
          <p className="font-medium text-slate-200">
            {summary.dryRun
              ? `Preview: ${totalCandidates} candidate(s), ${summary.totalMissing} missing on disk, ${formatBytes(summary.totalReclaimedBytes)} reclaimable.`
              : `Completed: ${summary.totalDeleted} deleted, ${summary.totalMissing} missing on disk, ${formatBytes(summary.totalReclaimedBytes)} reclaimed.`}
          </p>
          {skipped.length > 0 ? (
            <p className="text-amber-300">
              Skipped: {skipped.map((p) => `${p.profileName} (${p.skipReason})`).join(', ')}
            </p>
          ) : null}
          {errorProfiles.length > 0 ? (
            <p className="text-rose-300">
              Errors:{' '}
              {errorProfiles
                .map((p) => `${p.profileName}: ${(p.errors ?? []).join('; ')}`)
                .join(' | ')}
            </p>
          ) : null}
        </div>
      ) : null}
    </section>
  )
}
