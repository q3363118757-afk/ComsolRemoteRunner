import React, { useEffect, useState } from 'react';
import { config, main, runner, sshclient, store } from '../../wailsjs/go/models';
import {
  CancelActiveTransfer,
  PickMphFile,
  PickOutputDirectory,
  PreSubmitCheck,
  PreviewCommand,
  SubmitJob,
} from '../../wailsjs/go/main/App';
import { formatBytes, formatETA, formatSpeed, TransferProgress } from '../utils/format';
import {
  IconAlert,
  IconCheck,
  IconChevron,
  IconCpu,
  IconFileBox,
  IconFolder,
  IconLayers,
  IconPlay,
  IconTerminal,
  IconUpload,
  IconX,
} from './Icons';

interface SubmitViewProps {
  appConfig: config.AppConfig;
  activeProfile?: config.ServerProfile;
  env: sshclient.EnvironmentReport | null;
  inspectResult: main.MphInspectResult | null;
  inspecting: boolean;
  onInspectPath: (filePath: string) => void;
  onClearModel: () => void;
  onOpenServerSettings: () => void;
  onJobSubmitted: (job: store.Job) => void;
  activeUpload?: TransferProgress | null;
  onToast: (msg: string, tone?: 'info' | 'success' | 'error') => void;
}

