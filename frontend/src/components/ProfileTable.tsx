import {
  AlertTriangle,
  CheckCircle2,
  Clock,
  FolderOpen,
  History,
  Pause,
  Pencil,
  Play,
  Square,
  Trash2,
  XCircle,
} from 'lucide-react'
import { useState } from 'react'
import {
  formatBytes,
  formatRelativeTime,
  formatRetentionSummary,
  formatTimestamp,
  statusLabel,
  transferModeLabel,
} from '../lib/format'
import type { models, ProgressEvent } from '../lib/wails'
import { ProgressBar } from './ProgressBar'

type ProfileTableProps = {
  items: models.ProfileDashboardItem[]
  progressByProfile: Record<string, ProgressEvent | undefined>
  onRun: (profileId: string) => void
  onCancel: (profileId: string) => void
  onEdit: (profile: models.Profile) => void
  onHistory: (profile: models.Profile) => void
  onOpenFolder: (path: string) => void
  onToggleEnabled: (profile: models.Profile) => void
  onDelete: (profile: models.Profile) => void
  onNewProfile: () => void
}

function StatusBadge({ item }: { item: models.ProfileDashboardItem }) {
  if (item.isRunning) {
    return (
      <span className="inline-flex items-center gap-1 rounded-full bg-sky-500/15 px-2.5 py-0.5 text-xs font-medium text-sky-300 ring-1 ring-sky-500/30">
        <span className="h-1.5 w-1.5 animate-pulse rounded-full bg-sky-400" />
        Running
      </span>
    )
  }
  if (!item.profile.enabled) {
    return (
      <span className="inline-flex items-center gap-1 rounded-full bg-slate-700/50 px-2.5 py-0.5 text-xs font-medium text-slate-300">
        Paused
      </span>
    )
  }
  if (!item.lastRun) {
    return (
      <span className="inline-flex items-center gap-1 rounded-full bg-amber-500/15 px-2.5 py-0.5 text-xs font-medium text-amber-300 ring-1 ring-amber-500/30">
        <Clock className="h-3 w-3" />
        Never run
      </span>
    )
  }
  if (item.lastRun.status === 'success') {
    if (item.lastRun.warningMessage) {
      return (
        <span
          className="inline-flex items-center gap-1 rounded-full bg-amber-500/15 px-2.5 py-0.5 text-xs font-medium text-amber-300 ring-1 ring-amber-500/30"
          title={item.lastRun.warningMessage}
        >
          <AlertTriangle className="h-3 w-3" />
          Warning
        </span>
      )
    }
    return (
      <span className="inline-flex items-center gap-1 rounded-full bg-emerald-500/15 px-2.5 py-0.5 text-xs font-medium text-emerald-300 ring-1 ring-emerald-500/30">
        <CheckCircle2 className="h-3 w-3" />
        {item.lastRun.crcVerified ? 'Verified' : 'Success'}
      </span>
    )
  }
  return (
    <span
      className="inline-flex items-center gap-1 rounded-full bg-rose-500/15 px-2.5 py-0.5 text-xs font-medium text-rose-300 ring-1 ring-rose-500/30"
      title={item.lastRun.errorMessage}
    >
      <XCircle className="h-3 w-3" />
      {statusLabel(item.lastRun.status)}
    </span>
  )
}

