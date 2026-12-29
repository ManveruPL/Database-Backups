export function formatBytes(bytes: number): string {
  if (!Number.isFinite(bytes) || bytes <= 0) return '0 B'
  const units = ['B', 'KiB', 'MiB', 'GiB', 'TiB']
  const exp = Math.min(Math.floor(Math.log(bytes) / Math.log(1024)), units.length - 1)
  const val = bytes / 1024 ** exp
  return exp === 0 ? `${Math.round(val)} B` : `${val.toFixed(1)} ${units[exp]}`
}

export function formatDuration(ms: number): string {
  if (!Number.isFinite(ms) || ms <= 0) return '0s'
  if (ms < 1000) return `${Math.round(ms)}ms`
  const totalSec = Math.round(ms / 1000)
  const h = Math.floor(totalSec / 3600)
  const m = Math.floor((totalSec % 3600) / 60)
  const s = totalSec % 60
  if (h > 0) return `${h}h ${m}m ${s}s`
  if (m > 0) return `${m}m ${s}s`
  return `${s}s`
}

export function formatTimestamp(iso?: string): string {
  if (!iso) return '—'
  const d = new Date(iso)
  if (Number.isNaN(d.getTime())) return iso
  return d.toLocaleString(undefined, {
    year: 'numeric',
    month: 'short',
    day: '2-digit',
    hour: '2-digit',
    minute: '2-digit',
    second: '2-digit',
  })
}

export function formatRelativeTime(iso?: string): string {
  if (!iso) return '—'
  const d = new Date(iso)
  if (Number.isNaN(d.getTime())) return iso
  const diffSec = Math.round((d.getTime() - Date.now()) / 1000)
  const abs = Math.abs(diffSec)
  const suffix = diffSec >= 0 ? 'from now' : 'ago'
  if (abs < 60) return diffSec >= 0 ? 'in <1m' : 'just now'
  if (abs < 3600) return `${Math.round(abs / 60)}m ${suffix}`
  if (abs < 86400) return `${Math.round(abs / 3600)}h ${suffix}`
  return `${Math.round(abs / 86400)}d ${suffix}`
}

export function transferModeLabel(mode: string): string {
  switch (mode) {
    case 'ssh_stream':
      return 'SSH Stream'
    case 'ssh_sftp':
      return 'SSH + SFTP'
    case 'direct':
      return 'Direct MySQL'
    default:
      return mode
  }
}

export function statusLabel(status: string): string {
  switch (status) {
    case 'success':
      return 'Success'
    case 'failed':
      return 'Failed'
    case 'cancelled':
      return 'Cancelled'
    case 'running':
      return 'Running'
    default:
      return status
  }
}

export function parseIntSafe(raw: string, fallback: number, min = 0, max = 1_000_000): number {
  const parsed = Number.parseInt(raw, 10)
  if (!Number.isFinite(parsed)) return fallback
  if (parsed < min) return min
  if (parsed > max) return max
  return parsed
}

export function formatRetentionSummary(profile: {
  autoCleanup: boolean
  retentionMode: string
  retentionDays: number
  retentionCount: number
  retentionGfs?: { daily: number; weekly: number; monthly: number }
}): string {
  if (!profile.autoCleanup) return 'Keep all'
  switch (profile.retentionMode) {
    case 'days':
      return profile.retentionDays > 0 ? `${profile.retentionDays}d` : 'Keep all'
    case 'count':
      return profile.retentionCount > 0 ? `Last ${profile.retentionCount}` : 'Keep all'
    case 'both': {
      const parts: string[] = []
      if (profile.retentionDays > 0) parts.push(`${profile.retentionDays}d`)
      if (profile.retentionCount > 0) parts.push(`${profile.retentionCount}`)
      return parts.length > 0 ? parts.join(' / ') : 'Keep all'
    }
    case 'gfs': {
      const g = profile.retentionGfs
      if (!g || (g.daily <= 0 && g.weekly <= 0 && g.monthly <= 0)) return 'Keep all'
      return `GFS ${g.daily}/${g.weekly}/${g.monthly}`
    }
    default:
      return 'Keep all'
  }
}

export function prunedReasonLabel(reason?: string): string {
  switch (reason) {
    case 'retention_age':
      return 'Pruned (age)'
    case 'retention_count':
      return 'Pruned (count)'
    case 'retention_gfs':
      return 'Pruned (GFS)'
    case 'manual':
      return 'Pruned (manual)'
    case 'missing_on_disk':
      return 'Missing on disk'
    default:
      return 'Pruned'
  }
}

export function restoreOperationLabel(op?: string): string {
  switch (op) {
    case 'verify_file':
      return 'Verify (L1)'
    case 'test_restore':
      return 'Test Restore (L2)'
    case 'restore':
      return 'Restore'
    default:
      return op ?? '—'
  }
}
