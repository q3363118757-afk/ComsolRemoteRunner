import React, { useEffect, useMemo, useRef, useState } from 'react';
import { store } from '../../wailsjs/go/models';
import { ReadJobLog } from '../../wailsjs/go/main/App';
import { formatBytes, getJobStatusBadge } from '../utils/format';
import { parseComsolLog } from '../utils/logParser';
import { ConvergencePanel } from './ConvergencePanel';
import { IconCopy, IconRefresh, IconX } from './Icons';

interface LogDrawerProps {
  job: store.Job | null;
  onClose: () => void;
  onToast: (msg: string, tone?: 'info' | 'success' | 'error') => void;
}

type ViewMode = 'split' | 'chart' | 'log';

export const LogDrawer: React.FC<LogDrawerProps> = ({ job, onClose, onToast }) => {
  const [content, setContent] = useState('');
  const [totalBytes, setTotalBytes] = useState(0);
  const [live, setLive] = useState(true);
  const [autoScroll, setAutoScroll] = useState(true);
  const [loading, setLoading] = useState(false);
  const [viewMode, setViewMode] = useState<ViewMode>('split');

  const offsetRef = useRef<number>(0);
  const terminalRef = useRef<HTMLDivElement | null>(null);

  const parsedLog = useMemo(() => parseComsolLog(content), [content]);

  const fetchNext = async (reset = false) => {
    if (!job) return;
    if (reset) {
      offsetRef.current = 0;
      setContent('');
      setTotalBytes(0);
    }
    setLoading(true);
    try {
      const chunk = await ReadJobLog(job.id, offsetRef.current);
      if (chunk && chunk.exists) {
        if (chunk.content) {
          setContent((prev) => (reset ? chunk.content : prev + chunk.content));
        }
        offsetRef.current = chunk.nextOffset;
        setTotalBytes(chunk.totalSize);
      }
    } catch {
      // ignore transient polling glitches
    } finally {
      setLoading(false);
    }
  };

  useEffect(() => {
    if (!job) return;
    setLive(job.status === 'running');
    setViewMode('split');
    fetchNext(true);
  }, [job?.id]);

  // Esc key closes full-window monitor cleanly
  useEffect(() => {
    if (!job) return;
    const onKeyDown = (e: KeyboardEvent) => {
      if (e.key === 'Escape') onClose();
    };
    window.addEventListener('keydown', onKeyDown);
    return () => window.removeEventListener('keydown', onKeyDown);
  }, [job, onClose]);

  useEffect(() => {
    if (!job || !live) return;
    const timer = window.setInterval(() => {
      fetchNext(false);
    }, 2500);
    return () => window.clearInterval(timer);
  }, [job?.id, live]);

  useEffect(() => {
    if (autoScroll && terminalRef.current) {
      terminalRef.current.scrollTop = terminalRef.current.scrollHeight;
    }
  }, [content, autoScroll, viewMode]);

  if (!job) return null;

  const badge = getJobStatusBadge(job.status);

  const handleCopy = () => {
    navigator.clipboard?.writeText(content);
    onToast('日志已复制', 'info');
  };

  const renderLines = () => {
    if (!content) {
      return <span style={{ color: '#64748b' }}>{loading ? '读取日志中...' : '等待求解日志输出...'}</span>;
    }
    return content.split('\n').map((line, idx) => {
      const low = line.toLowerCase();
      let cls = '';
      if (
        low.includes('error') ||
        low.includes('failed') ||
        low.includes('not converged') ||
        low.includes('singular') ||
        low.includes('out of memory') ||
        line.includes('错误') ||
        line.includes('未收敛')
      ) {
        cls = 'log-line-error';
      } else if (low.includes('warning') || line.includes('警告')) {
        cls = 'log-line-warn';
      } else if (line.startsWith('>>>') || line.startsWith('<<<') || line.startsWith('===')) {
        cls = 'log-line-step';
      }
      return (
        <span key={idx} className={cls}>
          {line}
          {'\n'}
        </span>
      );
    });
  };

  return (
    <div className="log-fullscreen">
      {/* Full-Window Header */}
      <header className="log-fs-header">
        <div style={{ display: 'flex', alignItems: 'center', gap: 10, minWidth: 0 }}>
          <button type="button" className="btn btn-sm" onClick={onClose}>
            <IconX size={13} />
            返回
          </button>
          <span
            style={{
              fontSize: 14.5,
              fontWeight: 650,
              overflow: 'hidden',
              textOverflow: 'ellipsis',
              whiteSpace: 'nowrap',
            }}
            title={job.modelName}
          >
            {job.modelName}
          </span>
          <span className={`badge ${badge.tone}`}>{badge.label}</span>
          <span style={{ fontSize: 12, color: 'var(--text-muted)' }} className="tabular">
            {formatBytes(totalBytes)}
          </span>
        </div>

        <div style={{ display: 'flex', alignItems: 'center', gap: 10, flexShrink: 0 }}>
          <div className="mini-seg">
            {(
              [
                ['split', '左右分栏'],
                ['chart', '全屏收敛图'],
                ['log', '全屏日志'],
              ] as [ViewMode, string][]
            ).map(([mode, label]) => (
              <button
                key={mode}
                type="button"
                className={`mini-seg-btn ${viewMode === mode ? 'active' : ''}`}
                onClick={() => setViewMode(mode)}
              >
                {label}
              </button>
            ))}
          </div>

          <label style={{ display: 'inline-flex', alignItems: 'center', gap: 5, fontSize: 12, cursor: 'pointer' }}>
            <input type="checkbox" checked={live} onChange={(e) => setLive(e.target.checked)} />
            实时
          </label>
          {viewMode !== 'chart' && (
            <label style={{ display: 'inline-flex', alignItems: 'center', gap: 5, fontSize: 12, cursor: 'pointer' }}>
              <input type="checkbox" checked={autoScroll} onChange={(e) => setAutoScroll(e.target.checked)} />
              滚底
            </label>
          )}

          <button type="button" className="btn btn-sm" onClick={() => fetchNext(false)} disabled={loading}>
            <IconRefresh size={12} className={loading ? 'spin' : ''} />
            刷新
          </button>
          <button type="button" className="btn btn-sm" onClick={handleCopy} disabled={!content}>
            <IconCopy size={12} />
            复制
          </button>
        </div>
      </header>

      {/* Full-Window Workspace Body */}
      <div className={`log-fs-body ${viewMode}`}>
        {viewMode !== 'log' && (
          <div className="log-fs-chart-pane">
            <ConvergencePanel
              parsed={parsedLog}
              isRunning={job.status === 'running'}
              tall={viewMode === 'chart'}
            />
          </div>
        )}

        {viewMode !== 'chart' && (
          <div className="log-fs-terminal" ref={terminalRef}>
            {renderLines()}
          </div>
        )}
      </div>
    </div>
  );
};
