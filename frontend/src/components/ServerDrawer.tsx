import React, { useEffect, useState } from 'react';
import { config, sshclient } from '../../wailsjs/go/models';
import {
  Disconnect,
  PickPrivateKeyFile,
  SaveConfig,
  TestAndConnect,
} from '../../wailsjs/go/main/App';
import {
  IconCheck,
  IconEye,
  IconEyeOff,
  IconFolder,
  IconPlus,
  IconRefresh,
  IconTrash,
  IconX,
} from './Icons';

interface ServerDrawerProps {
  open: boolean;
  appConfig: config.AppConfig;
  connected: boolean;
  onClose: () => void;
  onConfigSaved: (cfg: config.AppConfig, env?: sshclient.EnvironmentReport) => void;
  onToast: (msg: string, tone?: 'info' | 'success' | 'error') => void;
}

const FALLBACK_PROFILE = () =>
  config.ServerProfile.createFrom({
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
  });

function normalizeDraft(src: config.AppConfig): config.AppConfig {
  const cloned = config.AppConfig.createFrom(src || {});
  if (!Array.isArray(cloned.profiles) || cloned.profiles.length === 0) {
    cloned.profiles = [FALLBACK_PROFILE()];
    cloned.activeProfileId = cloned.profiles[0].id;
  }
  return cloned;
}

