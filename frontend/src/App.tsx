import React, { useCallback, useEffect, useMemo, useState } from 'react';
import { config, main, sshclient, store } from '../wailsjs/go/models';
import {
  ConnectActive,
  GetCachedEnvironment,
  GetConfig,
  InspectMphFile,
  ListJobs,
  RefreshEnvironment,
  SetTelemetryEnabled,
  SyncJobs,
  UpdateTheme,
} from '../wailsjs/go/main/App';
import { EventsOn, OnFileDrop, OnFileDropOff } from '../wailsjs/runtime/runtime';
import { TelemetrySample, TransferProgress } from './utils/format';
import { SubmitView } from './components/SubmitView';
import { TasksView } from './components/TasksView';
import { WorkstationView } from './components/WorkstationView';
import { ServerDrawer } from './components/ServerDrawer';
import { LogDrawer } from './components/LogDrawer';
import {
  BrandLogo,
  IconActivity,
  IconMoon,
  IconRefresh,
  IconServer,
  IconSun,
  IconUpload,
} from './components/Icons';

type TabKey = 'submit' | 'tasks' | 'workstation';

interface ToastItem {
  id: number;
  message: string;
  tone: 'info' | 'success' | 'error';
}

function resolveTheme(pref: string): 'light' | 'dark' {
  if (pref === 'dark') return 'dark';
  if (pref === 'light') return 'light';
  return window.matchMedia?.('(prefers-color-scheme: dark)').matches ? 'dark' : 'light';
}

