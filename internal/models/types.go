package models

// Transfer mode constants matching the CHECK constraint in the profiles table.
const (
	TransferModeSSHStream = "ssh_stream"
	TransferModeSSHSFTP   = "ssh_sftp"
	TransferModeDirect    = "direct"
)

// SSH authentication type constants.
const (
	SSHAuthPassword = "password"
	SSHAuthKey      = "key"
)

// Backup run status constants.
const (
	RunStatusRunning   = "running"
	RunStatusSuccess   = "success"
	RunStatusFailed    = "failed"
	RunStatusCancelled = "cancelled"
)

// Backup run trigger constants.
const (
	RunTriggerManual   = "manual"
	RunTriggerSchedule = "schedule"
	RunTriggerCLI      = "cli"
)

// Retention mode constants matching the CHECK constraint in the profiles table.
const (
	RetentionModeDays  = "days"
	RetentionModeCount = "count"
	RetentionModeBoth  = "both"
	RetentionModeGFS   = "gfs"
)

// Pruned reason constants recorded in backup_runs.pruned_reason.
const (
	PrunedReasonAge     = "retention_age"
	PrunedReasonCount   = "retention_count"
	PrunedReasonGFS     = "retention_gfs"
	PrunedReasonManual  = "manual"
	PrunedReasonMissing = "missing_on_disk"
)

// RetentionGFS configures Grandfather-Father-Son tiered retention buckets.
type RetentionGFS struct {
	Daily   int `json:"daily"`
	Weekly  int `json:"weekly"`
	Monthly int `json:"monthly"`
}

// Profile represents a database backup configuration without exposing raw secrets.
type Profile struct {
	ID                    string        `json:"id"`
	Name                  string        `json:"name"`
	Enabled               bool          `json:"enabled"`
	DBEngine              string        `json:"dbEngine"`
	DBHost                string        `json:"dbHost"`
	DBPort                int           `json:"dbPort"`
	DBName                string        `json:"dbName"`
	DBUser                string        `json:"dbUser"`
	HasDBPassword         bool          `json:"hasDbPassword"`
	TransferMode          string        `json:"transferMode"`
	SSHHost               string        `json:"sshHost"`
	SSHPort               int           `json:"sshPort"`
	SSHUser               string        `json:"sshUser"`
	SSHAuthType           string        `json:"sshAuthType"`
	HasSSHPassword        bool          `json:"hasSshPassword"`
	SSHKeyPath            string        `json:"sshKeyPath"`
	HasSSHKeyPassphrase   bool          `json:"hasSshKeyPassphrase"`
	SSHHostKeyFingerprint string        `json:"sshHostKeyFingerprint"`
	SSHRemoteTmp          string        `json:"sshRemoteTmp"`
	LocalDest             string        `json:"localDest"`
	GzipLevel             int           `json:"gzipLevel"`
	DumpRoutines          bool          `json:"dumpRoutines"`
	DumpTriggers          bool          `json:"dumpTriggers"`
	DumpEvents            bool          `json:"dumpEvents"`
	CronExpr              string        `json:"cronExpr"`
	RunMissedOnStartup    bool          `json:"runMissedOnStartup"`
	AutoCleanup           bool          `json:"autoCleanup"`
	RetentionMode         string        `json:"retentionMode"`
	RetentionDays         int           `json:"retentionDays"`
	RetentionCount        int           `json:"retentionCount"`
	RetentionMinKeep      int           `json:"retentionMinKeep"`
	RetentionGFS          *RetentionGFS `json:"retentionGfs,omitempty"`
	SizeChangeWarnPercent int           `json:"sizeChangeWarnPercent"`
	TimeoutSeconds        int           `json:"timeoutSeconds"`
	CreatedAt             string        `json:"createdAt"`
	UpdatedAt             string        `json:"updatedAt"`
}

// ProfileSecrets holds decrypted credentials strictly in memory.
type ProfileSecrets struct {
	DBPassword       string `json:"-"`
	SSHPassword      string `json:"-"`
	SSHKeyPassphrase string `json:"-"`
}

