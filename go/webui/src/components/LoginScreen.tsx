import { UiAuthCharacters, UiAuthLayout, type CharacterMode } from '@ai-design-system/react';
import '@ai-design-system/react/effects.css';
import './login-screen.css';
import { Compass, Eye, EyeOff, KeyRound, LoaderCircle, LockKeyhole, ShieldCheck, UserRound } from 'lucide-react';
import { useState } from 'react';
import {
  connectCloud,
  getCloudConnectionConfig,
  isNativeCapacitorApp,
  login,
} from '../lib/api';
import { isDesktopQueryOrRuntime } from '../lib/desktopBridge';
import { DesktopWindowControls } from './DesktopWindowControls';
import { NisooBrandMark } from './NisooBrandMark';
import { Button } from './ui';

export function LoginScreen({ onSuccess }: { onSuccess: () => void }) {
  const [mode, setMode] = useState<'token' | 'password'>('token');
  const [cloudUrl, setCloudUrl] = useState(() => getCloudConnectionConfig().serverUrl);
  const [token, setToken] = useState(() => getCloudConnectionConfig().token);
  const [username, setUsername] = useState('');
  const [password, setPassword] = useState('');
  const [showSecret, setShowSecret] = useState(false);
  const [focusField, setFocusField] = useState<'none' | 'username' | 'secret'>('none');
  const [submitting, setSubmitting] = useState(false);
  const [error, setError] = useState('');
  const native = isNativeCapacitorApp();
  const showCloudUrlField = native || Boolean(cloudUrl) || typeof window !== 'undefined' && window.innerWidth < 900;

  const characterMode: CharacterMode =
    focusField === 'secret'
      ? showSecret
        ? 'reveal'
        : 'password'
      : focusField === 'username'
        ? 'typing'
        : 'idle';

  return (
    <main className="auth-layout friendly-auth admin-auth-shell erdai-auth-split-host">
      {isDesktopQueryOrRuntime() ? (
        <div className="desktop-top-drag-strip is-desktop-drag">
          <span className="desktop-top-drag-title">Nisoo</span>
          <DesktopWindowControls />
        </div>
      ) : null}
      <div className="auth-grid" />
      <UiAuthLayout
        label="Nisoo 管理员登录"
        className={native ? 'erdai-auth-split native-connect' : 'erdai-auth-split erdai-card-breath is-breath-live'}
        visual={!native && (
          <div className="erdai-auth-visual-panel">
            <div className="erdai-auth-visual-head">
              <div className="auth-mark" style={{ background: 'transparent', padding: 0, boxShadow: 'none' }}>
                <NisooBrandMark size={40} title="Nisoo" />
              </div>
              <div>
                <span className="hero-kicker">Nisoo</span>
                <h2>本地优先 · 长期陪伴</h2>
              </div>
            </div>
            <div className="erdai-auth-characters-wrap">
              <UiAuthCharacters mode={characterMode} />
            </div>
            <div className="erdai-auth-highlights">
              <span><Compass size={13} /> 有记忆、有外观、有声音的角色群像</span>
              <span><ShieldCheck size={13} /> 本机私藏或 24h 云端陪伴 · 数据始终归你</span>
            </div>
          </div>
        )}
        footer={
          <small className="auth-footnote">
            <LockKeyhole size={13} /> 仅管理员可进入，请勿分享登录信息。
          </small>
        }
      >
        <section className="auth-panel erdai-auth-form-card">
          {!native && <span className="hero-kicker">Nisoo</span>}
          <h1>{native ? <><NisooBrandMark size={36} />连接 Nisoo</> : '欢迎回来'}</h1>
          <p>
            {native
              ? '连接你的服务，继续使用已有的角色和记忆。'
              : '进入陪伴空间，或管理你的角色、记忆与渠道。'}
          </p>
          {!native && <div className="login-modes" role="group" aria-label="选择登录方式">
            <button
              type="button"
              aria-pressed={mode === 'token'}
              disabled={submitting}
              onClick={() => {
                setMode('token');
                setError('');
                setFocusField('none');
              }}
            >
              登录密钥
            </button>
            <button
              type="button"
              aria-pressed={mode === 'password'}
              disabled={submitting}
              onClick={() => {
                setMode('password');
                setError('');
                setFocusField('none');
              }}
            >
              账号密码
            </button>
          </div>}
          <form
            onSubmit={async (event) => {
              event.preventDefault();
              setSubmitting(true);
              setError('');
              try {
                const trimmedCloud = cloudUrl.trim().replace(/\/+$/, '');
                if (isNativeCapacitorApp() && !trimmedCloud) {
                  throw new Error('请先填写 Nisoo 服务的 HTTPS 地址');
                }
                if (mode === 'token' && !token.trim()) {
                  throw new Error('请填写管理员密钥');
                }
                if (mode === 'password' && (!username.trim() || !password)) {
                  throw new Error('请填写管理员账号和密码');
                }
                if (trimmedCloud) {
                  if (mode !== 'token') throw new Error('连接远程服务请使用登录密钥。');
                  await connectCloud({ serverUrl: trimmedCloud, token });
                } else {
                  await login(mode === 'token' ? { token: token.trim() } : { username: username.trim(), password });
                }
                onSuccess();
              } catch (cause) {
                setError(cause instanceof Error ? cause.message : '登录失败');
              } finally {
                setSubmitting(false);
              }
            }}
          >
            {showCloudUrlField ? (
              <label className="input-field">
                <span>{native ? '服务地址（HTTPS）' : '云端服务地址（可选，连远端时填）'}</span>
                <span className="input-wrap">
                  <Compass size={15} />
                  <input
                    type="url"
                    autoCapitalize="none"
                    spellCheck={false}
                    enterKeyHint="next"
                    required={native}
                    value={cloudUrl}
                    onChange={(event) => { setCloudUrl(event.target.value); setToken(''); setPassword(''); setError(''); }}
                    placeholder="https://nisoo.example.com"
                    disabled={submitting}
                  />
                </span>
              </label>
            ) : null}
            {mode === 'password' ? (
              <>
                <label className="input-field">
                  <span>管理员账号</span>
                  <span className="input-wrap">
                    <UserRound size={15} />
                    <input
                      type="text"
                      value={username}
                      onChange={(event) => setUsername(event.target.value)}
                      onFocus={() => setFocusField('username')}
                      onBlur={() => setFocusField('none')}
                      autoComplete="username"
                      placeholder="输入管理员账号"
                      required
                      disabled={submitting}
                    />
                  </span>
                </label>
                <label className="input-field">
                  <span>管理员密码</span>
                  <span className="input-wrap">
                    <KeyRound size={15} />
                    <input
                      type={showSecret ? 'text' : 'password'}
                      value={password}
                      onChange={(event) => setPassword(event.target.value)}
                      onFocus={() => setFocusField('secret')}
                      onBlur={() => setFocusField('none')}
                      autoComplete="current-password"
                      placeholder="管理员密码"
                      required
                      disabled={submitting}
                    />
                    <button
                      type="button"
                      className="erdai-secret-eye-btn"
                      onMouseDown={(ev) => ev.preventDefault()}
                      onClick={() => setShowSecret((v) => !v)}
                      aria-label={showSecret ? '隐藏密码' : '显示密码'}
                    >
                      {showSecret ? <EyeOff size={15} /> : <Eye size={15} />}
                    </button>
                  </span>
                </label>
                <p className="login-help">仅适用于已设置管理员账号密码的服务。没有账号时，请使用登录密钥。</p>
              </>
            ) : (
              <label className="input-field">
                <span>管理员登录密钥</span>
                <span className="input-wrap">
                  <LockKeyhole size={15} />
                  <input
                    type={showSecret ? 'text' : 'password'}
                    enterKeyHint="go"
                    value={token}
                    onChange={(event) => setToken(event.target.value)}
                    onFocus={() => setFocusField('secret')}
                    onBlur={() => setFocusField('none')}
                    autoComplete="off"
                    placeholder="粘贴你的登录密钥"
                    required
                    disabled={submitting}
                    aria-describedby="login-token-help"
                  />
                  <button
                    type="button"
                    className="erdai-secret-eye-btn"
                    onMouseDown={(ev) => ev.preventDefault()}
                    onClick={() => setShowSecret((v) => !v)}
                    aria-label={showSecret ? '隐藏密钥' : '显示密钥'}
                  >
                    {showSecret ? <EyeOff size={15} /> : <Eye size={15} />}
                  </button>
                </span>
                <small className="login-help" id="login-token-help">{native ? '使用部署 Nisoo Core 时设置的管理员密钥。' : '填写部署时设置的管理员密钥，这种方式无需账号密码。'}</small>
              </label>
            )}
            {error ? <p className="form-error" role="alert">{error}</p> : null}
            <Button variant="primary" type="submit" disabled={submitting} icon={submitting ? <LoaderCircle className="spin" size={16} /> : <LockKeyhole size={16} />}>
              {submitting ? '正在登录…' : native ? '连接并登录' : '进入 Nisoo'}
            </Button>
          </form>
        </section>
      </UiAuthLayout>
    </main>
  );
}