export function ProfileTable({
  items,
  progressByProfile,
  onRun,
  onCancel,
  onEdit,
  onHistory,
  onOpenFolder,
  onToggleEnabled,
  onDelete,
  onNewProfile,
}: ProfileTableProps) {
  const [confirmDeleteId, setConfirmDeleteId] = useState<string | null>(null)

  const total = items.length
  const runningCount = items.filter((i) => i.isRunning).length
  const healthyCount = items.filter((i) => i.lastRun?.status === 'success').length
  const failingCount = items.filter(
    (i) =>
      i.lastRun &&
      ((i.lastRun.status !== 'success' && i.lastRun.status !== 'running') ||
        Boolean(i.lastRun.warningMessage)),
  ).length

  if (items.length === 0) {
    return (
      <div className="rounded-xl border border-dashed border-slate-700 bg-slate-900/50 p-12 text-center">
        <h2 className="text-lg font-semibold text-slate-100">No backup profiles yet</h2>
        <p className="mx-auto mt-2 max-w-md text-sm text-slate-400">
          Add your first WordPress or MySQL/MariaDB site to start streaming compressed,
          CRC32-verified backups to your local drive.
        </p>
        <button
          type="button"
          onClick={onNewProfile}
          className="mt-5 inline-flex items-center gap-2 rounded-lg bg-emerald-500 px-4 py-2 text-sm font-semibold text-slate-950 transition hover:bg-emerald-400"
        >
          Create First Profile
        </button>
      </div>
    )
  }

  return (
    <div className="space-y-4">
      <div className="grid grid-cols-2 gap-3 sm:grid-cols-4">
        <div className="rounded-xl border border-slate-800 bg-slate-900/70 p-4">
          <p className="text-xs font-medium uppercase tracking-wide text-slate-400">Profiles</p>
          <p className="mt-1 text-2xl font-semibold text-slate-100">{total}</p>
        </div>
        <div className="rounded-xl border border-slate-800 bg-slate-900/70 p-4">
          <p className="text-xs font-medium uppercase tracking-wide text-slate-400">Running</p>
          <p className="mt-1 text-2xl font-semibold text-sky-400">{runningCount}</p>
        </div>
        <div className="rounded-xl border border-slate-800 bg-slate-900/70 p-4">
          <p className="text-xs font-medium uppercase tracking-wide text-slate-400">Verified</p>
          <p className="mt-1 text-2xl font-semibold text-emerald-400">{healthyCount}</p>
        </div>
        <div className="rounded-xl border border-slate-800 bg-slate-900/70 p-4">
          <p className="text-xs font-medium uppercase tracking-wide text-slate-400">
            Needs Attention
          </p>
          <p className="mt-1 text-2xl font-semibold text-rose-400">{failingCount}</p>
        </div>
      </div>

      <div className="overflow-x-auto rounded-xl border border-slate-800 bg-slate-900/70">
        <table className="min-w-full divide-y divide-slate-800 text-left text-sm">
          <thead className="bg-slate-900 text-xs font-medium uppercase tracking-wider text-slate-400">
            <tr>
              <th className="px-4 py-3">Profile &amp; Database</th>
              <th className="px-4 py-3">Status</th>
              <th className="px-4 py-3">Mode</th>
              <th className="px-4 py-3">Retention</th>
              <th className="px-4 py-3">Last Run</th>
              <th className="px-4 py-3">Size</th>
              <th className="px-4 py-3">Next Run</th>
              <th className="px-4 py-3 text-right">Actions</th>
            </tr>
          </thead>
          <tbody className="divide-y divide-slate-800/80">
            {items.map((item) => {
              const p = item.profile
              const progress = progressByProfile[p.id]
              const confirming = confirmDeleteId === p.id
              return (
                <tr key={p.id} className="align-top transition hover:bg-slate-800/35">
                  <td className="px-4 py-3.5">
                    <div className="font-medium text-slate-100">{p.name}</div>
                    <div className="mt-0.5 font-mono text-xs text-slate-400">
                      {p.dbUser}@{p.dbHost}:{p.dbPort}/{p.dbName}
                    </div>
                    {item.isRunning ? <ProgressBar progress={progress} /> : null}
                  </td>
                  <td className="px-4 py-3.5">
                    <StatusBadge item={item} />
                  </td>
                  <td className="px-4 py-3.5">
                    <span className="rounded-md bg-slate-800 px-2 py-1 text-xs font-medium text-slate-300">
                      {transferModeLabel(p.transferMode)}
                    </span>
                  </td>
                  <td className="px-4 py-3.5">
                    <span
                      className={`inline-flex rounded-md px-2 py-1 text-xs font-medium ${
                        p.autoCleanup
                          ? 'bg-cyan-500/15 text-cyan-300 ring-1 ring-cyan-500/25'
                          : 'bg-slate-800 text-slate-400'
                      }`}
                    >
                      {formatRetentionSummary(p)}
                    </span>
                  </td>
                  <td className="px-4 py-3.5">
                    <div className="text-slate-200">
                      {item.lastRun ? formatRelativeTime(item.lastRun.startedAt) : '—'}
                    </div>
                    {item.lastRun ? (
                      <div className="mt-0.5 text-xs text-slate-500">
                        {formatTimestamp(item.lastRun.startedAt)}
                      </div>
                    ) : null}
                  </td>
                  <td className="px-4 py-3.5 font-mono text-xs text-slate-300">
                    {item.lastRun && item.lastRun.bytesWritten > 0 ? (
                      <span
                        className="inline-flex items-center gap-1"
                        title={item.lastRun.warningMessage || undefined}
                      >
                        {formatBytes(item.lastRun.bytesWritten)}
                        {item.lastRun.warningMessage ? (
                          <AlertTriangle className="h-3.5 w-3.5 text-amber-400" />
                        ) : null}
                      </span>
                    ) : (
                      '—'
                    )}
                  </td>
                  <td className="px-4 py-3.5">
                    {p.enabled && item.nextRun ? (
                      <>
                        <div className="text-slate-200">{formatRelativeTime(item.nextRun)}</div>
                        <div className="mt-0.5 font-mono text-[11px] text-slate-500">
                          {p.cronExpr}
                        </div>
                      </>
                    ) : (
                      <span className="text-xs text-slate-500">Manual only</span>
                    )}
                  </td>
                  <td className="px-4 py-3.5">
                    <div className="flex items-center justify-end gap-1">
                      {item.isRunning ? (
                        <button
                          type="button"
                          onClick={() => onCancel(p.id)}
                          title="Cancel Backup"
                          className="rounded-md bg-rose-500/20 p-1.5 text-rose-300 transition hover:bg-rose-500/30"
                        >
                          <Square className="h-4 w-4" />
                        </button>
                      ) : (
                        <button
                          type="button"
                          onClick={() => onRun(p.id)}
                          title="Run Backup Now"
                          className="rounded-md bg-emerald-500/15 p-1.5 text-emerald-300 transition hover:bg-emerald-500/25"
                        >
                          <Play className="h-4 w-4" />
                        </button>
                      )}
                      <button
                        type="button"
                        onClick={() => onToggleEnabled(p)}
                        title={p.enabled ? 'Pause Schedule' : 'Enable Schedule'}
                        className="rounded-md p-1.5 text-slate-300 transition hover:bg-slate-700"
                      >
                        {p.enabled ? <Pause className="h-4 w-4" /> : <Play className="h-4 w-4" />}
                      </button>
                      <button
                        type="button"
                        onClick={() => onEdit(p)}
                        title="Edit Profile"
                        className="rounded-md p-1.5 text-slate-300 transition hover:bg-slate-700"
                      >
                        <Pencil className="h-4 w-4" />
                      </button>
                      <button
                        type="button"
                        onClick={() => onHistory(p)}
                        title="Run History"
                        className="rounded-md p-1.5 text-slate-300 transition hover:bg-slate-700"
                      >
                        <History className="h-4 w-4" />
                      </button>
                      <button
                        type="button"
                        onClick={() => onOpenFolder(p.localDest)}
                        title="Open Backup Folder"
                        className="rounded-md p-1.5 text-slate-300 transition hover:bg-slate-700"
                      >
                        <FolderOpen className="h-4 w-4" />
                      </button>
                      {confirming ? (
                        <button
                          type="button"
                          onClick={() => {
                            setConfirmDeleteId(null)
                            onDelete(p)
                          }}
                          className="ml-1 rounded-md bg-rose-600 px-2 py-1 text-xs font-semibold text-white transition hover:bg-rose-500"
                        >
                          Confirm
                        </button>
                      ) : (
                        <button
                          type="button"
                          onClick={() => setConfirmDeleteId(p.id)}
                          title="Delete Profile"
                          className="rounded-md p-1.5 text-slate-400 transition hover:bg-rose-500/20 hover:text-rose-300"
                        >
                          <Trash2 className="h-4 w-4" />
                        </button>
                      )}
                    </div>
                  </td>
                </tr>
              )
            })}
          </tbody>
        </table>
      </div>
    </div>
  )
}