// SecretUpdates allows partial updates to profile secrets:
// nil = leave unchanged, "" = clear stored secret, non-empty = encrypt and replace.
type SecretUpdates struct {
	DBPassword       *string `json:"dbPassword,omitempty"`
	SSHPassword      *string `json:"sshPassword,omitempty"`
	SSHKeyPassphrase *string `json:"sshKeyPassphrase,omitempty"`
}

// BackupRun records a single backup execution and its verification status.
type BackupRun struct {
	ID           string `json:"id"`
	ProfileID    string `json:"profileId"`
	Status       string `json:"status"`
	Trigger      string `json:"trigger"`
	TransferMode string `json:"transferMode"`
	FilePath     string `json:"filePath"`
	BytesWritten int64  `json:"bytesWritten"`
	CRCVerified    bool   `json:"crcVerified"`
	ErrorMessage   string `json:"errorMessage"`
	WarningMessage string `json:"warningMessage"`
	StartedAt      string `json:"startedAt"`
	FinishedAt   string `json:"finishedAt"`
	DurationMs     int64  `json:"durationMs"`
	PrunedAt       string `json:"prunedAt"`
	PrunedReason   string `json:"prunedReason"`
}

// AppSettings holds global application configuration persisted in SQLite.
type AppSettings struct {
	MaxConcurrentJobs       int    `json:"maxConcurrentJobs"`
	MinFreeDiskGB           int    `json:"minFreeDiskGb"`
	HardStopOnLowDisk       bool   `json:"hardStopOnLowDisk"`
	MysqldumpPath           string `json:"mysqldumpPath"`
	StartMinimized          bool   `json:"startMinimized"`
	StartOnLogin            bool   `json:"startOnLogin"`
	AutoCleanupSweepEnabled bool   `json:"autoCleanupSweepEnabled"`
	CleanupCron             string `json:"cleanupCron"`
}

// DefaultAppSettings returns sensible defaults for global application settings.
func DefaultAppSettings() AppSettings {
	return AppSettings{
		MaxConcurrentJobs:       3,
		MinFreeDiskGB:           20,
		AutoCleanupSweepEnabled: true,
		CleanupCron:             "30 4 * * *",
	}
}

// PruneCandidate describes a backup run targeted by retention cleanup (dry-run or executed).
type PruneCandidate struct {
	RunID         string `json:"runId"`
	ProfileID     string `json:"profileId"`
	ProfileName   string `json:"profileName"`
	FilePath      string `json:"filePath"`
	BytesWritten  int64  `json:"bytesWritten"`
	StartedAt     string `json:"startedAt"`
	Reason        string `json:"reason"`
	MissingOnDisk bool   `json:"missingOnDisk"`
}

// PruneProfileSummary summarizes retention cleanup for a single profile.
type PruneProfileSummary struct {
	ProfileID      string           `json:"profileId"`
	ProfileName    string           `json:"profileName"`
	Skipped        bool             `json:"skipped"`
	SkipReason     string           `json:"skipReason,omitempty"`
	Candidates     []PruneCandidate `json:"candidates"`
	DeletedCount   int              `json:"deletedCount"`
	MissingCount   int              `json:"missingCount"`
	ReclaimedBytes int64            `json:"reclaimedBytes"`
	Errors         []string         `json:"errors,omitempty"`
}

// PruneSummary aggregates retention cleanup results across one or more profiles.
type PruneSummary struct {
	DryRun              bool                  `json:"dryRun"`
	Profiles            []PruneProfileSummary `json:"profiles"`
	TotalDeleted        int                   `json:"totalDeleted"`
	TotalMissing        int                   `json:"totalMissing"`
	TotalReclaimedBytes int64                 `json:"totalReclaimedBytes"`
	CompletedAt         string                `json:"completedAt"`
}

