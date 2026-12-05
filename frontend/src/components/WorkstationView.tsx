import React from 'react';
import { sshclient } from '../../wailsjs/go/models';
import {
  IconActivity,
  IconAlert,
  IconCheck,
  IconCpu,
  IconHardDrive,
  IconRefresh,
  IconServer,
  IconSettings,
} from './Icons';

interface WorkstationViewProps {
  env: sshclient.EnvironmentReport | null;
  cpuHistory: { ts: string; cpu: number }[];
  telemetryOn: boolean;
  onToggleTelemetry: () => void;
  checking: boolean;
  onRefresh: () => void;
  onOpenSettings: () => void;
}

export const WorkstationView: React.FC<WorkstationViewProps> = ({
  env,
  cpuHistory,
  telemetryOn,
  onToggleTelemetry,
  checking,
  onRefresh,
  onOpenSettings,
}) => {
  if (!env || !env.connected) {
    return (
      <div className="card empty-state" style={{ padding: '60px 24px' }}>
        <div className="empty-icon" style={{ width: 58, height: 58 }}>
          <IconServer size={26} />
        </div>
        <h3 style={{ margin: '0 0 18px', fontSize: 15.5, color: 'var(--text-primary)' }}>尚未连接到计算工作站</h3>
        <div style={{ display: 'inline-flex', gap: 10 }}>
          <button type="button" className="btn btn-primary" onClick={onRefresh} disabled={checking}>
            <IconRefresh size={14} className={checking ? 'spin' : ''} />
            {checking ? '正在连接自检...' : '连接并一键自检'}
          </button>
          <button type="button" className="btn" onClick={onOpenSettings}>
            <IconSettings size={14} />
            配置连接信息
          </button>
        </div>
      </div>
    );
  }

  const targetDisk = (env.disks || []).find((d) =>
    env.remoteRoot?.toUpperCase().startsWith(d.drive.toUpperCase()),
  ) || env.disks?.[0];
  const otherDisks = (env.disks || []).filter((d) => d.drive !== targetDisk?.drive);

  const diskTone =
    env.targetDiskLevel === 'danger' ? 'red' : env.targetDiskLevel === 'warn' ? 'amber' : 'green';

  return (
    <div>
      <div className="toolbar">
        <div>
          <div style={{ fontSize: 15.5, fontWeight: 650 }}>
            {env.hostname} <span className="mono" style={{ fontWeight: 400, color: 'var(--text-muted)', fontSize: 13 }}>({env.host})</span>
          </div>
          <div style={{ fontSize: 12.5, color: 'var(--text-muted)' }}>
            {env.osVersion} · 最近自检：{env.checkedAt}
          </div>
        </div>
        <div style={{ display: 'flex', gap: 8, alignItems: 'center' }}>
          <button
            type="button"
            className={`btn btn-sm ${telemetryOn ? '' : 'btn-ghost'}`}
            onClick={onToggleTelemetry}
            title="复用轻量内核计数器每 3 秒刷新 CPU 与内存，最小化到托盘自动暂停（<0.05% 开销）"
          >
            <span className={`dot ${telemetryOn ? 'ok pulse' : 'off'}`} />
            {telemetryOn ? '实时监控中 (3s)' : '实时监控已暂停'}
          </button>
          <button type="button" className="btn btn-sm" onClick={onOpenSettings}>
            <IconSettings size={13} />
            连接设置
          </button>
          <button type="button" className="btn btn-sm btn-primary" onClick={onRefresh} disabled={checking}>
            <IconRefresh size={13} className={checking ? 'spin' : ''} />
            完整自检
          </button>
        </div>
      </div>

      {/* Warnings Banner */}
      {(env.warnings || []).length > 0 && (
        <div className={`alert-banner ${env.overallStatus === 'danger' ? 'danger' : 'warn'}`}>
          <IconAlert size={17} style={{ flexShrink: 0, marginTop: 1 }} />
          <div>
            {env.warnings.map((w, i) => (
              <div key={i}>{w}</div>
            ))}
          </div>
        </div>
      )}

      {/* 4 KPI Cards */}
      <div className="kpi-grid">
        <div className="kpi-card">
          <div className="kpi-head">
            <span>COMSOL 批处理引擎</span>
            <span className={`badge ${env.comsolOk ? 'green' : 'red'}`}>
              {env.comsolOk ? <IconCheck size={12} /> : <IconAlert size={12} />}
              {env.comsolOk ? '正常就绪' : '不可用'}
            </span>
          </div>
          <div className="kpi-value tabular">{env.comsolVersion || '未检测到'}</div>
          <div className="kpi-sub">
            {env.licenseOk ? 'License 正常' : '未确认 License'} · -3drend sw
          </div>
        </div>

        <div className="kpi-card">
          <div className="kpi-head">
            <span>处理器与算力推荐（全机汇总）</span>
            <span className="badge green">推荐 -np {env.recommendedNp}</span>
          </div>
          <div className="kpi-value tabular">
            {(Number(env.cpuLoadPct) || 0).toFixed(1)}%{' '}
            <span style={{ fontSize: 13.5, fontWeight: 500, color: 'var(--text-muted)' }}>
              全机负载 · {env.physicalCores} 核 / {env.logicalCores} 线程
            </span>
          </div>
          {cpuHistory.length >= 2 ? (
            <div className="sparkline-wrap" title="近 2 分钟实时 CPU 总负载趋势（每 3 秒采样）">
              <svg viewBox="0 0 240 42" className="sparkline-svg" preserveAspectRatio="none">
                <defs>
                  <linearGradient id="cpuSparkFill" x1="0" y1="0" x2="0" y2="1">
                    <stop offset="0%" stopColor="var(--accent)" stopOpacity="0.28" />
                    <stop offset="100%" stopColor="var(--accent)" stopOpacity="0.02" />
                  </linearGradient>
                </defs>
                <line x1="0" y1="21" x2="240" y2="21" stroke="var(--border-subtle)" strokeDasharray="3 3" />
                {(() => {
                  const pts = cpuHistory.map((p, idx) => {
                    const x = (idx / Math.max(1, cpuHistory.length - 1)) * 240;
                    const y = 39 - (Math.max(0, Math.min(100, p.cpu)) / 100) * 35;
                    return `${x.toFixed(1)},${y.toFixed(1)}`;
                  });
                  const lineD = `M ${pts.join(' L ')}`;
                  const areaD = `${lineD} L 240,42 L 0,42 Z`;
                  const last = cpuHistory[cpuHistory.length - 1];
                  const lastY = 39 - (Math.max(0, Math.min(100, last.cpu)) / 100) * 35;
                  return (
                    <>
                      <path d={areaD} fill="url(#cpuSparkFill)" />
                      <path d={lineD} fill="none" stroke="var(--accent)" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" />
                      <circle cx="238" cy={lastY} r="3" fill="var(--accent)" />
                    </>
                  );
                })()}
              </svg>
            </div>
          ) : (
            <div className="progress-track">
              <div
                className={`progress-fill ${env.cpuLoadPct > 80 ? 'red' : env.cpuLoadPct > 50 ? 'amber' : 'green'}`}
                style={{ width: `${Math.min(100, env.cpuLoadPct)}%` }}
              />
            </div>
          )}
          <div className="kpi-sub">{env.cpuName}</div>
        </div>

        <div className="kpi-card">
          <div className="kpi-head">
            <span>系统内存（RAM）</span>
            <span className="badge blue tabular">{env.usedMemPct.toFixed(0)}% 已用</span>
          </div>
          <div className="kpi-value tabular">
            {env.freeMemGb.toFixed(1)} GB{' '}
            <span style={{ fontSize: 13.5, fontWeight: 500, color: 'var(--text-muted)' }}>
              可用 / 共 {env.totalMemGb.toFixed(1)} GB
            </span>
          </div>
          <div className="progress-track">
            <div
              className={`progress-fill ${env.usedMemPct > 85 ? 'red' : env.usedMemPct > 65 ? 'amber' : ''}`}
              style={{ width: `${Math.min(100, env.usedMemPct)}%` }}
            />
          </div>
        </div>

        <div className="kpi-card">
          <div className="kpi-head">
            <span>工作站磁盘空间（{targetDisk?.drive || 'D:'}）</span>
            <span className={`badge ${diskTone}`}>
              {env.targetDiskLevel === 'danger' ? '< 20 GB 告警' : env.targetDiskLevel === 'warn' ? '< 50 GB 预警' : '空间健康'}
            </span>
          </div>
          <div className="kpi-value tabular">
            {env.targetDriveFreeGb.toFixed(1)} GB{' '}
            <span style={{ fontSize: 13.5, fontWeight: 500, color: 'var(--text-muted)' }}>
              剩余 / {targetDisk ? targetDisk.totalGb.toFixed(0) : '--'} GB
            </span>
          </div>
          <div className="progress-track">
            <div
              className={`progress-fill ${diskTone}`}
              style={{ width: `${Math.min(100, targetDisk?.usedPct || 0)}%` }}
            />
          </div>
          <div className="kpi-sub tabular">
            {otherDisks.map((d) => `${d.drive} 剩 ${d.freeGb.toFixed(1)} GB`).join(' · ') || '临时与恢复文件均定向至 D 盘'}
          </div>
        </div>
      </div>

      {/* Active Solvers Table */}
      <div className="card">
        <div className="card-header">
          <h3 className="card-title">
            <IconActivity size={15} />
            在跑求解器进程
          </h3>
          <span className={`badge ${(env.activeSolvers || []).length > 0 ? 'amber' : 'green'}`}>
            {(env.activeSolvers || []).length > 0
              ? `${env.activeSolvers.length} 个运行中`
              : '当前空闲'}
          </span>
        </div>

        {(env.activeSolvers || []).length === 0 ? (
          <div style={{ padding: '16px 8px', textAlign: 'center', color: 'var(--text-muted)', fontSize: 13 }}>
            无在跑求解进程
          </div>
        ) : (
          <table className="table tabular">
            <thead>
              <tr>
                <th>软件</th>
                <th>进程名</th>
                <th>PID</th>
                <th>内存占用</th>
                <th>已运行</th>
                <th>命令行提示</th>
              </tr>
            </thead>
            <tbody>
              {env.activeSolvers.map((p) => (
                <tr key={p.pid}>
                  <td>
                    <span className={`badge ${p.category === 'COMSOL' ? 'blue' : p.category === 'Fluent' ? 'amber' : 'teal'}`}>
                      {p.category}
                    </span>
                  </td>
                  <td className="mono">{p.name}</td>
                  <td className="mono">{p.pid}</td>
                  <td>{p.memoryGb.toFixed(2)} GB</td>
                  <td>{p.runtimeMinutes >= 60 ? `${(p.runtimeMinutes / 60).toFixed(1)} h` : `${p.runtimeMinutes.toFixed(0)} min`}</td>
                  <td className="mono" style={{ fontSize: 11.5, color: 'var(--text-muted)', maxWidth: 260, overflow: 'hidden', textOverflow: 'ellipsis', whiteSpace: 'nowrap' }} title={p.commandHint}>
                    {p.commandHint || '--'}
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        )}
      </div>

      {/* Remote Workspace Folder Usage */}
      {(env.rootFolders || []).length > 0 && (
        <div className="card">
          <div className="card-header">
            <h3 className="card-title">
              <IconHardDrive size={16} />
              远程工作根目录占用概览（<code className="mono">{env.remoteRoot}</code>）
            </h3>
          </div>
          <table className="table tabular">
            <thead>
              <tr>
                <th>子目录</th>
                <th>路径</th>
                <th style={{ textAlign: 'right' }}>当前占用</th>
              </tr>
            </thead>
            <tbody>
              {env.rootFolders.map((f) => (
                <tr key={f.path}>
                  <td style={{ fontWeight: 600 }}>{f.name}</td>
                  <td className="mono" style={{ fontSize: 12, color: 'var(--text-muted)' }}>
                    {f.path}
                  </td>
                  <td style={{ textAlign: 'right', fontWeight: 600 }}>{f.sizeGb.toFixed(2)} GB</td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}
    </div>
  );
};
