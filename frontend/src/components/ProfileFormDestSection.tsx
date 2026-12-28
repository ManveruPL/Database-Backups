import { FolderOpen } from 'lucide-react'
import { formatBytes, parseIntSafe } from '../lib/format'
import type { models } from '../lib/wails'

const CRON_PRESETS = [
  { label: 'Manual only', value: '' },
  { label: 'Hourly', value: '0 * * * *' },
  { label: 'Daily 03:00', value: '0 3 * * *' },
  { label: 'Twice daily (03:00 & 15:00)', value: '0 3,15 * * *' },
  { label: 'Weekly (Sun 03:00)', value: '0 3 * * 0' },
]

type ProfileFormDestSectionProps = {
  profile: models.Profile
  diskStatus: models.DiskStatus | null
  onUpdate: <K extends keyof models.Profile>(key: K, value: models.Profile[K]) => void
  onPickDest: () => void
}

export function ProfileFormDestSection({
  profile,
  diskStatus,
  onUpdate,
  onPickDest,
}: ProfileFormDestSectionProps) {
  const isPreset = CRON_PRESETS.some((p) => p.value === profile.cronExpr)

  return (
    <>
      <fieldset className="space-y-3 rounded-xl border border-slate-800 bg-slate-950/40 p-4">
        <legend className="px-2 text-xs font-semibold uppercase tracking-wider text-amber-400">
          Destination &amp; Dump Options
        </legend>
        <div>
          <label htmlFor="pf-dest" className="mb-1 block text-xs font-medium text-slate-300">
            Local Destination Folder
          </label>
          <div className="flex gap-2">
            <input
              id="pf-dest"
              type="text"
              required
              value={profile.localDest}
              onChange={(e) => onUpdate('localDest', e.target.value)}
              placeholder="D:\Backups\my-site"
              className="flex-1 rounded-lg border border-slate-700 bg-slate-950 px-3 py-2 font-mono text-xs text-slate-100 outline-none focus:border-amber-500"
            />
            <button
              type="button"
              onClick={onPickDest}
              className="inline-flex items-center gap-1.5 rounded-lg border border-slate-700 bg-slate-800 px-3 py-2 text-xs font-medium text-slate-200 hover:bg-slate-700"
            >
              <FolderOpen className="h-3.5 w-3.5" />
              Browse
            </button>
          </div>
          {diskStatus ? (
            <p
              className={`mt-1 text-xs ${diskStatus.error ? (diskStatus.lowSpace ? 'text-amber-300' : 'text-rose-300') : 'text-slate-400'}`}
            >
              {diskStatus.error
                ? diskStatus.error
                : `${formatBytes(diskStatus.availableBytes)} free of ${formatBytes(diskStatus.totalBytes)} on ${diskStatus.path}`}
            </p>
          ) : null}
        </div>

        <div className="grid gap-3 sm:grid-cols-4">
          <div>
            <label htmlFor="pf-gzip" className="mb-1 block text-xs font-medium text-slate-300">
              Gzip Level ({profile.gzipLevel})
            </label>
            <input
              id="pf-gzip"
              type="range"
              min={1}
              max={9}
              value={profile.gzipLevel}
              onChange={(e) =>
                onUpdate('gzipLevel', parseIntSafe(e.target.value, profile.gzipLevel, 1, 9))
              }
              className="w-full accent-emerald-500"
            />
            <div className="flex justify-between text-[10px] text-slate-500">
              <span>1 (Fast)</span>
              <span>3</span>
              <span>9 (Small)</span>
            </div>
          </div>
          <div>
            <label htmlFor="pf-retention" className="mb-1 block text-xs font-medium text-slate-300">
              Retention (0 = All)
            </label>
            <input
              id="pf-retention"
              type="number"
              min={0}
              value={profile.retentionCount}
              onChange={(e) =>
                onUpdate(
                  'retentionCount',
                  parseIntSafe(e.target.value, profile.retentionCount, 0, 10_000),
                )
              }
              className="w-full rounded-lg border border-slate-700 bg-slate-950 px-3 py-2 text-sm text-slate-100 outline-none focus:border-amber-500"
            />
          </div>
          <div>
            <label htmlFor="pf-size-warn" className="mb-1 block text-xs font-medium text-slate-300">
              Size Warning (%)
            </label>
            <input
              id="pf-size-warn"
              type="number"
              min={0}
              max={1000}
              value={profile.sizeChangeWarnPercent}
              onChange={(e) =>
                onUpdate(
                  'sizeChangeWarnPercent',
                  parseIntSafe(e.target.value, profile.sizeChangeWarnPercent, 0, 1000),
                )
              }
              className="w-full rounded-lg border border-slate-700 bg-slate-950 px-3 py-2 text-sm text-slate-100 outline-none focus:border-amber-500"
            />
            <p className="mt-1 text-[10px] text-slate-500">0 = off; ±% vs recent</p>
          </div>
          <div>
            <label htmlFor="pf-timeout" className="mb-1 block text-xs font-medium text-slate-300">
              Timeout (seconds)
            </label>
            <input
              id="pf-timeout"
              type="number"
              min={10}
              value={profile.timeoutSeconds}
              onChange={(e) =>
                onUpdate(
                  'timeoutSeconds',
                  parseIntSafe(e.target.value, profile.timeoutSeconds, 10, 86_400),
                )
              }
              className="w-full rounded-lg border border-slate-700 bg-slate-950 px-3 py-2 text-sm text-slate-100 outline-none focus:border-amber-500"
            />
          </div>
        </div>

        <div className="flex flex-wrap gap-5 pt-1 text-xs text-slate-300">
          <label className="flex items-center gap-2">
            <input
              type="checkbox"
              checked={profile.dumpTriggers}
              onChange={(e) => onUpdate('dumpTriggers', e.target.checked)}
            />
            Include --triggers
          </label>
          <label className="flex items-center gap-2">
            <input
              type="checkbox"
              checked={profile.dumpRoutines}
              onChange={(e) => onUpdate('dumpRoutines', e.target.checked)}
            />
            Include --routines (needs SHOW_ROUTINE)
          </label>
          <label className="flex items-center gap-2">
            <input
              type="checkbox"
              checked={profile.dumpEvents}
              onChange={(e) => onUpdate('dumpEvents', e.target.checked)}
            />
            Include --events
          </label>
        </div>
      </fieldset>

      <fieldset className="space-y-3 rounded-xl border border-slate-800 bg-slate-950/40 p-4">
        <legend className="px-2 text-xs font-semibold uppercase tracking-wider text-violet-400">
          Schedule
        </legend>
        <div className="grid gap-3 sm:grid-cols-2">
          <div>
            <label
              htmlFor="pf-cron-preset"
              className="mb-1 block text-xs font-medium text-slate-300"
            >
              Preset
            </label>
            <select
              id="pf-cron-preset"
              value={isPreset ? profile.cronExpr : '__custom__'}
              onChange={(e) => {
                if (e.target.value !== '__custom__') onUpdate('cronExpr', e.target.value)
              }}
              className="w-full rounded-lg border border-slate-700 bg-slate-950 px-3 py-2 text-sm text-slate-100 outline-none focus:border-violet-500"
            >
              {CRON_PRESETS.map((preset) => (
                <option key={preset.label} value={preset.value}>
                  {preset.label}
                </option>
              ))}
              {!isPreset ? <option value="__custom__">Custom</option> : null}
            </select>
          </div>
          <div>
            <label htmlFor="pf-cron-expr" className="mb-1 block text-xs font-medium text-slate-300">
              Cron Expression (5 fields)
            </label>
            <input
              id="pf-cron-expr"
              type="text"
              value={profile.cronExpr}
              onChange={(e) => onUpdate('cronExpr', e.target.value)}
              placeholder="0 3 * * *"
              className="w-full rounded-lg border border-slate-700 bg-slate-950 px-3 py-2 font-mono text-sm text-slate-100 outline-none focus:border-violet-500"
            />
          </div>
        </div>
        <div className="flex flex-wrap gap-5 text-xs text-slate-300">
          <label className="flex items-center gap-2">
            <input
              type="checkbox"
              checked={profile.enabled}
              onChange={(e) => onUpdate('enabled', e.target.checked)}
            />
            Schedule enabled
          </label>
          <label className="flex items-center gap-2">
            <input
              type="checkbox"
              checked={profile.runMissedOnStartup}
              onChange={(e) => onUpdate('runMissedOnStartup', e.target.checked)}
            />
            Run missed scheduled backup on startup / wake
          </label>
        </div>
      </fieldset>
    </>
  )
}
