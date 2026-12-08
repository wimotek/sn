import React, { useCallback, useEffect, useState } from 'react';
import { Save } from 'lucide-react';
import type { Language, SystemSettings } from '../core/types';
import { useT } from '../i18n/translations';
import { apiFetch } from '../lib/api';
import { useToast } from './ToastProvider';

export function SettingsView({
  lang,
  onSettingsUpdated,
}: {
  lang: Language;
  onSettingsUpdated: (s: SystemSettings) => void;
}) {
  const t = useT(lang);
  const toast = useToast();
  const [settings, setSettings] = useState<SystemSettings | null>(null);
  const [clientSecretDraft, setClientSecretDraft] = useState('');
  const [saving, setSaving] = useState(false);
  const [discovery, setDiscovery] = useState<{
    ok: boolean;
    issuer?: string;
    endpoints?: Record<string, string | null>;
    pkce?: boolean;
    idTokenAlgs?: string[];
    error?: string;
  } | null>(null);

  const load = useCallback(async () => {
    try {
      const res = await apiFetch<{ settings: SystemSettings }>('/api/settings');
      setSettings(res.settings);
    } catch (err: any) {
      toast.error(err.message);
    }
  }, [toast]);

  const loadDiscovery = useCallback(async () => {
    try {
      const res = await apiFetch<{
        ok: boolean;
        issuer?: string;
        endpoints?: Record<string, string | null>;
        pkce?: boolean;
        idTokenAlgs?: string[];
        error?: string;
      }>('/api/auth/sso/discovery');
      setDiscovery(res);
    } catch (err: any) {
      setDiscovery({ ok: false, error: err?.message || 'Discovery unavailable' });
    }
  }, []);

  useEffect(() => {
    void load();
    void loadDiscovery();
  }, [load, loadDiscovery]);

  const handleSave = async (e: React.FormEvent) => {
    e.preventDefault();
    if (!settings) return;
    setSaving(true);
    try {
      const res = await apiFetch<{ settings: SystemSettings }>('/api/settings', {
        method: 'PUT',
        body: {
          ...settings,
          oauth: {
            ...settings.oauth,
            clientSecret: clientSecretDraft.trim() || undefined,
          },
        },
      });
      setSettings(res.settings);
      setClientSecretDraft('');
      onSettingsUpdated(res.settings);
      void loadDiscovery();
      toast.success(lang === 'zh-CN' ? '系统配置已保存并生效' : 'System settings saved');
    } catch (err: any) {
      toast.error(err.message);
    } finally {
      setSaving(false);
    }
  };

  if (!settings) {
    return <div className="py-12 text-center text-sm text-slate-500">{t('loading')}</div>;
  }

  return (
    <form onSubmit={handleSave} className="space-y-6">
      <div className="flex flex-wrap items-center justify-between gap-4">
        <div>
          <h1 className="text-xl font-bold tracking-tight text-slate-900 dark:text-slate-100">
            {t('navSettings')}
          </h1>
          <p className="mt-0.5 text-sm text-slate-500 dark:text-slate-400">
            {lang === 'zh-CN'
              ? '站点 OIDC 基址、Redis/SQL Cache 回退、风控阈值、滚动审计留存与 Wimotek OAuth 单点登录配置'
              : 'Site Issuer URL, Redis/SQL Cache fallback, risk & rate-limit thresholds, and Wimotek OAuth SSO'}
          </p>
        </div>

        <button
          type="submit"
          disabled={saving}
          className="inline-flex items-center gap-2 rounded-lg bg-blue-700 px-4 py-2 text-xs font-medium text-white hover:bg-blue-800 disabled:opacity-50 whitespace-nowrap dark:bg-blue-600 dark:hover:bg-blue-500"
        >
          <Save className="h-3.5 w-3.5" />
          {saving ? t('loading') : t('save')}
        </button>
      </div>

      {/* Core Site & Cache */}
      <section className="rounded-xl border border-slate-200 bg-white p-6 dark:border-slate-800 dark:bg-slate-900 space-y-4">
        <h2 className="text-sm font-semibold text-slate-900 dark:text-slate-100">
          {lang === 'zh-CN' ? '站点与缓存引擎' : 'Site & Cache Acceleration'}
        </h2>

        <div className="space-y-4">
          <div className="space-y-1">
            <label htmlFor="set-site" className="block text-sm font-medium text-slate-700 dark:text-slate-300">
              {lang === 'zh-CN' ? '站点名称' : 'Site Name'}
            </label>
            <input
              id="set-site"
              type="text"
              value={settings.siteName}
              onChange={(e) => setSettings({ ...settings, siteName: e.target.value })}
              className="ergo-input block rounded-lg border border-slate-300 bg-white px-3.5 py-2 text-sm dark:border-slate-700 dark:bg-slate-950 dark:text-slate-100"
            />
          </div>

          <div className="space-y-1">
            <label htmlFor="set-issuer" className="block text-sm font-medium text-slate-700 dark:text-slate-300">
              Issuer URL (OIDC &amp; GS1 Digital Link)
            </label>
            <input
              id="set-issuer"
              type="url"
              value={settings.issuerUrl}
              onChange={(e) => setSettings({ ...settings, issuerUrl: e.target.value })}
              className="ergo-input block rounded-lg border border-slate-300 bg-white px-3.5 py-2 font-mono text-sm dark:border-slate-700 dark:bg-slate-950 dark:text-slate-100"
            />
          </div>

          <div className="space-y-1">
            <label htmlFor="set-cache" className="block text-sm font-medium text-slate-700 dark:text-slate-300">
              {lang === 'zh-CN' ? '缓存模式（Redis 不可用时自动回退 SQL Cache）' : 'Cache Mode (Auto-fallback to SQL Cache)'}
            </label>
            <select
              id="set-cache"
              value={settings.cacheMode}
              onChange={(e) =>
                setSettings({ ...settings, cacheMode: e.target.value as 'redis' | 'sql_cache' })
              }
              className="ergo-input block rounded-lg border border-slate-300 bg-white px-3.5 py-2 text-sm dark:border-slate-700 dark:bg-slate-950 dark:text-slate-100"
            >
              <option value="sql_cache">SQL Cache (Zero Dependency)</option>
              <option value="redis">Redis Primary + SQL Cache Fallback</option>
            </select>
          </div>

          {settings.cacheMode === 'redis' && (
            <div className="space-y-1">
              <label htmlFor="set-redis" className="block text-sm font-medium text-slate-700 dark:text-slate-300">
                Redis URL
              </label>
              <input
                id="set-redis"
                type="text"
                placeholder="redis://127.0.0.1:6379/0"
                value={settings.redisUrl || ''}
                onChange={(e) => setSettings({ ...settings, redisUrl: e.target.value })}
                className="ergo-input block rounded-lg border border-slate-300 bg-white px-3.5 py-2 font-mono text-sm dark:border-slate-700 dark:bg-slate-950 dark:text-slate-100"
              />
            </div>
          )}

          <div className="space-y-1">
            <label htmlFor="set-bak-days" className="block text-sm font-medium text-slate-700 dark:text-slate-300">
              {lang === 'zh-CN' ? '数据库定期备份留存天数' : 'Database Backup Retention (Days)'}
            </label>
            <input
              id="set-bak-days"
              type="number"
              min={1}
              max={365}
              value={settings.dbBackupRetentionDays}
              onChange={(e) =>
                setSettings({ ...settings, dbBackupRetentionDays: Number(e.target.value) })
              }
              className="ergo-input block rounded-lg border border-slate-300 bg-white px-3.5 py-2 font-mono text-sm dark:border-slate-700 dark:bg-slate-950 dark:text-slate-100"
            />
          </div>
        </div>
      </section>

      {/* Risk & Audit Rolling Policy */}
      <section className="rounded-xl border border-slate-200 bg-white p-6 dark:border-slate-800 dark:bg-slate-900 space-y-4">
        <h2 className="text-sm font-semibold text-slate-900 dark:text-slate-100">
          {lang === 'zh-CN' ? '风控预警与滚动审计策略' : 'Risk Guardrails & Rolling Audit Policy'}
        </h2>

        <div className="space-y-4">
          <div className="space-y-1">
            <label htmlFor="set-reg-th" className="block text-sm font-medium text-slate-700 dark:text-slate-300">
              {lang === 'zh-CN' ? '高危异地地域数阈值' : 'High-Risk Distinct Regions Threshold'}
            </label>
            <input
              id="set-reg-th"
              type="number"
              min={2}
              value={settings.riskRegionThreshold}
              onChange={(e) => setSettings({ ...settings, riskRegionThreshold: Number(e.target.value) })}
              className="ergo-input block rounded-lg border border-slate-300 bg-white px-3.5 py-2 font-mono text-sm dark:border-slate-700 dark:bg-slate-950 dark:text-slate-100"
            />
          </div>

          <div className="space-y-1">
            <label htmlFor="set-dev-th" className="block text-sm font-medium text-slate-700 dark:text-slate-300">
              {lang === 'zh-CN' ? '高危多设备数阈值' : 'High-Risk Distinct Devices Threshold'}
            </label>
            <input
              id="set-dev-th"
              type="number"
              min={2}
              value={settings.riskDeviceThreshold}
              onChange={(e) => setSettings({ ...settings, riskDeviceThreshold: Number(e.target.value) })}
              className="ergo-input block rounded-lg border border-slate-300 bg-white px-3.5 py-2 font-mono text-sm dark:border-slate-700 dark:bg-slate-950 dark:text-slate-100"
            />
          </div>

          <div className="space-y-1">
            <label htmlFor="set-rl-max" className="block text-sm font-medium text-slate-700 dark:text-slate-300">
              {lang === 'zh-CN' ? '单 IP 频控阈值（次 / 60 秒）' : 'IP Rate Limit (Requests / 60s)'}
            </label>
            <input
              id="set-rl-max"
              type="number"
              min={5}
              value={settings.rateLimitMaxReq}
              onChange={(e) => setSettings({ ...settings, rateLimitMaxReq: Number(e.target.value) })}
              className="ergo-input block rounded-lg border border-slate-300 bg-white px-3.5 py-2 font-mono text-sm dark:border-slate-700 dark:bg-slate-950 dark:text-slate-100"
            />
          </div>

          <div className="space-y-1">
            <label htmlFor="set-audit-rows" className="block text-sm font-medium text-slate-700 dark:text-slate-300">
              {lang === 'zh-CN' ? '审计日志滚动上限条数' : 'Rolling Audit Max Rows'}
            </label>
            <input
              id="set-audit-rows"
              type="number"
              min={50}
              value={settings.auditMaxRows}
              onChange={(e) => setSettings({ ...settings, auditMaxRows: Number(e.target.value) })}
              className="ergo-input block rounded-lg border border-slate-300 bg-white px-3.5 py-2 font-mono text-sm dark:border-slate-700 dark:bg-slate-950 dark:text-slate-100"
            />
          </div>
        </div>
      </section>

      {/* Wimotek OAuth / OIDC */}
      <section className="rounded-xl border border-slate-200 bg-white p-6 dark:border-slate-800 dark:bg-slate-900 space-y-4">
        <h2 className="text-sm font-semibold text-slate-900 dark:text-slate-100">
          {lang === 'zh-CN' ? 'Wimotek / OAuth2 & OIDC 登录集成' : 'Wimotek / OAuth2 & OIDC SSO'}
        </h2>
        <p className="text-xs leading-relaxed text-slate-500 dark:text-slate-400">
          {lang === 'zh-CN'
            ? '仅 4 项可配置（Issuer / Client ID / Client Secret / Redirect URI）。授权、令牌、用户信息、JWKS 与登出端点全部由 /.well-known/openid-configuration 自动发现，无需手工填写。授权码 + PKCE S256 + RS256 验签。'
            : 'Only 4 parameters are configurable. Authorize / token / userinfo / JWKS / end-session endpoints are auto-discovered from /.well-known/openid-configuration. Authorization Code + PKCE S256 + RS256.'}
        </p>

        <label className="inline-flex items-center gap-2 text-sm text-slate-700 dark:text-slate-300">
          <input
            type="checkbox"
            checked={settings.oauth.wimotekEnabled}
            onChange={(e) =>
              setSettings({
                ...settings,
                oauth: { ...settings.oauth, wimotekEnabled: e.target.checked },
              })
            }
            className="h-4 w-4 rounded border-slate-300 text-blue-600"
          />
          <span>{lang === 'zh-CN' ? '启用 Wimotek OAuth 单点登录' : 'Enable Wimotek OAuth Login'}</span>
        </label>

        <label className="inline-flex items-center gap-2 text-sm text-slate-700 dark:text-slate-300">
          <input
            type="checkbox"
            checked={settings.oauth.allowNewUserRegistration !== false}
            onChange={(e) =>
              setSettings({
                ...settings,
                oauth: { ...settings.oauth, allowNewUserRegistration: e.target.checked },
              })
            }
            className="h-4 w-4 rounded border-slate-300 text-blue-600"
          />
          <span>
            {lang === 'zh-CN' ? '允许首次 SSO 用户注册新账号（默认开启）' : 'Allow new user registration (default ON)'}
          </span>
        </label>
        <p className="text-[11px] leading-relaxed text-slate-400 dark:text-slate-500">
          {lang === 'zh-CN'
            ? '关闭后，首次 SSO 用户只能绑定已有本地账号；后端注册接口强制返回 403，无法通过界面绕过。新账号固定为 viewer 非管理员角色。'
            : 'When OFF, first-time OIDC users can only bind an existing local account; the backend registration endpoint returns 403. New accounts always get the non-admin viewer role.'}
        </p>

        <div className="space-y-4">
          <div className="space-y-1">
            <label htmlFor="oauth-issuer" className="block text-sm font-medium text-slate-700 dark:text-slate-300">
              Wimotek OIDC Issuer URL
            </label>
            <input
              id="oauth-issuer"
              type="url"
              value={settings.oauth.issuerUrl}
              onChange={(e) =>
                setSettings({
                  ...settings,
                  oauth: { ...settings.oauth, issuerUrl: e.target.value },
                })
              }
              className="ergo-input block rounded-lg border border-slate-300 bg-white px-3.5 py-2 font-mono text-sm dark:border-slate-700 dark:bg-slate-950 dark:text-slate-100"
            />
          </div>

          <div className="space-y-1">
            <label htmlFor="oauth-client" className="block text-sm font-medium text-slate-700 dark:text-slate-300">
              Client ID
            </label>
            <input
              id="oauth-client"
              type="text"
              value={settings.oauth.clientId}
              onChange={(e) =>
                setSettings({
                  ...settings,
                  oauth: { ...settings.oauth, clientId: e.target.value },
                })
              }
              className="ergo-input block rounded-lg border border-slate-300 bg-white px-3.5 py-2 font-mono text-sm dark:border-slate-700 dark:bg-slate-950 dark:text-slate-100"
            />
          </div>

          <div className="space-y-1">
            <label htmlFor="oauth-secret" className="block text-sm font-medium text-slate-700 dark:text-slate-300">
              Client Secret {settings.oauth.hasClientSecret ? '(Configured on Server)' : ''}
            </label>
            <input
              id="oauth-secret"
              type="password"
              placeholder={settings.oauth.hasClientSecret ? '•••••••• (Leave blank to keep)' : 'Enter client secret'}
              value={clientSecretDraft}
              onChange={(e) => setClientSecretDraft(e.target.value)}
              className="ergo-input block rounded-lg border border-slate-300 bg-white px-3.5 py-2 font-mono text-sm dark:border-slate-700 dark:bg-slate-950 dark:text-slate-100"
            />
          </div>

          <div className="space-y-1">
            <label htmlFor="oauth-redirect" className="block text-sm font-medium text-slate-700 dark:text-slate-300">
              Redirect URI (OAUTH_REDIRECT_URI)
            </label>
            <input
              id="oauth-redirect"
              type="url"
              value={settings.oauth.redirectUri || ''}
              onChange={(e) =>
                setSettings({
                  ...settings,
                  oauth: { ...settings.oauth, redirectUri: e.target.value },
                })
              }
              className="ergo-input block rounded-lg border border-slate-300 bg-white px-3.5 py-2 font-mono text-sm dark:border-slate-700 dark:bg-slate-950 dark:text-slate-100"
            />
            <p className="text-[11px] text-slate-400 dark:text-slate-500">
              {lang === 'zh-CN'
                ? '必须与 IdP 侧登记的地址完全一致；退出登录的 post_logout_redirect_uri 使用同源根地址。'
                : 'Must exactly match the URI registered at the IdP. post_logout_redirect_uri uses the same-origin root.'}
            </p>
          </div>
        </div>

        {/* Auto-discovered endpoints: read-only, never admin-editable */}
        <div className="rounded-lg border border-slate-200 bg-slate-50 p-4 dark:border-slate-700 dark:bg-slate-800/50">
          <div className="mb-2 flex flex-wrap items-center justify-between gap-2">
            <h3 className="text-xs font-semibold text-slate-700 dark:text-slate-200">
              {lang === 'zh-CN' ? 'OIDC 自动发现（只读）' : 'OIDC Auto-Discovery (read-only)'}
            </h3>
            <span
              className={`rounded px-2 py-0.5 font-mono text-[10px] ${
                discovery?.ok
                  ? 'bg-emerald-100 text-emerald-800 dark:bg-emerald-950/60 dark:text-emerald-300'
                  : 'bg-amber-100 text-amber-800 dark:bg-amber-950/60 dark:text-amber-300'
              }`}
            >
              {discovery?.ok ? `OK${discovery.pkce ? ' · PKCE S256' : ''}` : 'UNAVAILABLE'}
            </span>
          </div>
          {discovery?.ok && discovery.endpoints ? (
            <dl className="space-y-1.5">
              {Object.entries(discovery.endpoints).map(([key, value]) => (
                <div key={key} className="grid grid-cols-[minmax(0,1fr)_minmax(0,2fr)] gap-2 text-[11px]">
                  <dt className="font-mono text-slate-500 dark:text-slate-400">{key}</dt>
                  <dd className="break-all font-mono text-slate-700 dark:text-slate-200">{value || '—'}</dd>
                </div>
              ))}
            </dl>
          ) : (
            <p className="text-[11px] text-amber-700 dark:text-amber-300">
              {discovery?.error ||
                (lang === 'zh-CN' ? '正在读取发现文档…' : 'Loading discovery document…')}
            </p>
          )}
        </div>
      </section>
    </form>
  );
}