export const ServerDrawer: React.FC<ServerDrawerProps> = ({
  open,
  appConfig,
  connected,
  onClose,
  onConfigSaved,
  onToast,
}) => {
  const [draft, setDraft] = useState<config.AppConfig>(() => normalizeDraft(appConfig));
  const [testing, setTesting] = useState(false);
  const [testError, setTestError] = useState('');
  const [showPassword, setShowPassword] = useState(false);
  const [showPassphrase, setShowPassphrase] = useState(false);

  useEffect(() => {
    setDraft(normalizeDraft(appConfig));
    if (open) {
      setTestError('');
      setShowPassword(false);
      setShowPassphrase(false);
    }
  }, [open, appConfig]);

  if (!open) return null;

  const profiles = draft.profiles && draft.profiles.length > 0 ? draft.profiles : [FALLBACK_PROFILE()];
  const activeIdx = Math.max(
    0,
    profiles.findIndex((p) => p.id === draft.activeProfileId),
  );
  const profile = profiles[activeIdx] || profiles[0];

  const updateProfile = (patch: Partial<config.ServerProfile>) => {
    const nextProfiles = profiles.map((p, i) =>
      i === activeIdx ? config.ServerProfile.createFrom({ ...p, ...patch }) : p,
    );
    setDraft(config.AppConfig.createFrom({ ...draft, profiles: nextProfiles }));
  };

  const handleAddProfile = () => {
    const newId = `profile-${Date.now().toString(36)}`;
    const newProf = config.ServerProfile.createFrom({
      ...profile,
      id: newId,
      name: '校外 VPN 连接',
      isVPN: true,
      timeoutSec: 30,
    });
    setDraft(
      config.AppConfig.createFrom({
        ...draft,
        activeProfileId: newId,
        profiles: [...profiles, newProf],
      }),
    );
  };

  const handleDeleteProfile = () => {
    if (profiles.length <= 1) return;
    const next = profiles.filter((_, i) => i !== activeIdx);
    setDraft(
      config.AppConfig.createFrom({
        ...draft,
        activeProfileId: next[0].id,
        profiles: next,
      }),
    );
  };

  const handlePickKey = async () => {
    try {
      const p = await PickPrivateKeyFile();
      if (p) updateProfile({ privateKeyPath: p });
    } catch {}
  };

  const handleSaveOnly = async () => {
    try {
      await SaveConfig(draft);
      onConfigSaved(draft);
      onToast('连接配置已加密保存', 'success');
      onClose();
    } catch (err: any) {
      setTestError(String(err));
    }
  };

  const handleTestAndSave = async () => {
    setTesting(true);
    setTestError('');
    try {
      await SaveConfig(draft);
      const env = await TestAndConnect(profile);
      onConfigSaved(draft, env);
      onToast(`已成功连接 ${env.hostname}（COMSOL ${env.comsolVersion}）`, 'success');
      onClose();
    } catch (err: any) {
      setTestError(String(err));
    } finally {
      setTesting(false);
    }
  };

  const handleDisconnect = async () => {
    await Disconnect();
    onToast('已断开工作站连接', 'info');
  };

  return (
    <div className="drawer-backdrop" onClick={onClose}>
      <div className="drawer-panel" onClick={(e) => e.stopPropagation()}>
        <div className="drawer-header">
          <div style={{ fontSize: 15, fontWeight: 650 }}>工作站连接设置</div>
          <button type="button" className="icon-btn" onClick={onClose}>
            <IconX size={16} />
          </button>
        </div>

        <div className="drawer-body">
          {/* Profile Switcher */}
          <div style={{ display: 'flex', alignItems: 'center', gap: 6, flexWrap: 'wrap', marginBottom: 16 }}>
            {profiles.map((p) => (
              <button
                key={p.id}
                type="button"
                className={`filter-pill ${p.id === profile.id ? 'active' : ''}`}
                onClick={() => setDraft(config.AppConfig.createFrom({ ...draft, activeProfileId: p.id }))}
              >
                {p.name || p.host}
              </button>
            ))}
            <button type="button" className="btn btn-sm btn-ghost" onClick={handleAddProfile}>
              <IconPlus size={13} />
              新增配置
            </button>
            {profiles.length > 1 && (
              <button
                type="button"
                className="btn btn-sm btn-danger-ghost"
                onClick={handleDeleteProfile}
                title="删除当前配置"
              >
                <IconTrash size={12} />
              </button>
            )}
          </div>

          {testError && (
            <div className="alert-banner danger" style={{ marginBottom: 14 }}>
              <div>{testError}</div>
            </div>
          )}

          <div className="form-grid">
            <div className="form-field full">
              <label className="form-label">配置名称</label>
              <input
                className="input"
                value={profile.name}
                onChange={(e) => updateProfile({ name: e.target.value })}
                placeholder="例如：实验室工作站（内网直连）"
              />
            </div>

            <div className="form-field">
              <label className="form-label">服务器 IP / 主机名</label>
              <input
                className="input mono"
                value={profile.host}
                onChange={(e) => updateProfile({ host: e.target.value })}
                placeholder="例如：192.168.1.100"
              />
            </div>

            <div className="form-field">
              <label className="form-label">SSH 端口</label>
              <input
                type="number"
                className="input mono"
                value={profile.port}
                onChange={(e) => updateProfile({ port: Number(e.target.value) || 22 })}
              />
            </div>

            <div className="form-field">
              <label className="form-label">用户名</label>
              <input
                className="input mono"
                value={profile.username}
                onChange={(e) => updateProfile({ username: e.target.value })}
                placeholder="Administrator"
              />
            </div>

            <div className="form-field">
              <label className="form-label">认证方式</label>
              <select
                className="select"
                value={profile.authMethod}
                onChange={(e) => updateProfile({ authMethod: e.target.value })}
              >
                <option value="password">密码登录</option>
                <option value="privateKey">SSH 私钥免密</option>
              </select>
            </div>

            {profile.authMethod === 'password' ? (
              <div className="form-field full">
                <label className="form-label">
                  <span>SSH 登录密码</span>
                  {profile.password.length > 0 && (
                    <span className="form-hint tabular">{profile.password.length} 位</span>
                  )}
                </label>
                <div className="input-group">
                  <input
                    type={showPassword ? 'text' : 'password'}
                    className="input"
                    value={profile.password}
                    onChange={(e) => updateProfile({ password: e.target.value })}
                    placeholder="输入工作站登录密码"
                  />
                  <button
                    type="button"
                    className="icon-btn"
                    style={{ width: 35, height: 35 }}
                    title={showPassword ? '隐藏密码' : '显示密码'}
                    onClick={() => setShowPassword((v) => !v)}
                  >
                    {showPassword ? <IconEyeOff size={15} /> : <IconEye size={15} />}
                  </button>
                </div>
              </div>
            ) : (
              <>
                <div className="form-field full">
                  <label className="form-label">SSH 私钥文件路径</label>
                  <div className="input-group">
                    <input
                      className="input mono"
                      value={profile.privateKeyPath}
                      onChange={(e) => updateProfile({ privateKeyPath: e.target.value })}
                      placeholder="C:\Users\...\id_ed25519"
                    />
                    <button type="button" className="btn" onClick={handlePickKey}>
                      <IconFolder size={14} />
                      选择
                    </button>
                  </div>
                </div>
                <div className="form-field full">
                  <label className="form-label">私钥口令（无口令可留空）</label>
                  <div className="input-group">
                    <input
                      type={showPassphrase ? 'text' : 'password'}
                      className="input"
                      value={profile.passphrase}
                      onChange={(e) => updateProfile({ passphrase: e.target.value })}
                    />
                    <button
                      type="button"
                      className="icon-btn"
                      style={{ width: 35, height: 35 }}
                      title={showPassphrase ? '隐藏口令' : '显示口令'}
                      onClick={() => setShowPassphrase((v) => !v)}
                    >
                      {showPassphrase ? <IconEyeOff size={15} /> : <IconEye size={15} />}
                    </button>
                  </div>
                </div>
              </>
            )}

            <div className="form-field full">
              <label className="form-label">工作站课题组根目录</label>
              <input
                className="input mono"
                value={profile.remoteRoot}
                onChange={(e) => updateProfile({ remoteRoot: e.target.value })}
                placeholder="D:\comsol_jobs"
              />
            </div>

            <div className="form-field full">
              <label className="form-label">COMSOL 批处理程序路径（comsolbatch.exe）</label>
              <input
                className="input mono"
                style={{ fontSize: 12 }}
                value={profile.comsolBatchPath}
                onChange={(e) => updateProfile({ comsolBatchPath: e.target.value })}
              />
            </div>

            <div className="form-field full">
              <label className="form-label">
                <span>完成通知 Webhook（可选：飞书 / 钉钉 / 企业微信）</span>
              </label>
              <input
                className="input mono"
                style={{ fontSize: 12 }}
                value={profile.webhookUrl}
                onChange={(e) => updateProfile({ webhookUrl: e.target.value })}
                placeholder="留空则仅使用桌面弹窗提示"
              />
            </div>

            <div className="form-field full">
              <div className="switch-row">
                <div style={{ fontSize: 13, fontWeight: 500 }}>VPN 省流量模式</div>
                <button
                  type="button"
                  className={`switch ${profile.isVPN ? 'on' : ''}`}
                  onClick={() =>
                    updateProfile({ isVPN: !profile.isVPN, timeoutSec: !profile.isVPN ? 30 : 15 })
                  }
                />
              </div>
            </div>

            <div className="form-field full">
              <div className="switch-row">
                <div style={{ fontSize: 13, fontWeight: 500 }}>关闭窗口时最小化到系统托盘</div>
                <button
                  type="button"
                  className={`switch ${draft.minimizeToTray ? 'on' : ''}`}
                  onClick={() =>
                    setDraft(
                      config.AppConfig.createFrom({
                        ...draft,
                        minimizeToTray: !draft.minimizeToTray,
                      }),
                    )
                  }
                />
              </div>
            </div>
          </div>
        </div>

        <div className="drawer-footer">
          <div>
            {connected && (
              <button type="button" className="btn btn-sm btn-danger-ghost" onClick={handleDisconnect}>
                断开当前连接
              </button>
            )}
          </div>
          <div style={{ display: 'flex', gap: 8 }}>
            <button type="button" className="btn" onClick={handleSaveOnly} disabled={testing}>
              仅保存
            </button>
            <button type="button" className="btn btn-primary" onClick={handleTestAndSave} disabled={testing}>
              {testing ? <IconRefresh size={14} className="spin" /> : <IconCheck size={14} />}
              {testing ? '正在连接自检...' : '测试连接并保存'}
            </button>
          </div>
        </div>
      </div>
    </div>
  );
};
