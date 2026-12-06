import React, { useEffect, useMemo, useState } from 'react';
import {
  ConvergencePoint,
  getSeriesLabel,
  ParsedSolveLog,
  StudyLogMetrics,
} from '../utils/logParser';

interface ConvergencePanelProps {
  parsed: ParsedSolveLog;
  isRunning: boolean;
  tall?: boolean;
}

const SERIES_COLORS: Record<string, string> = {
  SolEst: '#2563eb',
  ResEst: '#10b981',
  LinErr: '#f59e0b',
  LinRes: '#8b5cf6',
  InvStepsize: '#06b6d4',
  Error: '#ec4899',
};

const FALLBACK_PALETTE = ['#2563eb', '#10b981', '#f59e0b', '#8b5cf6', '#06b6d4', '#ec4899'];
const MAX_BUCKETS = 360; // <= 720 SVG vertices per curve (min+max per bucket)

function getColor(key: string, idx: number, allKeys: string[]): string {
  if (key === 'ResEst' && !allKeys.includes('SolEst')) return '#2563eb';
  return SERIES_COLORS[key] || FALLBACK_PALETTE[idx % FALLBACK_PALETTE.length];
}

function formatSci(val: number): string {
  if (!Number.isFinite(val)) return '--';
  if (val >= 0.01 && val < 1000) return Number(val.toPrecision(3)).toString();
  return val.toExponential(2);
}

interface SeriesRenderPath {
  key: string;
  color: string;
  d: string;
  lastX: number;
  lastY: number;
  rawDots: { x: number; y: number; i: number }[] | null;
}

/**
 * Min-Max pixel-bucket envelope downsampling:
 * Preserves 100% of every convergence spike, retry jump, and local minimum
 * while capping SVG polyline vertices to <= 2 * MAX_BUCKETS (~720) even for 100k+ steps.
 */
function buildSeriesPath(
  points: ConvergencePoint[],
  key: string,
  color: string,
  xOf: (idx: number) => number,
  yOf: (val: number) => number,
): SeriesRenderPath | null {
  const n = points.length;
  if (n === 0) return null;

  // Small / medium dataset: exact vertices directly
  if (n <= MAX_BUCKETS * 2) {
    const parts: string[] = [];
    const dots: { x: number; y: number; i: number }[] | null = n <= 40 ? [] : null;
    let lastX = 0;
    let lastY = 0;
    let hasAny = false;

    for (let i = 0; i < n; i++) {
      const val = points[i].values[key];
      if (val && val > 0) {
        const x = xOf(i);
        const y = yOf(val);
        parts.push(`${hasAny ? 'L' : 'M'}${x.toFixed(1)} ${y.toFixed(1)}`);
        if (dots) dots.push({ x, y, i });
        lastX = x;
        lastY = y;
        hasAny = true;
      }
    }
    if (!hasAny) return null;
    return { key, color, d: parts.join(' '), lastX, lastY, rawDots: dots };
  }

  // Large dataset (e.g. 25,630+ steps): Min-Max envelope per horizontal bucket
  const parts: string[] = [];
  const bucketSize = n / MAX_BUCKETS;
  let lastX = 0;
  let lastY = 0;
  let hasAny = false;

  const pushPt = (idx: number, val: number) => {
    const x = xOf(idx);
    const y = yOf(val);
    parts.push(`${hasAny ? 'L' : 'M'}${x.toFixed(1)} ${y.toFixed(1)}`);
    lastX = x;
    lastY = y;
    hasAny = true;
  };

  for (let b = 0; b < MAX_BUCKETS; b++) {
    const start = Math.floor(b * bucketSize);
    const end = Math.min(n, Math.floor((b + 1) * bucketSize));
    let minIdx = -1;
    let maxIdx = -1;
    let minVal = Infinity;
    let maxVal = -Infinity;

    for (let i = start; i < end; i++) {
      const val = points[i].values[key];
      if (val && val > 0) {
        if (val < minVal) {
          minVal = val;
          minIdx = i;
        }
        if (val > maxVal) {
          maxVal = val;
          maxIdx = i;
        }
      }
    }

    if (minIdx === -1) continue;
    if (minIdx === maxIdx) {
      pushPt(minIdx, minVal);
    } else if (minIdx < maxIdx) {
      pushPt(minIdx, minVal);
      pushPt(maxIdx, maxVal);
    } else {
      pushPt(maxIdx, maxVal);
      pushPt(minIdx, minVal);
    }
  }

  if (!hasAny) return null;
  return { key, color, d: parts.join(' '), lastX, lastY, rawDots: null };
}

