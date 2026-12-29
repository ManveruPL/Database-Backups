import { KeyRound } from 'lucide-react'
import { parseIntSafe } from '../lib/format'

export type CustomTargetState = {
  transferMode: 'ssh_stream' | 'ssh_sftp' | 'direct'
  dbHost: string
  dbPort: number
  dbName: string
  dbUser: string
  dbPassword: string
  sshHost: string
  sshPort: number
  sshUser: string
  sshAuthType: 'password' | 'key'
  sshPassword: string
  sshKeyPath: string
  sshKeyPassphrase: string
  sshRemoteTmp: string
}

type RestoreTargetSectionProps = {
  custom: CustomTargetState
  onChange: <K extends keyof CustomTargetState>(key: K, value: CustomTargetState[K]) => void
  onPickKey: () => void
}

export function RestoreTargetSection({ custom, onChange, onPickKey }: RestoreTargetSectionProps) {
  return (
    <div className="space-y-3 rounded-xl border border-slate-800 bg-slate-950/40 p-4">
      <div className="grid gap-3 sm:grid-cols-3">
        <div>
          <label htmlFor="rt-mode" className="mb-1 block text-xs font-medium text-slate-300">
            Transfer Mode
          </label>
          <select
            id="rt-mode"
            value={custom.transferMode}
            onChange={(e) =>
              onChange('transferMode', e.target.value as CustomTargetState['transferMode'])
            }
            className="w-full rounded-lg border border-slate-700 bg-slate-950 px-3 py-2 text-xs text-slate-100 outline-none focus:border-sky-500"
          >
            <option value="ssh_stream">SSH Stream</option>
            <option value="ssh_sftp">SSH + SFTP Upload</option>
            <option value="direct">Direct MySQL</option>
          </select>
        </div>
        <div>
          <label htmlFor="rt-db-host" className="mb-1 block text-xs font-medium text-slate-300">
            DB Host
          </label>
          <input
            id="rt-db-host"
            type="text"
            value={custom.dbHost}
            onChange={(e) => onChange('dbHost', e.target.value)}
            placeholder="127.0.0.1"
            className="w-full rounded-lg border border-slate-700 bg-slate-950 px-3 py-2 text-xs text-slate-100 outline-none focus:border-sky-500"
          />
        </div>
        <div>
          <label htmlFor="rt-db-port" className="mb-1 block text-xs font-medium text-slate-300">
            DB Port
          </label>
          <input
            id="rt-db-port"
            type="number"
            min={1}
            max={65535}
            value={custom.dbPort}
            onChange={(e) => onChange('dbPort', parseIntSafe(e.target.value, 3306, 1, 65535))}
            className="w-full rounded-lg border border-slate-700 bg-slate-950 px-3 py-2 text-xs text-slate-100 outline-none focus:border-sky-500"
          />
        </div>
      </div>

      <div className="grid gap-3 sm:grid-cols-3">
        <div>
          <label htmlFor="rt-db-name" className="mb-1 block text-xs font-medium text-slate-300">
            Target DB Name
          </label>
          <input
            id="rt-db-name"
            type="text"
            value={custom.dbName}
            onChange={(e) => onChange('dbName', e.target.value)}
            placeholder="wp_staging"
            className="w-full rounded-lg border border-slate-700 bg-slate-950 px-3 py-2 text-xs text-slate-100 outline-none focus:border-sky-500"
          />
        </div>
        <div>
          <label htmlFor="rt-db-user" className="mb-1 block text-xs font-medium text-slate-300">
            DB User
          </label>
          <input
            id="rt-db-user"
            type="text"
            value={custom.dbUser}
            onChange={(e) => onChange('dbUser', e.target.value)}
            className="w-full rounded-lg border border-slate-700 bg-slate-950 px-3 py-2 text-xs text-slate-100 outline-none focus:border-sky-500"
          />
        </div>
        <div>
          <label htmlFor="rt-db-pass" className="mb-1 block text-xs font-medium text-slate-300">
            DB Password (in-memory only)
          </label>
          <input
            id="rt-db-pass"
            type="password"
            value={custom.dbPassword}
            onChange={(e) => onChange('dbPassword', e.target.value)}
            className="w-full rounded-lg border border-slate-700 bg-slate-950 px-3 py-2 text-xs text-slate-100 outline-none focus:border-sky-500"
          />
        </div>
      </div>

      {custom.transferMode !== 'direct' ? (
        <div className="space-y-3 border-t border-slate-800 pt-3">
          <div className="grid gap-3 sm:grid-cols-4">
            <div className="sm:col-span-2">
              <label
                htmlFor="rt-ssh-host"
                className="mb-1 block text-xs font-medium text-slate-300"
              >
                SSH Host
              </label>
              <input
                id="rt-ssh-host"
                type="text"
                value={custom.sshHost}
                onChange={(e) => onChange('sshHost', e.target.value)}
                placeholder="staging.example.com"
                className="w-full rounded-lg border border-slate-700 bg-slate-950 px-3 py-2 text-xs text-slate-100 outline-none focus:border-sky-500"
              />
            </div>
            <div>
              <label
                htmlFor="rt-ssh-port"
                className="mb-1 block text-xs font-medium text-slate-300"
              >
                SSH Port
              </label>
              <input
                id="rt-ssh-port"
                type="number"
                min={1}
                max={65535}
                value={custom.sshPort}
                onChange={(e) => onChange('sshPort', parseIntSafe(e.target.value, 22, 1, 65535))}
                className="w-full rounded-lg border border-slate-700 bg-slate-950 px-3 py-2 text-xs text-slate-100 outline-none focus:border-sky-500"
              />
            </div>
            <div>
              <label
                htmlFor="rt-ssh-user"
                className="mb-1 block text-xs font-medium text-slate-300"
              >
                SSH User
              </label>
              <input
                id="rt-ssh-user"
                type="text"
                value={custom.sshUser}
                onChange={(e) => onChange('sshUser', e.target.value)}
                className="w-full rounded-lg border border-slate-700 bg-slate-950 px-3 py-2 text-xs text-slate-100 outline-none focus:border-sky-500"
              />
            </div>
          </div>

          <div className="grid gap-3 sm:grid-cols-2">
            <div>
              <label
                htmlFor="rt-ssh-auth"
                className="mb-1 block text-xs font-medium text-slate-300"
              >
                SSH Auth
              </label>
              <select
                id="rt-ssh-auth"
                value={custom.sshAuthType}
                onChange={(e) =>
                  onChange('sshAuthType', e.target.value as CustomTargetState['sshAuthType'])
                }
                className="w-full rounded-lg border border-slate-700 bg-slate-950 px-3 py-2 text-xs text-slate-100 outline-none focus:border-sky-500"
              >
                <option value="password">Password</option>
                <option value="key">Private Key File</option>
              </select>
            </div>
            {custom.sshAuthType === 'password' ? (
              <div>
                <label
                  htmlFor="rt-ssh-pass"
                  className="mb-1 block text-xs font-medium text-slate-300"
                >
                  SSH Password (in-memory only)
                </label>
                <input
                  id="rt-ssh-pass"
                  type="password"
                  value={custom.sshPassword}
                  onChange={(e) => onChange('sshPassword', e.target.value)}
                  className="w-full rounded-lg border border-slate-700 bg-slate-950 px-3 py-2 text-xs text-slate-100 outline-none focus:border-sky-500"
                />
              </div>
            ) : (
              <div>
                <label
                  htmlFor="rt-ssh-key-pass"
                  className="mb-1 block text-xs font-medium text-slate-300"
                >
                  Key Passphrase (optional)
                </label>
                <input
                  id="rt-ssh-key-pass"
                  type="password"
                  value={custom.sshKeyPassphrase}
                  onChange={(e) => onChange('sshKeyPassphrase', e.target.value)}
                  className="w-full rounded-lg border border-slate-700 bg-slate-950 px-3 py-2 text-xs text-slate-100 outline-none focus:border-sky-500"
                />
              </div>
            )}
          </div>

          {custom.sshAuthType === 'key' ? (
            <div>
              <label htmlFor="rt-ssh-key" className="mb-1 block text-xs font-medium text-slate-300">
                SSH Private Key Path
              </label>
              <div className="flex gap-2">
                <input
                  id="rt-ssh-key"
                  type="text"
                  value={custom.sshKeyPath}
                  onChange={(e) => onChange('sshKeyPath', e.target.value)}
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

          {custom.transferMode === 'ssh_sftp' ? (
            <div>
              <label htmlFor="rt-ssh-tmp" className="mb-1 block text-xs font-medium text-slate-300">
                Remote Temp Directory (optional, defaults to $HOME/tmp)
              </label>
              <input
                id="rt-ssh-tmp"
                type="text"
                value={custom.sshRemoteTmp}
                onChange={(e) => onChange('sshRemoteTmp', e.target.value)}
                placeholder="$HOME/tmp"
                className="w-full rounded-lg border border-slate-700 bg-slate-950 px-3 py-2 font-mono text-xs text-slate-100 outline-none focus:border-sky-500"
              />
            </div>
          ) : null}
        </div>
      ) : null}
    </div>
  )
}