// ProgressEvent reports real-time progress during backup execution.
type ProgressEvent struct {
	RunID          string  `json:"runId"`
	ProfileID      string  `json:"profileId"`
	Stage          string  `json:"stage"`
	BytesWritten   int64   `json:"bytesWritten"`
	TotalBytes     int64   `json:"totalBytes"`
	BytesPerSecond float64 `json:"bytesPerSecond"`
	Message        string  `json:"message"`
}

// TestStepResult represents the result of one categorized connection test step.
type TestStepResult struct {
	Name    string `json:"name"`
	Passed  bool   `json:"passed"`
	Message string `json:"message"`
	Warning string `json:"warning,omitempty"`
}

// ConnectionTestResult aggregates all connection test step outcomes.
type ConnectionTestResult struct {
	Success     bool             `json:"success"`
	Steps       []TestStepResult `json:"steps"`
	HostKeyFP   string           `json:"hostKeyFp,omitempty"`
	DumpBinary  string           `json:"dumpBinary,omitempty"`
	DumpVersion string           `json:"dumpVersion,omitempty"`
}

// NewDefaultProfile returns a Profile pre-populated with recommended defaults.
func NewDefaultProfile() Profile {
	return Profile{
		Enabled:            true,
		DBEngine:           "mysql",
		DBHost:             "127.0.0.1",
		DBPort:             3306,
		TransferMode:       TransferModeSSHStream,
		SSHPort:            22,
		SSHAuthType:        SSHAuthPassword,
		GzipLevel:          3,
		DumpRoutines:       false,
		DumpTriggers:       true,
		DumpEvents:         false,
		RunMissedOnStartup:    true,
		AutoCleanup:           true,
		RetentionMode:         RetentionModeDays,
		RetentionDays:         30,
		RetentionCount:        0,
		RetentionMinKeep:      1,
		SizeChangeWarnPercent: 20,
		TimeoutSeconds:        1800,
	}
}

// ProfileDashboardItem combines a profile with live runtime state for the desktop UI.
type ProfileDashboardItem struct {
	Profile   Profile    `json:"profile"`
	IsRunning bool       `json:"isRunning"`
	LastRun   *BackupRun `json:"lastRun,omitempty"`
	NextRun   string     `json:"nextRun,omitempty"`
}

// ProfileSaveRequest carries profile fields and optional secret updates from the UI.
type ProfileSaveRequest struct {
	Profile Profile       `json:"profile"`
	Secrets SecretUpdates `json:"secrets"`
}

// ImportResult summarizes an encrypted profile bundle import operation.
type ImportResult struct {
	Imported int `json:"imported"`
	Updated  int `json:"updated"`
	Skipped  int `json:"skipped"`
}

// DiskStatus summarizes drive/mount availability and free space for UI display.
type DiskStatus struct {
	Path           string `json:"path"`
	TotalBytes     uint64 `json:"totalBytes"`
	AvailableBytes uint64 `json:"availableBytes"`
	LowSpace       bool   `json:"lowSpace"`
	Error          string `json:"error,omitempty"`
}

// BackupCompletedEvent is emitted over Wails IPC when a backup run finishes.
type BackupCompletedEvent struct {
	ProfileID string     `json:"profileId"`
	Run       *BackupRun `json:"run,omitempty"`
	Error     string     `json:"error,omitempty"`
}

// NotificationSettings configures failure notifications without exposing raw secrets.
type NotificationSettings struct {
	Enabled              bool   `json:"enabled"`
	NotifyOnCancelled    bool   `json:"notifyOnCancelled"`
	NotifyOnWarnings     bool   `json:"notifyOnWarnings"`
	SMTPEnabled          bool   `json:"smtpEnabled"`
	SMTPHost             string `json:"smtpHost"`
	SMTPPort             int    `json:"smtpPort"`
	SMTPSecurity         string `json:"smtpSecurity"` // "starttls", "tls", or "none"
	SMTPUser             string `json:"smtpUser"`
	HasSMTPPassword      bool   `json:"hasSmtpPassword"`
	SMTPFrom             string `json:"smtpFrom"`
	SMTPTo               string `json:"smtpTo"`
	GoogleChatEnabled    bool   `json:"googleChatEnabled"`
	HasGoogleChatWebhook bool   `json:"hasGoogleChatWebhook"`
	SlackEnabled         bool   `json:"slackEnabled"`
	HasSlackWebhook      bool   `json:"hasSlackWebhook"`
}

