import {
  AlertTriangle,
  CheckCircle2,
  Loader2,
  RotateCcw,
  ShieldCheck,
  Trash2,
  X,
  XCircle,
} from 'lucide-react'
import { useCallback, useEffect, useState } from 'react'
import {
  formatBytes,
  formatDuration,
  formatTimestamp,
  prunedReasonLabel,
  restoreOperationLabel,
  statusLabel,
  transferModeLabel,
} from '../lib/format'
import { api, type models } from '../lib/wails'
import type { BackupSourceRef } from './BackupVerifyModal'

type RunHistoryModalProps = {
  profile?: models.Profile | null
  profileNames: Record<string, string>
  onClose?: () => void
  embedded?: boolean
  onVerify?: (source: BackupSourceRef) => void
  onRestore?: (source: BackupSourceRef) => void
}

export function RunHistoryModal({
  profile,
  profileNames,
  onClose,
  embedded = false,
  onVerify,
  onRestore,
}: RunHistoryModalProps) {
  const [view, setView] = useState<'backups' | 'restores'>('backups')
  const [runs, setRuns] = useState<models.BackupRun[]>([])
  const [restoreRuns, setRestoreRuns] = useState<models.RestoreRun[]>([])
  const [filter, setFilter] = useState<'all' | 'success' | 'failed' | 'cancelled'>('all')
  const [loading, setLoading] = useState(true)
  const [error, setError] = useState('')
  const [preview, setPreview] = useState<models.PruneSummary | null>(null)
  const [cleanupBusy, setCleanupBusy] = useState(false)
  const [cleanupMsg, setCleanupMsg] = useState('')

  const loadRuns = useCallback(async () => {
    try {
      const [backupData, restoreData] = await Promise.all([
        api.getHistory(profile?.id ?? '', 100),
        profile ? Promise.resolve([]) : api.getRestoreHistory(100),
      ])
      setRuns(backupData ?? [])
      setRestoreRuns(restoreData ?? [])
    } catch (err) {
      setError(err instanceof Error ? err.message : String(err))
    } finally {
      setLoading(false)
    }
  }, [profile])

  useEffect(() => {
    void loadRuns()
  }, [loadRuns])

  const handlePreviewCleanup = async () => {
    setCleanupBusy(true)
    setCleanupMsg('')
    setError('')
    try {
      const res = await api.previewPrune(profile?.id ?? '')
      setPreview(res)
    } catch (err) {
      setError(err instanceof Error ? err.message : String(err))
    } finally {
      setCleanupBusy(false)
    }
  }

  const handleCleanNow = async () => {
    setCleanupBusy(true)
    setCleanupMsg('')
    setError('')
    try {
      const res = await api.runPrune(profile?.id ?? '')
      setPreview(null)
      setCleanupMsg(
        `Cleaned ${res.totalDeleted} backup(s), ${res.totalMissing} missing on disk, reclaimed ${formatBytes(res.totalReclaimedBytes)}.`,
      )
      await loadRuns()
    } catch (err) {
      setError(err instanceof Error ? err.message : String(err))
    } finally {
      setCleanupBusy(false)
    }
  }

  const filtered = filter === 'all' ? runs : runs.filter((r) => r.status === filter)
  const candidateCount = preview
    ? preview.profiles.reduce((sum, p) => sum + (p.candidates?.length ?? 0), 0)
    : 0
  const skippedProfiles = preview ? preview.profiles.filter((p) => p.skipped) : []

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
            {profile
              ? `Run History — ${profile.name}`
              : view === 'backups'
                ? 'All Backup Runs'
                : 'Verify & Restore History'}
          </h2>
          <p className="text-xs text-slate-400">
            {view === 'backups'
              ? `Showing latest ${filtered.length} of ${runs.length} recorded run(s).`
              : `Showing latest ${restoreRuns.length} verify/restore audit record(s).`}
          </p>
        </div>
        <div className="flex flex-wrap items-center gap-2">
          {!profile ? (
            <div className="flex rounded-lg border border-slate-700 bg-slate-950 p-0.5 text-xs">
              <button
                type="button"
                onClick={() => setView('backups')}
                className={`rounded-md px-2.5 py-1 font-medium transition ${
                  view === 'backups'
                    ? 'bg-slate-700 text-slate-100'
                    : 'text-slate-400 hover:text-slate-200'
                }`}
              >
                Backups
              </button>
              <button
                type="button"
                onClick={() => setView('restores')}
                className={`rounded-md px-2.5 py-1 font-medium transition ${
                  view === 'restores'
                    ? 'bg-slate-700 text-slate-100'
                    : 'text-slate-400 hover:text-slate-200'
                }`}
              >
                Verify / Restore
              </button>
            </div>
          ) : null}
          {view === 'backups' ? (
            <>
              <button
                type="button"
                disabled={cleanupBusy}
                onClick={handlePreviewCleanup}
                className="inline-flex items-center gap-1.5 rounded-lg border border-cyan-500/40 bg-cyan-500/10 px-3 py-1.5 text-xs font-medium text-cyan-200 transition hover:bg-cyan-500/20 disabled:opacity-50"
              >
                {cleanupBusy ? (
                  <Loader2 className="h-3.5 w-3.5 animate-spin" />
                ) : (
                  <Trash2 className="h-3.5 w-3.5" />
                )}
                Preview Cleanup
              </button>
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
            </>
          ) : null}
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

      {preview ? (
        <div className="flex flex-wrap items-center justify-between gap-3 border-b border-cyan-500/30 bg-cyan-950/30 px-6 py-3 text-xs text-cyan-100">
          <div className="space-y-0.5">
            <p className="font-medium">
              {candidateCount > 0
                ? `${candidateCount} expired backup(s) (${preview.totalMissing} missing on disk) · ${formatBytes(preview.totalReclaimedBytes)} to reclaim.`
                : 'No backups qualify for cleanup under current retention rules.'}
            </p>
            {skippedProfiles.length > 0 ? (
              <p className="text-amber-300">
                Skipped:{' '}
                {skippedProfiles.map((p) => `${p.profileName} (${p.skipReason})`).join(', ')}
              </p>
            ) : null}
          </div>
          <div className="flex items-center gap-2">
            <button
              type="button"
              onClick={() => setPreview(null)}
              className="rounded-md border border-slate-600 px-2.5 py-1 text-xs text-slate-300 hover:bg-slate-800"
            >
              Dismiss
            </button>
            {candidateCount > 0 ? (
              <button
                type="button"
                disabled={cleanupBusy}
                onClick={handleCleanNow}
                className="inline-flex items-center gap-1 rounded-md bg-rose-600 px-3 py-1 text-xs font-semibold text-white hover:bg-rose-500 disabled:opacity-50"
              >
                {cleanupBusy ? <Loader2 className="h-3 w-3 animate-spin" /> : null}
                Clean Now
              </button>
            ) : null}
          </div>
        </div>
      ) : null}

      {cleanupMsg ? (
        <div className="border-b border-emerald-500/30 bg-emerald-950/30 px-6 py-2.5 text-xs text-emerald-200">
          {cleanupMsg}
        </div>
      ) : null}

      <div className="max-h-[68vh] overflow-auto">
        {loading ? (
          <div className="p-8 text-center text-sm text-slate-400">Loading history…</div>
        ) : error ? (
          <div className="p-8 text-center text-sm text-rose-300">{error}</div>
        ) : view === 'restores' ? (
          restoreRuns.length === 0 ? (
            <div className="p-8 text-center text-sm text-slate-400">
              No verify or restore runs recorded yet.
            </div>
          ) : (
            <table className="min-w-full divide-y divide-slate-800 text-left text-xs">
              <thead className="sticky top-0 bg-slate-900 text-[11px] font-medium uppercase tracking-wider text-slate-400">
                <tr>
                  <th className="px-4 py-3">Started</th>
                  <th className="px-4 py-3">Operation</th>
                  <th className="px-4 py-3">Status</th>
                  <th className="px-4 py-3">Target / Source</th>
                  <th className="px-4 py-3">Tables</th>
                  <th className="px-4 py-3">Size</th>
                  <th className="px-4 py-3">Duration</th>
                  <th className="px-4 py-3">Details</th>
                </tr>
              </thead>
              <tbody className="divide-y divide-slate-800/80">
                {restoreRuns.map((r) => (
                  <tr key={r.id} className="align-top hover:bg-slate-800/30">
                    <td className="whitespace-nowrap px-4 py-3 text-slate-300">
                      {formatTimestamp(r.startedAt)}
                    </td>
                    <td className="whitespace-nowrap px-4 py-3 font-medium text-sky-300">
                      {restoreOperationLabel(r.operation)}
                    </td>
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
                    <td className="max-w-xs px-4 py-3 font-mono text-[11px] text-slate-300">
                      <p className="truncate" title={r.targetLabel || r.sourceFilePath}>
                        {r.targetLabel || r.sourceFilePath}
                      </p>
                      {r.targetTransferMode ? (
                        <span className="text-slate-500">
                          {transferModeLabel(r.targetTransferMode)}
                        </span>
                      ) : null}
                    </td>
                    <td className="whitespace-nowrap px-4 py-3 font-mono text-slate-300">
                      {r.tablesCount}
                    </td>
                    <td className="whitespace-nowrap px-4 py-3 font-mono text-slate-300">
                      {r.bytesProcessed > 0 ? formatBytes(r.bytesProcessed) : '—'}
                    </td>
                    <td className="whitespace-nowrap px-4 py-3 font-mono text-slate-300">
                      {r.durationMs > 0 ? formatDuration(r.durationMs) : '—'}
                    </td>
                    <td className="max-w-xs px-4 py-3">
                      {r.errorMessage ? (
                        <p className="break-words text-rose-300">{r.errorMessage}</p>
                      ) : null}
                      {r.warnings?.length ? (
                        <p className="break-words text-amber-300">{r.warnings.join('; ')}</p>
                      ) : null}
                      {!r.errorMessage && !r.warnings?.length ? (
                        <span className="text-slate-500">—</span>
                      ) : null}
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          )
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
                {onVerify || onRestore ? <th className="px-4 py-3 text-right">Actions</th> : null}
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
                          title={`${prunedReasonLabel(r.prunedReason)} at ${formatTimestamp(r.prunedAt)}`}
                        >
                          <Trash2 className="h-3 w-3" />
                          {prunedReasonLabel(r.prunedReason)}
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
                  {onVerify || onRestore ? (
                    <td className="whitespace-nowrap px-4 py-3 text-right">
                      {r.status === 'success' && !r.prunedAt && r.filePath ? (
                        <div className="inline-flex items-center gap-1.5">
                          {onVerify ? (
                            <button
                              type="button"
                              onClick={() =>
                                onVerify({
                                  runId: r.id,
                                  profileId: r.profileId,
                                  filePath: r.filePath,
                                })
                              }
                              className="inline-flex items-center gap-1 rounded-md border border-emerald-500/40 bg-emerald-500/10 px-2 py-1 text-[11px] font-medium text-emerald-300 hover:bg-emerald-500/20"
                            >
                              <ShieldCheck className="h-3 w-3" />
                              Verify
                            </button>
                          ) : null}
                          {onRestore ? (
                            <button
                              type="button"
                              onClick={() =>
                                onRestore({
                                  runId: r.id,
                                  profileId: r.profileId,
                                  filePath: r.filePath,
                                })
                              }
                              className="inline-flex items-center gap-1 rounded-md border border-sky-500/40 bg-sky-500/10 px-2 py-1 text-[11px] font-medium text-sky-300 hover:bg-sky-500/20"
                            >
                              <RotateCcw className="h-3 w-3" />
                              Restore
                            </button>
                          ) : null}
                        </div>
                      ) : (
                        <span className="text-slate-600">—</span>
                      )}
                    </td>
                  ) : null}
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
