import { sshclient, store } from '../../wailsjs/go/models';

export interface TelemetrySample {
  timestamp: string;
  cpuLoadPct: number;
  totalMemGb: number;
  freeMemGb: number;
  usedMemPct: number;
  targetDriveFreeGb: number;
  targetDiskLevel: string;
  recommendedNp: number;
  activeSolvers: sshclient.ActiveSolverProc[];
}

export interface TransferProgress {
  jobId: string;
  direction: 'upload' | 'download';
  fileName: string;
  transferred: number;
  total: number;
  percent: number;
  speedBps: number;
  etaSeconds: number;
  resumedFrom: number;
}

export function formatBytes(bytes: number | undefined | null): string {
  if (!bytes || bytes <= 0) return '0 B';
  const units = ['B', 'KB', 'MB', 'GB', 'TB'];
  let idx = 0;
  let val = bytes;
  while (val >= 1024 && idx < units.length - 1) {
    val /= 1024;
    idx++;
  }
  return `${val >= 100 || idx === 0 ? val.toFixed(0) : val >= 10 ? val.toFixed(1) : val.toFixed(2)} ${units[idx]}`;
}

export function formatSpeed(bps: number | undefined | null): string {
  if (!bps || bps <= 0) return '-- MB/s';
  return `${formatBytes(bps)}/s`;
}

export function formatETA(seconds: number | undefined | null): string {
  if (!seconds || seconds <= 0 || !Number.isFinite(seconds)) return '计算中...';
  if (seconds < 60) return `约 ${Math.ceil(seconds)} 秒`;
  const mins = Math.floor(seconds / 60);
  const secs = Math.floor(seconds % 60);
  if (mins < 60) return `约 ${mins} 分 ${secs} 秒`;
  const hrs = Math.floor(mins / 60);
  return `约 ${hrs} 小时 ${mins % 60} 分`;
}

export function formatTimeShort(iso: string | undefined): string {
  if (!iso) return '--';
  const d = new Date(iso);
  if (Number.isNaN(d.getTime())) return iso;
  const pad = (n: number) => String(n).padStart(2, '0');
  return `${pad(d.getMonth() + 1)}-${pad(d.getDate())} ${pad(d.getHours())}:${pad(d.getMinutes())}`;
}

export function formatElapsed(startIso?: string, endIso?: string): string {
  if (!startIso) return '';
  const start = new Date(startIso).getTime();
  if (Number.isNaN(start)) return '';
  const end = endIso ? new Date(endIso).getTime() : Date.now();
  const diffSec = Math.max(0, Math.floor((end - start) / 1000));
  if (diffSec < 60) return `${diffSec}s`;
  const mins = Math.floor(diffSec / 60);
  if (mins < 60) return `${mins}m ${diffSec % 60}s`;
  const hrs = Math.floor(mins / 60);
  return `${hrs}h ${mins % 60}m`;
}

export interface StatusBadge {
  label: string;
  tone: 'blue' | 'amber' | 'green' | 'teal' | 'red' | 'slate';
  pulse?: boolean;
}

export function getJobStatusBadge(status: string): StatusBadge {
  switch (status) {
    case 'uploading':
      return { label: '上传中', tone: 'blue', pulse: true };
    case 'running':
      return { label: '求解运行中', tone: 'blue', pulse: true };
    case 'downloading':
      return { label: '回传中', tone: 'blue', pulse: true };
    case 'completed_pending':
      return { label: '已完成 · 待回传', tone: 'amber' };
    case 'completed_cleaned':
      return { label: '已回传并清理', tone: 'green' };
    case 'completed_kept':
      return { label: '已回传（远程未删）', tone: 'teal' };
    case 'failed':
      return { label: '求解失败 / 异常', tone: 'red' };
    case 'stopped':
      return { label: '已中止', tone: 'slate' };
    default:
      return { label: status || '未知', tone: 'slate' };
  }
}

export function formatStudyList(studies?: store.SelectedStudy[]): string {
  if (!studies || studies.length === 0) return '默认全部研究';
  return studies.map((s) => (s.name && s.name !== s.tag ? `${s.name} (${s.tag})` : s.tag)).join(' → ');
}
