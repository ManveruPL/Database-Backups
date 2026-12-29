import {
  AlertTriangle,
  ArrowLeft,
  ArrowRight,
  CheckCircle2,
  Loader2,
  PlugZap,
  RotateCcw,
  ShieldAlert,
  X,
  XCircle,
} from 'lucide-react'
import { useEffect, useMemo, useRef, useState } from 'react'
import { formatBytes, formatDuration } from '../lib/format'
import { api, models, type RestoreProgressEvent } from '../lib/wails'
import type { BackupSourceRef } from './BackupVerifyModal'
import { ProgressBar } from './ProgressBar'
import { type CustomTargetState, RestoreTargetSection } from './RestoreTargetSection'

function buildTargetLabelSummary(
  targetMode: 'original' | 'profile' | 'custom',
  originalProfile: models.Profile | undefined,
  selectedProfile: models.Profile | undefined,
  custom: CustomTargetState,
): { dbName: string; label: string; isSavedProfile: boolean } {
  if (targetMode === 'original' && originalProfile) {
    return {
      dbName: originalProfile.dbName,
      label: `${originalProfile.name} (${originalProfile.dbUser}@${originalProfile.dbHost}:${originalProfile.dbPort}/${originalProfile.dbName})`,
      isSavedProfile: true,
    }
  }
  if (targetMode === 'profile' && selectedProfile) {
    return {
      dbName: selectedProfile.dbName,
      label: `${selectedProfile.name} (${selectedProfile.dbUser}@${selectedProfile.dbHost}:${selectedProfile.dbPort}/${selectedProfile.dbName})`,
      isSavedProfile: true,
    }
  }
  return {
    dbName: custom.dbName.trim(),
    label: `${custom.dbUser || '?'}@${custom.dbHost || '127.0.0.1'}:${custom.dbPort}/${custom.dbName || '?'} (via ${custom.transferMode})`,
    isSavedProfile: false,
  }
}

type RestoreWizardModalProps = {
  source: BackupSourceRef
  initialInspect?: models.BackupInspectResult | null
  profiles: models.Profile[]
  onClose: () => void
  onCompleted?: (run: models.RestoreRun) => void
}

const DEFAULT_CUSTOM_TARGET: CustomTargetState = {
  transferMode: 'ssh_stream',
  dbHost: '127.0.0.1',
  dbPort: 3306,
  dbName: '',
  dbUser: '',
  dbPassword: '',
  sshHost: '',
  sshPort: 22,
  sshUser: '',
  sshAuthType: 'password',
  sshPassword: '',
  sshKeyPath: '',
  sshKeyPassphrase: '',
  sshRemoteTmp: '',
}