export const SubmitView: React.FC<SubmitViewProps> = ({
  appConfig,
  activeProfile,
  env,
  inspectResult,
  inspecting,
  onInspectPath,
  onClearModel,
  onOpenServerSettings,
  onJobSubmitted,
  activeUpload,
  onToast,
}) => {
  const [userName, setUserName] = useState(appConfig.lastUserName || '');
  const [note, setNote] = useState('');
  const [selectedTags, setSelectedTags] = useState<string[]>([]);
  const [np, setNp] = useState<number>(env?.recommendedNp || 24);
  const [localOutputDir, setLocalOutputDir] = useState(appConfig.lastLocalOutputDir || '');
  const [transferMode, setTransferMode] = useState(
    activeProfile?.isVPN ? 'logs_only' : appConfig.defaultTransferMode || 'download_and_clean',
  );
  const [advancedOpen, setAdvancedOpen] = useState(false);
  const [extraArgs, setExtraArgs] = useState('');
  const [customTmpDir, setCustomTmpDir] = useState('');
  const [cmdPreview, setCmdPreview] = useState('');
  const [submitting, setSubmitting] = useState(false);
  const [dragActive, setDragActive] = useState(false);
  const [collisionWarn, setCollisionWarn] = useState<sshclient.PreSubmitStatus | null>(null);

  // Sync defaults from config / environment when loaded
  useEffect(() => {
    if (!userName && appConfig.lastUserName) {
      setUserName(appConfig.lastUserName);
    }
    if (!localOutputDir && appConfig.lastLocalOutputDir) {
      setLocalOutputDir(appConfig.lastLocalOutputDir);
    }
  }, [appConfig.lastUserName, appConfig.lastLocalOutputDir]);

  useEffect(() => {
    if (env?.recommendedNp && env.recommendedNp > 0) {
      setNp(env.recommendedNp);
    }
  }, [env?.recommendedNp]);

  useEffect(() => {
    if (activeProfile?.isVPN) {
      setTransferMode('logs_only');
    } else if (appConfig.defaultTransferMode) {
      setTransferMode(appConfig.defaultTransferMode);
    }
  }, [activeProfile?.id, activeProfile?.isVPN]);

  // Select all parsed studies in order whenever a new .mph file is inspected
  useEffect(() => {
    const studies = inspectResult?.metadata?.studies || [];
    setSelectedTags(studies.map((s) => s.tag));
  }, [inspectResult?.metadata?.filePath]);

  const buildRequest = (): runner.SubmitRequest => {
    const studies = inspectResult?.metadata?.studies || [];
    const chosen: store.SelectedStudy[] = selectedTags
      .map((tag) => {
        const found = studies.find((s) => s.tag === tag);
        return found ? store.SelectedStudy.createFrom({ tag: found.tag, name: found.name }) : null;
      })
      .filter((x): x is store.SelectedStudy => x !== null);

    return runner.SubmitRequest.createFrom({
      localMphPath: inspectResult?.metadata?.filePath || '',
      userName: userName.trim(),
      note: note.trim(),
      studies: chosen,
      np,
      localOutputDir: localOutputDir.trim(),
      transferMode,
      extraArgs: extraArgs.trim(),
      customTmpDir: customTmpDir.trim(),
    });
  };

  // Refresh live command preview whenever advanced drawer is open or params change
  useEffect(() => {
    if (!advancedOpen || !inspectResult?.metadata) return;
    let active = true;
    PreviewCommand(buildRequest())
      .then((cmd) => {
        if (active) setCmdPreview(cmd);
      })
      .catch(() => {});
    return () => {
      active = false;
    };
  }, [advancedOpen, inspectResult, userName, selectedTags, np, extraArgs, customTmpDir, activeProfile?.id]);

  const handleBrowseMph = async () => {
    try {
      const picked = await PickMphFile();
      if (picked) {
        onInspectPath(picked);
      }
    } catch (err: any) {
      onToast(String(err), 'error');
    }
  };

  const handleBrowseOutput = async () => {
    try {
      const dir = await PickOutputDirectory();
      if (dir) setLocalOutputDir(dir);
    } catch (err: any) {
      onToast(String(err), 'error');
    }
  };

  const toggleStudy = (tag: string) => {
    setSelectedTags((prev) => (prev.includes(tag) ? prev.filter((t) => t !== tag) : [...prev, tag]));
  };

  const executeSubmit = async (overrideNP?: number) => {
    setCollisionWarn(null);
    setSubmitting(true);
    try {
      const req = buildRequest();
      if (overrideNP && overrideNP > 0) {
        req.np = overrideNP;
        setNp(overrideNP);
      }
      const job = await SubmitJob(req);
      onToast(`已提交求解：${job.modelName}`, 'success');
      onJobSubmitted(job);
    } catch (err: any) {
      onToast(String(err), 'error');
    } finally {
      setSubmitting(false);
    }
  };

  const handleSubmit = async () => {
    if (!inspectResult?.metadata) return;
    if (!env?.connected) {
      onOpenServerSettings();
      onToast('请先连接工作站', 'info');
      return;
    }
    if (!userName.trim()) {
      onToast('请填写使用者姓名或缩写', 'error');
      return;
    }
    if (inspectResult.versionCheck.status === 'incompatible') {
      onToast('模型 COMSOL 版本高于工作站版本', 'error');
      return;
    }

    setSubmitting(true);
    try {
      const check = await PreSubmitCheck(inspectResult.metadata.fileSize || 0, np);
      if (check && !check.ok && (check.warnings || []).length > 0) {
        setSubmitting(false);
        setCollisionWarn(check);
        return;
      }
    } catch {
      // Proceed if fast check skipped
    }
    await executeSubmit();
  };

  // --- State A: Clean Dropzone Hero ---
  if (!inspectResult?.metadata) {
    return (
      <div className="dropzone-wrap">
        <div
          className={`dropzone ${dragActive ? 'wails-drop-target-active' : ''}`}
          onClick={handleBrowseMph}
          onDragEnter={(e) => {
            e.preventDefault();
            setDragActive(true);
          }}
          onDragOver={(e) => {
            e.preventDefault();
            if (!dragActive) setDragActive(true);
          }}
          onDragLeave={() => setDragActive(false)}
          onDrop={() => setDragActive(false)}
          role="button"
          tabIndex={0}
        >
          <div className="dropzone-icon">
            <IconUpload size={28} />
          </div>
          <h2 className="dropzone-title" style={{ marginBottom: 18 }}>
            {inspecting ? '正在解析 .mph 元数据...' : '拖入 .mph 模型文件，或点击选择'}
          </h2>
          <button
            type="button"
            className="btn btn-primary"
            onClick={(e) => {
              e.stopPropagation();
              handleBrowseMph();
            }}
            disabled={inspecting}
          >
            <IconFileBox size={15} />
            选择 .mph 文件
          </button>
        </div>

        <div className="dropzone-meta">
          <span className="mono">{activeProfile?.host || '未配置'}</span>
          <span>·</span>
          <span className="mono">{activeProfile?.remoteRoot || 'D:\\comsol_jobs'}</span>
          {!env?.connected && (
            <>
              <span>·</span>
              <button
                type="button"
                className="btn btn-sm btn-ghost"
                style={{ color: 'var(--accent)', padding: '2px 6px' }}
                onClick={onOpenServerSettings}
              >
                连接工作站
              </button>
            </>
          )}
        </div>
      </div>
    );
  }

  // --- State B: Progressive Disclosure Form ---
  const meta = inspectResult.metadata;
  const vc = inspectResult.versionCheck;
  const studies = meta.studies || [];
  const maxCores = env?.physicalCores && env.physicalCores > 0 ? env.physicalCores : 64;
  const presets = [8, 16, 24, 32, 48].filter((c) => c <= maxCores);
  const remoteUserPreview = (userName.trim() || '<姓名>').replace(/[<>:"/\\|?*]+/g, '_');
  const remoteRootPreview = (activeProfile?.remoteRoot || 'D:\\comsol_jobs').replace(/\\+$/, '');

  const vcTone =
    vc.status === 'match'
      ? 'green'
      : vc.status === 'compatible'
        ? 'blue'
        : vc.status === 'incompatible'
          ? 'red'
          : 'slate';

  return (
    <div>
      {/* Model Summary Strip */}
      <div className="model-strip">
        <div className="model-strip-left">
          <div className="model-icon">
            <IconFileBox size={22} />
          </div>
          <div style={{ minWidth: 0 }}>
            <div className="model-name" title={meta.filePath}>
              {meta.fileName}
            </div>
            <div className="model-meta-row">
              <span className="tabular">{formatBytes(meta.fileSize)}</span>
              {meta.comsolVersion && (
                <span className={`badge ${vcTone}`} title={vc.message}>
                  {vc.status === 'match' && <IconCheck size={12} />}
                  {vc.status === 'incompatible' && <IconAlert size={12} />}
                  COMSOL {meta.comsolVersion}
                </span>
              )}
              {(meta.usedLicenses || []).slice(0, 4).map((lic) => (
                <span key={lic} className="badge slate" style={{ fontSize: 11 }}>
                  {lic}
                </span>
              ))}
              {(meta.usedLicenses || []).length > 4 && (
                <span className="badge slate" style={{ fontSize: 11 }}>
                  +{meta.usedLicenses.length - 4} 模块
                </span>
              )}
            </div>
          </div>
        </div>
        <div style={{ display: 'flex', gap: 8, flexShrink: 0 }}>
          <button type="button" className="btn btn-sm" onClick={handleBrowseMph} disabled={submitting}>
            更换文件
          </button>
          <button type="button" className="icon-btn" title="清除当前模型" onClick={onClearModel} disabled={submitting}>
            <IconX size={15} />
          </button>
        </div>
      </div>

      {vc.status === 'incompatible' && (
        <div className="alert-banner danger">
          <IconAlert size={17} style={{ flexShrink: 0, marginTop: 1 }} />
          <div>{vc.message}</div>
        </div>
      )}

      {/* Study Selection Card */}
      <div className="card">
        <div className="card-header">
          <h3 className="card-title">
            <IconLayers size={15} />
            研究步骤
          </h3>
          {studies.length > 1 && (
            <div style={{ display: 'flex', gap: 6 }}>
              <button
                type="button"
                className="btn btn-sm btn-ghost"
                onClick={() => setSelectedTags(studies.map((s) => s.tag))}
              >
                全选串行
              </button>
              <button type="button" className="btn btn-sm btn-ghost" onClick={() => setSelectedTags([])}>
                默认全部
              </button>
            </div>
          )}
        </div>

        {studies.length > 0 && (
          <div className="study-grid">
            {studies.map((st) => {
              const orderIdx = selectedTags.indexOf(st.tag);
              const isSelected = orderIdx >= 0;
              return (
                <button
                  key={st.tag}
                  type="button"
                  className={`study-card ${isSelected ? 'selected' : ''}`}
                  onClick={() => toggleStudy(st.tag)}
                >
                  <div className="study-card-top">
                    <div style={{ display: 'flex', alignItems: 'center', gap: 7 }}>
                      <span className="study-name">{st.name}</span>
                      <span className="study-tag">{st.tag}</span>
                    </div>
                    {isSelected ? (
                      <span className="study-order">
                        {selectedTags.length > 1 ? `#${orderIdx + 1}` : <IconCheck size={12} />}
                      </span>
                    ) : (
                      <span style={{ fontSize: 11.5, color: 'var(--text-muted)' }}>未选</span>
                    )}
                  </div>
                  <div className="study-steps">
                    {(st.steps || []).length > 0 ? (
                      st.steps.map((step) => (
                        <span key={step.tag || step.name} className="step-chip">
                          {step.name || step.op}
                        </span>
                      ))
                    ) : (
                      <span className="step-chip">标准求解步</span>
                    )}
                  </div>
                </button>
              );
            })}
          </div>
        )}
      </div>

      {/* Core Parameters Card */}
      <div className="card">
        <div className="card-header">
          <h3 className="card-title">
            <IconCpu size={15} />
            运行参数
          </h3>
        </div>

        <div className="form-grid">
          <div className="form-field">
            <label className="form-label">
              <span>使用者 *</span>
              <span className="form-hint mono" title="工作站独立任务目录">
                {remoteRootPreview}\{remoteUserPreview}\
              </span>
            </label>
            <input
              className="input"
              placeholder="姓名或缩写，如 alice"
              value={userName}
              onChange={(e) => setUserName(e.target.value)}
            />
          </div>

          <div className="form-field">
            <label className="form-label">
              <span>任务备注</span>
            </label>
            <input
              className="input"
              placeholder="可选"
              value={note}
              onChange={(e) => setNote(e.target.value)}
            />
          </div>

          <div className="form-field">
            <label className="form-label">
              <span>计算核心数（-np）</span>
              {env?.connected && (
                <span className="form-hint">工作站共 {env.physicalCores} 物理核</span>
              )}
            </label>
            <div className="np-row">
              <input
                type="number"
                min={1}
                max={maxCores}
                className="input np-input tabular"
                value={np}
                onChange={(e) => setNp(Math.max(1, Math.min(maxCores, Number(e.target.value) || 1)))}
              />
              {env?.connected && env.recommendedNp > 0 && (
                <button
                  type="button"
                  className="rec-chip"
                  onClick={() => setNp(env.recommendedNp)}
                  title="根据工作站当前空闲算力自动推荐"
                >
                  推荐 {env.recommendedNp} 核
                </button>
              )}
              <div style={{ display: 'flex', gap: 4, flexWrap: 'wrap' }}>
                {presets.slice(0, 3).map((c) => (
                  <button
                    key={c}
                    type="button"
                    className={`btn btn-sm ${np === c ? 'btn-primary' : 'btn-ghost'}`}
                    style={{ padding: '4px 8px' }}
                    onClick={() => setNp(c)}
                  >
                    {c}
                  </button>
                ))}
              </div>
            </div>
          </div>

          <div className="form-field">
            <label className="form-label">
              <span>本地结果保存路径</span>
            </label>
            <div className="input-group">
              <input
                className="input"
                value={localOutputDir}
                onChange={(e) => setLocalOutputDir(e.target.value)}
                placeholder="选择结果保存目录"
              />
              <button type="button" className="btn" onClick={handleBrowseOutput}>
                <IconFolder size={15} />
                浏览
              </button>
            </div>
          </div>

          <div className="form-field full">
            <label className="form-label">
              <span>结果回传策略</span>
              {activeProfile?.isVPN && <span className="badge amber">VPN 模式</span>}
            </label>
            <div className="mode-grid">
              <button
                type="button"
                className={`mode-card ${transferMode === 'download_and_clean' ? 'selected' : ''}`}
                onClick={() => setTransferMode('download_and_clean')}
              >
                <div className="mode-title">
                  <span>回传并自动清理</span>
                  <span className="badge green" style={{ fontSize: 10.5, padding: '1px 5px' }}>
                    推荐
                  </span>
                </div>
                <span className="mode-desc">校验回传后删远程文件</span>
              </button>

              <button
                type="button"
                className={`mode-card ${transferMode === 'logs_only' ? 'selected' : ''}`}
                onClick={() => setTransferMode('logs_only')}
              >
                <div className="mode-title">
                  <span>仅回传日志</span>
                </div>
                <span className="mode-desc">VPN 省流量，回内网补传</span>
              </button>

              <button
                type="button"
                className={`mode-card ${transferMode === 'download_keep' ? 'selected' : ''}`}
                onClick={() => setTransferMode('download_keep')}
              >
                <div className="mode-title">
                  <span>回传但保留远程</span>
                </div>
                <span className="mode-desc">保留工作站副本，手动清理</span>
              </button>
            </div>
          </div>
        </div>
      </div>

      {/* Collapsible Advanced CLI Options */}
      <button
        type="button"
        className="collapse-toggle"
        onClick={() => setAdvancedOpen((v) => !v)}
      >
        <span style={{ display: 'flex', alignItems: 'center', gap: 8 }}>
          <IconTerminal size={15} />
          高级命令行参数与执行预览
          {extraArgs.trim() && <span className="badge blue">已自定义参数</span>}
        </span>
        <IconChevron size={15} className={`collapse-chevron ${advancedOpen ? 'open' : ''}`} />
      </button>

      {advancedOpen && (
        <div className="collapse-body">
          <div className="form-grid">
            <div className="form-field">
              <label className="form-label">
                <span>附加 CLI 参数（透传给 comsolbatch）</span>
              </label>
              <input
                className="input mono"
                style={{ fontSize: 12.5 }}
                placeholder='例如：-pname "v0" -plist "2.5[m/s]" -stoptime 7200'
                value={extraArgs}
                onChange={(e) => setExtraArgs(e.target.value)}
              />
            </div>
            <div className="form-field">
              <label className="form-label">
                <span>自定义临时目录（-tmpdir，留空默认 D:\comsol_jobs\...\tmp）</span>
              </label>
              <input
                className="input mono"
                style={{ fontSize: 12.5 }}
                placeholder="默认使用隔离的 D 盘任务临时目录"
                value={customTmpDir}
                onChange={(e) => setCustomTmpDir(e.target.value)}
              />
            </div>
          </div>
          <div style={{ marginTop: 12 }}>
            <div className="form-label" style={{ marginBottom: 4 }}>
              <span>实际命令行预览（自动注入 -3drend sw 与 -recoverydir）</span>
            </div>
            <div className="cmd-preview">{cmdPreview || '正在生成预览...'}</div>
          </div>
        </div>
      )}

      {/* Primary Submit / Upload Footer */}
      <div className="submit-footer">
        {submitting && activeUpload ? (
          <div className="progress-wrap">
            <div className="progress-header">
              <span>
                正在上传 <strong>{activeUpload.fileName}</strong>
                {activeUpload.resumedFrom > 0 && (
                  <span className="badge blue" style={{ marginLeft: 8 }}>
                    已从 {formatBytes(activeUpload.resumedFrom)} 断点续传
                  </span>
                )}
              </span>
              <span className="tabular">
                {activeUpload.percent.toFixed(1)}% · {formatBytes(activeUpload.transferred)} /{' '}
                {formatBytes(activeUpload.total)} · {formatSpeed(activeUpload.speedBps)} · 剩余{' '}
                {formatETA(activeUpload.etaSeconds)}
              </span>
            </div>
            <div style={{ display: 'flex', alignItems: 'center', gap: 12 }}>
              <div className="progress-track" style={{ flex: 1 }}>
                <div className="progress-fill" style={{ width: `${Math.min(100, activeUpload.percent)}%` }} />
              </div>
              <button
                type="button"
                className="btn btn-sm btn-danger-ghost"
                onClick={() => CancelActiveTransfer(activeUpload.jobId)}
              >
                取消上传
              </button>
            </div>
          </div>
        ) : (
          <>
            <div style={{ fontSize: 12.5, color: 'var(--text-muted)' }} className="tabular">
              {!env?.connected ? (
                <span style={{ color: 'var(--amber)' }}>尚未连接工作站</span>
              ) : env.targetDiskLevel === 'danger' ? (
                <span style={{ color: 'var(--red)' }}>
                  D 盘剩余仅 {env.targetDriveFreeGb.toFixed(1)} GB
                </span>
              ) : (
                <span>
                  {selectedTags.length > 0 ? selectedTags.join(' → ') : '默认研究'} · -np {np}
                </span>
              )}
            </div>

            <button
              type="button"
              className="btn btn-primary btn-lg"
              onClick={handleSubmit}
              disabled={submitting || vc.status === 'incompatible'}
            >
              <IconPlay size={15} />
              {submitting ? '正在提交...' : env?.connected ? '上传并开始求解' : '连接工作站'}
            </button>
          </>
        )}
      </div>

      {/* Pre-Submit Multi-User Collision Confirmation Modal */}
      {collisionWarn && (
        <div className="modal-backdrop" onClick={() => setCollisionWarn(null)}>
          <div className="modal-card" onClick={(e) => e.stopPropagation()}>
            <div style={{ display: 'flex', alignItems: 'center', gap: 8, fontWeight: 650, fontSize: 15, marginBottom: 10 }}>
              <IconAlert size={17} style={{ color: 'var(--amber)' }} />
              提交前资源提醒
            </div>
            <div style={{ fontSize: 13, color: 'var(--text-secondary)', lineHeight: 1.6, marginBottom: 16 }}>
              {collisionWarn.warnings.map((w, i) => (
                <div key={i}>• {w}</div>
              ))}
            </div>
            <div style={{ display: 'flex', justifyContent: 'flex-end', gap: 8 }}>
              <button type="button" className="btn btn-sm" onClick={() => setCollisionWarn(null)}>
                取消
              </button>
              {collisionWarn.recommendedNp > 0 && collisionWarn.recommendedNp < np && (
                <button
                  type="button"
                  className="btn btn-sm btn-primary"
                  onClick={() => executeSubmit(collisionWarn.recommendedNp)}
                >
                  改为 {collisionWarn.recommendedNp} 核并提交
                </button>
              )}
              <button type="button" className="btn btn-sm" onClick={() => executeSubmit()}>
                仍按 {np} 核提交
              </button>
            </div>
          </div>
        </div>
      )}
    </div>
  );
};
