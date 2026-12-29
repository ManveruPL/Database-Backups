import {
  AlertTriangle,
  ArrowRight,
  CheckCircle2,
  ChevronDown,
  ChevronRight,
  Container,
  Database,
  Loader2,
  ShieldCheck,
  X,
  XCircle,
} from 'lucide-react'
import { useEffect, useState } from 'react'
import { formatBytes, formatDuration } from '../lib/format'
import { api, models, type RestoreProgressEvent } from '../lib/wails'
import { ProgressBar } from './ProgressBar'

export type BackupSourceRef = {
  runId?: string
  profileId?: string
  filePath: string
}

type BackupVerifyModalProps = {
  source: BackupSourceRef
  profiles: models.Profile[]
  onClose: () => void
  onOpenRestore: (source: BackupSourceRef, inspectResult: models.BackupInspectResult | null) => void
}

const DOCKER_IMAGES = ['mysql:8.0', 'mysql:8.4', 'mariadb:10.11', 'mariadb:11.4']

export function BackupVerifyModal({
  source,
  profiles,
  onClose,
  onOpenRestore,
}: BackupVerifyModalProps) {
  const [inspecting, setInspecting] = useState(true)
  const [inspectResult, setInspectResult] = useState<models.BackupInspectResult | null>(null)
  const [inspectError, setInspectError] = useState('')
  const [showTables, setShowTables] = useState(false)

  const [sandboxMode, setSandboxMode] = useState<'profile' | 'docker'>(
    profiles.length > 0 ? 'profile' : 'docker',
  )
  const [sandboxProfileId, setSandboxProfileId] = useState(
    source.profileId || profiles[0]?.id || '',
  )
  const [dockerImage, setDockerImage] = useState('mysql:8.0')
  const [keepTestDb, setKeepTestDb] = useState(false)

  const [activeRestoreId, setActiveRestoreId] = useState('')
  const [progress, setProgress] = useState<RestoreProgressEvent | null>(null)
  const [testResult, setTestResult] = useState<models.RestoreRun | null>(null)
  const [testError, setTestError] = useState('')

  useEffect(() => {
    let cancelled = false
    api
      .inspectBackup(source.runId ?? '', source.filePath)
      .then((res) => {
        if (!cancelled) setInspectResult(res)
      })
      .catch((err) => {
        if (!cancelled) setInspectError(err instanceof Error ? err.message : String(err))
      })
      .finally(() => {
        if (!cancelled) setInspecting(false)
      })
    return () => {
      cancelled = true
    }
  }, [source.filePath, source.runId])

  useEffect(() => {
    if (!activeRestoreId) return
    const offProgress = api.onRestoreProgress((ev) => {
      if (ev.restoreId === activeRestoreId) setProgress(ev)
    })
    const offCompleted = api.onRestoreCompleted((run) => {
      if (run.id === activeRestoreId) {
        setActiveRestoreId('')
        setProgress(null)
        setTestResult(run)
        if (run.status !== 'success') {
          setTestError(run.errorMessage || `Test restore ${run.status}`)
        }
      }
    })
    return () => {
      offProgress()
      offCompleted()
    }
  }, [activeRestoreId])

  const handleRunSandbox = async () => {
    setTestError('')
    setTestResult(null)
    setProgress(null)
    try {
      const req = models.RestoreRequest.createFrom({
        sourceRunId: source.runId ?? '',
        sourceFilePath: source.filePath,
        target:
          sandboxMode === 'profile'
            ? { mode: 'profile', profileId: sandboxProfileId }
            : { mode: 'custom' },
        targetSecrets: {},
        options: {
          keepTestDb,
          dockerImage: sandboxMode === 'docker' ? dockerImage.trim() || 'mysql:8.0' : '',
        },
      })
      const id = await api.startTestRestore(req)
      setActiveRestoreId(id)
    } catch (err) {
      setTestError(err instanceof Error ? err.message : String(err))
    }
  }

  const handleCancelSandbox = async () => {
    if (!activeRestoreId) return
    try {
      await api.cancelRestore(activeRestoreId)
    } catch {
      // Ignore cancel error if already finished.
    }
  }

  const canRunSandbox =
    Boolean(inspectResult?.valid) &&
    !activeRestoreId &&
    (sandboxMode === 'docker' ? dockerImage.trim().length > 0 : Boolean(sandboxProfileId))

  return (
    <div className="fixed inset-0 z-50 flex items-start justify-center overflow-y-auto bg-slate-950/80 p-4 backdrop-blur-sm sm:p-8">
      <div className="w-full max-w-3xl rounded-2xl border border-slate-800 bg-slate-900 shadow-2xl">
        <div className="flex items-center justify-between border-b border-slate-800 px-6 py-4">
          <div className="min-w-0">
            <h2 className="flex items-center gap-2 text-lg font-semibold text-slate-100">
              <ShieldCheck className="h-5 w-5 text-emerald-400" />
              Verify Backup
            </h2>
            <p className="truncate font-mono text-xs text-slate-400" title={source.filePath}>
              {source.filePath}
            </p>
          </div>
          <button
            type="button"
            aria-label="Close verify modal"
            onClick={onClose}
            className="ml-3 rounded-lg p-1.5 text-slate-400 transition hover:bg-slate-800 hover:text-slate-100"
          >
            <X className="h-5 w-5" />
          </button>
        </div>

        <div className="space-y-5 p-6">
          {/* Level 1 */}
          <section className="space-y-3 rounded-xl border border-slate-800 bg-slate-950/50 p-4">
            <div className="flex items-center justify-between">
              <h3 className="text-xs font-semibold uppercase tracking-wider text-sky-400">
                Level 1 — Offline Deep Verification
              </h3>
              {inspecting ? (
                <span className="inline-flex items-center gap-1.5 text-xs text-slate-400">
                  <Loader2 className="h-3.5 w-3.5 animate-spin" />
                  Scanning…
                </span>
              ) : inspectResult?.valid ? (
                <span className="inline-flex items-center gap-1 rounded-full bg-emerald-500/15 px-2.5 py-0.5 text-xs font-medium text-emerald-300">
                  <CheckCircle2 className="h-3.5 w-3.5" />
                  Valid Dump
                </span>
              ) : (
                <span className="inline-flex items-center gap-1 rounded-full bg-rose-500/15 px-2.5 py-0.5 text-xs font-medium text-rose-300">
                  <XCircle className="h-3.5 w-3.5" />
                  Invalid / Error
                </span>
              )}
            </div>

            {inspectError ? (
              <div className="rounded-lg border border-rose-500/40 bg-rose-950/40 px-3 py-2 text-xs text-rose-200">
                {inspectError}
              </div>
            ) : null}

            {inspectResult ? (
              <div className="space-y-3">
                {inspectResult.error ? (
                  <div className="rounded-lg border border-rose-500/40 bg-rose-950/40 px-3 py-2 text-xs text-rose-200">
                    {inspectResult.error}
                  </div>
                ) : null}

                <div className="grid grid-cols-2 gap-3 text-xs sm:grid-cols-4">
                  <div className="rounded-lg border border-slate-800 bg-slate-900 px-3 py-2">
                    <div className="text-[11px] text-slate-400">Format</div>
                    <div className="mt-0.5 font-medium text-slate-100">
                      {inspectResult.isGzip ? 'gzip (.sql.gz)' : 'Plain SQL (.sql)'}
                    </div>
                  </div>
                  <div className="rounded-lg border border-slate-800 bg-slate-900 px-3 py-2">
                    <div className="text-[11px] text-slate-400">Size</div>
                    <div className="mt-0.5 font-mono text-slate-100">
                      {inspectResult.isGzip
                        ? `${formatBytes(inspectResult.compressedBytes)} → ${formatBytes(inspectResult.uncompressedBytes)}`
                        : formatBytes(inspectResult.uncompressedBytes)}
                    </div>
                  </div>
                  <div className="rounded-lg border border-slate-800 bg-slate-900 px-3 py-2">
                    <div className="text-[11px] text-slate-400">Source DB</div>
                    <div className="mt-0.5 truncate font-mono text-slate-100">
                      {inspectResult.sourceDbName || '—'}
                    </div>
                  </div>
                  <div className="rounded-lg border border-slate-800 bg-slate-900 px-3 py-2">
                    <div className="text-[11px] text-slate-400">Completion Trailer</div>
                    <div className="mt-0.5 font-medium text-slate-100">
                      {inspectResult.trailerFound ? 'Found' : 'Missing'}
                    </div>
                  </div>
                </div>

                {inspectResult.sourceHeader ? (
                  <p className="font-mono text-[11px] text-slate-400">
                    {inspectResult.sourceHeader}
                  </p>
                ) : null}

                <div className="flex flex-wrap gap-2 text-xs">
                  <span className="rounded-md bg-slate-800 px-2.5 py-1 text-slate-200">
                    Tables: <strong>{inspectResult.tableCount}</strong>
                  </span>
                  <span className="rounded-md bg-slate-800 px-2.5 py-1 text-slate-200">
                    INSERTs: <strong>{inspectResult.insertCount}</strong>
                  </span>
                  <span className="rounded-md bg-slate-800 px-2.5 py-1 text-slate-200">
                    Views: <strong>{inspectResult.viewCount}</strong>
                  </span>
                  <span className="rounded-md bg-slate-800 px-2.5 py-1 text-slate-200">
                    Triggers: <strong>{inspectResult.triggerCount}</strong>
                  </span>
                  <span className="rounded-md bg-slate-800 px-2.5 py-1 text-slate-200">
                    Routines: <strong>{inspectResult.routineCount}</strong>
                  </span>
                </div>

                {inspectResult.tables && inspectResult.tables.length > 0 ? (
                  <div>
                    <button
                      type="button"
                      onClick={() => setShowTables((v) => !v)}
                      className="inline-flex items-center gap-1 text-xs font-medium text-sky-400 hover:text-sky-300"
                    >
                      {showTables ? (
                        <ChevronDown className="h-3.5 w-3.5" />
                      ) : (
                        <ChevronRight className="h-3.5 w-3.5" />
                      )}
                      {showTables ? 'Hide' : 'Show'} detected tables ({inspectResult.tableCount})
                    </button>
                    {showTables ? (
                      <div className="mt-2 max-h-36 overflow-y-auto rounded-lg border border-slate-800 bg-slate-900 p-2.5 font-mono text-[11px] text-slate-300">
                        {inspectResult.tables.join(', ')}
                      </div>
                    ) : null}
                  </div>
                ) : null}

                {inspectResult.warnings && inspectResult.warnings.length > 0 ? (
                  <div className="space-y-1.5 rounded-lg border border-amber-500/30 bg-amber-950/30 p-3 text-xs text-amber-200">
                    {inspectResult.warnings.map((w) => (
                      <p key={w} className="flex items-start gap-2">
                        <AlertTriangle className="mt-0.5 h-3.5 w-3.5 shrink-0 text-amber-400" />
                        <span>{w}</span>
                      </p>
                    ))}
                  </div>
                ) : null}
              </div>
            ) : null}
          </section>

          {/* Level 2 */}
          <section className="space-y-3 rounded-xl border border-slate-800 bg-slate-950/50 p-4">
            <h3 className="text-xs font-semibold uppercase tracking-wider text-emerald-400">
              Level 2 — Live Sandbox Test-Restore
            </h3>
            <p className="text-xs text-slate-400">
              Imports the dump into an isolated temporary database or ephemeral local Docker
              container, verifies imported tables, and removes the sandbox automatically.
            </p>

            <div className="grid gap-3 sm:grid-cols-2">
              <button
                type="button"
                onClick={() => setSandboxMode('profile')}
                disabled={profiles.length === 0}
                className={`flex items-center gap-2.5 rounded-lg border px-3 py-2.5 text-left text-xs transition ${
                  sandboxMode === 'profile'
                    ? 'border-emerald-500/60 bg-emerald-500/10 text-emerald-100'
                    : 'border-slate-800 bg-slate-900 text-slate-300 hover:border-slate-700'
                } disabled:opacity-40`}
              >
                <Database className="h-4 w-4 shrink-0" />
                <div>
                  <div className="font-medium">Saved Profile Temp DB</div>
                  <div className="text-[11px] text-slate-400">
                    Uses netivo_test_&lt;id&gt; on target server
                  </div>
                </div>
              </button>
              <button
                type="button"
                onClick={() => setSandboxMode('docker')}
                className={`flex items-center gap-2.5 rounded-lg border px-3 py-2.5 text-left text-xs transition ${
                  sandboxMode === 'docker'
                    ? 'border-emerald-500/60 bg-emerald-500/10 text-emerald-100'
                    : 'border-slate-800 bg-slate-900 text-slate-300 hover:border-slate-700'
                }`}
              >
                <Container className="h-4 w-4 shrink-0" />
                <div>
                  <div className="font-medium">Local Docker Container</div>
                  <div className="text-[11px] text-slate-400">
                    Zero risk to any remote database server
                  </div>
                </div>
              </button>
            </div>

            {sandboxMode === 'profile' ? (
              <div>
                <label
                  htmlFor="bv-profile"
                  className="mb-1 block text-xs font-medium text-slate-300"
                >
                  Target Profile (must have CREATE/DROP DATABASE privilege)
                </label>
                <select
                  id="bv-profile"
                  value={sandboxProfileId}
                  onChange={(e) => setSandboxProfileId(e.target.value)}
                  className="w-full rounded-lg border border-slate-700 bg-slate-950 px-3 py-2 text-xs text-slate-100 outline-none focus:border-emerald-500"
                >
                  {profiles.map((p) => (
                    <option key={p.id} value={p.id}>
                      {p.name} ({p.dbUser}@{p.dbHost}:{p.dbPort})
                    </option>
                  ))}
                </select>
              </div>
            ) : (
              <div>
                <label
                  htmlFor="bv-docker-img"
                  className="mb-1 block text-xs font-medium text-slate-300"
                >
                  Docker Image
                </label>
                <div className="flex gap-2">
                  <input
                    id="bv-docker-img"
                    list="bv-docker-images"
                    type="text"
                    value={dockerImage}
                    onChange={(e) => setDockerImage(e.target.value)}
                    placeholder="mysql:8.0"
                    className="flex-1 rounded-lg border border-slate-700 bg-slate-950 px-3 py-2 font-mono text-xs text-slate-100 outline-none focus:border-emerald-500"
                  />
                  <datalist id="bv-docker-images">
                    {DOCKER_IMAGES.map((img) => (
                      <option key={img} value={img} />
                    ))}
                  </datalist>
                </div>
              </div>
            )}

            <div className="flex flex-wrap items-center justify-between gap-3">
              <label className="flex items-center gap-2 text-xs text-slate-300">
                <input
                  type="checkbox"
                  checked={keepTestDb}
                  onChange={(e) => setKeepTestDb(e.target.checked)}
                />
                Keep test DB / container for manual inspection
              </label>

              {activeRestoreId ? (
                <button
                  type="button"
                  onClick={handleCancelSandbox}
                  className="rounded-lg border border-rose-500/50 bg-rose-500/10 px-3.5 py-1.5 text-xs font-medium text-rose-200 hover:bg-rose-500/20"
                >
                  Cancel Test
                </button>
              ) : (
                <button
                  type="button"
                  disabled={!canRunSandbox}
                  onClick={handleRunSandbox}
                  className="inline-flex items-center gap-1.5 rounded-lg bg-emerald-500 px-3.5 py-1.5 text-xs font-semibold text-slate-950 transition hover:bg-emerald-400 disabled:opacity-40"
                >
                  <ShieldCheck className="h-3.5 w-3.5" />
                  Run Test Restore
                </button>
              )}
            </div>

            {activeRestoreId && progress ? (
              <ProgressBar
                progress={{
                  runId: progress.restoreId,
                  profileId: '',
                  stage: progress.stage,
                  bytesWritten: progress.bytesProcessed,
                  totalBytes: progress.totalBytes,
                  bytesPerSecond: progress.bytesPerSecond,
                  message: progress.message,
                }}
              />
            ) : null}

            {testError ? (
              <div className="rounded-lg border border-rose-500/40 bg-rose-950/40 px-3 py-2 text-xs text-rose-200">
                {testError}
              </div>
            ) : null}

            {testResult && testResult.status === 'success' ? (
              <div className="space-y-1 rounded-lg border border-emerald-500/40 bg-emerald-950/30 px-3 py-2.5 text-xs text-emerald-200">
                <p className="flex items-center gap-1.5 font-medium">
                  <CheckCircle2 className="h-4 w-4 text-emerald-400" />
                  Sandbox test-restore passed — {testResult.tablesCount} table(s) verified in{' '}
                  {formatDuration(testResult.durationMs)}.
                </p>
                {testResult.warnings?.map((w) => (
                  <p key={w} className="pl-5 text-amber-200">
                    {w}
                  </p>
                ))}
              </div>
            ) : null}
          </section>
        </div>

        <div className="flex items-center justify-between border-t border-slate-800 px-6 py-4">
          <button
            type="button"
            onClick={onClose}
            className="rounded-lg border border-slate-700 px-4 py-1.5 text-xs font-medium text-slate-300 hover:bg-slate-800"
          >
            Close
          </button>
          <button
            type="button"
            onClick={() => onOpenRestore(source, inspectResult)}
            className="inline-flex items-center gap-1.5 rounded-lg bg-sky-500 px-4 py-1.5 text-xs font-semibold text-slate-950 transition hover:bg-sky-400"
          >
            Restore This Backup
            <ArrowRight className="h-3.5 w-3.5" />
          </button>
        </div>
      </div>
    </div>
  )
}