// DefaultNotificationSettings returns safe defaults for notification settings.
func DefaultNotificationSettings() NotificationSettings {
	return NotificationSettings{
		NotifyOnWarnings: true,
		SMTPPort:         587,
		SMTPSecurity:     "starttls",
	}
}

// NotificationSecrets holds decrypted notification credentials strictly in memory.
type NotificationSecrets struct {
	SMTPPassword      string `json:"-"`
	GoogleChatWebhook string `json:"-"`
	SlackWebhook      string `json:"-"`
}

// NotificationSecretUpdates allows partial updates to notification secrets:
// nil = keep existing, "" = clear, non-empty = encrypt and replace.
type NotificationSecretUpdates struct {
	SMTPPassword      *string `json:"smtpPassword,omitempty"`
	GoogleChatWebhook *string `json:"googleChatWebhook,omitempty"`
	SlackWebhook      *string `json:"slackWebhook,omitempty"`
}

// NotificationSaveRequest carries non-secret settings and optional secret updates.
type NotificationSaveRequest struct {
	Settings NotificationSettings      `json:"settings"`
	Secrets  NotificationSecretUpdates `json:"secrets"`
}

// NotificationChannelResult reports delivery outcome for a single notification channel.
type NotificationChannelResult struct {
	Channel string `json:"channel"`
	Success bool   `json:"success"`
	Message string `json:"message"`
}

// Restore operation constants matching the CHECK constraint in the restore_runs table.
const (
	RestoreOpVerifyFile  = "verify_file"
	RestoreOpTestRestore = "test_restore"
	RestoreOpRestore     = "restore"
)

// Restore target mode constants.
const (
	RestoreTargetOriginal = "original"
	RestoreTargetProfile  = "profile"
	RestoreTargetCustom   = "custom"
)

// RestoreTarget describes where a restore or live test-restore runs without storing secrets.
type RestoreTarget struct {
	Mode                  string `json:"mode"`
	ProfileID             string `json:"profileId,omitempty"`
	TransferMode          string `json:"transferMode,omitempty"`
	DBHost                string `json:"dbHost,omitempty"`
	DBPort                int    `json:"dbPort,omitempty"`
	DBName                string `json:"dbName,omitempty"`
	DBUser                string `json:"dbUser,omitempty"`
	SSHHost               string `json:"sshHost,omitempty"`
	SSHPort               int    `json:"sshPort,omitempty"`
	SSHUser               string `json:"sshUser,omitempty"`
	SSHAuthType           string `json:"sshAuthType,omitempty"`
	SSHKeyPath            string `json:"sshKeyPath,omitempty"`
	SSHHostKeyFingerprint string `json:"sshHostKeyFingerprint,omitempty"`
	SSHRemoteTmp          string `json:"sshRemoteTmp,omitempty"`
}

// RestoreTargetSecrets holds in-memory credentials for an ad-hoc custom restore target.
// These are strictly transient and are never persisted to SQLite or written to logs.
type RestoreTargetSecrets struct {
	DBPassword       string `json:"dbPassword,omitempty"`
	SSHPassword      string `json:"sshPassword,omitempty"`
	SSHKeyPassphrase string `json:"sshKeyPassphrase,omitempty"`
}

// RestoreOptions configures compatibility filters, target prep, and safety guards.
type RestoreOptions struct {
	TransferMode        string `json:"transferMode,omitempty"`
	StripDefiner        bool   `json:"stripDefiner"`
	StripMariaDBSandbox bool   `json:"stripMariadbSandbox"`
	StripGTID           bool   `json:"stripGtid"`
	CreateDBIfMissing   bool   `json:"createDbIfMissing"`
	DropExistingTables  bool   `json:"dropExistingTables"`
	TakeSafetyBackup    bool   `json:"takeSafetyBackup"`
	KeepTestDB          bool   `json:"keepTestDb"`
	Force               bool   `json:"force,omitempty"`
	DockerImage         string `json:"dockerImage,omitempty"`
	ConfirmDBName       string `json:"confirmDbName,omitempty"`
}