export const ConvergencePanel: React.FC<ConvergencePanelProps> = ({
  parsed,
  isRunning,
  tall = false,
}) => {
  const [selectedStudyIdx, setSelectedStudyIdx] = useState<number>(parsed.activeStudyIdx);
  const [selectedSweep, setSelectedSweep] = useState<number | 'all'>('all');
  const [hiddenSeries, setHiddenSeries] = useState<Record<string, boolean>>({});
  const [hoverIdx, setHoverIdx] = useState<number | null>(null);

  useEffect(() => {
    if (isRunning || selectedStudyIdx >= parsed.studies.length) {
      setSelectedStudyIdx(parsed.activeStudyIdx);
      setSelectedSweep('all');
    }
  }, [parsed.activeStudyIdx, parsed.studies.length, isRunning]);

  const study: StudyLogMetrics | undefined = parsed.studies[selectedStudyIdx] || parsed.studies[0];
  const rev = parsed.revision;

  const visiblePoints: ConvergencePoint[] = useMemo(() => {
    if (!study) return [];
    if (selectedSweep === 'all') return study.points;
    const sw = study.sweeps.find((s) => s.index === selectedSweep);
    if (sw && sw.endPointIdx >= sw.startPointIdx && sw.startPointIdx < study.points.length) {
      return study.points.slice(sw.startPointIdx, sw.endPointIdx + 1);
    }
    return study.points.filter((p) => p.sweepIndex === selectedSweep);
  }, [study, selectedSweep, rev]);

  const activeKeys = useMemo(() => {
    if (!study) return [];
    const visible = study.seriesKeys.filter((k) => !hiddenSeries[k]);
    return visible.length > 0 ? visible : study.seriesKeys.slice(0, 1);
  }, [study, hiddenSeries, rev]);

  // Compute Log10 bounds & pre-built downsampled SVG paths (memoized cleanly, NEVER recomputed on hover!)
  const chartData = useMemo(() => {
    const W = 680;
    const H = tall ? 380 : 300;
    const padL = 56;
    const padR = 18;
    const padT = 18;
    const padB = 30;
    const plotW = W - padL - padR;
    const plotH = H - padT - padB;
    const n = visiblePoints.length;

    let minLog = Infinity;
    let maxLog = -Infinity;

    for (let i = 0; i < n; i++) {
      const vals = visiblePoints[i].values;
      for (let k = 0; k < activeKeys.length; k++) {
        const v = vals[activeKeys[k]];
        if (v && v > 0) {
          const lg = Math.log10(v);
          if (lg < minLog) minLog = lg;
          if (lg > maxLog) maxLog = lg;
        }
      }
    }

    if (!Number.isFinite(minLog) || !Number.isFinite(maxLog)) {
      minLog = -6;
      maxLog = 2;
    } else {
      minLog = Math.floor(minLog) - 0.5;
      maxLog = Math.ceil(maxLog) + 0.5;
      if (maxLog - minLog < 2) {
        minLog -= 1;
        maxLog += 1;
      }
    }

    const span = Math.max(1, maxLog - minLog);
    const stepExp = Math.max(1, Math.ceil(span / 5));
    const yTicks: number[] = [];
    for (let e = Math.ceil(minLog); e <= Math.floor(maxLog); e += stepExp) {
      yTicks.push(e);
    }

    const xOf = (idx: number) => {
      if (n <= 1) return padL + plotW / 2;
      return padL + (idx / (n - 1)) * plotW;
    };

    const yOf = (val: number) => {
      const lg = Math.log10(Math.max(val, 1e-30));
      const norm = (lg - minLog) / (maxLog - minLog);
      return padT + (1 - norm) * plotH;
    };

    const paths: SeriesRenderPath[] = [];
    if (study) {
      for (let i = 0; i < activeKeys.length; i++) {
        const key = activeKeys[i];
        const sIdx = study.seriesKeys.indexOf(key);
        const color = getColor(key, sIdx, study.seriesKeys);
        const built = buildSeriesPath(visiblePoints, key, color, xOf, yOf);
        if (built) paths.push(built);
      }
    }

    // O(1) Sweep dividers directly from startPointIdx (capped to 60 lines to keep SVG crisp)
    const sweepDividers: { index: number; x: number; showLabel: boolean }[] = [];
    if (study && selectedSweep === 'all' && study.sweeps.length > 1 && n > 1) {
      const sweeps = study.sweeps.slice(1);
      const step = Math.max(1, Math.ceil(sweeps.length / 60));
      const labelStep = Math.max(1, Math.ceil(sweeps.length / 12));
      for (let i = 0; i < sweeps.length; i += step) {
        const sw = sweeps[i];
        if (sw.startPointIdx > 0 && sw.startPointIdx < n) {
          sweepDividers.push({
            index: sw.index,
            x: xOf(sw.startPointIdx),
            showLabel: i % labelStep === 0,
          });
        }
      }
    }

    return {
      W,
      H,
      padL,
      padR,
      padT,
      padB,
      plotW,
      plotH,
      yTicks,
      xOf,
      yOf,
      paths,
      sweepDividers,
      downsampled: n > MAX_BUCKETS * 2,
    };
  }, [visiblePoints, activeKeys, tall, study, selectedSweep, rev]);

  if (!study) {
    return (
      <div className="conv-panel empty">
        <span>等待求解进度与收敛表...</span>
      </div>
    );
  }

  const hasMultiSweeps =
    study.sweeps.length > 1 || (study.sweeps.length === 1 && study.sweeps[0].label !== '常规求解');
  const latestSweep = study.sweeps[study.sweeps.length - 1];
  const latestPoint = visiblePoints[visiblePoints.length - 1];
  const safeHoverIdx =
    hoverIdx !== null && hoverIdx >= 0 && hoverIdx < visiblePoints.length ? hoverIdx : null;
  const hoveredPoint = safeHoverIdx !== null ? visiblePoints[safeHoverIdx] : null;

  const toggleSeries = (k: string) => {
    setHiddenSeries((prev) => ({ ...prev, [k]: !prev[k] }));
  };

  const handlePointerMove = (e: React.MouseEvent<SVGRectElement>) => {
    const n = visiblePoints.length;
    if (n === 0) return;
    const rect = e.currentTarget.getBoundingClientRect();
    if (rect.width <= 0) return;
    const ratio = Math.max(0, Math.min(1, (e.clientX - rect.left) / rect.width));
    const idx = Math.round(ratio * (n - 1));
    if (idx !== hoverIdx) {
      setHoverIdx(idx);
    }
  };

  return (
    <div className="conv-panel">
      {/* Row 1: Study Tabs + Key Metric Chips */}
      <div className="conv-top-row">
        <div className="conv-study-tabs">
          {parsed.studies.map((s, idx) => (
            <button
              key={s.id}
              type="button"
              className={`conv-tab ${idx === selectedStudyIdx ? 'active' : ''}`}
              onClick={() => {
                setSelectedStudyIdx(idx);
                setSelectedSweep('all');
                setHoverIdx(null);
              }}
            >
              <span>{s.label}</span>
              {s.completed && <span className="conv-tab-dot done" />}
              {!s.completed && isRunning && idx === parsed.activeStudyIdx && (
                <span className="conv-tab-dot running" />
              )}
            </button>
          ))}
        </div>

        <div className="conv-chips tabular">
          {study.dofs && study.dofs > 0 && (
            <span className="badge slate">{study.dofs.toLocaleString()} 自由度</span>
          )}
          {study.peakPhysMemGb > 0 && (
            <span
              className="badge blue"
              title={`当前物理内存 ${study.physMemGb.toFixed(2)} GB / 虚拟内存峰值 ${study.peakVirtMemGb.toFixed(2)} GB`}
            >
              内存 {study.physMemGb.toFixed(1)} / 峰 {study.peakPhysMemGb.toFixed(1)} GB
            </span>
          )}
          {study.solveTimeText && <span className="badge green">耗时 {study.solveTimeText}</span>}
        </div>
      </div>

      {/* Row 2: Progress Bar */}
      <div className="conv-progress-row">
        <div className="conv-progress-meta tabular">
          <span>
            {study.solverName ? `${study.solverName} · ` : ''}
            <strong>{study.phase || (study.completed ? '求解完成' : '初始化中')}</strong>
            {study.kind === 'transient' && latestPoint?.time !== undefined && (
              <span style={{ marginLeft: 8, color: 'var(--accent)' }}>
                t = {formatSci(latestPoint.time)} s
              </span>
            )}
          </span>
          <span style={{ fontWeight: 600 }}>{study.progressPct}%</span>
        </div>
        <div className="progress-track" style={{ height: 5 }}>
          <div
            className={`progress-fill ${study.progressPct >= 100 ? 'green' : ''}`}
            style={{ width: `${study.progressPct}%` }}
          />
        </div>
      </div>

      {/* Optional Row 2b: Auxiliary / Parametric Sweep Progress */}
      {hasMultiSweeps && latestSweep && (
        <div className="conv-sweep-bar">
          <div style={{ display: 'flex', alignItems: 'center', gap: 8, flexWrap: 'wrap' }}>
            <span className="badge amber">
              参数扫描 ·{' '}
              {latestSweep.total
                ? `第 ${latestSweep.index}/${latestSweep.total} 步`
                : `共 ${study.sweeps.length} 步`}
            </span>
            <span className="mono" style={{ fontSize: 12, color: 'var(--text-primary)' }}>
              {latestSweep.label}
            </span>
          </div>
          {study.sweeps.length > 1 && (
            <select
              className="conv-sweep-select"
              value={selectedSweep === 'all' ? 'all' : String(selectedSweep)}
              onChange={(e) => {
                setSelectedSweep(e.target.value === 'all' ? 'all' : Number(e.target.value));
                setHoverIdx(null);
              }}
            >
              <option value="all">全部扫描步 ({study.sweeps.length})</option>
              {study.sweeps.slice(0, 500).map((sw) => (
                <option key={sw.index} value={sw.index}>
                  #{sw.index} {sw.label}
                </option>
              ))}
            </select>
          )}
        </div>
      )}

      {/* Row 3: Interactive Log10 Convergence Chart (O(1) DOM Hover + Min-Max Envelope) */}
      <div className="conv-chart-box">
        <div className="conv-legend">
          <span className="conv-chart-title tabular">
            {study.kind === 'transient' ? '瞬态收敛图（log₁₀ 1/Stepsize）' : '迭代收敛图（log₁₀ 误差估计）'}
            {chartData.downsampled && (
              <span style={{ marginLeft: 8, fontWeight: 400, color: 'var(--text-muted)' }}>
                {visiblePoints.length.toLocaleString()} 步 · 保峰谷渲染
              </span>
            )}
          </span>
          <div className="conv-legend-pills">
            {study.seriesKeys.map((k, idx) => {
              const color = getColor(k, idx, study.seriesKeys);
              const active = activeKeys.includes(k);
              return (
                <button
                  key={k}
                  type="button"
                  className={`conv-legend-btn ${active ? 'active' : 'muted'}`}
                  onClick={() => toggleSeries(k)}
                >
                  <span className="conv-legend-dot" style={{ background: color }} />
                  {getSeriesLabel(k)}
                </button>
              );
            })}
          </div>
        </div>

        {visiblePoints.length === 0 ? (
          <div className="conv-chart-empty">等待迭代求解数据...</div>
        ) : (
          <div style={{ position: 'relative' }}>
            <svg
              viewBox={`0 0 ${chartData.W} ${chartData.H}`}
              className="conv-svg"
              onMouseLeave={() => setHoverIdx(null)}
            >
              {/* Horizontal Decade Gridlines & Y Labels */}
              {chartData.yTicks.map((exp) => {
                const y = chartData.yOf(Math.pow(10, exp));
                return (
                  <g key={exp}>
                    <line
                      x1={chartData.padL}
                      x2={chartData.W - chartData.padR}
                      y1={y}
                      y2={y}
                      className="conv-grid-line"
                    />
                    <text x={chartData.padL - 8} y={y + 3.5} textAnchor="end" className="conv-axis-text">
                      1e{exp >= 0 ? `+${exp}` : exp}
                    </text>
                  </g>
                );
              })}

              {/* Vertical Dashed Dividers Between Auxiliary Sweep Steps */}
              {chartData.sweepDividers.map((div) => (
                <g key={div.index}>
                  <line
                    x1={div.x}
                    x2={div.x}
                    y1={chartData.padT}
                    y2={chartData.H - chartData.padB}
                    className="conv-sweep-divider"
                  />
                  {div.showLabel && (
                    <text x={div.x + 4} y={chartData.padT + 10} className="conv-sweep-tag">
                      #{div.index}
                    </text>
                  )}
                </g>
              ))}

              {/* Memoized Convergence Polylines */}
              {chartData.paths.map((sp) => (
                <g key={sp.key}>
                  <path
                    d={sp.d}
                    fill="none"
                    stroke={sp.color}
                    strokeWidth={chartData.downsampled ? 1.5 : 2.0}
                    strokeLinecap="round"
                    strokeLinejoin="round"
                  />
                  {sp.rawDots &&
                    sp.rawDots.map((c) => (
                      <circle key={c.i} cx={c.x} cy={c.y} r={2.5} fill={sp.color} />
                    ))}
                  <circle
                    cx={sp.lastX}
                    cy={sp.lastY}
                    r={3.8}
                    fill={sp.color}
                    stroke="var(--bg-surface)"
                    strokeWidth={1.5}
                  />
                </g>
              ))}

              {/* Hover Crosshair & Active Hover Dots (only <= 4 circles!) */}
              {safeHoverIdx !== null && hoveredPoint && (
                <g style={{ pointerEvents: 'none' }}>
                  <line
                    x1={chartData.xOf(safeHoverIdx)}
                    x2={chartData.xOf(safeHoverIdx)}
                    y1={chartData.padT}
                    y2={chartData.H - chartData.padB}
                    className="conv-crosshair"
                  />
                  {chartData.paths.map((sp) => {
                    const v = hoveredPoint.values[sp.key];
                    if (!v || v <= 0) return null;
                    return (
                      <circle
                        key={sp.key}
                        cx={chartData.xOf(safeHoverIdx)}
                        cy={chartData.yOf(v)}
                        r={4.2}
                        fill={sp.color}
                        stroke="var(--bg-surface)"
                        strokeWidth={1.5}
                      />
                    );
                  })}
                </g>
              )}

              {/* X-Axis Labels */}
              {visiblePoints.length > 0 &&
                Array.from(
                  new Set([
                    0,
                    Math.floor((visiblePoints.length - 1) / 2),
                    visiblePoints.length - 1,
                  ]),
                ).map((idx) => (
                  <text
                    key={idx}
                    x={chartData.xOf(idx)}
                    y={chartData.H - 7}
                    textAnchor="middle"
                    className="conv-axis-text"
                  >
                    {study.kind === 'transient'
                      ? `Step ${visiblePoints[idx].iter}`
                      : `Iter ${visiblePoints[idx].iter}`}
                  </text>
                ))}

              {/* SINGLE O(1) Interactive Hit Overlay (replaces 25,630+ <rect> nodes!) */}
              <rect
                x={chartData.padL}
                y={chartData.padT}
                width={chartData.plotW}
                height={chartData.plotH}
                fill="transparent"
                style={{ cursor: 'crosshair' }}
                onMouseMove={handlePointerMove}
              />
            </svg>

            {/* Hover Readout Bar */}
            <div className="conv-readout mono tabular">
              {hoveredPoint ? (
                <>
                  <strong>
                    {study.kind === 'transient' ? `Step ${hoveredPoint.iter}` : `Iter ${hoveredPoint.iter}`}
                  </strong>
                  {hasMultiSweeps && <span className="conv-readout-sep">· {hoveredPoint.sweepLabel}</span>}
                  {hoveredPoint.time !== undefined && (
                    <span className="conv-readout-sep">· t={formatSci(hoveredPoint.time)}s</span>
                  )}
                  {hoveredPoint.stepsize !== undefined && (
                    <span className="conv-readout-sep">· dt={formatSci(hoveredPoint.stepsize)}</span>
                  )}
                  {activeKeys.map((k) => {
                    const v = hoveredPoint.values[k];
                    if (v === undefined) return null;
                    return (
                      <span key={k} className="conv-readout-val">
                        {k}=<strong>{formatSci(v)}</strong>
                      </span>
                    );
                  })}
                </>
              ) : latestPoint ? (
                <>
                  <span>
                    最新 {study.kind === 'transient' ? `Step ${latestPoint.iter}` : `Iter ${latestPoint.iter}`}（共{' '}
                    {visiblePoints.length.toLocaleString()} 点）：
                  </span>
                  {activeKeys.map((k) => {
                    const v = latestPoint.values[k];
                    if (v === undefined) return null;
                    return (
                      <span key={k} className="conv-readout-val">
                        {k}=<strong>{formatSci(v)}</strong>
                      </span>
                    );
                  })}
                </>
              ) : null}
            </div>
          </div>
        )}
      </div>
    </div>
  );
};
