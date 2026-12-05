export interface SweepSegment {
  index: number;
  total?: number;
  label: string;
  startPointIdx: number;
  endPointIdx: number;
}

export interface ConvergencePoint {
  seq: number;
  iter: number;
  sweepIndex: number;
  sweepLabel: string;
  time?: number;
  stepsize?: number;
  values: Record<string, number>;
}

export interface StudyLogMetrics {
  id: string;
  label: string;
  solverName: string;
  kind: 'stationary' | 'transient';
  dofs?: number;
  progressPct: number;
  phase: string;
  physMemGb: number;
  peakPhysMemGb: number;
  virtMemGb: number;
  peakVirtMemGb: number;
  solveTimeText: string;
  completed: boolean;
  seriesKeys: string[];
  points: ConvergencePoint[];
  sweeps: SweepSegment[];
}

export interface ParsedSolveLog {
  studies: StudyLogMetrics[];
  activeStudyIdx: number;
  overallPeakMemGb: number;
  currentPhysMemGb: number;
}

const SERIES_LABELS: Record<string, string> = {
  SolEst: '解估计 (SolEst)',
  ResEst: '残差 (ResEst)',
  LinErr: '线性误差 (LinErr)',
  LinRes: '线性残差 (LinRes)',
  Error: '误差 (Error)',
  InvStepsize: '1 / 步长 (1/Stepsize)',
};

export function getSeriesLabel(key: string): string {
  return SERIES_LABELS[key] || key;
}

const KNOWN_ERROR_COLS = new Set([
  'SolEst',
  'ResEst',
  'LinErr',
  'LinRes',
  'Error',
  'RelErr',
  'AbsErr',
]);

function isPlotColumn(col: string): boolean {
  if (KNOWN_ERROR_COLS.has(col)) return true;
  if (/^(Seg|Group|Est|Err|Res)/i.test(col) && col !== '#Res' && col !== 'Res') return true;
  return false;
}

const NUM_RE = /^[+-]?(?:\d+\.?\d*|\.\d+)(?:[eE][+-]?\d+)?$/;

function parseNum(tok: string): number | null {
  if (!NUM_RE.test(tok)) return null;
  const v = Number(tok);
  return Number.isFinite(v) ? v : null;
}

function createStudy(idx: number, label: string): StudyLogMetrics {
  return {
    id: `study-${idx}`,
    label,
    solverName: '',
    kind: 'stationary',
    progressPct: 0,
    phase: '',
    physMemGb: 0,
    peakPhysMemGb: 0,
    virtMemGb: 0,
    peakVirtMemGb: 0,
    solveTimeText: '',
    completed: false,
    seriesKeys: [],
    points: [],
    sweeps: [],
  };
}

/**
 * Parses COMSOL 6.3 batch solve.log (both Chinese & English) into structured
 * per-study convergence series, auxiliary/parametric sweep progress, progress %, DOFs, and RAM.
 */
