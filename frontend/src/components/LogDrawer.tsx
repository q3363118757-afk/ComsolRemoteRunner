import React, { useEffect, useMemo, useRef, useState } from 'react';
import { store } from '../../wailsjs/go/models';
import { ReadJobLog } from '../../wailsjs/go/main/App';
import { formatBytes, getJobStatusBadge } from '../utils/format';
import { IncrementalComsolLogParser, ParsedSolveLog } from '../utils/logParser';
import { ConvergencePanel } from './ConvergencePanel';
import { IconCopy, IconRefresh, IconX } from './Icons';

interface LogDrawerProps {
  job: store.Job | null;
  onClose: () => void;
  onToast: (msg: string, tone?: 'info' | 'success' | 'error') => void;
}

type ViewMode = 'split' | 'chart' | 'log';

const DEFAULT_TAIL_LINES = 1500;
const EMPTY_PARSED: ParsedSolveLog = {
  studies: [],
  activeStudyIdx: 0,
  overallPeakMemGb: 0,
  currentPhysMemGb: 0,
  revision: 0,
};

export const LogDrawer: React.FC<LogDrawerProps> = ({ job, onClose, onToast }) => {
  const [totalBytes, setTotalBytes] = useState(0);
  const [totalLines, setTotalLines] = useState(0);
  const [tailLimit, setTailLimit] = useState(DEFAULT_TAIL_LINES);
  const [logRev, setLogRev] = useState(0);
  const [parsedLog, setParsedLog] = useState<ParsedSolveLog>(EMPTY_PARSED);
  const [live, setLive] = useState(true);
  const [autoScroll, setAutoScroll] = useState(true);
  const [loading, setLoading] = useState(false);
  const [viewMode, setViewMode] = useState<ViewMode>('split');

  const offsetRef = useRef<number>(0);
  const parserRef = useRef<IncrementalComsolLogParser>(new IncrementalComsolLogParser());
  const linesRef = useRef<string[]>([]);
  const partialLineRef = useRef<string>('');
  const fetchingRef = useRef<boolean>(false);
  const terminalRef = useRef<HTMLDivElement | null>(null);

  const appendRawText = (chunk: string) => {
    if (!chunk) return;
    const combined = partialLineRef.current + chunk.replace(/\r\n/g, '\n');
    const parts = combined.split('\n');
    partialLineRef.current = parts.pop() || '';
    if (parts.length > 0) {
      for (let i = 0; i < parts.length; i++) {
        linesRef.current.push(parts[i]);
      }
    }
  };

  const fetchNext = async (reset = false) => {
    if (!job || fetchingRef.current) return;
    fetchingRef.current = true;

    if (reset) {
      offsetRef.current = 0;
      parserRef.current.reset();
      linesRef.current = [];
      partialLineRef.current = '';
      setTotalBytes(0);
      setTotalLines(0);
      setTailLimit(DEFAULT_TAIL_LINES);
      setParsedLog(EMPTY_PARSED);
    }

    setLoading(true);
    try {
      let gotAny = false;
      // On initial open or catch-up, read up to EOF in 512 KB chunks (capped at 120 chunks = 60 MB)
      const maxRounds = reset ? 120 : 12;
      for (let round = 0; round < maxRounds; round++) {
        const chunk = await ReadJobLog(job.id, offsetRef.current);
        if (!chunk || !chunk.exists) break;

        if (chunk.content) {
          gotAny = true;
          appendRawText(chunk.content);
          const atEOF = chunk.nextOffset >= chunk.totalSize;
          parserRef.current.feed(chunk.content, atEOF && job.status !== 'running');
        }
        offsetRef.current = chunk.nextOffset;
        setTotalBytes(chunk.totalSize);

        if (chunk.nextOffset >= chunk.totalSize || !chunk.content) {
          break;
        }
      }

      if (gotAny || reset) {
        setParsedLog(parserRef.current.snapshot());
        setTotalLines(linesRef.current.length + (partialLineRef.current ? 1 : 0));
        setLogRev((r) => r + 1);
      }
    } catch {
      // ignore transient polling glitches
    } finally {
      fetchingRef.current = false;
      setLoading(false);
    }
  };

  useEffect(() => {
    if (!job) return;
    setLive(job.status === 'running');
    setViewMode('split');
    fetchNext(true);
  }, [job?.id]);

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
  }, [logRev, autoScroll, viewMode]);

  // Windowed tail rendering: render ONLY the latest `tailLimit` lines in DOM!
  const visibleLogData = useMemo(() => {
    const all = linesRef.current;
    const total = all.length + (partialLineRef.current ? 1 : 0);
    if (total === 0) {
      return { hiddenCount: 0, startIndex: 0, lines: [] as string[] };
    }
    const startIndex = Math.max(0, all.length - tailLimit);
    const slice = all.slice(startIndex);
    if (partialLineRef.current) {
      slice.push(partialLineRef.current);
    }
    return {
      hiddenCount: startIndex,
      startIndex,
      lines: slice,
    };
  }, [logRev, tailLimit]);

  const renderedLogNodes = useMemo(() => {
    if (viewMode === 'chart') return null;
    if (visibleLogData.lines.length === 0) {
      return <span style={{ color: '#64748b' }}>{loading ? '读取日志中...' : '等待求解日志输出...'}</span>;
    }
    return visibleLogData.lines.map((line, i) => {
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
        <span key={visibleLogData.startIndex + i} className={cls}>
          {line}
          {'\n'}
        </span>
      );
    });
  }, [visibleLogData, viewMode, loading]);

  if (!job) return null;

  const badge = getJobStatusBadge(job.status);

  const handleCopy = () => {
    const fullText = partialLineRef.current
      ? [...linesRef.current, partialLineRef.current].join('\n')
      : linesRef.current.join('\n');
    navigator.clipboard?.writeText(fullText);
    onToast(`已复制完整日志（${totalLines.toLocaleString()} 行）`, 'info');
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
            {formatBytes(totalBytes)} · {totalLines.toLocaleString()} 行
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
          <button type="button" className="btn btn-sm" onClick={handleCopy} disabled={totalLines === 0}>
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
            {visibleLogData.hiddenCount > 0 && (
              <div className="log-tail-banner">
                <span className="tabular">
                  已折叠更早的 {visibleLogData.hiddenCount.toLocaleString()} 行（收敛图已基于全量解析）
                </span>
                <div style={{ display: 'flex', gap: 6 }}>
                  <button
                    type="button"
                    className="log-tail-btn"
                    onClick={() => setTailLimit((n) => n + 2000)}
                  >
                    +2,000 行
                  </button>
                  {visibleLogData.hiddenCount <= 15000 && (
                    <button
                      type="button"
                      className="log-tail-btn"
                      onClick={() => setTailLimit(totalLines + 100)}
                    >
                      展开全部
                    </button>
                  )}
                </div>
              </div>
            )}
            {renderedLogNodes}
          </div>
        )}
      </div>
    </div>
  );
};
