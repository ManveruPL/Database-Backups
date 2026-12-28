import { AlertTriangle, CheckCircle2, ShieldCheck, Trash2, X, XCircle } from 'lucide-react'
import { useEffect, useState } from 'react'
import {
  formatBytes,
  formatDuration,
  formatTimestamp,
  statusLabel,
  transferModeLabel,
} from '../lib/format'
import { api, type models } from '../lib/wails'

type RunHistoryModalProps = {
  profile?: models.Profile | null
  profileNames: Record<string, string>
  onClose?: () => void
  embedded?: boolean
}

export function RunHistoryModal({
  profile,
  profileNames,
  onClose,
  embedded = false,
}: RunHistoryModalProps) {
  const [runs, setRuns] = useState<models.BackupRun[]>([])
  const [filter, setFilter] = useState<'all' | 'success' | 'failed' | 'cancelled'>('all')
  const [loading, setLoading] = useState(true)
  const [error, setError] = useState('')

  useEffect(() => {
    let active = true
    api
      .getHistory(profile?.id ?? '', 100)
      .then((data) => {
        if (active) setRuns(data ?? [])
      })
      .catch((err) => {
        if (active) setError(err instanceof Error ? err.message : String(err))
      })
      .finally(() => {
        if (active) setLoading(false)
      })
    return () => {
      active = false
    }
  }, [profile?.id])

  const filtered = filter === 'all' ? runs : runs.filter((r) => r.status === filter)

  const content = (
    <div
      className={
        embedded
          ? 'rounded-2xl border border-slate-800 bg-slate-900/70'
          : 'w-full max-w-5xl rounded-2xl border border-slate-800 bg-slate-900 shadow-2xl'
      }
    >
      <div className="flex flex-wrap items-center justify-between gap-3 border-b border-slate-800 px-6 py-4">
        <div>
          <h2 className="text-lg font-semibold text-slate-100">
            {profile ? `Run History — ${profile.name}` : 'All Backup Runs'}
          </h2>
          <p className="text-xs text-slate-400">
            Showing latest {filtered.length} of {runs.length} recorded run(s).
          </p>
        </div>
        <div className="flex items-center gap-2">
          <div className="flex rounded-lg border border-slate-700 bg-slate-950 p-0.5 text-xs">
            {(['all', 'success', 'failed', 'cancelled'] as const).map((status) => (
              <button
                key={status}
                type="button"
                onClick={() => setFilter(status)}
                className={`rounded-md px-2.5 py-1 font-medium capitalize transition ${
                  filter === status
                    ? 'bg-slate-700 text-slate-100'
                    : 'text-slate-400 hover:text-slate-200'
                }`}
              >
                {status}
              </button>
            ))}
          </div>
          {onClose ? (
            <button
              type="button"
              aria-label="Close run history"
              onClick={onClose}
              className="rounded-lg p-1.5 text-slate-400 transition hover:bg-slate-800 hover:text-slate-100"
            >
              <X className="h-5 w-5" />
            </button>
          ) : null}
        </div>
      </div>

      <div className="max-h-[68vh] overflow-auto">
        {loading ? (
          <div className="p-8 text-center text-sm text-slate-400">Loading history…</div>
        ) : error ? (
          <div className="p-8 text-center text-sm text-rose-300">{error}</div>
        ) : filtered.length === 0 ? (
          <div className="p-8 text-center text-sm text-slate-400">No matching runs recorded.</div>
        ) : (
          <table className="min-w-full divide-y divide-slate-800 text-left text-xs">
            <thead className="sticky top-0 bg-slate-900 text-[11px] font-medium uppercase tracking-wider text-slate-400">
              <tr>
                <th className="px-4 py-3">Started</th>
                {!profile ? <th className="px-4 py-3">Profile</th> : null}
                <th className="px-4 py-3">Status</th>
                <th className="px-4 py-3">Trigger / Mode</th>
                <th className="px-4 py-3">Size</th>
                <th className="px-4 py-3">Duration</th>
                <th className="px-4 py-3">Integrity &amp; Retention</th>
                <th className="px-4 py-3">Details</th>
              </tr>
            </thead>
            <tbody className="divide-y divide-slate-800/80">
              {filtered.map((r) => (
                <tr key={r.id} className="align-top hover:bg-slate-800/30">
                  <td className="whitespace-nowrap px-4 py-3 text-slate-300">
                    {formatTimestamp(r.startedAt)}
                  </td>
                  {!profile ? (
                    <td className="px-4 py-3 font-medium text-slate-200">
                      {profileNames[r.profileId] ?? r.profileId.slice(0, 8)}
                    </td>
                  ) : null}
                  <td className="px-4 py-3">
                    {r.status === 'success' ? (
                      <span className="inline-flex items-center gap-1 rounded-full bg-emerald-500/15 px-2 py-0.5 font-medium text-emerald-300">
                        <CheckCircle2 className="h-3 w-3" />
                        {statusLabel(r.status)}
                      </span>
                    ) : (
                      <span className="inline-flex items-center gap-1 rounded-full bg-rose-500/15 px-2 py-0.5 font-medium text-rose-300">
                        <XCircle className="h-3 w-3" />
                        {statusLabel(r.status)}
                      </span>
                    )}
                  </td>
                  <td className="px-4 py-3 text-slate-300">
                    <span className="capitalize">{r.trigger}</span>
                    <span className="mx-1 text-slate-600">·</span>
                    <span className="text-slate-400">{transferModeLabel(r.transferMode)}</span>
                  </td>
                  <td className="whitespace-nowrap px-4 py-3 font-mono text-slate-300">
                    {r.bytesWritten > 0 ? formatBytes(r.bytesWritten) : '—'}
                  </td>
                  <td className="whitespace-nowrap px-4 py-3 font-mono text-slate-300">
                    {r.durationMs > 0 ? formatDuration(r.durationMs) : '—'}
                  </td>
                  <td className="px-4 py-3">
                    <div className="flex flex-wrap gap-1.5">
                      {r.crcVerified ? (
                        <span className="inline-flex items-center gap-1 rounded bg-emerald-500/15 px-1.5 py-0.5 text-[11px] text-emerald-300">
                          <ShieldCheck className="h-3 w-3" />
                          CRC + Trailer
                        </span>
                      ) : null}
                      {r.warningMessage ? (
                        <span
                          className="inline-flex items-center gap-1 rounded bg-amber-500/15 px-1.5 py-0.5 text-[11px] text-amber-300"
                          title={r.warningMessage}
                        >
                          <AlertTriangle className="h-3 w-3" />
                          Warning
                        </span>
                      ) : null}
                      {r.prunedAt ? (
                        <span
                          className="inline-flex items-center gap-1 rounded bg-slate-700/70 px-1.5 py-0.5 text-[11px] text-slate-300"
                          title={`Pruned at ${formatTimestamp(r.prunedAt)}`}
                        >
                          <Trash2 className="h-3 w-3" />
                          Pruned
                        </span>
                      ) : null}
                    </div>
                  </td>
                  <td className="max-w-xs px-4 py-3">
                    {r.errorMessage ? (
                      <p className="break-words text-rose-300">{r.errorMessage}</p>
                    ) : null}
                    {r.warningMessage ? (
                      <p className="break-words text-amber-300">{r.warningMessage}</p>
                    ) : null}
                    {!r.errorMessage && r.filePath ? (
                      <p
                        className="truncate font-mono text-[11px] text-slate-400"
                        title={r.filePath}
                      >
                        {r.filePath}
                      </p>
                    ) : null}
                    {!r.errorMessage && !r.warningMessage && !r.filePath ? (
                      <span className="text-slate-500">—</span>
                    ) : null}
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        )}
      </div>
    </div>
  )

  if (embedded) return content

  return (
    <div className="fixed inset-0 z-40 flex items-start justify-center overflow-y-auto bg-slate-950/80 p-4 backdrop-blur-sm sm:p-8">
      {content}
    </div>
  )
}