export function RestoreWizardModal({
  source,
  initialInspect = null,
  profiles,
  onClose,
  onCompleted,
}: RestoreWizardModalProps) {
  const originalProfile = useMemo(
    () => profiles.find((p) => p.id === source.profileId),
    [profiles, source.profileId],
  )

  const [step, setStep] = useState<1 | 2 | 3>(1)
  const [inspecting, setInspecting] = useState(!initialInspect)
  const [inspectResult, setInspectResult] = useState<models.BackupInspectResult | null>(
    initialInspect,
  )
  const [inspectError, setInspectError] = useState('')
  const [overrideInvalid, setOverrideInvalid] = useState(false)

  const [targetMode, setTargetMode] = useState<'original' | 'profile' | 'custom'>(
    originalProfile ? 'original' : profiles.length > 0 ? 'profile' : 'custom',
  )
  const [selectedProfileId, setSelectedProfileId] = useState(
    originalProfile?.id || profiles[0]?.id || '',
  )
  const [custom, setCustom] = useState<CustomTargetState>(DEFAULT_CUSTOM_TARGET)
  const [checkingTarget, setCheckingTarget] = useState(false)
  const [targetCheck, setTargetCheck] = useState<models.RestoreTargetCheckResult | null>(null)
  const [targetCheckError, setTargetCheckError] = useState('')

  const [stripDefiner, setStripDefiner] = useState(false)
  const [stripSandbox, setStripSandbox] = useState(false)
  const [stripGtid, setStripGtid] = useState(false)
  const [createDbIfMissing, setCreateDbIfMissing] = useState(false)
  const [dropExistingTables, setDropExistingTables] = useState(false)
  const [takeSafetyBackup, setTakeSafetyBackup] = useState(Boolean(originalProfile))
  const [confirmDbName, setConfirmDbName] = useState('')
  const defaultsAppliedRef = useRef(false)

  const [activeRestoreId, setActiveRestoreId] = useState('')
  const [progress, setProgress] = useState<RestoreProgressEvent | null>(null)
  const [result, setResult] = useState<models.RestoreRun | null>(null)
  const [runError, setRunError] = useState('')

  const selectedProfile = useMemo(
    () => profiles.find((p) => p.id === selectedProfileId),
    [profiles, selectedProfileId],
  )
  const targetSummary = useMemo(
    () => buildTargetLabelSummary(targetMode, originalProfile, selectedProfile, custom),
    [targetMode, originalProfile, selectedProfile, custom],
  )

  useEffect(() => {
    if (initialInspect) return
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
  }, [initialInspect, source.filePath, source.runId])

  useEffect(() => {
    if (!activeRestoreId) return
    const offProgress = api.onRestoreProgress((ev) => {
      if (ev.restoreId === activeRestoreId) setProgress(ev)
    })
    const offCompleted = api.onRestoreCompleted((run) => {
      if (run.id === activeRestoreId) {
        setActiveRestoreId('')
        setProgress(null)
        setResult(run)
        if (run.status !== 'success') {
          setRunError(run.errorMessage || `Restore ${run.status}`)
        }
        onCompleted?.(run)
      }
    })
    return () => {
      offProgress()
      offCompleted()
    }
  }, [activeRestoreId, onCompleted])

  const buildRequest = (includeConfirm: boolean) => {
    const target =
      targetMode === 'original'
        ? { mode: 'original', profileId: originalProfile?.id ?? '' }
        : targetMode === 'profile'
          ? { mode: 'profile', profileId: selectedProfileId }
          : {
              mode: 'custom',
              transferMode: custom.transferMode,
              dbHost: custom.dbHost.trim(),
              dbPort: custom.dbPort,
              dbName: custom.dbName.trim(),
              dbUser: custom.dbUser.trim(),
              sshHost: custom.sshHost.trim(),
              sshPort: custom.sshPort,
              sshUser: custom.sshUser.trim(),
              sshAuthType: custom.sshAuthType,
              sshKeyPath: custom.sshKeyPath.trim(),
              sshRemoteTmp: custom.sshRemoteTmp.trim(),
            }
    const targetSecrets =
      targetMode === 'custom'
        ? {
            dbPassword: custom.dbPassword,
            sshPassword: custom.sshPassword,
            sshKeyPassphrase: custom.sshKeyPassphrase,
          }
        : {}
    return models.RestoreRequest.createFrom({
      sourceRunId: source.runId ?? '',
      sourceFilePath: source.filePath,
      target,
      targetSecrets,
      options: {
        transferMode: targetMode === 'custom' ? custom.transferMode : '',
        stripDefiner,
        stripMariadbSandbox: stripSandbox,
        stripGtid,
        createDbIfMissing,
        dropExistingTables,
        takeSafetyBackup: targetSummary.isSavedProfile && takeSafetyBackup,
        force: overrideInvalid,
        confirmDbName: includeConfirm ? confirmDbName.trim() : '',
      },
    })
  }

  const handleTestTarget = async () => {
    setCheckingTarget(true)
    setTargetCheck(null)
    setTargetCheckError('')
    try {
      const res = await api.testRestoreTarget(buildRequest(false))
      setTargetCheck(res)
    } catch (err) {
      setTargetCheckError(err instanceof Error ? err.message : String(err))
    } finally {
      setCheckingTarget(false)
    }
  }

  const applyStep3Defaults = () => {
    if (defaultsAppliedRef.current) return
    const isCrossServer = targetMode !== 'original'
    setStripDefiner(Boolean(inspectResult?.hasDefiner || isCrossServer))
    setStripSandbox(Boolean(inspectResult?.hasMariadbSandbox && !targetCheck?.isMariadb))
    setStripGtid(Boolean(inspectResult?.hasGtidPurged))
    if (targetCheck && !targetCheck.targetExists) {
      setCreateDbIfMissing(true)
    }
    if (targetSummary.isSavedProfile && (!targetCheck || targetCheck.existingTables > 0)) {
      setTakeSafetyBackup(true)
    } else if (!targetSummary.isSavedProfile) {
      setTakeSafetyBackup(false)
    }
    defaultsAppliedRef.current = true
  }

  const handleStartRestore = async () => {
    setRunError('')
    setResult(null)
    setProgress(null)
    try {
      const id = await api.startRestore(buildRequest(true))
      setActiveRestoreId(id)
    } catch (err) {
      setRunError(err instanceof Error ? err.message : String(err))
    }
  }

  const handleCancelRestore = async () => {
    if (!activeRestoreId) return
    try {
      await api.cancelRestore(activeRestoreId)
    } catch {
      // Already finished.
    }
  }

  const handlePickKey = async () => {
    try {
      const picked = await api.pickFile('Select SSH Private Key')
      if (picked) setCustom((prev) => ({ ...prev, sshKeyPath: picked }))
    } catch (err) {
      setTargetCheckError(err instanceof Error ? err.message : String(err))
    }
  }

  const canLeaveStep1 = !inspecting && (Boolean(inspectResult?.valid) || overrideInvalid)
  const canLeaveStep2 =
    (targetMode === 'original' && Boolean(originalProfile)) ||
    (targetMode === 'profile' && Boolean(selectedProfile)) ||
    (targetMode === 'custom' &&
      custom.dbName.trim().length > 0 &&
      custom.dbUser.trim().length > 0 &&
      (custom.transferMode === 'direct' ||
        (custom.sshHost.trim().length > 0 && custom.sshUser.trim().length > 0)))
  const confirmMatches =
    targetSummary.dbName.length > 0 && confirmDbName.trim() === targetSummary.dbName

  return (
    <div className="fixed inset-0 z-50 flex items-start justify-center overflow-y-auto bg-slate-950/85 p-4 backdrop-blur-sm sm:p-8">
      <div className="w-full max-w-3xl rounded-2xl border border-slate-800 bg-slate-900 shadow-2xl">
        <div className="flex items-center justify-between border-b border-slate-800 px-6 py-4">
          <div className="min-w-0">
            <h2 className="flex items-center gap-2 text-lg font-semibold text-slate-100">
              <RotateCcw className="h-5 w-5 text-sky-400" />
              Restore Backup Wizard
            </h2>
            <p className="truncate font-mono text-xs text-slate-400" title={source.filePath}>
              {source.filePath}
            </p>
          </div>
          <button
            type="button"
            aria-label="Close restore wizard"
            disabled={Boolean(activeRestoreId)}
            onClick={onClose}
            className="ml-3 rounded-lg p-1.5 text-slate-400 transition hover:bg-slate-800 hover:text-slate-100 disabled:opacity-40"
          >
            <X className="h-5 w-5" />
          </button>
        </div>

        {/* Stepper */}
        <div className="grid grid-cols-3 border-b border-slate-800 bg-slate-950/40 text-xs">
          {[
            { num: 1, label: '1. Source & Verify' },
            { num: 2, label: '2. Target Server' },
            { num: 3, label: '3. Safeguards & Run' },
          ].map((item) => (
            <div
              key={item.num}
              className={`border-b-2 px-4 py-2.5 text-center font-medium transition ${
                step === item.num
                  ? 'border-sky-400 text-sky-300'
                  : step > item.num
                    ? 'border-emerald-500/50 text-emerald-300'
                    : 'border-transparent text-slate-500'
              }`}
            >
              {item.label}
            </div>
          ))}
        </div>

        <div className="space-y-4 p-6">
          {/* STEP 1 */}
          {step === 1 ? (
            <div className="space-y-4">
              {inspecting ? (
                <div className="flex items-center justify-center gap-2 rounded-xl border border-slate-800 bg-slate-950/50 p-8 text-sm text-slate-300">
                  <Loader2 className="h-4 w-4 animate-spin text-sky-400" />
                  Verifying backup integrity and SQL structure…
                </div>
              ) : inspectError ? (
                <div className="rounded-xl border border-rose-500/40 bg-rose-950/40 p-4 text-xs text-rose-200">
                  {inspectError}
                </div>
              ) : inspectResult ? (
                <div className="space-y-3 rounded-xl border border-slate-800 bg-slate-950/50 p-4 text-xs">
                  <div className="flex items-center justify-between">
                    <span className="font-semibold text-slate-200">Offline Inspection Result</span>
                    {inspectResult.valid ? (
                      <span className="inline-flex items-center gap-1 rounded-full bg-emerald-500/15 px-2.5 py-0.5 font-medium text-emerald-300">
                        <CheckCircle2 className="h-3.5 w-3.5" />
                        Valid
                      </span>
                    ) : (
                      <span className="inline-flex items-center gap-1 rounded-full bg-rose-500/15 px-2.5 py-0.5 font-medium text-rose-300">
                        <XCircle className="h-3.5 w-3.5" />
                        Invalid
                      </span>
                    )}
                  </div>
                  {inspectResult.error ? (
                    <p className="rounded-lg border border-rose-500/40 bg-rose-950/40 px-3 py-2 text-rose-200">
                      {inspectResult.error}
                    </p>
                  ) : null}
                  <div className="flex flex-wrap gap-3 text-slate-300">
                    <span>
                      Size:{' '}
                      <strong className="font-mono">
                        {formatBytes(
                          inspectResult.compressedBytes || inspectResult.uncompressedBytes,
                        )}
                      </strong>
                    </span>
                    <span>
                      Tables: <strong>{inspectResult.tableCount}</strong>
                    </span>
                    <span>
                      Views: <strong>{inspectResult.viewCount}</strong>
                    </span>
                    <span>
                      Triggers: <strong>{inspectResult.triggerCount}</strong>
                    </span>
                    <span>
                      Routines: <strong>{inspectResult.routineCount}</strong>
                    </span>
                  </div>
                  {inspectResult.sourceDbName ? (
                    <p className="text-slate-400">
                      Source DB:{' '}
                      <span className="font-mono text-slate-200">{inspectResult.sourceDbName}</span>
                    </p>
                  ) : null}
                  {inspectResult.warnings?.length ? (
                    <div className="space-y-1 rounded-lg border border-amber-500/30 bg-amber-950/30 p-3 text-amber-200">
                      {inspectResult.warnings.map((w) => (
                        <p key={w} className="flex items-start gap-2">
                          <AlertTriangle className="mt-0.5 h-3.5 w-3.5 shrink-0 text-amber-400" />
                          <span>{w}</span>
                        </p>
                      ))}
                    </div>
                  ) : null}
                  {!inspectResult.valid ? (
                    <label className="flex items-center gap-2 pt-1 text-rose-300">
                      <input
                        type="checkbox"
                        checked={overrideInvalid}
                        onChange={(e) => setOverrideInvalid(e.target.checked)}
                      />
                      I understand this file failed integrity verification — continue anyway
                    </label>
                  ) : null}
                </div>
              ) : null}
            </div>
          ) : null}

          {/* STEP 2 */}
          {step === 2 ? (
            <div className="space-y-4">
              <div className="grid gap-2.5 sm:grid-cols-3">
                <button
                  type="button"
                  disabled={!originalProfile}
                  onClick={() => {
                    setTargetMode('original')
                    setTargetCheck(null)
                    defaultsAppliedRef.current = false
                  }}
                  className={`rounded-lg border px-3 py-2.5 text-left text-xs transition ${
                    targetMode === 'original'
                      ? 'border-sky-500/60 bg-sky-500/10 text-sky-100'
                      : 'border-slate-800 bg-slate-950/40 text-slate-300 hover:border-slate-700'
                  } disabled:opacity-40`}
                >
                  <div className="font-semibold">Original Profile</div>
                  <div className="truncate text-[11px] text-slate-400">
                    {originalProfile ? originalProfile.name : 'Not linked to a profile'}
                  </div>
                </button>
                <button
                  type="button"
                  disabled={profiles.length === 0}
                  onClick={() => {
                    setTargetMode('profile')
                    setTargetCheck(null)
                    defaultsAppliedRef.current = false
                  }}
                  className={`rounded-lg border px-3 py-2.5 text-left text-xs transition ${
                    targetMode === 'profile'
                      ? 'border-sky-500/60 bg-sky-500/10 text-sky-100'
                      : 'border-slate-800 bg-slate-950/40 text-slate-300 hover:border-slate-700'
                  } disabled:opacity-40`}
                >
                  <div className="font-semibold">Saved Profile</div>
                  <div className="text-[11px] text-slate-400">Staging / another server</div>
                </button>
                <button
                  type="button"
                  onClick={() => {
                    setTargetMode('custom')
                    setTargetCheck(null)
                    defaultsAppliedRef.current = false
                  }}
                  className={`rounded-lg border px-3 py-2.5 text-left text-xs transition ${
                    targetMode === 'custom'
                      ? 'border-sky-500/60 bg-sky-500/10 text-sky-100'
                      : 'border-slate-800 bg-slate-950/40 text-slate-300 hover:border-slate-700'
                  }`}
                >
                  <div className="font-semibold">Custom Server</div>
                  <div className="text-[11px] text-slate-400">Ad-hoc (not saved to DB)</div>
                </button>
              </div>

              {targetMode === 'profile' ? (
                <div>
                  <label
                    htmlFor="rw-profile"
                    className="mb-1 block text-xs font-medium text-slate-300"
                  >
                    Select Target Profile
                  </label>
                  <select
                    id="rw-profile"
                    value={selectedProfileId}
                    onChange={(e) => {
                      setSelectedProfileId(e.target.value)
                      setTargetCheck(null)
                      defaultsAppliedRef.current = false
                    }}
                    className="w-full rounded-lg border border-slate-700 bg-slate-950 px-3 py-2 text-xs text-slate-100 outline-none focus:border-sky-500"
                  >
                    {profiles.map((p) => (
                      <option key={p.id} value={p.id}>
                        {p.name} — {p.dbUser}@{p.dbHost}:{p.dbPort}/{p.dbName}
                      </option>
                    ))}
                  </select>
                </div>
              ) : null}

              {targetMode === 'custom' ? (
                <RestoreTargetSection
                  custom={custom}
                  onChange={(k, v) => {
                    setCustom((prev) => ({ ...prev, [k]: v }))
                    setTargetCheck(null)
                    defaultsAppliedRef.current = false
                  }}
                  onPickKey={handlePickKey}
                />
              ) : null}

              <div className="flex items-center justify-between gap-3 rounded-lg border border-slate-800 bg-slate-950/50 px-3 py-2.5 text-xs">
                <div className="min-w-0">
                  <div className="text-[11px] text-slate-400">Target Summary</div>
                  <div className="truncate font-mono text-slate-200">{targetSummary.label}</div>
                </div>
                <button
                  type="button"
                  disabled={checkingTarget || !canLeaveStep2}
                  onClick={handleTestTarget}
                  className="inline-flex shrink-0 items-center gap-1.5 rounded-lg border border-sky-500/40 bg-sky-500/10 px-3 py-1.5 text-xs font-medium text-sky-200 hover:bg-sky-500/20 disabled:opacity-40"
                >
                  {checkingTarget ? (
                    <Loader2 className="h-3.5 w-3.5 animate-spin" />
                  ) : (
                    <PlugZap className="h-3.5 w-3.5" />
                  )}
                  Test Target Connection
                </button>
              </div>

              {targetCheckError ? (
                <div className="rounded-lg border border-rose-500/40 bg-rose-950/40 px-3 py-2 text-xs text-rose-200">
                  {targetCheckError}
                </div>
              ) : null}

              {targetCheck ? (
                <div className="space-y-1.5 rounded-lg border border-slate-800 bg-slate-950/60 p-3 text-xs">
                  {targetCheck.steps?.map((st) => (
                    <div key={st.name} className="space-y-0.5">
                      <p className="flex items-start gap-2">
                        {st.passed ? (
                          <CheckCircle2 className="mt-0.5 h-3.5 w-3.5 shrink-0 text-emerald-400" />
                        ) : (
                          <XCircle className="mt-0.5 h-3.5 w-3.5 shrink-0 text-rose-400" />
                        )}
                        <span className="font-mono uppercase text-slate-400">{st.name}:</span>
                        <span className="text-slate-200">{st.message}</span>
                      </p>
                      {st.warning ? (
                        <p className="pl-6 text-[11px] text-amber-300">{st.warning}</p>
                      ) : null}
                    </div>
                  ))}
                </div>
              ) : null}
            </div>
          ) : null}

          {/* STEP 3 */}
          {step === 3 ? (
            <div className="space-y-4 text-xs">
              <div className="rounded-lg border border-slate-800 bg-slate-950/50 px-3 py-2.5">
                <div className="text-[11px] text-slate-400">Restoring into</div>
                <div className="font-mono text-slate-100">{targetSummary.label}</div>
              </div>

              <fieldset className="space-y-2 rounded-xl border border-slate-800 bg-slate-950/40 p-4">
                <legend className="px-2 text-[11px] font-semibold uppercase tracking-wider text-sky-400">
                  Compatibility Filters
                </legend>
                <label className="flex items-center gap-2 text-slate-200">
                  <input
                    type="checkbox"
                    checked={stripDefiner}
                    onChange={(e) => setStripDefiner(e.target.checked)}
                  />
                  Strip <code>DEFINER=</code> clauses (and rewrite{' '}
                  <code>SQL SECURITY DEFINER → INVOKER</code>)
                </label>
                <label className="flex items-center gap-2 text-slate-200">
                  <input
                    type="checkbox"
                    checked={stripSandbox}
                    onChange={(e) => setStripSandbox(e.target.checked)}
                  />
                  Strip MariaDB sandbox mode header (<code>/*!999999\- ... */</code>)
                </label>
                <label className="flex items-center gap-2 text-slate-200">
                  <input
                    type="checkbox"
                    checked={stripGtid}
                    onChange={(e) => setStripGtid(e.target.checked)}
                  />
                  Strip <code>GTID_PURGED</code> / <code>SQL_LOG_BIN</code> statements
                </label>
              </fieldset>

              <fieldset className="space-y-2 rounded-xl border border-slate-800 bg-slate-950/40 p-4">
                <legend className="px-2 text-[11px] font-semibold uppercase tracking-wider text-amber-400">
                  Target Preparation &amp; Safety
                </legend>
                <label className="flex items-center gap-2 text-slate-200">
                  <input
                    type="checkbox"
                    checked={createDbIfMissing}
                    onChange={(e) => setCreateDbIfMissing(e.target.checked)}
                  />
                  Create target database if missing (<code>utf8mb4_unicode_ci</code>)
                </label>
                <label className="flex items-center gap-2 text-slate-200">
                  <input
                    type="checkbox"
                    checked={dropExistingTables}
                    onChange={(e) => setDropExistingTables(e.target.checked)}
                  />
                  Drop existing tables and views before restore
                </label>
                {targetSummary.isSavedProfile ? (
                  <label className="flex items-center gap-2 text-emerald-200">
                    <input
                      type="checkbox"
                      checked={takeSafetyBackup}
                      onChange={(e) => setTakeSafetyBackup(e.target.checked)}
                    />
                    Take a safety backup of the target profile first (aborts restore if backup
                    fails)
                  </label>
                ) : (
                  <p className="text-[11px] text-slate-400">
                    Safety backup is available only when restoring onto a saved profile.
                  </p>
                )}
              </fieldset>

              {!result ? (
                <div className="rounded-xl border border-rose-500/40 bg-rose-950/20 p-4">
                  <label
                    htmlFor="rw-confirm-db"
                    className="mb-1.5 flex items-center gap-1.5 font-medium text-rose-200"
                  >
                    <ShieldAlert className="h-4 w-4 text-rose-400" />
                    Type the exact target database name (
                    <code className="text-rose-100">{targetSummary.dbName}</code>) to confirm
                  </label>
                  <input
                    id="rw-confirm-db"
                    type="text"
                    disabled={Boolean(activeRestoreId)}
                    value={confirmDbName}
                    onChange={(e) => setConfirmDbName(e.target.value)}
                    placeholder={targetSummary.dbName}
                    className="w-full rounded-lg border border-rose-500/40 bg-slate-950 px-3 py-2 font-mono text-xs text-slate-100 outline-none focus:border-rose-400"
                  />
                </div>
              ) : null}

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

              {runError ? (
                <div className="rounded-lg border border-rose-500/40 bg-rose-950/40 px-3 py-2 text-rose-200">
                  {runError}
                </div>
              ) : null}

              {result && result.status === 'success' ? (
                <div className="space-y-1 rounded-lg border border-emerald-500/40 bg-emerald-950/30 px-4 py-3 text-emerald-200">
                  <p className="flex items-center gap-1.5 font-semibold">
                    <CheckCircle2 className="h-4 w-4 text-emerald-400" />
                    Restore completed successfully!
                  </p>
                  <p className="pl-5">
                    {result.tablesCount} table(s) · {formatBytes(result.bytesProcessed)} ·{' '}
                    {formatDuration(result.durationMs)}
                  </p>
                  {result.safetyBackupRunId ? (
                    <p className="pl-5 font-mono text-[11px] text-emerald-300">
                      Safety backup run ID: {result.safetyBackupRunId}
                    </p>
                  ) : null}
                  {result.warnings?.map((w) => (
                    <p key={w} className="pl-5 text-amber-200">
                      {w}
                    </p>
                  ))}
                </div>
              ) : null}
            </div>
          ) : null}
        </div>

        <div className="flex items-center justify-between border-t border-slate-800 px-6 py-4">
          <div>
            {step > 1 && !activeRestoreId && !result ? (
              <button
                type="button"
                onClick={() => setStep((s) => (s === 3 ? 2 : 1))}
                className="inline-flex items-center gap-1.5 rounded-lg border border-slate-700 px-3.5 py-1.5 text-xs font-medium text-slate-300 hover:bg-slate-800"
              >
                <ArrowLeft className="h-3.5 w-3.5" />
                Back
              </button>
            ) : (
              <button
                type="button"
                disabled={Boolean(activeRestoreId)}
                onClick={onClose}
                className="rounded-lg border border-slate-700 px-3.5 py-1.5 text-xs font-medium text-slate-300 hover:bg-slate-800 disabled:opacity-40"
              >
                {result ? 'Close' : 'Cancel'}
              </button>
            )}
          </div>

          <div className="flex items-center gap-2">
            {step === 1 ? (
              <button
                type="button"
                disabled={!canLeaveStep1}
                onClick={() => setStep(2)}
                className="inline-flex items-center gap-1.5 rounded-lg bg-sky-500 px-4 py-1.5 text-xs font-semibold text-slate-950 hover:bg-sky-400 disabled:opacity-40"
              >
                Next: Target Server
                <ArrowRight className="h-3.5 w-3.5" />
              </button>
            ) : null}

            {step === 2 ? (
              <button
                type="button"
                disabled={!canLeaveStep2}
                onClick={() => {
                  applyStep3Defaults()
                  setStep(3)
                }}
                className="inline-flex items-center gap-1.5 rounded-lg bg-sky-500 px-4 py-1.5 text-xs font-semibold text-slate-950 hover:bg-sky-400 disabled:opacity-40"
              >
                Next: Safeguards
                <ArrowRight className="h-3.5 w-3.5" />
              </button>
            ) : null}

            {step === 3 && activeRestoreId ? (
              <button
                type="button"
                onClick={handleCancelRestore}
                className="rounded-lg border border-rose-500/50 bg-rose-500/15 px-4 py-1.5 text-xs font-semibold text-rose-200 hover:bg-rose-500/25"
              >
                Cancel Restore
              </button>
            ) : null}

            {step === 3 && !activeRestoreId && !result ? (
              <button
                type="button"
                disabled={!confirmMatches}
                onClick={handleStartRestore}
                className="inline-flex items-center gap-1.5 rounded-lg bg-rose-600 px-4 py-1.5 text-xs font-semibold text-white hover:bg-rose-500 disabled:opacity-40"
              >
                <RotateCcw className="h-3.5 w-3.5" />
                Start Restore
              </button>
            ) : null}
          </div>
        </div>
      </div>
    </div>
  )
}