export function parseComsolLog(raw: string): ParsedSolveLog {
  const result: ParsedSolveLog = {
    studies: [],
    activeStudyIdx: 0,
    overallPeakMemGb: 0,
    currentPhysMemGb: 0,
  };
  if (!raw || !raw.trim()) return result;

  const lines = raw.replace(/\r\n/g, '\n').split('\n');

  let curStudy: StudyLogMetrics | null = null;
  let tableMode: 'none' | 'iter' | 'transient' = 'none';
  let tableCols: string[] = [];
  let pendingSweepLabel = '';
  let pendingSweepStep: number | undefined;
  let pendingSweepTotal: number | undefined;
  let inParametricBlock = false;
  let lastIterNum = -1;

  const ensureStudy = (fallbackLabel = '默认研究'): StudyLogMetrics => {
    if (!curStudy) {
      curStudy = createStudy(result.studies.length + 1, fallbackLabel);
      result.studies.push(curStudy);
    }
    return curStudy;
  };

  const addSeriesKey = (st: StudyLogMetrics, key: string) => {
    if (!st.seriesKeys.includes(key)) {
      st.seriesKeys.push(key);
    }
  };

  const startOrGetSweep = (st: StudyLogMetrics, forceNew: boolean): SweepSegment => {
    if (!forceNew && st.sweeps.length > 0 && !pendingSweepLabel) {
      return st.sweeps[st.sweeps.length - 1];
    }
    const nextIdx = pendingSweepStep ?? st.sweeps.length + 1;
    const label = pendingSweepLabel || (st.sweeps.length === 0 ? '常规求解' : `参数步 #${nextIdx}`);
    const seg: SweepSegment = {
      index: nextIdx,
      total: pendingSweepTotal,
      label,
      startPointIdx: st.points.length,
      endPointIdx: st.points.length,
    };
    st.sweeps.push(seg);
    pendingSweepLabel = '';
    pendingSweepStep = undefined;
    pendingSweepTotal = undefined;
    return seg;
  };

  for (const rawLine of lines) {
    const line = rawLine.trim();
    if (!line) continue;

    // 1. Runner multi-study delimiter: >>> [步骤 1/2] 开始求解: 研究 1 (std1)
    const stepStart = line.match(/^>>>\s*\[步骤\s*\d+\/\d+\]\s*开始求解:\s*(.+)$/);
    if (stepStart) {
      curStudy = createStudy(result.studies.length + 1, stepStart[1].trim());
      result.studies.push(curStudy);
      tableMode = 'none';
      tableCols = [];
      pendingSweepLabel = '';
      inParametricBlock = false;
      lastIterNum = -1;
      continue;
    }

    // Runner step end
    if (line.startsWith('<<< [步骤')) {
      if (curStudy) {
        curStudy.completed = true;
        if (curStudy.progressPct < 100 && line.includes('ExitCode = 0')) {
          curStudy.progressPct = 100;
        }
      }
      tableMode = 'none';
      continue;
    }

    // COMSOL native study heading (if runner delimiter not present)
    const runningStudy = line.match(/^(?:正在运行|Running):\s*(.+)$/);
    if (runningStudy && !curStudy) {
      curStudy = createStudy(result.studies.length + 1, runningStudy[1].trim());
      result.studies.push(curStudy);
      continue;
    }

    // Solver feature banner: <---- 研究 1/解 1 (sol1) 中的“稳态求解器 1” ----
    const solverBanner = line.match(/^<----.*(?:中的[“"]([^”"]+)[”"]|in\s+[^:]+:\s*(.+?)\s*-+$)/);
    if (solverBanner) {
      const st = ensureStudy();
      const name = (solverBanner[1] || solverBanner[2] || '').trim();
      if (name && !name.startsWith('编译方程') && !name.startsWith('因变量') && !name.startsWith('Compile') && !name.startsWith('Dependent')) {
        st.solverName = name;
        if (/瞬态|Time-Dependent/i.test(name)) {
          st.kind = 'transient';
        }
      }
      tableMode = 'none';
      continue;
    }

    // Progress line: 当前进度:  51 % - 矩阵分解  OR  Current progress: 51 % - ...
    const progMatch = line.match(/(?:当前进度|Current progress)\s*[:：]\s*(\d+)\s*%(?:\s*-\s*(.*))?$/i);
    if (progMatch) {
      const st = ensureStudy();
      const pct = Math.max(0, Math.min(100, Number(progMatch[1]) || 0));
      st.progressPct = pct;
      const phase = (progMatch[2] || '').trim();
      if (phase) st.phase = phase;
      continue;
    }

    // Memory line: Memory: 22405/23260 25696/26583 (MB)
    const memMatch = line.match(/^Memory:\s*(\d+)\/(\d+)\s+(\d+)\/(\d+)/);
    if (memMatch) {
      const st = ensureStudy();
      const physCur = Number(memMatch[1]) / 1024;
      const physPeak = Number(memMatch[2]) / 1024;
      const virtCur = Number(memMatch[3]) / 1024;
      const virtPeak = Number(memMatch[4]) / 1024;
      st.physMemGb = physCur;
      st.peakPhysMemGb = Math.max(st.peakPhysMemGb, physPeak);
      st.virtMemGb = virtCur;
      st.peakVirtMemGb = Math.max(st.peakVirtMemGb, virtPeak);
      result.currentPhysMemGb = physCur;
      result.overallPeakMemGb = Math.max(result.overallPeakMemGb, physPeak);
      continue;
    }

    // Degrees of freedom
    const dofMatch = line.match(/(?:求解的自由度数|Number of degrees of freedom solved for)\s*[:：]\s*(\d+)/i);
    if (dofMatch) {
      ensureStudy().dofs = Number(dofMatch[1]);
      continue;
    }

    // Solve time summary
    const timeSummary = line.match(/^(?:求解时间|Solution time)\s*[:：]\s*(.+)$/);
    if (timeSummary && curStudy) {
      curStudy.solveTimeText = timeSummary[1].replace(/[。.]$/, '').trim();
      continue;
    }

    // Parametric / Auxiliary sweep markers (Chinese & English COMSOL 6.3)
    if (/^(?:参数化求解器|Parametric solver|辅助扫描|Auxiliary sweep)/i.test(line)) {
      inParametricBlock = true;
      continue;
    }

    const sweepStepRatio = line.match(/(?:参数步|参数组合|Parameter\s+step|Parameter)\s*(\d+)\s*(?:\/|of)\s*(\d+)\s*[:：]?\s*(.*)$/i);
    if (sweepStepRatio) {
      pendingSweepStep = Number(sweepStepRatio[1]);
      pendingSweepTotal = Number(sweepStepRatio[2]);
      pendingSweepLabel = (sweepStepRatio[3] || `参数步 ${pendingSweepStep}/${pendingSweepTotal}`).trim();
      inParametricBlock = true;
      continue;
    }

    const paramValMatch = line.match(
      /^(?:参数值|继续参数|当前参数值?|辅助扫描参数|Parameter value|Continuation parameter|Current parameter)\s*[:：]\s*(.+)$/i,
    );
    if (paramValMatch) {
      pendingSweepLabel = paramValMatch[1].trim();
      inParametricBlock = true;
      continue;
    }

    // COMSOL Parametric Solver often prints plain "paramName = 0.5" or "F(1) = 0.2, T = 300" right before Iter header
    if (
      inParametricBlock &&
      tableMode === 'none' &&
      /^[A-Za-z_\u4e00-\u9fa5][\w\u4e00-\u9fa5()]*\s*=\s*[+-]?\d/.test(line) &&
      !line.includes('ExitCode') &&
      !line.includes('Memory')
    ) {
      pendingSweepLabel = line;
      continue;
    }

    // 2. Stationary / Nonlinear / Segregated Convergence Table Header
    if (/^Iter\s+/i.test(line)) {
      const st = ensureStudy();
      tableMode = 'iter';
      tableCols = line.split(/\s+/);
      lastIterNum = -1;
      continue;
    }

    // 3. Transient Time-Dependent Table Header: Step  Time  Stepsize  Res  Jac  Sol ...
    if (/^Step\s+Time\s+Stepsize/i.test(line)) {
      const st = ensureStudy();
      st.kind = 'transient';
      tableMode = 'transient';
      tableCols = line.split(/\s+/);
      lastIterNum = -1;
      continue;
    }

    // Stop reading table on section end banner
    if (line.startsWith('----- ') || line.startsWith('=====')) {
      tableMode = 'none';
      continue;
    }

    // 4. Parse Table Data Rows
    if (tableMode === 'iter' && tableCols.length >= 2) {
      const tokens = line.split(/\s+/);
      // Must start with an integer iteration number and have enough numeric columns
      if (/^\d+$/.test(tokens[0]) && tokens.length >= Math.min(tableCols.length, 3)) {
        const iterNum = Number(tokens[0]);
        const vals: Record<string, number> = {};
        let hasValidMetric = false;

        for (let c = 1; c < tableCols.length && c < tokens.length; c++) {
          const col = tableCols[c];
          if (!isPlotColumn(col)) continue;
          const num = parseNum(tokens[c]);
          if (num !== null && num > 0) {
            vals[col] = num;
            hasValidMetric = true;
          }
        }

        if (hasValidMetric) {
          const st = ensureStudy();
          const forceNewSweep =
            Boolean(pendingSweepLabel) ||
            (st.points.length > 0 && iterNum === 1 && lastIterNum >= 1);
          const sweep = startOrGetSweep(st, forceNewSweep);
          lastIterNum = iterNum;

          for (const k of Object.keys(vals)) {
            addSeriesKey(st, k);
          }
          const pt: ConvergencePoint = {
            seq: st.points.length + 1,
            iter: iterNum,
            sweepIndex: sweep.index,
            sweepLabel: sweep.label,
            values: vals,
          };
          st.points.push(pt);
          sweep.endPointIdx = st.points.length - 1;
        }
      }
      continue;
    }

    if (tableMode === 'transient' && tableCols.length >= 3) {
      const tokens = line.split(/\s+/);
      if (/^\d+$/.test(tokens[0]) && tokens.length >= 3) {
        const stepNum = Number(tokens[0]);
        const timeVal = parseNum(tokens[1]);
        const stepSize = parseNum(tokens[2]);
        if (timeVal !== null && stepSize !== null && stepSize > 0) {
          const st = ensureStudy();
          const forceNewSweep =
            Boolean(pendingSweepLabel) || (st.points.length > 0 && stepNum === 0 && lastIterNum > 0);
          const sweep = startOrGetSweep(st, forceNewSweep);
          lastIterNum = stepNum;

          const invStep = 1 / stepSize;
          addSeriesKey(st, 'InvStepsize');
          const pt: ConvergencePoint = {
            seq: st.points.length + 1,
            iter: stepNum,
            sweepIndex: sweep.index,
            sweepLabel: sweep.label,
            time: timeVal,
            stepsize: stepSize,
            values: { InvStepsize: invStep },
          };
          st.points.push(pt);
          sweep.endPointIdx = st.points.length - 1;
        }
      }
    }
  }

  result.activeStudyIdx = Math.max(0, result.studies.length - 1);
  return result;
}
