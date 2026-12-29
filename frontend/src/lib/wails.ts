import {
  CancelBackup,
  CheckDiskStatus,
  DeleteProfile,
  ExportProfilesDialog,
  GetDashboard,
  GetHistory,
  GetNotificationSettings,
  GetSettings,
  GetVersion,
  ImportProfilesDialog,
  OpenFolder,
  PickFile,
  PickFolder,
  PreviewPrune,
  ResetHostKeyFingerprint,
  RunAllDue,
  RunBackup,
  RunPrune,
  SaveNotificationSettings,
  SaveProfile,
  SaveSettings,
  TestConnection,
  TestNotification,
  ToggleProfileEnabled,
} from '../wailsjs/go/main/App'
import { models } from '../wailsjs/go/models'
import { EventsOff, EventsOn } from '../wailsjs/runtime/runtime'

export type ProgressEvent = {
  runId: string
  profileId: string
  stage: string
  bytesWritten: number
  totalBytes: number
  bytesPerSecond: number
  message: string
}

export type BackupCompletedEvent = {
  profileId: string
  run?: models.BackupRun
  error?: string
}

export const api = {
  getDashboard: () => GetDashboard(),
  saveProfile: (req: models.ProfileSaveRequest) => SaveProfile(req),
  deleteProfile: (id: string) => DeleteProfile(id),
  toggleProfileEnabled: (id: string, enabled: boolean) => ToggleProfileEnabled(id, enabled),
  resetHostKeyFingerprint: (id: string) => ResetHostKeyFingerprint(id),
  testConnection: (req: models.ProfileSaveRequest) => TestConnection(req),
  runBackup: (profileId: string) => RunBackup(profileId),
  runAllDue: () => RunAllDue(),
  cancelBackup: (profileId: string) => CancelBackup(profileId),
  previewPrune: (profileId: string) => PreviewPrune(profileId),
  runPrune: (profileId: string) => RunPrune(profileId),
  getHistory: (profileId: string, limit = 100) => GetHistory(profileId, limit),
  getSettings: () => GetSettings(),
  getNotificationSettings: () => GetNotificationSettings(),
  saveNotificationSettings: (req: models.NotificationSaveRequest) => SaveNotificationSettings(req),
  testNotification: (req: models.NotificationSaveRequest, channel: string) =>
    TestNotification(req, channel),
  getVersion: () => GetVersion(),
  saveSettings: (cfg: models.AppSettings) => SaveSettings(cfg),
  checkDiskStatus: (path: string) => CheckDiskStatus(path),
  pickFolder: (title: string) => PickFolder(title),
  pickFile: (title: string) => PickFile(title),
  openFolder: (path: string) => OpenFolder(path),
  exportProfilesDialog: (passphrase: string) => ExportProfilesDialog(passphrase),
  importProfilesDialog: (passphrase: string, overwrite: boolean) =>
    ImportProfilesDialog(passphrase, overwrite),
  onProgress: (cb: (ev: ProgressEvent) => void) => {
    EventsOn('backup:progress', cb)
    return () => EventsOff('backup:progress')
  },
  onCompleted: (cb: (ev: BackupCompletedEvent) => void) => {
    EventsOn('backup:completed', cb)
    return () => EventsOff('backup:completed')
  },
  onScheduleUpdated: (cb: () => void) => {
    EventsOn('schedule:updated', cb)
    return () => EventsOff('schedule:updated')
  },
  onCleanupCompleted: (cb: (summary: models.PruneSummary) => void) => {
    EventsOn('retention:cleaned', cb)
    return () => EventsOff('retention:cleaned')
  },
}

export { models }