export function App() {
  const [tab, setTab] = useState<TabKey>('submit');
  const [appConfig, setAppConfig] = useState<config.AppConfig>(() =>
    config.AppConfig.createFrom({
      activeProfileId: 'lab-lan',
      profiles: [
        {
          id: 'lab-lan',
          name: '工作站（内网直连）',
          host: '',
          port: 22,
          username: '',
          authMethod: 'password',
          password: '',
          privateKeyPath: '',
          passphrase: '',
          remoteRoot: 'D:\\comsol_jobs',
          comsolBatchPath: 'C:\\Program Files\\COMSOL\\COMSOL63\\Multiphysics\\bin\\win64\\comsolbatch.exe',
          isVPN: false,
          timeoutSec: 15,
          webhookUrl: '',
        },
      ],
      theme: 'system',
      defaultTransferMode: 'download_and_clean',
      minimizeToTray: true,
      autoConnectOnStart: true,
    }),
  );
  const [themeMode, setThemeMode] = useState<'light' | 'dark'>(() => resolveTheme('system'));
  const [env, setEnv] = useState<sshclient.EnvironmentReport | null>(null);
  const [checkingEnv, setCheckingEnv] = useState(false);
  const [cpuHistory, setCpuHistory] = useState<{ ts: string; cpu: number }[]>([]);
  const [telemetryOn, setTelemetryOn] = useState(true);

  const [inspectResult, setInspectResult] = useState<main.MphInspectResult | null>(null);
  const [inspecting, setInspecting] = useState(false);

  const [jobs, setJobs] = useState<store.Job[]>([]);
  const [syncingJobs, setSyncingJobs] = useState(false);
  const [transfers, setTransfers] = useState<Record<string, TransferProgress>>({});

  const [serverDrawerOpen, setServerDrawerOpen] = useState(false);
  const [logJob, setLogJob] = useState<store.Job | null>(null);
  const [toasts, setToasts] = useState<ToastItem[]>([]);

  const pushToast = useCallback((message: string, tone: 'info' | 'success' | 'error' = 'info') => {
    const id = Date.now() + Math.random();
    setToasts((prev) => [...prev.slice(-3), { id, message, tone }]);
    window.setTimeout(() => {
      setToasts((prev) => prev.filter((t) => t.id !== id));
    }, 4200);
  }, []);

  // Apply theme to document root
  useEffect(() => {
    document.documentElement.setAttribute('data-theme', themeMode);
  }, [themeMode]);

  const handleInspectPath = useCallback(
    async (filePath: string) => {
      setInspecting(true);
      try {
        const res = await InspectMphFile(filePath);
        setInspectResult(res);
        setTab('submit');
      } catch (err: any) {
        pushToast(String(err), 'error');
      } finally {
        setInspecting(false);
      }
    },
    [pushToast],
  );

  // Initial load & Wails event subscriptions
  useEffect(() => {
    GetConfig()
      .then((cfg) => {
        setAppConfig(cfg);
        setThemeMode(resolveTheme(cfg.theme || 'system'));
      })
      .catch(() => {});

    GetCachedEnvironment()
      .then((cached) => {
        if (cached && cached.connected) setEnv(cached);
      })
      .catch(() => {});

    ListJobs()
      .then((list) => setJobs(list || []))
      .catch(() => {});

    OnFileDrop((_x, _y, paths) => {
      if (!paths || paths.length === 0) return;
      const mphPath = paths.find((p) => p.toLowerCase().endsWith('.mph'));
      if (mphPath) {
        handleInspectPath(mphPath);
      } else {
        pushToast('请拖入 COMSOL 的 .mph 模型文件', 'error');
      }
    }, false);

    const offOpenArg = EventsOn('file:open-arg', (filePath: string) => {
      if (filePath) handleInspectPath(filePath);
    });

    const offEnv = EventsOn('env:updated', (report: sshclient.EnvironmentReport | null) => {
      setEnv(report);
      if (report && report.connected) {
        setCpuHistory((prev) => [
          ...prev.slice(-39),
          { ts: report.checkedAt || '', cpu: Number(report.cpuLoadPct) || 0 },
        ]);
      } else if (!report) {
        setCpuHistory([]);
      }
    });

    const offTelem = EventsOn('telemetry:tick', (sample: TelemetrySample) => {
      if (!sample) return;
      setCpuHistory((prev) => [...prev.slice(-39), { ts: sample.timestamp, cpu: sample.cpuLoadPct }]);
      setEnv((prev) => {
        if (!prev) return prev;
        const nextDisks = (prev.disks || []).map((d) => {
          if (prev.remoteRoot?.toUpperCase().startsWith(d.drive.toUpperCase())) {
            const usedPct = d.totalGb > 0 ? ((d.totalGb - sample.targetDriveFreeGb) / d.totalGb) * 100 : d.usedPct;
            return sshclient.DiskStatus.createFrom({
              ...d,
              freeGb: sample.targetDriveFreeGb,
              usedPct,
              level: sample.targetDiskLevel,
            });
          }
          return d;
        });
        const overall =
          !prev.comsolOk || sample.targetDiskLevel === 'danger'
            ? 'danger'
            : sample.targetDiskLevel === 'warn' || (sample.activeSolvers || []).length > 0
              ? 'warn'
              : 'ok';
        return sshclient.EnvironmentReport.createFrom({
          ...prev,
          checkedAt: sample.timestamp,
          cpuLoadPct: sample.cpuLoadPct,
          totalMemGb: sample.totalMemGb,
          freeMemGb: sample.freeMemGb,
          usedMemPct: sample.usedMemPct,
          targetDriveFreeGb: sample.targetDriveFreeGb,
          targetDiskLevel: sample.targetDiskLevel,
          recommendedNp: sample.recommendedNp,
          activeSolvers: sample.activeSolvers || [],
          disks: nextDisks,
          overallStatus: overall,
        });
      });
    });

    const offJobUpdated = EventsOn('job:updated', (updated: store.Job) => {
      if (!updated) return;
      setJobs((prev) => {
        const exists = prev.some((j) => j.id === updated.id);
        if (exists) {
          return prev.map((j) => (j.id === updated.id ? updated : j));
        }
        return [updated, ...prev];
      });
      setLogJob((cur) => (cur && cur.id === updated.id ? updated : cur));
    });

    const offJobsSynced = EventsOn('jobs:synced', (list: store.Job[]) => {
      if (Array.isArray(list)) setJobs(list);
    });

    const offProgress = EventsOn('transfer:progress', (p: TransferProgress) => {
      if (!p || !p.jobId) return;
      setTransfers((prev) => ({ ...prev, [p.jobId]: p }));
    });

    return () => {
      OnFileDropOff();
      offOpenArg();
      offEnv();
      offTelem();
      offJobUpdated();
      offJobsSynced();
      offProgress();
    };
  }, [handleInspectPath, pushToast]);

  const activeProfile = useMemo(() => {
    const list = appConfig.profiles || [];
    return list.find((p) => p.id === appConfig.activeProfileId) || list[0];
  }, [appConfig]);

  const attentionCount = useMemo(() => {
    return jobs.filter(
      (j) =>
        j.status === 'running' ||
        j.status === 'uploading' ||
        j.status === 'downloading' ||
        j.status === 'completed_pending',
    ).length;
  }, [jobs]);

  const activeUpload = useMemo(() => {
    const uploadingJob = jobs.find((j) => j.status === 'uploading');
    if (!uploadingJob) return null;
    return transfers[uploadingJob.id] || null;
  }, [jobs, transfers]);

  const handleToggleTheme = async () => {
    const next = themeMode === 'dark' ? 'light' : 'dark';
    setThemeMode(next);
    await UpdateTheme(next).catch(() => {});
  };

  const handleRefreshEnv = async () => {
    setCheckingEnv(true);
    try {
      const report = env?.connected ? await RefreshEnvironment() : await ConnectActive();
      setEnv(report);
      // Re-validate loaded .mph version compatibility if any
      if (inspectResult?.metadata?.filePath) {
        InspectMphFile(inspectResult.metadata.filePath)
          .then(setInspectResult)
          .catch(() => {});
      }
      pushToast(`工作站自检完成：推荐 -np ${report.recommendedNp}，D 盘剩 ${report.targetDriveFreeGb.toFixed(1)} GB`, 'success');
    } catch (err: any) {
      const msg = String(err);
      pushToast(msg, 'error');
      if (msg.includes('密码') || msg.includes('认证') || msg.includes('私钥')) {
        setServerDrawerOpen(true);
      }
    } finally {
      setCheckingEnv(false);
    }
  };

  const handleSyncJobs = async () => {
    setSyncingJobs(true);
    try {
      const list = await SyncJobs();
      setJobs(list || []);
    } catch (err: any) {
      pushToast(String(err), 'error');
    } finally {
      setSyncingJobs(false);
    }
  };

  const refreshLocalJobs = async () => {
    try {
      const list = await ListJobs();
      setJobs(list || []);
    } catch {}
  };

  const capsuleDotClass = !env?.connected
    ? 'off'
    : env.overallStatus === 'danger'
      ? 'danger'
      : env.overallStatus === 'warn'
        ? 'warn'
        : 'ok';

  const capsuleLabel = !env?.connected
    ? '未连接 · 点击配置工作站'
    : `${env.hostname || env.host} · CPU ${(Number(env.cpuLoadPct) || 0).toFixed(0)}% · 推荐 ${env.recommendedNp} 核 · D盘 ${env.targetDriveFreeGb.toFixed(0)} GB`;

  // Tab-scoped telemetry: only keep the 3s workstation heartbeat open while viewing Workstation tab
  useEffect(() => {
    const shouldStream = Boolean(env?.connected) && tab === 'workstation' && telemetryOn;
    SetTelemetryEnabled(shouldStream).catch(() => {});
  }, [tab, telemetryOn, env?.connected]);

  const handleToggleTelemetry = () => {
    setTelemetryOn((prev) => !prev);
  };

  return (
    <div className="app-shell">
      {/* Top Navigation Bar */}
      <header className="topbar">
        <div className="brand">
          <BrandLogo />
          <div className="brand-title">ComsolRemoteRunner</div>
        </div>

        <nav className="nav-pills" aria-label="主导航">
          <button
            type="button"
            className={`nav-pill ${tab === 'submit' ? 'active' : ''}`}
            onClick={() => setTab('submit')}
          >
            <IconUpload size={14} />
            提交求解
          </button>
          <button
            type="button"
            className={`nav-pill ${tab === 'tasks' ? 'active' : ''}`}
            onClick={() => setTab('tasks')}
          >
            <IconActivity size={14} />
            我的任务
            {attentionCount > 0 && <span className="nav-count tabular">{attentionCount}</span>}
          </button>
          <button
            type="button"
            className={`nav-pill ${tab === 'workstation' ? 'active' : ''}`}
            onClick={() => setTab('workstation')}
          >
            <IconServer size={14} />
            工作站状态
          </button>
        </nav>

        <div className="topbar-right">
          <button
            type="button"
            className="status-capsule"
            onClick={() => setServerDrawerOpen(true)}
            title="点击展开工作站连接与配置设置"
          >
            <span className={`dot ${capsuleDotClass}`} />
            <span className="status-capsule-text tabular">{capsuleLabel}</span>
          </button>

          <button
            type="button"
            className="icon-btn"
            onClick={handleRefreshEnv}
            disabled={checkingEnv}
            title="一键刷新工作站自检状态"
          >
            <IconRefresh size={15} className={checkingEnv ? 'spin' : ''} />
          </button>

          <button
            type="button"
            className="icon-btn"
            onClick={handleToggleTheme}
            title={themeMode === 'dark' ? '切换浅色模式' : '切换深色模式'}
          >
            {themeMode === 'dark' ? <IconSun size={15} /> : <IconMoon size={15} />}
          </button>
        </div>
      </header>

      {/* Main Content Area */}
      <main className="main-scroll">
        <div className="main-container">
          {tab === 'submit' && (
            <SubmitView
              appConfig={appConfig}
              activeProfile={activeProfile}
              env={env}
              inspectResult={inspectResult}
              inspecting={inspecting}
              onInspectPath={handleInspectPath}
              onClearModel={() => setInspectResult(null)}
              onOpenServerSettings={() => setServerDrawerOpen(true)}
              onJobSubmitted={(job) => {
                setJobs((prev) => [job, ...prev.filter((j) => j.id !== job.id)]);
                setInspectResult(null);
                setTab('tasks');
              }}
              activeUpload={activeUpload}
              onToast={pushToast}
            />
          )}

          {tab === 'tasks' && (
            <TasksView
              jobs={jobs}
              transfers={transfers}
              connected={Boolean(env?.connected)}
              syncing={syncingJobs}
              onSync={handleSyncJobs}
              onOpenLog={(job) => setLogJob(job)}
              onRefreshJobs={refreshLocalJobs}
              onToast={pushToast}
            />
          )}

          {tab === 'workstation' && (
            <WorkstationView
              env={env}
              cpuHistory={cpuHistory}
              telemetryOn={telemetryOn}
              onToggleTelemetry={handleToggleTelemetry}
              checking={checkingEnv}
              onRefresh={handleRefreshEnv}
              onOpenSettings={() => setServerDrawerOpen(true)}
            />
          )}
        </div>
      </main>

      {/* Slide-over Drawers */}
      {serverDrawerOpen && (
        <ServerDrawer
          open={serverDrawerOpen}
          appConfig={appConfig}
          connected={Boolean(env?.connected)}
          onClose={() => setServerDrawerOpen(false)}
          onConfigSaved={(cfg, newEnv) => {
            setAppConfig(cfg);
            if (newEnv) {
              setEnv(newEnv);
              if (inspectResult?.metadata?.filePath) {
                InspectMphFile(inspectResult.metadata.filePath)
                  .then(setInspectResult)
                  .catch(() => {});
              }
            }
          }}
          onToast={pushToast}
        />
      )}

      <LogDrawer job={logJob} onClose={() => setLogJob(null)} onToast={pushToast} />

      {/* Toast Notifications */}
      {toasts.length > 0 && (
        <div className="toast-stack" role="status" aria-live="polite">
          {toasts.map((t) => (
            <div key={t.id} className={`toast ${t.tone}`}>
              <span>{t.message}</span>
            </div>
          ))}
        </div>
      )}
    </div>
  );
}

export default App;
