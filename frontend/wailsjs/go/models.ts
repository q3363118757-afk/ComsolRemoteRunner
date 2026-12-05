export namespace config {
	
	export class ServerProfile {
	    id: string;
	    name: string;
	    host: string;
	    port: number;
	    username: string;
	    authMethod: string;
	    password: string;
	    privateKeyPath: string;
	    passphrase: string;
	    remoteRoot: string;
	    comsolBatchPath: string;
	    isVPN: boolean;
	    timeoutSec: number;
	    webhookUrl: string;
	
	    static createFrom(source: any = {}) {
	        return new ServerProfile(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.id = source["id"];
	        this.name = source["name"];
	        this.host = source["host"];
	        this.port = source["port"];
	        this.username = source["username"];
	        this.authMethod = source["authMethod"];
	        this.password = source["password"];
	        this.privateKeyPath = source["privateKeyPath"];
	        this.passphrase = source["passphrase"];
	        this.remoteRoot = source["remoteRoot"];
	        this.comsolBatchPath = source["comsolBatchPath"];
	        this.isVPN = source["isVPN"];
	        this.timeoutSec = source["timeoutSec"];
	        this.webhookUrl = source["webhookUrl"];
	    }
	}
	export class AppConfig {
	    activeProfileId: string;
	    profiles: ServerProfile[];
	    lastUserName: string;
	    lastLocalOutputDir: string;
	    theme: string;
	    defaultTransferMode: string;
	    minimizeToTray: boolean;
	    autoConnectOnStart: boolean;
	
	    static createFrom(source: any = {}) {
	        return new AppConfig(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.activeProfileId = source["activeProfileId"];
	        this.profiles = this.convertValues(source["profiles"], ServerProfile);
	        this.lastUserName = source["lastUserName"];
	        this.lastLocalOutputDir = source["lastLocalOutputDir"];
	        this.theme = source["theme"];
	        this.defaultTransferMode = source["defaultTransferMode"];
	        this.minimizeToTray = source["minimizeToTray"];
	        this.autoConnectOnStart = source["autoConnectOnStart"];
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

export namespace main {
	
	export class MphInspectResult {
	    metadata?: mph.ModelMetadata;
	    versionCheck: mph.VersionCheck;
	
	    static createFrom(source: any = {}) {
	        return new MphInspectResult(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.metadata = this.convertValues(source["metadata"], mph.ModelMetadata);
	        this.versionCheck = this.convertValues(source["versionCheck"], mph.VersionCheck);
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

export namespace mph {
	
	export class StudyStep {
	    op: string;
	    tag: string;
	    name: string;
	
	    static createFrom(source: any = {}) {
	        return new StudyStep(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.op = source["op"];
	        this.tag = source["tag"];
	        this.name = source["name"];
	    }
	}
	export class StudyInfo {
	    tag: string;
	    name: string;
	    steps: StudyStep[];
	
	    static createFrom(source: any = {}) {
	        return new StudyInfo(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.tag = source["tag"];
	        this.name = source["name"];
	        this.steps = this.convertValues(source["steps"], StudyStep);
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
	export class ModelMetadata {
	    filePath: string;
	    fileName: string;
	    fileSize: number;
	    rawFileVersion: string;
	    comsolVersion: string;
	    usedLicenses: string[];
	    physicsModules: string[];
	    studies: StudyInfo[];
	    parseWarnings: string[];
	
	    static createFrom(source: any = {}) {
	        return new ModelMetadata(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.filePath = source["filePath"];
	        this.fileName = source["fileName"];
	        this.fileSize = source["fileSize"];
	        this.rawFileVersion = source["rawFileVersion"];
	        this.comsolVersion = source["comsolVersion"];
	        this.usedLicenses = source["usedLicenses"];
	        this.physicsModules = source["physicsModules"];
	        this.studies = this.convertValues(source["studies"], StudyInfo);
	        this.parseWarnings = source["parseWarnings"];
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
	
	
	export class VersionCheck {
	    status: string;
	    message: string;
	
	    static createFrom(source: any = {}) {
	        return new VersionCheck(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.status = source["status"];
	        this.message = source["message"];
	    }
	}

}

export namespace runner {
	
	export class SubmitRequest {
	    localMphPath: string;
	    userName: string;
	    note: string;
	    studies: store.SelectedStudy[];
	    np: number;
	    localOutputDir: string;
	    transferMode: string;
	    extraArgs: string;
	    customTmpDir: string;
	
	    static createFrom(source: any = {}) {
	        return new SubmitRequest(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.localMphPath = source["localMphPath"];
	        this.userName = source["userName"];
	        this.note = source["note"];
	        this.studies = this.convertValues(source["studies"], store.SelectedStudy);
	        this.np = source["np"];
	        this.localOutputDir = source["localOutputDir"];
	        this.transferMode = source["transferMode"];
	        this.extraArgs = source["extraArgs"];
	        this.customTmpDir = source["customTmpDir"];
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

export namespace sshclient {
	
	export class ActiveSolverProc {
	    pid: number;
	    name: string;
	    category: string;
	    memoryGb: number;
	    runtimeMinutes: number;
	    commandHint: string;
	
	    static createFrom(source: any = {}) {
	        return new ActiveSolverProc(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.pid = source["pid"];
	        this.name = source["name"];
	        this.category = source["category"];
	        this.memoryGb = source["memoryGb"];
	        this.runtimeMinutes = source["runtimeMinutes"];
	        this.commandHint = source["commandHint"];
	    }
	}
	export class DiskStatus {
	    drive: string;
	    totalGb: number;
	    freeGb: number;
	    usedPct: number;
	    level: string;
	
	    static createFrom(source: any = {}) {
	        return new DiskStatus(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.drive = source["drive"];
	        this.totalGb = source["totalGb"];
	        this.freeGb = source["freeGb"];
	        this.usedPct = source["usedPct"];
	        this.level = source["level"];
	    }
	}
	export class RemoteDirUsage {
	    name: string;
	    path: string;
	    sizeGb: number;
	
	    static createFrom(source: any = {}) {
	        return new RemoteDirUsage(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.name = source["name"];
	        this.path = source["path"];
	        this.sizeGb = source["sizeGb"];
	    }
	}
	export class EnvironmentReport {
	    connected: boolean;
	    checkedAt: string;
	    host: string;
	    hostname: string;
	    osVersion: string;
	    cpuName: string;
	    physicalCores: number;
	    logicalCores: number;
	    cpuLoadPct: number;
	    totalMemGb: number;
	    freeMemGb: number;
	    usedMemPct: number;
	    comsolOk: boolean;
	    comsolVersion: string;
	    comsolPath: string;
	    licenseOk: boolean;
	    disks: DiskStatus[];
	    targetDriveFreeGb: number;
	    targetDiskLevel: string;
	    activeSolvers: ActiveSolverProc[];
	    recommendedNp: number;
	    remoteRoot: string;
	    remoteRootOk: boolean;
	    rootFolders: RemoteDirUsage[];
	    overallStatus: string;
	    warnings: string[];
	
	    static createFrom(source: any = {}) {
	        return new EnvironmentReport(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.connected = source["connected"];
	        this.checkedAt = source["checkedAt"];
	        this.host = source["host"];
	        this.hostname = source["hostname"];
	        this.osVersion = source["osVersion"];
	        this.cpuName = source["cpuName"];
	        this.physicalCores = source["physicalCores"];
	        this.logicalCores = source["logicalCores"];
	        this.cpuLoadPct = source["cpuLoadPct"];
	        this.totalMemGb = source["totalMemGb"];
	        this.freeMemGb = source["freeMemGb"];
	        this.usedMemPct = source["usedMemPct"];
	        this.comsolOk = source["comsolOk"];
	        this.comsolVersion = source["comsolVersion"];
	        this.comsolPath = source["comsolPath"];
	        this.licenseOk = source["licenseOk"];
	        this.disks = this.convertValues(source["disks"], DiskStatus);
	        this.targetDriveFreeGb = source["targetDriveFreeGb"];
	        this.targetDiskLevel = source["targetDiskLevel"];
	        this.activeSolvers = this.convertValues(source["activeSolvers"], ActiveSolverProc);
	        this.recommendedNp = source["recommendedNp"];
	        this.remoteRoot = source["remoteRoot"];
	        this.remoteRootOk = source["remoteRootOk"];
	        this.rootFolders = this.convertValues(source["rootFolders"], RemoteDirUsage);
	        this.overallStatus = source["overallStatus"];
	        this.warnings = source["warnings"];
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
	export class LogChunk {
	    content: string;
	    nextOffset: number;
	    totalSize: number;
	    exists: boolean;
	
	    static createFrom(source: any = {}) {
	        return new LogChunk(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.content = source["content"];
	        this.nextOffset = source["nextOffset"];
	        this.totalSize = source["totalSize"];
	        this.exists = source["exists"];
	    }
	}
	export class PreSubmitStatus {
	    ok: boolean;
	    cpuLoadPct: number;
	    targetDriveFreeGb: number;
	    activeSolvers: number;
	    recommendedNp: number;
	    warnings: string[];
	
	    static createFrom(source: any = {}) {
	        return new PreSubmitStatus(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.ok = source["ok"];
	        this.cpuLoadPct = source["cpuLoadPct"];
	        this.targetDriveFreeGb = source["targetDriveFreeGb"];
	        this.activeSolvers = source["activeSolvers"];
	        this.recommendedNp = source["recommendedNp"];
	        this.warnings = source["warnings"];
	    }
	}

}

export namespace store {
	
	export class SelectedStudy {
	    tag: string;
	    name: string;
	
	    static createFrom(source: any = {}) {
	        return new SelectedStudy(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.tag = source["tag"];
	        this.name = source["name"];
	    }
	}
	export class Job {
	    id: string;
	    profileId: string;
	    host: string;
	    userName: string;
	    note: string;
	    modelName: string;
	    localMphPath: string;
	    localMphSize: number;
	    localOutputDir: string;
	    localJobDir: string;
	    remoteJobDir: string;
	    remoteInputPath: string;
	    remoteOutputPath: string;
	    studies: SelectedStudy[];
	    np: number;
	    extraArgs: string;
	    transferMode: string;
	    status: string;
	    statusDetail: string;
	    exitCode: number;
	    remotePid: number;
	    currentStudy: string;
	    studyIndex: number;
	    studyTotal: number;
	    errorSummary: string;
	    remoteDiskBytes: number;
	    outputFileBytes: number;
	    cleanedRemote: boolean;
	    comsolVersion: string;
	    fullCommand: string;
	    createdAt: string;
	    startedAt: string;
	    finishedAt: string;
	    updatedAt: string;
	
	    static createFrom(source: any = {}) {
	        return new Job(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.id = source["id"];
	        this.profileId = source["profileId"];
	        this.host = source["host"];
	        this.userName = source["userName"];
	        this.note = source["note"];
	        this.modelName = source["modelName"];
	        this.localMphPath = source["localMphPath"];
	        this.localMphSize = source["localMphSize"];
	        this.localOutputDir = source["localOutputDir"];
	        this.localJobDir = source["localJobDir"];
	        this.remoteJobDir = source["remoteJobDir"];
	        this.remoteInputPath = source["remoteInputPath"];
	        this.remoteOutputPath = source["remoteOutputPath"];
	        this.studies = this.convertValues(source["studies"], SelectedStudy);
	        this.np = source["np"];
	        this.extraArgs = source["extraArgs"];
	        this.transferMode = source["transferMode"];
	        this.status = source["status"];
	        this.statusDetail = source["statusDetail"];
	        this.exitCode = source["exitCode"];
	        this.remotePid = source["remotePid"];
	        this.currentStudy = source["currentStudy"];
	        this.studyIndex = source["studyIndex"];
	        this.studyTotal = source["studyTotal"];
	        this.errorSummary = source["errorSummary"];
	        this.remoteDiskBytes = source["remoteDiskBytes"];
	        this.outputFileBytes = source["outputFileBytes"];
	        this.cleanedRemote = source["cleanedRemote"];
	        this.comsolVersion = source["comsolVersion"];
	        this.fullCommand = source["fullCommand"];
	        this.createdAt = source["createdAt"];
	        this.startedAt = source["startedAt"];
	        this.finishedAt = source["finishedAt"];
	        this.updatedAt = source["updatedAt"];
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

