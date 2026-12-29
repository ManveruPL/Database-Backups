import {
  Database,
  FileCheck2,
  History,
  LayoutDashboard,
  PlayCircle,
  Plus,
  Settings,
} from 'lucide-react'
import { useCallback, useEffect, useMemo, useState } from 'react'
import { BackupVerifyModal, type BackupSourceRef } from './components/BackupVerifyModal'
import { ProfileForm } from './components/ProfileForm'
import { ProfileTable } from './components/ProfileTable'
import { RestoreWizardModal } from './components/RestoreWizardModal'
import { RunHistoryModal } from './components/RunHistoryModal'
import { SettingsView } from './components/SettingsView'
import { formatBytes } from './lib/format'
import { api, models, type ProgressEvent } from './lib/wails'

type Tab = 'dashboard' | 'history' | 'settings'

type Toast = {
  id: number
  kind: 'success' | 'warning' | 'error'
  message: string
}

export default function App() {
  const [tab, setTab] = useState<Tab>('dashboard')
  const [items, setItems] = useState<models.ProfileDashboardItem[]>([])
  const [loading, setLoading] = useState(true)
  const [progressByProfile, setProgressByProfile] = useState<Record<string, ProgressEvent>>({})
  const [editingProfile, setEditingProfile] = useState<models.Profile | null | undefined>(undefined)
  const [historyProfile, setHistoryProfile] = useState<models.Profile | null>(null)
  const [verifySource, setVerifySource] = useState<BackupSourceRef | null>(null)
  const [restoreState, setRestoreState] = useState<{
    source: BackupSourceRef
    inspectResult: models.BackupInspectResult | null
  } | null>(null)
  const [appVersion, setAppVersion] = useState('')
  const [toast, setToast] = useState<Toast | null>(null)

  const notify = useCallback((kind: 'success' | 'warning' | 'error', message: string) => {
    setToast({ id: Date.now(), kind, message })
  }, [])

  useEffect(() => {
    if (!toast) return
    const timer = window.setTimeout(() => setToast(null), 5000)
    return () => window.clearTimeout(timer)
  }, [toast])

  const loadDashboard = useCallback(async () => {
    try {
      const data = await api.getDashboard()
      setItems(data ?? [])
    } catch (err) {
      notify('error', err instanceof Error ? err.message : String(err))
    } finally {
      setLoading(false)
    }
  }, [notify])

  useEffect(() => {
    void loadDashboard()
    api
      .getVersion()
      .then((info) => setAppVersion(info.version))
      .catch(() => undefined)
    const offProgress = api.onProgress((ev) => {
      setProgressByProfile((prev) => ({ ...prev, [ev.profileId]: ev }))
      setItems((prev) =>
        prev.map((item) =>
          item.profile.id === ev.profileId
            ? models.ProfileDashboardItem.createFrom({ ...item, isRunning: true })
            : item,
        ),
      )
    })
    const offCompleted = api.onCompleted((ev) => {
      setProgressByProfile((prev) => {
        const next = { ...prev }
        delete next[ev.profileId]
        return next
      })
      if (ev.error) {
        notify('error', `Backup failed: ${ev.error}`)
      } else if (ev.run?.warningMessage) {
        notify('warning', `Backup completed with warning: ${ev.run.warningMessage}`)
      } else if (ev.run?.status === 'success') {
        notify('success', 'Backup completed and verified.')
      }
      void loadDashboard()
    })
    const offSchedule = api.onScheduleUpdated(() => {
      void loadDashboard()
    })
    const offCleanup = api.onCleanupCompleted((summary) => {
      if (summary.totalDeleted > 0 || summary.totalMissing > 0) {
        notify(
          'success',
          `Cleanup removed ${summary.totalDeleted} old backup(s) (${formatBytes(summary.totalReclaimedBytes)} reclaimed).`,
        )
      }
      void loadDashboard()
    })
    return () => {
      offProgress()
      offCompleted()
      offSchedule()
      offCleanup()
    }
  }, [loadDashboard, notify])

  const profileNames = useMemo(() => {
    const map: Record<string, string> = {}
    for (const item of items) {
      map[item.profile.id] = item.profile.name
    }
    return map
  }, [items])

  const profiles = useMemo(() => items.map((item) => item.profile), [items])

  const handlePickVerifyFile = async () => {
    try {
      const filePath = await api.pickFile('Select Backup File (.sql.gz or .sql)')
      if (filePath) {
        setVerifySource({ filePath })
      }
    } catch (err) {
      notify('error', err instanceof Error ? err.message : String(err))
    }
  }

  const handleRun = async (profileId: string) => {
    try {
      await api.runBackup(profileId)
      setItems((prev) =>
        prev.map((item) =>
          item.profile.id === profileId
            ? models.ProfileDashboardItem.createFrom({ ...item, isRunning: true })
            : item,
        ),
      )
    } catch (err) {
      notify('error', err instanceof Error ? err.message : String(err))
    }
  }

  const handleRunAllDue = async () => {
    try {
      const count = await api.runAllDue()
      notify(
        'success',
        count > 0 ? `Queued ${count} overdue backup(s).` : 'No overdue backups due right now.',
      )
    } catch (err) {
      notify('error', err instanceof Error ? err.message : String(err))
    }
  }

  const handleCancel = async (profileId: string) => {
    try {
      await api.cancelBackup(profileId)
    } catch (err) {
      notify('error', err instanceof Error ? err.message : String(err))
    }
  }

  const handleToggleEnabled = async (profile: models.Profile) => {
    try {
      await api.toggleProfileEnabled(profile.id, !profile.enabled)
      await loadDashboard()
    } catch (err) {
      notify('error', err instanceof Error ? err.message : String(err))
    }
  }

  const handleDelete = async (profile: models.Profile) => {
    try {
      await api.deleteProfile(profile.id)
      notify('success', `Deleted profile "${profile.name}".`)
      await loadDashboard()
    } catch (err) {
      notify('error', err instanceof Error ? err.message : String(err))
    }
  }

  const handleOpenFolder = async (path: string) => {
    try {
      await api.openFolder(path)
    } catch (err) {
      notify('error', err instanceof Error ? err.message : String(err))
    }
  }

  return (
    <div className="min-h-screen bg-slate-950 text-slate-100">
      <header className="sticky top-0 z-20 border-b border-slate-800/80 bg-slate-950/90 backdrop-blur">
        <div className="mx-auto flex max-w-7xl flex-wrap items-center justify-between gap-3 px-5 py-3.5">
          <div className="flex items-center gap-3">
            <div className="flex h-9 w-9 items-center justify-center rounded-xl bg-emerald-500/15 text-emerald-400 ring-1 ring-emerald-500/30">
              <Database className="h-5 w-5" />
            </div>
            <div>
              <h1 className="flex items-center gap-2 text-base font-semibold leading-tight">
                Database Backups
                {appVersion ? (
                  <span className="rounded bg-slate-800 px-1.5 py-0.5 font-mono text-[10px] font-medium text-slate-400">
                    v{appVersion}
                  </span>
                ) : null}
              </h1>
              <p className="text-[11px] text-slate-400">
                Verified MySQL/MariaDB backups · Minimizes to tray
              </p>
            </div>
          </div>

          <nav className="flex items-center gap-1 rounded-xl border border-slate-800 bg-slate-900 p-1 text-xs font-medium">
            <button
              type="button"
              onClick={() => setTab('dashboard')}
              className={`inline-flex items-center gap-1.5 rounded-lg px-3 py-1.5 transition ${
                tab === 'dashboard'
                  ? 'bg-slate-800 text-slate-100'
                  : 'text-slate-400 hover:text-slate-200'
              }`}
            >
              <LayoutDashboard className="h-3.5 w-3.5" />
              Dashboard
            </button>
            <button
              type="button"
              onClick={() => setTab('history')}
              className={`inline-flex items-center gap-1.5 rounded-lg px-3 py-1.5 transition ${
                tab === 'history'
                  ? 'bg-slate-800 text-slate-100'
                  : 'text-slate-400 hover:text-slate-200'
              }`}
            >
              <History className="h-3.5 w-3.5" />
              History
            </button>
            <button
              type="button"
              onClick={() => setTab('settings')}
              className={`inline-flex items-center gap-1.5 rounded-lg px-3 py-1.5 transition ${
                tab === 'settings'
                  ? 'bg-slate-800 text-slate-100'
                  : 'text-slate-400 hover:text-slate-200'
              }`}
            >
              <Settings className="h-3.5 w-3.5" />
              Settings
            </button>
          </nav>

          <div className="flex items-center gap-2">
            <button
              type="button"
              onClick={handlePickVerifyFile}
              className="inline-flex items-center gap-1.5 rounded-lg border border-slate-700 bg-slate-900 px-3 py-1.5 text-xs font-medium text-slate-200 transition hover:bg-slate-800"
            >
              <FileCheck2 className="h-4 w-4 text-emerald-400" />
              Verify / Restore File
            </button>
            <button
              type="button"
              onClick={handleRunAllDue}
              className="inline-flex items-center gap-1.5 rounded-lg border border-slate-700 bg-slate-900 px-3 py-1.5 text-xs font-medium text-slate-200 transition hover:bg-slate-800"
            >
              <PlayCircle className="h-4 w-4 text-sky-400" />
              Run All Due
            </button>
            <button
              type="button"
              onClick={() => setEditingProfile(null)}
              className="inline-flex items-center gap-1.5 rounded-lg bg-emerald-500 px-3.5 py-1.5 text-xs font-semibold text-slate-950 transition hover:bg-emerald-400"
            >
              <Plus className="h-4 w-4" />
              New Profile
            </button>
          </div>
        </div>
      </header>

      <main className="mx-auto max-w-7xl px-5 py-6">
        {toast ? (
          <div
            className={`mb-4 rounded-xl border px-4 py-2.5 text-sm ${
              toast.kind === 'success'
                ? 'border-emerald-500/40 bg-emerald-950/40 text-emerald-200'
                : toast.kind === 'warning'
                  ? 'border-amber-500/40 bg-amber-950/40 text-amber-200'
                  : 'border-rose-500/40 bg-rose-950/40 text-rose-200'
            }`}
          >
            {toast.message}
          </div>
        ) : null}

        {tab === 'dashboard' ? (
          loading ? (
            <div className="rounded-xl border border-slate-800 bg-slate-900/70 p-12 text-center text-sm text-slate-400">
              Loading backup profiles…
            </div>
          ) : (
            <ProfileTable
              items={items}
              progressByProfile={progressByProfile}
              onRun={handleRun}
              onCancel={handleCancel}
              onEdit={(p) => setEditingProfile(p)}
              onHistory={(p) => setHistoryProfile(p)}
              onOpenFolder={handleOpenFolder}
              onToggleEnabled={handleToggleEnabled}
              onDelete={handleDelete}
              onNewProfile={() => setEditingProfile(null)}
            />
          )
        ) : null}

        {tab === 'history' ? (
          <RunHistoryModal
            profileNames={profileNames}
            embedded
            onVerify={(src) => setVerifySource(src)}
            onRestore={(src) => setRestoreState({ source: src, inspectResult: null })}
          />
        ) : null}

        {tab === 'settings' ? (
          <SettingsView
            onNotify={notify}
            onProfilesChanged={() => {
              void loadDashboard()
            }}
          />
        ) : null}
      </main>

      {editingProfile !== undefined ? (
        <ProfileForm
          initial={editingProfile}
          onCancel={() => setEditingProfile(undefined)}
          onSaved={() => {
            setEditingProfile(undefined)
            notify('success', 'Profile saved.')
            void loadDashboard()
          }}
        />
      ) : null}

      {historyProfile ? (
        <RunHistoryModal
          profile={historyProfile}
          profileNames={profileNames}
          onClose={() => setHistoryProfile(null)}
          onVerify={(src) => {
            setHistoryProfile(null)
            setVerifySource(src)
          }}
          onRestore={(src) => {
            setHistoryProfile(null)
            setRestoreState({ source: src, inspectResult: null })
          }}
        />
      ) : null}

      {verifySource ? (
        <BackupVerifyModal
          source={verifySource}
          profiles={profiles}
          onClose={() => setVerifySource(null)}
          onOpenRestore={(src, inspectResult) => {
            setVerifySource(null)
            setRestoreState({ source: src, inspectResult })
          }}
        />
      ) : null}

      {restoreState ? (
        <RestoreWizardModal
          source={restoreState.source}
          initialInspect={restoreState.inspectResult}
          profiles={profiles}
          onClose={() => setRestoreState(null)}
          onCompleted={(run) => {
            if (run.status === 'success') {
              notify('success', `Restore completed (${run.tablesCount} table(s)).`)
            }
          }}
        />
      ) : null}
    </div>
  )
}