// RestoreRequest carries the inputs for target checks, live test-restores, and restores.
type RestoreRequest struct {
	SourceRunID    string               `json:"sourceRunId,omitempty"`
	SourceFilePath string               `json:"sourceFilePath,omitempty"`
	Target         RestoreTarget        `json:"target"`
	TargetSecrets  RestoreTargetSecrets `json:"targetSecrets"`
	Options        RestoreOptions       `json:"options"`
}

// BackupInspectResult reports Level 1 offline verification and SQL structure inspection results.
type BackupInspectResult struct {
	FilePath          string   `json:"filePath"`
	IsGzip            bool     `json:"isGzip"`
	CompressedBytes   int64    `json:"compressedBytes"`
	UncompressedBytes int64    `json:"uncompressedBytes"`
	TrailerFound      bool     `json:"trailerFound"`
	SourceHeader      string   `json:"sourceHeader"`
	SourceDBName      string   `json:"sourceDbName"`
	TableCount        int      `json:"tableCount"`
	Tables            []string `json:"tables"`
	InsertCount       int      `json:"insertCount"`
	ViewCount         int      `json:"viewCount"`
	TriggerCount      int      `json:"triggerCount"`
	RoutineCount      int      `json:"routineCount"`
	HasDefiner        bool     `json:"hasDefiner"`
	HasMariaDBSandbox bool     `json:"hasMariadbSandbox"`
	HasGTIDPurged     bool     `json:"hasGtidPurged"`
	Warnings          []string `json:"warnings"`
	Valid             bool     `json:"valid"`
	Error             string   `json:"error,omitempty"`
}

// RestoreTargetCheckResult aggregates pre-flight check outcomes for a restore target.
type RestoreTargetCheckResult struct {
	Success        bool             `json:"success"`
	TargetExists   bool             `json:"targetExists"`
	ExistingTables int              `json:"existingTables"`
	ServerVersion  string           `json:"serverVersion"`
	IsMariaDB      bool             `json:"isMariadb"`
	HostKeyFP      string           `json:"hostKeyFp,omitempty"`
	Steps          []TestStepResult `json:"steps"`
}

// RestoreProgressEvent reports real-time progress during test-restore or restore operations.
type RestoreProgressEvent struct {
	RestoreID      string  `json:"restoreId"`
	Operation      string  `json:"operation"`
	Stage          string  `json:"stage"`
	BytesProcessed int64   `json:"bytesProcessed"`
	TotalBytes     int64   `json:"totalBytes"`
	BytesPerSecond float64 `json:"bytesPerSecond"`
	Message        string  `json:"message"`
}

// RestoreRun records an audit entry for a verify_file, test_restore, or restore operation.
type RestoreRun struct {
	ID                 string   `json:"id"`
	Operation          string   `json:"operation"`
	SourceRunID        string   `json:"sourceRunId"`
	SourceProfileID    string   `json:"sourceProfileId"`
	SourceFilePath     string   `json:"sourceFilePath"`
	TargetProfileID    string   `json:"targetProfileId"`
	TargetLabel        string   `json:"targetLabel"`
	TargetTransferMode string   `json:"targetTransferMode"`
	Status             string   `json:"status"`
	Trigger            string   `json:"trigger"`
	SafetyBackupRunID  string   `json:"safetyBackupRunId"`
	BytesProcessed     int64    `json:"bytesProcessed"`
	TablesCount        int      `json:"tablesCount"`
	Warnings           []string `json:"warnings"`
	ErrorMessage       string   `json:"errorMessage"`
	StartedAt          string   `json:"startedAt"`
	FinishedAt         string   `json:"finishedAt"`
	DurationMs         int64    `json:"durationMs"`
}
