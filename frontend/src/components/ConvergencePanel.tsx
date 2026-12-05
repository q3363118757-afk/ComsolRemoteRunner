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

function getColor(key: string, idx: number, allKeys: string[]): string {
  // If ResEst is the primary (no SolEst), use crisp cobalt blue for ResEst
  if (key === 'ResEst' && !allKeys.includes('SolEst')) return '#2563eb';
  return SERIES_COLORS[key] || FALLBACK_PALETTE[idx % FALLBACK_PALETTE.length];
}

function formatSci(val: number): string {
  if (!Number.isFinite(val)) return '--';
  if (val >= 0.01 && val < 1000) return Number(val.toPrecision(3)).toString();
  return val.toExponential(2);
}

export const ConvergencePanel: React.FC<ConvergencePanelProps> = ({ parsed, isRunning, tall = false }) => {
  const [selectedStudyIdx, setSelectedStudyIdx] = useState<number>(parsed.activeStudyIdx);
  const [selectedSweep, setSelectedSweep] = useState<number | 'all'>('all');
  const [hiddenSeries, setHiddenSeries] = useState<Record<string, boolean>>({});
  const [hoverIdx, setHoverIdx] = useState<number | null>(null);

  // Auto-follow the latest active study while running
  useEffect(() => {
    if (isRunning || selectedStudyIdx >= parsed.studies.length) {
      setSelectedStudyIdx(parsed.activeStudyIdx);
      setSelectedSweep('all');
    }
  }, [parsed.activeStudyIdx, parsed.studies.length, isRunning]);

  const study: StudyLogMetrics | undefined = parsed.studies[selectedStudyIdx] || parsed.studies[0];

  const visiblePoints: ConvergencePoint[] = useMemo(() => {
    if (!study) return [];
    if (selectedSweep === 'all') return study.points;
    return study.points.filter((p) => p.sweepIndex === selectedSweep);
  }, [study, selectedSweep]);

  const activeKeys = useMemo(() => {
    if (!study) return [];
    const visible = study.seriesKeys.filter((k) => !hiddenSeries[k]);
    return visible.length > 0 ? visible : study.seriesKeys.slice(0, 1);
  }, [study, hiddenSeries]);

  // Compute Log10 Y-axis bounds across visible points and active series
  const chartGeom = useMemo(() => {
    const W = 680;
    const H = tall ? 380 : 300;
    const padL = 56;
    const padR = 18;
    const padT = 18;
    const padB = 30;
    const plotW = W - padL - padR;
    const plotH = H - padT - padB;

    let minLog = Infinity;
    let maxLog = -Infinity;

    for (const pt of visiblePoints) {
      for (const k of activeKeys) {
        const v = pt.values[k];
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

    // Generate clean integer-decade Y ticks (4-6 ticks)
    const span = Math.max(1, maxLog - minLog);
    const stepExp = Math.max(1, Math.ceil(span / 5));
    const yTicks: number[] = [];
    const firstExp = Math.ceil(minLog);
    for (let e = firstExp; e <= Math.floor(maxLog); e += stepExp) {
      yTicks.push(e);
    }

    const xOf = (idx: number) => {
      if (visiblePoints.length <= 1) return padL + plotW / 2;
      return padL + (idx / (visiblePoints.length - 1)) * plotW;
    };

    const yOf = (val: number) => {
      const lg = Math.log10(Math.max(val, 1e-30));
      const norm = (lg - minLog) / (maxLog - minLog);
      return padT + (1 - norm) * plotH;
    };

    return { W, H, padL, padR, padT, padB, plotW, plotH, minLog, maxLog, yTicks, xOf, yOf };
  }, [visiblePoints, activeKeys, tall]);

  if (!study) {
    return (
      <div className="conv-panel empty">
        <span>等待 COMSOL 输出求解进度与收敛表...</span>
      </div>
    );
  }

  const hasMultiSweeps = study.sweeps.length > 1 || (study.sweeps.length === 1 && study.sweeps[0].label !== '常规求解');
  const latestSweep = study.sweeps[study.sweeps.length - 1];
  const latestPoint = visiblePoints[visiblePoints.length - 1];
  const hoveredPoint = hoverIdx !== null && visiblePoints[hoverIdx] ? visiblePoints[hoverIdx] : null;

  const toggleSeries = (k: string) => {
    setHiddenSeries((prev) => ({ ...prev, [k]: !prev[k] }));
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
            <span className="badge blue" title={`当前物理内存 ${study.physMemGb.toFixed(2)} GB / 虚拟内存峰值 ${study.peakVirtMemGb.toFixed(2)} GB`}>
              内存 {study.physMemGb.toFixed(1)} / 峰 {study.peakPhysMemGb.toFixed(1)} GB
            </span>
          )}
          {study.solveTimeText && <span className="badge green">耗时 {study.solveTimeText}</span>}
        </div>
      </div>

      {/* Row 2: Progress Bar & Auxiliary Sweep Status */}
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
              辅助 / 参数扫描 ·{' '}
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
              {study.sweeps.map((sw) => (
                <option key={sw.index} value={sw.index}>
                  #{sw.index} {sw.label}
                </option>
              ))}
            </select>
          )}
        </div>
      )}

      {/* Row 3: Interactive Log10 Convergence Chart */}
      <div className="conv-chart-box">
        <div className="conv-legend">
          <span className="conv-chart-title">
            {study.kind === 'transient' ? '瞬态收敛图（log₁₀ 1/Stepsize）' : '迭代收敛图（log₁₀ 误差估计）'}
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
          <div className="conv-chart-empty">
            等待迭代求解数据...
          </div>
        ) : (
          <div style={{ position: 'relative' }}>
            <svg
              viewBox={`0 0 ${chartGeom.W} ${chartGeom.H}`}
              className="conv-svg"
              onMouseLeave={() => setHoverIdx(null)}
            >
              {/* Horizontal Decade Gridlines & Y Labels */}
              {chartGeom.yTicks.map((exp) => {
                const y = chartGeom.yOf(Math.pow(10, exp));
                return (
                  <g key={exp}>
                    <line
                      x1={chartGeom.padL}
                      x2={chartGeom.W - chartGeom.padR}
                      y1={y}
                      y2={y}
                      className="conv-grid-line"
                    />
                    <text x={chartGeom.padL - 8} y={y + 3.5} textAnchor="end" className="conv-axis-text">
                      1e{exp >= 0 ? `+${exp}` : exp}
                    </text>
                  </g>
                );
              })}

              {/* Vertical Dashed Dividers Between Auxiliary Sweep Steps */}
              {selectedSweep === 'all' &&
                study.sweeps.slice(1).map((sw) => {
                  const idx = visiblePoints.findIndex((p) => p.sweepIndex === sw.index);
                  if (idx <= 0) return null;
                  const x = chartGeom.xOf(idx);
                  return (
                    <g key={sw.index}>
                      <line
                        x1={x}
                        x2={x}
                        y1={chartGeom.padT}
                        y2={chartGeom.H - chartGeom.padB}
                        className="conv-sweep-divider"
                      />
                      <text x={x + 4} y={chartGeom.padT + 10} className="conv-sweep-tag">
                        #{sw.index}
                      </text>
                    </g>
                  );
                })}

              {/* Convergence Polylines & Dots */}
              {activeKeys.map((key) => {
                const sIdx = study.seriesKeys.indexOf(key);
                const color = getColor(key, sIdx, study.seriesKeys);
                const coords: { x: number; y: number; i: number }[] = [];
                visiblePoints.forEach((pt, i) => {
                  const val = pt.values[key];
                  if (val && val > 0) {
                    coords.push({ x: chartGeom.xOf(i), y: chartGeom.yOf(val), i });
                  }
                });
                if (coords.length === 0) return null;
                const d = coords.map((c, idx) => `${idx === 0 ? 'M' : 'L'} ${c.x.toFixed(1)} ${c.y.toFixed(1)}`).join(' ');
                const last = coords[coords.length - 1];
                return (
                  <g key={key}>
                    <path d={d} fill="none" stroke={color} strokeWidth={2.1} strokeLinecap="round" strokeLinejoin="round" />
                    {coords.length <= 40 &&
                      coords.map((c) => (
                        <circle key={c.i} cx={c.x} cy={c.y} r={hoverIdx === c.i ? 4.5 : 2.6} fill={color} />
                      ))}
                    <circle cx={last.x} cy={last.y} r={4} fill={color} stroke="var(--bg-surface)" strokeWidth={1.5} />
                  </g>
                );
              })}

              {/* Hover Crosshair */}
              {hoverIdx !== null && visiblePoints[hoverIdx] && (
                <line
                  x1={chartGeom.xOf(hoverIdx)}
                  x2={chartGeom.xOf(hoverIdx)}
                  y1={chartGeom.padT}
                  y2={chartGeom.H - chartGeom.padB}
                  className="conv-crosshair"
                />
              )}

              {/* X-Axis Labels (start, middle, end) */}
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
                    x={chartGeom.xOf(idx)}
                    y={chartGeom.H - 7}
                    textAnchor="middle"
                    className="conv-axis-text"
                  >
                    {study.kind === 'transient'
                      ? `Step ${visiblePoints[idx].iter}`
                      : `Iter ${visiblePoints[idx].iter}`}
                  </text>
                ))}

              {/* Invisible Interactive Hit Columns */}
              {visiblePoints.map((pt, i) => {
                const x = chartGeom.xOf(i);
                const colW = visiblePoints.length > 1 ? chartGeom.plotW / (visiblePoints.length - 1) : chartGeom.plotW;
                return (
                  <rect
                    key={pt.seq}
                    x={Math.max(chartGeom.padL, x - colW / 2)}
                    y={chartGeom.padT}
                    width={Math.max(12, colW)}
                    height={chartGeom.plotH}
                    fill="transparent"
                    onMouseEnter={() => setHoverIdx(i)}
                  />
                );
              })}
            </svg>

            {/* Hover Readout Bar (never clips outside drawer) */}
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
                    最新 {study.kind === 'transient' ? `Step ${latestPoint.iter}` : `Iter ${latestPoint.iter}`}
                    （共 {visiblePoints.length} 点，悬停曲线查看详情）：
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
