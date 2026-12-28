import { formatBytes } from '../lib/format'
import type { ProgressEvent } from '../lib/wails'

type ProgressBarProps = {
  progress?: ProgressEvent
}

export function ProgressBar({ progress }: ProgressBarProps) {
  const stage = progress?.stage || 'queued'
  const written = progress?.bytesWritten ?? 0
  const total = progress?.totalBytes ?? 0
  const bps = progress?.bytesPerSecond ?? 0
  const pct = total > 0 ? Math.min(100, Math.round((written / total) * 100)) : null

  return (
    <div className="mt-2 rounded-lg border border-sky-500/30 bg-sky-950/30 p-2">
      <div className="mb-1 flex items-center justify-between gap-2 text-xs">
        <span className="font-medium capitalize text-sky-300">{stage}</span>
        <span className="font-mono text-slate-300">
          {written > 0 ? formatBytes(written) : 'Starting…'}
          {total > 0 ? ` / ${formatBytes(total)} (${pct}%)` : ''}
          {bps > 0 ? ` · ${formatBytes(bps)}/s` : ''}
        </span>
      </div>
      <div className="h-1.5 w-full overflow-hidden rounded-full bg-slate-800">
        {pct !== null ? (
          <div
            className="h-full rounded-full bg-sky-400 transition-[width] duration-200"
            style={{ width: `${pct}%` }}
          />
        ) : (
          <div className="h-full w-2/5 animate-pulse rounded-full bg-sky-400/80" />
        )}
      </div>
      {progress?.message ? (
        <p className="mt-1 truncate text-[11px] text-slate-400">{progress.message}</p>
      ) : null}
    </div>
  )
}
