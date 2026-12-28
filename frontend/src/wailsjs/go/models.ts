export namespace models {
	
	export class AppSettings {
	    maxConcurrentJobs: number;
	    minFreeDiskGb: number;
	    hardStopOnLowDisk: boolean;
	    mysqldumpPath: string;
	    startMinimized: boolean;
	    startOnLogin: boolean;
	
	    static createFrom(source: any = {}) {
	        return new AppSettings(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.maxConcurrentJobs = source["maxConcurrentJobs"];
	        this.minFreeDiskGb = source["minFreeDiskGb"];
	        this.hardStopOnLowDisk = source["hardStopOnLowDisk"];
	        this.mysqldumpPath = source["mysqldumpPath"];
	        this.startMinimized = source["startMinimized"];
	        this.startOnLogin = source["startOnLogin"];
	    }
	}
	export class BackupRun {
	    id: string;
	    profileId: string;
	    status: string;
	    trigger: string;
	    transferMode: string;
	    filePath: string;
	    bytesWritten: number;
	    crcVerified: boolean;
	    errorMessage: string;
	    warningMessage: string;
	    startedAt: string;
	    finishedAt: string;
	    durationMs: number;
	    prunedAt: string;
	
	    static createFrom(source: any = {}) {
	        return new BackupRun(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.id = source["id"];
	        this.profileId = source["profileId"];
	        this.status = source["status"];
	        this.trigger = source["trigger"];
	        this.transferMode = source["transferMode"];
	        this.filePath = source["filePath"];
	        this.bytesWritten = source["bytesWritten"];
	        this.crcVerified = source["crcVerified"];
	        this.errorMessage = source["errorMessage"];
	        this.warningMessage = source["warningMessage"];
	        this.startedAt = source["startedAt"];
	        this.finishedAt = source["finishedAt"];
	        this.durationMs = source["durationMs"];
	        this.prunedAt = source["prunedAt"];
	    }
	}
	export class TestStepResult {
	    name: string;
	    passed: boolean;
	    message: string;
	    warning?: string;
	
	    static createFrom(source: any = {}) {
	        return new TestStepResult(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.name = source["name"];
	        this.passed = source["passed"];
	        this.message = source["message"];
	        this.warning = source["warning"];
	    }
	}
	export class ConnectionTestResult {
	    success: boolean;
	    steps: TestStepResult[];
	    hostKeyFp?: string;
	    dumpBinary?: string;
	    dumpVersion?: string;
	
	    static createFrom(source: any = {}) {
	        return new ConnectionTestResult(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.success = source["success"];
	        this.steps = this.convertValues(source["steps"], TestStepResult);
	        this.hostKeyFp = source["hostKeyFp"];
	        this.dumpBinary = source["dumpBinary"];
	        this.dumpVersion = source["dumpVersion"];
	    }
	
		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}
	export class DiskStatus {
	    path: string;
	    totalBytes: number;
	    availableBytes: number;
	    lowSpace: boolean;
	    error?: string;
	
	    static createFrom(source: any = {}) {
	        return new DiskStatus(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.path = source["path"];
	        this.totalBytes = source["totalBytes"];
	        this.availableBytes = source["availableBytes"];
	        this.lowSpace = source["lowSpace"];
	        this.error = source["error"];
	    }
	}
	export class ImportResult {
	    imported: number;
	    updated: number;
	    skipped: number;
	
	    static createFrom(source: any = {}) {
	        return new ImportResult(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.imported = source["imported"];
	        this.updated = source["updated"];
	        this.skipped = source["skipped"];
	    }
	}
	export class NotificationChannelResult {
	    channel: string;
	    success: boolean;
	    message: string;
	
	    static createFrom(source: any = {}) {
	        return new NotificationChannelResult(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.channel = source["channel"];
	        this.success = source["success"];
	        this.message = source["message"];
	    }
	}
	export class NotificationSecretUpdates {
	    smtpPassword?: string;
	    googleChatWebhook?: string;
	    slackWebhook?: string;
	
	    static createFrom(source: any = {}) {
	        return new NotificationSecretUpdates(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.smtpPassword = source["smtpPassword"];
	        this.googleChatWebhook = source["googleChatWebhook"];
	        this.slackWebhook = source["slackWebhook"];
	    }
	}
	export class NotificationSettings {
	    enabled: boolean;
	    notifyOnCancelled: boolean;
	    notifyOnWarnings: boolean;
	    smtpEnabled: boolean;
	    smtpHost: string;
	    smtpPort: number;
	    smtpSecurity: string;
	    smtpUser: string;
	    hasSmtpPassword: boolean;
	    smtpFrom: string;
	    smtpTo: string;
	    googleChatEnabled: boolean;
	    hasGoogleChatWebhook: boolean;
	    slackEnabled: boolean;
	    hasSlackWebhook: boolean;
	
	    static createFrom(source: any = {}) {
	        return new NotificationSettings(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.enabled = source["enabled"];
	        this.notifyOnCancelled = source["notifyOnCancelled"];
	        this.notifyOnWarnings = source["notifyOnWarnings"];
	        this.smtpEnabled = source["smtpEnabled"];
	        this.smtpHost = source["smtpHost"];
	        this.smtpPort = source["smtpPort"];
	        this.smtpSecurity = source["smtpSecurity"];
	        this.smtpUser = source["smtpUser"];
	        this.hasSmtpPassword = source["hasSmtpPassword"];
	        this.smtpFrom = source["smtpFrom"];
	        this.smtpTo = source["smtpTo"];
	        this.googleChatEnabled = source["googleChatEnabled"];
	        this.hasGoogleChatWebhook = source["hasGoogleChatWebhook"];
	        this.slackEnabled = source["slackEnabled"];
	        this.hasSlackWebhook = source["hasSlackWebhook"];
	    }
	}
	export class NotificationSaveRequest {
	    settings: NotificationSettings;
	    secrets: NotificationSecretUpdates;
	
	    static createFrom(source: any = {}) {
	        return new NotificationSaveRequest(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.settings = this.convertValues(source["settings"], NotificationSettings);
	        this.secrets = this.convertValues(source["secrets"], NotificationSecretUpdates);
	    }
	
		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}
	
	
	export class Profile {
	    id: string;
	    name: string;
	    enabled: boolean;
	    dbEngine: string;
	    dbHost: string;
	    dbPort: number;
	    dbName: string;
	    dbUser: string;
	    hasDbPassword: boolean;
	    transferMode: string;
	    sshHost: string;
	    sshPort: number;
	    sshUser: string;
	    sshAuthType: string;
	    hasSshPassword: boolean;
	    sshKeyPath: string;
	    hasSshKeyPassphrase: boolean;
	    sshHostKeyFingerprint: string;
	    sshRemoteTmp: string;
	    localDest: string;
	    gzipLevel: number;
	    dumpRoutines: boolean;
	    dumpTriggers: boolean;
	    dumpEvents: boolean;
	    cronExpr: string;
	    runMissedOnStartup: boolean;
	    retentionCount: number;
	    sizeChangeWarnPercent: number;
	    timeoutSeconds: number;
	    createdAt: string;
	    updatedAt: string;
	
	    static createFrom(source: any = {}) {
	        return new Profile(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.id = source["id"];
	        this.name = source["name"];
	        this.enabled = source["enabled"];
	        this.dbEngine = source["dbEngine"];
	        this.dbHost = source["dbHost"];
	        this.dbPort = source["dbPort"];
	        this.dbName = source["dbName"];
	        this.dbUser = source["dbUser"];
	        this.hasDbPassword = source["hasDbPassword"];
	        this.transferMode = source["transferMode"];
	        this.sshHost = source["sshHost"];
	        this.sshPort = source["sshPort"];
	        this.sshUser = source["sshUser"];
	        this.sshAuthType = source["sshAuthType"];
	        this.hasSshPassword = source["hasSshPassword"];
	        this.sshKeyPath = source["sshKeyPath"];
	        this.hasSshKeyPassphrase = source["hasSshKeyPassphrase"];
	        this.sshHostKeyFingerprint = source["sshHostKeyFingerprint"];
	        this.sshRemoteTmp = source["sshRemoteTmp"];
	        this.localDest = source["localDest"];
	        this.gzipLevel = source["gzipLevel"];
	        this.dumpRoutines = source["dumpRoutines"];
	        this.dumpTriggers = source["dumpTriggers"];
	        this.dumpEvents = source["dumpEvents"];
	        this.cronExpr = source["cronExpr"];
	        this.runMissedOnStartup = source["runMissedOnStartup"];
	        this.retentionCount = source["retentionCount"];
	        this.sizeChangeWarnPercent = source["sizeChangeWarnPercent"];
	        this.timeoutSeconds = source["timeoutSeconds"];
	        this.createdAt = source["createdAt"];
	        this.updatedAt = source["updatedAt"];
	    }
	}
	export class ProfileDashboardItem {
	    profile: Profile;
	    isRunning: boolean;
	    lastRun?: BackupRun;
	    nextRun?: string;
	
	    static createFrom(source: any = {}) {
	        return new ProfileDashboardItem(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.profile = this.convertValues(source["profile"], Profile);
	        this.isRunning = source["isRunning"];
	        this.lastRun = this.convertValues(source["lastRun"], BackupRun);
	        this.nextRun = source["nextRun"];
	    }
	
		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}
	export class SecretUpdates {
	    dbPassword?: string;
	    sshPassword?: string;
	    sshKeyPassphrase?: string;
	
	    static createFrom(source: any = {}) {
	        return new SecretUpdates(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.dbPassword = source["dbPassword"];
	        this.sshPassword = source["sshPassword"];
	        this.sshKeyPassphrase = source["sshKeyPassphrase"];
	    }
	}
	export class ProfileSaveRequest {
	    profile: Profile;
	    secrets: SecretUpdates;
	
	    static createFrom(source: any = {}) {
	        return new ProfileSaveRequest(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.profile = this.convertValues(source["profile"], Profile);
	        this.secrets = this.convertValues(source["secrets"], SecretUpdates);
	    }
	
		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}
	

}

export namespace version {
	
	export class Info {
	    version: string;
	    commit: string;
	    buildDate: string;
	    goVersion: string;
	    os: string;
	    arch: string;
	
	    static createFrom(source: any = {}) {
	        return new Info(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.version = source["version"];
	        this.commit = source["commit"];
	        this.buildDate = source["buildDate"];
	        this.goVersion = source["goVersion"];
	        this.os = source["os"];
	        this.arch = source["arch"];
	    }
	}

}

