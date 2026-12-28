import { KeyRound, RotateCcw } from 'lucide-react'
import { parseIntSafe } from '../lib/format'
import type { models } from '../lib/wails'

type ProfileFormSSHSectionProps = {
  profile: models.Profile
  sshPassword: string
  sshKeyPassphrase: string
  clearSshPassword: boolean
  onUpdate: <K extends keyof models.Profile>(key: K, value: models.Profile[K]) => void
  onSshPasswordChange: (val: string) => void
  onSshKeyPassphraseChange: (val: string) => void
  onClearSshPasswordChange: (val: boolean) => void
  onPickKey: () => void
  onResetHostKey: () => void
}

export function ProfileFormSSHSection({
  profile,
  sshPassword,
  sshKeyPassphrase,
  clearSshPassword,
  onUpdate,
  onSshPasswordChange,
  onSshKeyPassphraseChange,
  onClearSshPasswordChange,
  onPickKey,
  onResetHostKey,
}: ProfileFormSSHSectionProps) {
  return (
    <fieldset className="space-y-3 rounded-xl border border-slate-800 bg-slate-950/40 p-4">
      <legend className="px-2 text-xs font-semibold uppercase tracking-wider text-sky-400">
        SSH Connection
      </legend>
      <div className="grid gap-3 sm:grid-cols-4">
        <div className="sm:col-span-2">
          <label htmlFor="pf-ssh-host" className="mb-1 block text-xs font-medium text-slate-300">
            SSH Host
          </label>
          <input
            id="pf-ssh-host"
            type="text"
            required
            value={profile.sshHost}
            onChange={(e) => onUpdate('sshHost', e.target.value)}
            placeholder="example.com"
            className="w-full rounded-lg border border-slate-700 bg-slate-950 px-3 py-2 text-sm text-slate-100 outline-none focus:border-sky-500"
          />
        </div>
        <div>
          <label htmlFor="pf-ssh-port" className="mb-1 block text-xs font-medium text-slate-300">
            Port
          </label>
          <input
            id="pf-ssh-port"
            type="number"
            min={1}
            max={65535}
            required
            value={profile.sshPort}
            onChange={(e) =>
              onUpdate('sshPort', parseIntSafe(e.target.value, profile.sshPort, 1, 65535))
            }
            className="w-full rounded-lg border border-slate-700 bg-slate-950 px-3 py-2 text-sm text-slate-100 outline-none focus:border-sky-500"
          />
        </div>
        <div>
          <label htmlFor="pf-ssh-user" className="mb-1 block text-xs font-medium text-slate-300">
            SSH User
          </label>
          <input
            id="pf-ssh-user"
            type="text"
            required
            value={profile.sshUser}
            onChange={(e) => onUpdate('sshUser', e.target.value)}
            className="w-full rounded-lg border border-slate-700 bg-slate-950 px-3 py-2 text-sm text-slate-100 outline-none focus:border-sky-500"
          />
        </div>
      </div>

      <div className="grid gap-3 sm:grid-cols-2">
        <div>
          <label htmlFor="pf-ssh-auth" className="mb-1 block text-xs font-medium text-slate-300">
            Authentication
          </label>
          <select
            id="pf-ssh-auth"
            value={profile.sshAuthType}
            onChange={(e) => onUpdate('sshAuthType', e.target.value)}
            className="w-full rounded-lg border border-slate-700 bg-slate-950 px-3 py-2 text-sm text-slate-100 outline-none focus:border-sky-500"
          >
            <option value="password">Password</option>
            <option value="key">Private Key File</option>
          </select>
        </div>

        {profile.sshAuthType === 'password' ? (
          <div>
            <label htmlFor="pf-ssh-pass" className="mb-1 block text-xs font-medium text-slate-300">
              SSH Password {profile.hasSshPassword ? '(saved)' : ''}
            </label>
            <input
              id="pf-ssh-pass"
              type="password"
              value={sshPassword}
              onChange={(e) => onSshPasswordChange(e.target.value)}
              placeholder={profile.hasSshPassword ? 'Leave blank to keep' : 'Enter SSH password'}
              className="w-full rounded-lg border border-slate-700 bg-slate-950 px-3 py-2 text-sm text-slate-100 outline-none focus:border-sky-500"
            />
            {profile.hasSshPassword ? (
              <label className="mt-1 flex items-center gap-1.5 text-[11px] text-slate-400">
                <input
                  type="checkbox"
                  checked={clearSshPassword}
                  onChange={(e) => onClearSshPasswordChange(e.target.checked)}
                />
                Clear saved SSH password
              </label>
            ) : null}
          </div>
        ) : (
          <div>
            <label
              htmlFor="pf-ssh-key-pass"
              className="mb-1 block text-xs font-medium text-slate-300"
            >
              Key Passphrase {profile.hasSshKeyPassphrase ? '(saved)' : '(optional)'}
            </label>
            <input
              id="pf-ssh-key-pass"
              type="password"
              value={sshKeyPassphrase}
              onChange={(e) => onSshKeyPassphraseChange(e.target.value)}
              placeholder={
                profile.hasSshKeyPassphrase ? 'Leave blank to keep' : 'Optional passphrase'
              }
              className="w-full rounded-lg border border-slate-700 bg-slate-950 px-3 py-2 text-sm text-slate-100 outline-none focus:border-sky-500"
            />
          </div>
        )}
      </div>

      {profile.sshAuthType === 'key' ? (
        <div>
          <label htmlFor="pf-ssh-key" className="mb-1 block text-xs font-medium text-slate-300">
            Private Key Path
          </label>
          <div className="flex gap-2">
            <input
              id="pf-ssh-key"
              type="text"
              value={profile.sshKeyPath}
              onChange={(e) => onUpdate('sshKeyPath', e.target.value)}
              placeholder="~/.ssh/id_ed25519"
              className="flex-1 rounded-lg border border-slate-700 bg-slate-950 px-3 py-2 font-mono text-xs text-slate-100 outline-none focus:border-sky-500"
            />
            <button
              type="button"
              onClick={onPickKey}
              className="inline-flex items-center gap-1.5 rounded-lg border border-slate-700 bg-slate-800 px-3 py-2 text-xs font-medium text-slate-200 hover:bg-slate-700"
            >
              <KeyRound className="h-3.5 w-3.5" />
              Browse
            </button>
          </div>
        </div>
      ) : null}

      {profile.transferMode === 'ssh_sftp' ? (
        <div>
          <label htmlFor="pf-ssh-tmp" className="mb-1 block text-xs font-medium text-slate-300">
            Remote Temp Directory (optional, defaults to $HOME/tmp)
          </label>
          <input
            id="pf-ssh-tmp"
            type="text"
            value={profile.sshRemoteTmp}
            onChange={(e) => onUpdate('sshRemoteTmp', e.target.value)}
            placeholder="$HOME/tmp"
            className="w-full rounded-lg border border-slate-700 bg-slate-950 px-3 py-2 font-mono text-xs text-slate-100 outline-none focus:border-sky-500"
          />
        </div>
      ) : null}

      <div className="flex items-center justify-between rounded-lg border border-slate-800 bg-slate-900 px-3 py-2">
        <div className="min-w-0">
          <div className="text-[11px] font-medium uppercase tracking-wide text-slate-400">
            Pinned Host Key (TOFU SHA-256)
          </div>
          <div className="truncate font-mono text-xs text-slate-200">
            {profile.sshHostKeyFingerprint || 'Not pinned yet (will trust on first use)'}
          </div>
        </div>
        {profile.sshHostKeyFingerprint ? (
          <button
            type="button"
            onClick={onResetHostKey}
            className="ml-3 inline-flex items-center gap-1 rounded-md border border-slate-700 px-2.5 py-1 text-xs text-slate-300 hover:bg-slate-800"
          >
            <RotateCcw className="h-3 w-3" />
            Reset
          </button>
        ) : null}
      </div>
    </fieldset>
  )
}
