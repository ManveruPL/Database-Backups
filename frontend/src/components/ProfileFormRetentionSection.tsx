import { parseIntSafe } from '../lib/format'
import { models } from '../lib/wails'

const AGE_PRESETS = [
  { label: '7d', days: 7 },
  { label: '14d', days: 14 },
  { label: '30d', days: 30 },
  { label: '90d', days: 90 },
  { label: '1 year', days: 365 },
]

type ProfileFormRetentionSectionProps = {
  profile: models.Profile
  onUpdate: <K extends keyof models.Profile>(key: K, value: models.Profile[K]) => void
}

export function ProfileFormRetentionSection({
  profile,
  onUpdate,
}: ProfileFormRetentionSectionProps) {
  const gfs = profile.retentionGfs ?? { daily: 7, weekly: 4, monthly: 6 }

  const handleModeChange = (mode: string) => {
    onUpdate('retentionMode', mode)
    if (mode === 'gfs' && !profile.retentionGfs) {
      onUpdate('retentionGfs', models.RetentionGFS.createFrom({ daily: 7, weekly: 4, monthly: 6 }))
    }
    if ((mode === 'count' || mode === 'both') && profile.retentionCount === 0) {
      onUpdate('retentionCount', 14)
    }
    if ((mode === 'days' || mode === 'both') && profile.retentionDays === 0) {
      onUpdate('retentionDays', 30)
    }
  }

  const updateGfs = (field: 'daily' | 'weekly' | 'monthly', value: number) => {
    onUpdate('retentionGfs', models.RetentionGFS.createFrom({ ...gfs, [field]: value }))
  }

  const showDays = profile.retentionMode === 'days' || profile.retentionMode === 'both'
  const showCount = profile.retentionMode === 'count' || profile.retentionMode === 'both'
  const showGfs = profile.retentionMode === 'gfs'

  return (
    <fieldset className="space-y-3 rounded-xl border border-slate-800 bg-slate-950/40 p-4">
      <legend className="px-2 text-xs font-semibold uppercase tracking-wider text-cyan-400">
        Retention &amp; Automatic Cleanup
      </legend>

      <label className="flex items-center gap-2 text-xs text-slate-200">
        <input
          type="checkbox"
          checked={profile.autoCleanup}
          onChange={(e) => onUpdate('autoCleanup', e.target.checked)}
        />
        Enable automatic cleanup of old verified backups
      </label>

      {profile.autoCleanup ? (
        <div className="space-y-3 pt-1">
          <div className="grid gap-3 sm:grid-cols-2">
            <div>
              <label
                htmlFor="pf-retention-mode"
                className="mb-1 block text-xs font-medium text-slate-300"
              >
                Retention Mode
              </label>
              <select
                id="pf-retention-mode"
                value={profile.retentionMode}
                onChange={(e) => handleModeChange(e.target.value)}
                className="w-full rounded-lg border border-slate-700 bg-slate-950 px-3 py-2 text-sm text-slate-100 outline-none focus:border-cyan-500"
              >
                <option value="days">By Age (days)</option>
                <option value="count">By Count</option>
                <option value="both">Age &amp; Count</option>
                <option value="gfs">Tiered (GFS)</option>
              </select>
            </div>
            <div>
              <label
                htmlFor="pf-retention-min-keep"
                className="mb-1 block text-xs font-medium text-slate-300"
              >
                Minimum Backups to Keep
              </label>
              <input
                id="pf-retention-min-keep"
                type="number"
                min={0}
                value={profile.retentionMinKeep}
                onChange={(e) =>
                  onUpdate(
                    'retentionMinKeep',
                    parseIntSafe(e.target.value, profile.retentionMinKeep, 0, 10_000),
                  )
                }
                className="w-full rounded-lg border border-slate-700 bg-slate-950 px-3 py-2 text-sm text-slate-100 outline-none focus:border-cyan-500"
              />
              <p className="mt-1 text-[10px] text-slate-500">
                Safety floor: newest N verified backups are never deleted
              </p>
            </div>
          </div>

          {showDays ? (
            <div className="space-y-2">
              <div className="flex flex-wrap items-center justify-between gap-2">
                <label htmlFor="pf-retention-days" className="text-xs font-medium text-slate-300">
                  Keep Backups For (days, 0 = unlimited)
                </label>
                <div className="flex flex-wrap gap-1">
                  {AGE_PRESETS.map((preset) => (
                    <button
                      key={preset.days}
                      type="button"
                      onClick={() => onUpdate('retentionDays', preset.days)}
                      className={`rounded-md border px-2 py-0.5 text-[11px] font-medium transition ${
                        profile.retentionDays === preset.days
                          ? 'border-cyan-500/60 bg-cyan-500/20 text-cyan-200'
                          : 'border-slate-700 bg-slate-900 text-slate-400 hover:text-slate-200'
                      }`}
                    >
                      {preset.label}
                    </button>
                  ))}
                </div>
              </div>
              <input
                id="pf-retention-days"
                type="number"
                min={0}
                value={profile.retentionDays}
                onChange={(e) =>
                  onUpdate(
                    'retentionDays',
                    parseIntSafe(e.target.value, profile.retentionDays, 0, 36_500),
                  )
                }
                className="w-full rounded-lg border border-slate-700 bg-slate-950 px-3 py-2 text-sm text-slate-100 outline-none focus:border-cyan-500"
              />
            </div>
          ) : null}

          {showCount ? (
            <div>
              <label
                htmlFor="pf-retention-count"
                className="mb-1 block text-xs font-medium text-slate-300"
              >
                Keep Last N Verified Backups (0 = unlimited)
              </label>
              <input
                id="pf-retention-count"
                type="number"
                min={0}
                value={profile.retentionCount}
                onChange={(e) =>
                  onUpdate(
                    'retentionCount',
                    parseIntSafe(e.target.value, profile.retentionCount, 0, 10_000),
                  )
                }
                className="w-full rounded-lg border border-slate-700 bg-slate-950 px-3 py-2 text-sm text-slate-100 outline-none focus:border-cyan-500"
              />
            </div>
          ) : null}

          {showGfs ? (
            <div className="grid gap-3 sm:grid-cols-3">
              <div>
                <label
                  htmlFor="pf-gfs-daily"
                  className="mb-1 block text-xs font-medium text-slate-300"
                >
                  Daily Buckets
                </label>
                <input
                  id="pf-gfs-daily"
                  type="number"
                  min={0}
                  value={gfs.daily}
                  onChange={(e) =>
                    updateGfs('daily', parseIntSafe(e.target.value, gfs.daily, 0, 366))
                  }
                  className="w-full rounded-lg border border-slate-700 bg-slate-950 px-3 py-2 text-sm text-slate-100 outline-none focus:border-cyan-500"
                />
              </div>
              <div>
                <label
                  htmlFor="pf-gfs-weekly"
                  className="mb-1 block text-xs font-medium text-slate-300"
                >
                  Weekly Buckets
                </label>
                <input
                  id="pf-gfs-weekly"
                  type="number"
                  min={0}
                  value={gfs.weekly}
                  onChange={(e) =>
                    updateGfs('weekly', parseIntSafe(e.target.value, gfs.weekly, 0, 260))
                  }
                  className="w-full rounded-lg border border-slate-700 bg-slate-950 px-3 py-2 text-sm text-slate-100 outline-none focus:border-cyan-500"
                />
              </div>
              <div>
                <label
                  htmlFor="pf-gfs-monthly"
                  className="mb-1 block text-xs font-medium text-slate-300"
                >
                  Monthly Buckets
                </label>
                <input
                  id="pf-gfs-monthly"
                  type="number"
                  min={0}
                  value={gfs.monthly}
                  onChange={(e) =>
                    updateGfs('monthly', parseIntSafe(e.target.value, gfs.monthly, 0, 120))
                  }
                  className="w-full rounded-lg border border-slate-700 bg-slate-950 px-3 py-2 text-sm text-slate-100 outline-none focus:border-cyan-500"
                />
              </div>
            </div>
          ) : null}
        </div>
      ) : (
        <p className="text-[11px] text-slate-400">
          All verified backups for this profile will be kept indefinitely.
        </p>
      )}
    </fieldset>
  )
}
