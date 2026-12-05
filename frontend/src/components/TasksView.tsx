import React, { useMemo, useState } from 'react';
import { store } from '../../wailsjs/go/models';
import {
  CancelActiveTransfer,
  CleanRemoteJob,
  DeleteJobRecord,
  DownloadJobResults,
  OpenLocalFolder,
  StopJob,
} from '../../wailsjs/go/main/App';
import {
  formatBytes,
  formatElapsed,
  formatETA,
  formatSpeed,
  formatStudyList,
  formatTimeShort,
  getJobStatusBadge,
  TransferProgress,
} from '../utils/format';
import {
  IconAlert,
  IconClean,
  IconCopy,
  IconDownload,
  IconFolder,
  IconRefresh,
  IconStop,
  IconTerminal,
  IconTrash,
} from './Icons';

interface TasksViewProps {
  jobs: store.Job[];
  transfers: Record<string, TransferProgress>;
  connected: boolean;
  syncing: boolean;
  onSync: () => void;
  onOpenLog: (job: store.Job) => void;
  onRefreshJobs: () => void;
  onToast: (msg: string, tone?: 'info' | 'success' | 'error') => void;
}

type FilterKey = 'all' | 'running' | 'pending' | 'done' | 'failed';

export const TasksView: React.FC<TasksViewProps> = ({
  jobs,
  transfers,
  connected,
  syncing,
  onSync,
  onOpenLog,
  onRefreshJobs,
  onToast,
}) => {
  const [filter, setFilter] = useState<FilterKey>('all');
  const [confirmStopId, setConfirmStopId] = useState<string | null>(null);
  const [busyJobId, setBusyJobId] = useState<string | null>(null);

  const filtered = useMemo(() => {
    return jobs.filter((j) => {
      switch (filter) {
        case 'running':
          return j.status === 'running' || j.status === 'uploading' || j.status === 'downloading';
        case 'pending':
          return j.status === 'completed_pending' || j.status === 'completed_kept';
        case 'done':
          return j.status === 'completed_cleaned' || j.status === 'completed_kept';
        case 'failed':
          return j.status === 'failed' || j.status === 'stopped';
        default:
          return true;
      }
    });
  }, [jobs, filter]);

  const totalRemoteOccupied = useMemo(() => {
    return jobs.reduce((sum, j) => sum + (!j.cleanedRemote && j.remoteDiskBytes > 0 ? j.remoteDiskBytes : 0), 0);
  }, [jobs]);

  const handleDownload = async (job: store.Job, cleanAfter: boolean) => {
    if (!connected) {
      onToast('请先连接工作站再执行回传', 'error');
      return;
    }
    setBusyJobId(job.id);
    try {
      await DownloadJobResults(job.id, cleanAfter);
      onToast(cleanAfter ? '结果已完整回传并清理工作站空间' : '结果已回传至本地', 'success');
      onRefreshJobs();
    } catch (err: any) {
      onToast(String(err), 'error');
    } finally {
      setBusyJobId(null);
    }
  };

  const handleCleanRemote = async (job: store.Job) => {
    if (!connected) {
      onToast('请先连接工作站再清理远程文件', 'error');
      return;
    }
    setBusyJobId(job.id);
    try {
      await CleanRemoteJob(job.id);
      onToast(`已释放工作站空间（${job.modelName}）`, 'success');
      onRefreshJobs();
    } catch (err: any) {
      onToast(String(err), 'error');
    } finally {
      setBusyJobId(null);
    }
  };

  const handleStop = async (job: store.Job) => {
    if (confirmStopId !== job.id) {
      setConfirmStopId(job.id);
      setTimeout(() => setConfirmStopId((cur) => (cur === job.id ? null : cur)), 4500);
      return;
    }
    setConfirmStopId(null);
    setBusyJobId(job.id);
    try {
      await StopJob(job.id);
      onToast('已向工作站发送安全中止指令', 'info');
      onRefreshJobs();
    } catch (err: any) {
      onToast(String(err), 'error');
    } finally {
      setBusyJobId(null);
    }
  };

  const handleDelete = async (job: store.Job) => {
    try {
      await DeleteJobRecord(job.id);
      onRefreshJobs();
      onToast('已从本机历史列表中移除该记录', 'info');
    } catch (err: any) {
      onToast(String(err), 'error');
    }
  };

  const handleOpenDir = async (dir: string) => {
    try {
      await OpenLocalFolder(dir);
    } catch (err: any) {
      onToast(String(err), 'error');
    }
  };

  const copyText = (txt: string) => {
    navigator.clipboard?.writeText(txt);
    onToast('报错摘要已复制到剪贴板', 'info');
  };

  return (
    <div>
      <div className="toolbar">
        <div className="filter-pills">
          {(
            [
              ['all', `全部 (${jobs.length})`],
              ['running', '运行 / 传输中'],
              ['pending', '待回传 / 未清理'],
              ['done', '已完成'],
              ['failed', '异常 / 中止'],
            ] as [FilterKey, string][]
          ).map(([key, label]) => (
            <button
              key={key}
              type="button"
              className={`filter-pill ${filter === key ? 'active' : ''}`}
              onClick={() => setFilter(key)}
            >
              {label}
            </button>
          ))}
        </div>

        <div style={{ display: 'flex', alignItems: 'center', gap: 10 }}>
          {totalRemoteOccupied > 0 && (
            <span className="badge amber tabular" title="当前你提交且尚未从工作站清理的远程文件总大小">
              工作站占用 {formatBytes(totalRemoteOccupied)}
            </span>
          )}
          <button type="button" className="btn btn-sm" onClick={onSync} disabled={syncing || !connected}>
            <IconRefresh size={13} className={syncing ? 'spin' : ''} />
            同步远程状态
          </button>
        </div>
      </div>

      {filtered.length === 0 ? (
        <div className="card empty-state">
          <div className="empty-icon">
            <IconTerminal size={20} />
          </div>
          <div style={{ fontWeight: 600, color: 'var(--text-primary)' }}>暂无任务记录</div>
        </div>
      ) : (
        filtered.map((job) => {
          const badge = getJobStatusBadge(job.status);
          const tp = transfers[job.id];
          const isBusy = busyJobId === job.id;
          const isTransferring = job.status === 'uploading' || job.status === 'downloading';

          return (
            <div key={job.id} className="task-card">
              <div className="task-top">
                <div>
                  <div className="task-title-row">
                    <span className="task-model">{job.modelName}</span>
                    {job.note && <span className="badge slate">{job.note}</span>}
                    <span className={`badge ${badge.tone}`}>
                      <span className={`dot ${badge.tone === 'blue' ? 'blue' : badge.tone === 'green' ? 'ok' : badge.tone === 'amber' ? 'warn' : badge.tone === 'red' ? 'danger' : 'off'} ${badge.pulse ? 'pulse' : ''}`} />
                      {badge.label}
                    </span>
                  </div>
                  <div className="task-meta tabular">
                    <span>提交人：{job.userName || '--'}</span>
                    <span>研究：{formatStudyList(job.studies)}</span>
                    <span>核心：-np {job.np}</span>
                    <span>提交于 {formatTimeShort(job.createdAt)}</span>
                    {job.startedAt && (
                      <span>耗时 {formatElapsed(job.startedAt, job.finishedAt || undefined)}</span>
                    )}
                  </div>
                </div>

                {!job.cleanedRemote && job.remoteDiskBytes > 0 && (
                  <span
                    className={`badge tabular ${job.status === 'running' ? 'slate' : 'amber'}`}
                    title={`远程目录：${job.remoteJobDir}`}
                  >
                    远程占 {formatBytes(job.remoteDiskBytes)}
                  </span>
                )}
              </div>

              {job.statusDetail && <div className="task-detail-line">{job.statusDetail}</div>}

              {/* Embedded Transfer Progress */}
              {isTransferring && tp && (
                <div className="progress-wrap" style={{ marginTop: 10 }}>
                  <div className="progress-header tabular">
                    <span>
                      {tp.direction === 'upload' ? '正在上传' : '正在回传'} {tp.fileName}
                      {tp.resumedFrom > 0 && `（已从 ${formatBytes(tp.resumedFrom)} 续传）`}
                    </span>
                    <span>
                      {tp.percent.toFixed(1)}% · {formatBytes(tp.transferred)} / {formatBytes(tp.total)} ·{' '}
                      {formatSpeed(tp.speedBps)} · 剩余 {formatETA(tp.etaSeconds)}
                    </span>
                  </div>
                  <div style={{ display: 'flex', alignItems: 'center', gap: 10 }}>
                    <div className="progress-track" style={{ flex: 1 }}>
                      <div className="progress-fill" style={{ width: `${Math.min(100, tp.percent)}%` }} />
                    </div>
                    <button
                      type="button"
                      className="btn btn-sm btn-ghost"
                      onClick={() => CancelActiveTransfer(job.id)}
                    >
                      暂停
                    </button>
                  </div>
                </div>
              )}

              {/* Failure Diagnostic Callout */}
              {job.status === 'failed' && job.errorSummary && (
                <div className="error-box">
                  <div
                    style={{
                      display: 'flex',
                      alignItems: 'center',
                      justifyContent: 'space-between',
                      marginBottom: 4,
                      fontWeight: 600,
                    }}
                  >
                    <span style={{ display: 'flex', alignItems: 'center', gap: 6 }}>
                      <IconAlert size={14} />
                      自动诊断报错摘要
                    </span>
                    <button
                      type="button"
                      className="btn btn-sm btn-ghost"
                      style={{ color: 'var(--red)', padding: '2px 7px' }}
                      onClick={() => copyText(job.errorSummary)}
                    >
                      <IconCopy size={12} />
                      复制
                    </button>
                  </div>
                  {job.errorSummary}
                </div>
              )}

              {/* Actions */}
              <div className="task-actions">
                <div className="task-actions-left">
                  <button type="button" className="btn btn-sm" onClick={() => onOpenLog(job)}>
                    <IconTerminal size={13} />
                    {job.status === 'running' ? '实时日志' : '查看日志'}
                  </button>

                  {job.status === 'completed_pending' && (
                    <button
                      type="button"
                      className="btn btn-sm btn-success"
                      disabled={isBusy}
                      onClick={() => handleDownload(job, true)}
                    >
                      <IconDownload size={13} />
                      回传结果并清理工作站
                    </button>
                  )}

                  {(job.status === 'completed_kept' ||
                    (job.status === 'failed' && !job.cleanedRemote && job.remoteDiskBytes > 1024 * 1024) ||
                    (job.status === 'stopped' && !job.cleanedRemote && job.remoteDiskBytes > 1024 * 1024)) && (
                    <button
                      type="button"
                      className="btn btn-sm"
                      disabled={isBusy}
                      onClick={() => handleCleanRemote(job)}
                    >
                      <IconClean size={13} />
                      清理工作站大文件
                    </button>
                  )}

                  {job.localJobDir && (
                    <button
                      type="button"
                      className="btn btn-sm btn-ghost"
                      onClick={() => handleOpenDir(job.localJobDir)}
                    >
                      <IconFolder size={13} />
                      本地目录
                    </button>
                  )}
                </div>

                <div className="task-actions-right">
                  {job.status === 'running' && (
                    <button
                      type="button"
                      className="btn btn-sm btn-danger-ghost"
                      disabled={isBusy}
                      onClick={() => handleStop(job)}
                    >
                      <IconStop size={12} />
                      {confirmStopId === job.id ? '再次点击确认中止' : '安全中止'}
                    </button>
                  )}

                  {job.status !== 'running' && !isTransferring && (
                    <button
                      type="button"
                      className="icon-btn"
                      style={{ width: 28, height: 28 }}
                      title="仅删除本机历史记录"
                      onClick={() => handleDelete(job)}
                    >
                      <IconTrash size={13} />
                    </button>
                  )}
                </div>
              </div>
            </div>
          );
        })
      )}
    </div>
  );
};
