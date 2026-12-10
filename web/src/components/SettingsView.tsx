import React, { useCallback, useEffect, useState } from 'react';
import { Boxes, Link2, Mail, Save, Send, Trash2, Upload } from 'lucide-react';
import type { CodeAlias, CodeScheme, CodeSchemeGroup, Language, SMTPSettings, SystemSettings } from '../core/types';
import { useT } from '../i18n/translations';
import { apiFetch } from '../lib/api';
import { useToast } from './ToastProvider';

const DEFAULT_SMTP: SMTPSettings = {
  enabled: false,
  host: '',
  port: 587,
  username: '',
  hasPassword: false,
  from: 'no-reply@sn-verify.io',
  fromName: 'SN Anti-Counterfeit Platform',
  starttls: true,
  implicitTls: false,
};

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

  // Code-format registry + legacy unsigned code aliases
  const [schemes, setSchemes] = useState<CodeScheme[]>([]);
  const [minLength, setMinLength] = useState(8);
  const [maxLength, setMaxLength] = useState(20);
  // Empty on a fresh install: no format is registered, so the form must not
  // imply that SN is already configured.
  const [schemeDraft, setSchemeDraft] = useState({ prefix: '', totalLength: 16, ownerGroupId: '' });
  const [schemeGroups, setSchemeGroups] = useState<CodeSchemeGroup[]>([]);
  const [canManageSchemes, setCanManageSchemes] = useState(false);
  const [schemeBusy, setSchemeBusy] = useState(false);
  const [aliases, setAliases] = useState<CodeAlias[]>([]);
  const [aliasCsv, setAliasCsv] = useState('');
  const [aliasSource, setAliasSource] = useState('legacy_import');
  const [aliasNote, setAliasNote] = useState('');
  const [aliasBusy, setAliasBusy] = useState(false);

  // SMTP mail relay configuration + diagnostics
  const [smtp, setSmtp] = useState<SMTPSettings>(DEFAULT_SMTP);
  const [smtpPasswordDraft, setSmtpPasswordDraft] = useState('');
  const [smtpTesting, setSmtpTesting] = useState(false);
  const [smtpTestResult, setSmtpTestResult] = useState<{ ok: boolean; error?: string; transport?: string } | null>(null);
  const [smtpSendTo, setSmtpSendTo] = useState('');
  const [smtpSending, setSmtpSending] = useState(false);
  const [smtpSendResult, setSmtpSendResult] = useState<{ ok: boolean; error?: string } | null>(null);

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
      setSmtp(res.settings.smtp ?? DEFAULT_SMTP);
      setSchemeDraft({
        prefix: res.settings.codePrefix || '',
        totalLength: res.settings.codeLength || 16,
        ownerGroupId: '',
      });
    } catch (err: any) {
      toast.error(err.message);
    }
    // Registries are additive; a failure here must not break the settings page.
    void (async () => {
      try {
        const [sRes, aRes] = await Promise.all([
          apiFetch<{
            schemes: CodeScheme[]; allSchemes?: CodeScheme[];
            groups?: CodeSchemeGroup[]; canManageAll?: boolean;
            minLength: number; maxLength: number;
          }>('/api/code-schemes'),
          apiFetch<{ aliases: CodeAlias[] }>('/api/code-aliases'),
        ]);
        setSchemes(sRes.allSchemes ?? sRes.schemes ?? []);
        setSchemeGroups(sRes.groups ?? []);
        setCanManageSchemes(sRes.canManageAll ?? false);
        setMinLength(sRes.minLength ?? 8);
        setMaxLength(sRes.maxLength ?? 20);
        setAliases(aRes.aliases ?? []);
      } catch {
        // Older backends without these endpoints still render the page.
      }
    })();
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
          smtp: {
            ...smtp,
            // Only send the password when the admin typed a new one; empty
            // means "keep the current server-side password".
            password: smtpPasswordDraft.trim() || undefined,
          },
        },
      });
      setSettings(res.settings);
      setSmtp(res.settings.smtp ?? smtp);
      setClientSecretDraft('');
      setSmtpPasswordDraft('');
      onSettingsUpdated(res.settings);
      void loadDiscovery();
      toast.success(lang === 'zh-CN' ? '系统配置已保存并生效' : 'System settings saved');
    } catch (err: any) {
      toast.error(err.message);
    } finally {
      setSaving(false);
    }
  };

  const L = (zh: string, en: string, ja: string) =>
    lang === 'zh-CN' ? zh : lang === 'ja-JP' ? ja : en;

  const noActiveScheme = schemes.length === 0;

  const applyScheme = async () => {
    if (!schemeDraft.prefix.trim()) return;
    setSchemeBusy(true);
    try {
      const isFirst = noActiveScheme;
      const res = await apiFetch<{ schemes: CodeScheme[]; allSchemes?: CodeScheme[] }>('/api/code-schemes', {
        method: 'POST',
        body: {
          prefix: schemeDraft.prefix.trim(),
          totalLength: Number(schemeDraft.totalLength),
          ownerGroupId: schemeDraft.ownerGroupId,
        },
      });
      setSchemes(res.allSchemes ?? res.schemes ?? []);
      const sRes = await apiFetch<{ settings: SystemSettings }>('/api/settings');
      setSettings(sRes.settings);
      onSettingsUpdated(sRes.settings);
      toast.success(
        L(
          isFirst ? '码制已创建，现在可以生成防伪码' : '码制已切换，旧格式停止生成新码但仍可验',
          isFirst
            ? 'Code format created; you can now generate codes'
            : 'Format switched; previous formats stop issuing new codes but remain verifiable',
          isFirst
            ? 'コード形式を作成しました。これでコードを生成できます'
            : '形式を変更しました。旧形式は新規発行を停止しますが検証可能です'
        )
      );
    } catch (err: any) {
      toast.error(err.message);
    } finally {
      setSchemeBusy(false);
    }
  };

  const toggleAliasLookup = async (enabled: boolean) => {
    try {
      const res = await apiFetch<{ settings: SystemSettings }>('/api/settings', {
        method: 'PUT',
        body: { aliasLookupEnabled: enabled },
      });
      setSettings(res.settings);
      onSettingsUpdated(res.settings);
      toast.success(
        L(
          enabled ? '已启用历史码查询' : '已关闭历史码查询',
          enabled ? 'Legacy code lookup enabled' : 'Legacy code lookup disabled',
          enabled ? '旧コード照会を有効化しました' : '旧コード照会を無効化しました'
        )
      );
    } catch (err: any) {
      toast.error(err.message);
    }
  };

  const importAliases = async () => {
    if (!aliasCsv.trim()) return;
    setAliasBusy(true);
    try {
      const res = await apiFetch<{ inserted: number; skipped: string[] }>(
        '/api/code-aliases/import',
        {
          method: 'POST',
          body: { csvText: aliasCsv, source: aliasSource, note: aliasNote },
        }
      );
      const aRes = await apiFetch<{ aliases: CodeAlias[] }>('/api/code-aliases');
      setAliases(aRes.aliases ?? []);
      setAliasCsv('');
      toast.success(
        L(
          `已导入 ${res.inserted} 条映射${res.skipped?.length ? `，跳过 ${res.skipped.length} 条` : ''}`,
          `Imported ${res.inserted} mapping(s)${res.skipped?.length ? `, ${res.skipped.length} skipped` : ''}`,
          `${res.inserted} 件のマッピングを登録${res.skipped?.length ? `（${res.skipped.length} 件スキップ）` : ''}`
        )
      );
    } catch (err: any) {
      toast.error(err.message);
    } finally {
      setAliasBusy(false);
    }
  };

  const deleteAlias = async (alias: string) => {
    if (
      !window.confirm(
        L(`确认删除映射 ${alias}？`, `Delete mapping ${alias}?`, `マッピング ${alias} を削除しますか？`)
      )
    ) {
      return;
    }
    try {
      await apiFetch(`/api/code-aliases/${encodeURIComponent(alias)}`, { method: 'DELETE' });
      setAliases((prev) => prev.filter((a) => a.aliasCode !== alias));
      toast.success(L('映射已删除', 'Mapping deleted', 'マッピングを削除しました'));
    } catch (err: any) {
      toast.error(err.message);
    }
  };

  const testSmtp = async () => {
    setSmtpTesting(true);
    setSmtpTestResult(null);
    try {
      const res = await apiFetch<{ ok: boolean; error?: string; transport?: string }>(
        '/api/settings/smtp/test-connection',
        { method: 'POST' }
      );
      setSmtpTestResult(res);
      if (res.ok) {
        toast.success(L('SMTP 连接测试成功', 'SMTP connection test succeeded', 'SMTP 接続テストに成功しました'));
      } else {
        toast.error(L('SMTP 连接测试失败', 'SMTP connection test failed', 'SMTP 接続テストに失敗しました'));
      }
    } catch (err: any) {
      setSmtpTestResult({ ok: false, error: err.message });
      toast.error(L('SMTP 连接测试失败：', 'SMTP connection test failed: ', 'SMTP 接続テストに失敗：') + err.message);
    } finally {
      setSmtpTesting(false);
    }
  };

  const sendTestEmail = async () => {
    if (!smtpSendTo.trim()) {
      toast.error(L('请输入收件人邮箱', 'Enter a recipient email', '受信者メールを入力してください'));
      return;
    }
    setSmtpSending(true);
    setSmtpSendResult(null);
    try {
      const res = await apiFetch<{ ok: boolean; error?: string }>('/api/settings/smtp/send-test', {
        method: 'POST',
        body: { to: smtpSendTo.trim() },
      });
      setSmtpSendResult(res);
      if (res.ok) {
        toast.success(L('测试邮件已发送', 'Test email sent', 'テストメールを送信しました'));
        setSmtpSendTo('');
      } else {
        toast.error(L('发送失败：', 'Send failed: ', '送信失敗：') + (res.error || ''));
      }
    } catch (err: any) {
      setSmtpSendResult({ ok: false, error: err.message });
      toast.error(err.message);
    } finally {
      setSmtpSending(false);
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

      {/* Global Registration Kill Switch */}
      <section className="rounded-xl border border-slate-200 bg-white p-6 dark:border-slate-800 dark:bg-slate-900 space-y-3">
        <h2 className="text-sm font-semibold text-slate-900 dark:text-slate-100">
          {lang === 'zh-CN' ? '新用户注册总开关' : 'New User Registration (Global)'}
        </h2>
        <label className="inline-flex items-center gap-2 text-sm text-slate-700 dark:text-slate-300">
          <input
            type="checkbox"
            checked={settings.allowAnyRegistration !== false}
            onChange={(e) =>
              setSettings({ ...settings, allowAnyRegistration: e.target.checked })
            }
            className="h-4 w-4 rounded border-slate-300 text-blue-600"
          />
          <span>
            {lang === 'zh-CN' ? '允许新用户注册（总开关）' : 'Allow new user registration (master switch)'}
          </span>
        </label>
        <p className="text-[11px] leading-relaxed text-slate-400 dark:text-slate-500">
          {lang === 'zh-CN'
            ? '关闭后，本地密码注册与 Wimotek/OIDC 首次登录建号将全部被禁止；下方 OIDC「允许新用户注册」开关会置灰且不可修改。后端强制拦截，无法绕过界面。'
            : 'When OFF, both local password signup and Wimotek/OIDC first-login account creation are blocked; the OIDC toggle below is greyed out and read-only. Enforced server-side.'}
        </p>
      </section>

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

        <label
          className={
            'inline-flex items-center gap-2 text-sm ' +
            (settings.oauth.registrationLocked || settings.allowAnyRegistration === false
              ? 'text-slate-400 dark:text-slate-600 cursor-not-allowed'
              : 'text-slate-700 dark:text-slate-300')
          }
          title={
            settings.oauth.registrationLocked || settings.allowAnyRegistration === false
              ? lang === 'zh-CN'
                ? '注册总开关已关闭，请先开启总开关'
                : 'Registration is globally disabled; enable the master switch first'
              : undefined
          }
        >
          <input
            type="checkbox"
            disabled={settings.oauth.registrationLocked || settings.allowAnyRegistration === false}
            checked={settings.oauth.allowNewUserRegistration !== false}
            onChange={(e) =>
              setSettings({
                ...settings,
                oauth: { ...settings.oauth, allowNewUserRegistration: e.target.checked },
              })
            }
            className="h-4 w-4 rounded border-slate-300 text-blue-600 disabled:opacity-50"
          />
          <span>
            {lang === 'zh-CN' ? '允许首次 SSO 用户注册新账号（默认开启）' : 'Allow new user registration (default ON)'}
            {(settings.oauth.registrationLocked || settings.allowAnyRegistration === false) && (
              <span className="ml-2 rounded bg-slate-200 px-1.5 py-0.5 text-[10px] text-slate-500 dark:bg-slate-700 dark:text-slate-400">
                {lang === 'zh-CN' ? '总开关已关闭' : 'Locked by master switch'}
              </span>
            )}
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

      {/* SMTP mail relay: outbound mail configuration + diagnostics */}
      <section className="space-y-4 rounded-xl border border-slate-200 bg-white p-6 dark:border-slate-800 dark:bg-slate-900">
        <div className="flex items-center gap-2">
          <Mail className="h-4 w-4 shrink-0 text-blue-600 dark:text-blue-400" />
          <h2 className="text-sm font-semibold text-slate-900 dark:text-slate-100">
            {L(
              'SMTP 邮件服务器（发件）',
              'SMTP Mail Relay (outbound)',
              'SMTP メールサーバー（送信）'
            )}
          </h2>
        </div>
        <p className="text-xs leading-relaxed text-slate-500 dark:text-slate-400">
          {L(
            '配置发件邮箱服务器，用于账户验证、通知与测试邮件。支持 STARTTLS（默认 587）与 SMTPS 隐式 TLS（465）。密码仅在服务端保存，界面不会回显。',
            'Configure the outbound mail relay used for account verification, notifications, and test mail. Supports STARTTLS (default 587) and SMTPS implicit TLS (465). The password is stored server-side only and is never echoed back.',
            '送信用メールサーバーを設定します。アカウント認証・通知・テストメールに使用します。STARTTLS（既定 587）と SMTPS 暗黙 TLS（465）に対応。パスワードはサーバー側のみ保存され、UI に表示されません。'
          )}
        </p>

        <label className="inline-flex items-center gap-2 text-sm text-slate-700 dark:text-slate-300">
          <input
            type="checkbox"
            checked={smtp.enabled}
            onChange={(e) => setSmtp({ ...smtp, enabled: e.target.checked })}
            className="h-4 w-4 rounded border-slate-300 text-blue-600"
          />
          <span>{L('启用邮件功能', 'Enable email', 'メール機能を有効化')}</span>
        </label>

        <div className="grid gap-3 sm:grid-cols-3">
          <div className="space-y-1">
            <label htmlFor="smtp-host" className="block text-xs font-medium text-slate-700 dark:text-slate-300">
              {L('服务器地址', 'Host', 'サーバー')}
            </label>
            <input
              id="smtp-host"
              type="text"
              placeholder="smtp.example.com"
              value={smtp.host}
              onChange={(e) => setSmtp({ ...smtp, host: e.target.value })}
              className="ergo-input block w-full rounded-lg border border-slate-300 bg-white px-3 py-2 font-mono text-sm dark:border-slate-700 dark:bg-slate-950 dark:text-slate-100"
            />
          </div>
          <div className="space-y-1">
            <label htmlFor="smtp-port" className="block text-xs font-medium text-slate-700 dark:text-slate-300">
              {L('端口', 'Port', 'ポート')}
            </label>
            <input
              id="smtp-port"
              type="number"
              min={1}
              max={65535}
              value={smtp.port}
              onChange={(e) => setSmtp({ ...smtp, port: Number(e.target.value) })}
              className="ergo-input block w-full rounded-lg border border-slate-300 bg-white px-3 py-2 font-mono text-sm dark:border-slate-700 dark:bg-slate-950 dark:text-slate-100"
            />
          </div>
          <div className="space-y-1">
            <label htmlFor="smtp-user" className="block text-xs font-medium text-slate-700 dark:text-slate-300">
              {L('用户名', 'Username', 'ユーザー名')}
            </label>
            <input
              id="smtp-user"
              type="text"
              value={smtp.username}
              onChange={(e) => setSmtp({ ...smtp, username: e.target.value })}
              className="ergo-input block w-full rounded-lg border border-slate-300 bg-white px-3 py-2 font-mono text-sm dark:border-slate-700 dark:bg-slate-950 dark:text-slate-100"
            />
          </div>
        </div>

        <div className="grid gap-3 sm:grid-cols-3">
          <div className="space-y-1">
            <label htmlFor="smtp-pass" className="block text-xs font-medium text-slate-700 dark:text-slate-300">
              {L('密码', 'Password', 'パスワード')} {smtp.hasPassword ? '(已配置)' : ''}
            </label>
            <input
              id="smtp-pass"
              type="password"
              placeholder={smtp.hasPassword ? '•••••••• (留空保留)' : 'SMTP password'}
              value={smtpPasswordDraft}
              onChange={(e) => setSmtpPasswordDraft(e.target.value)}
              className="ergo-input block w-full rounded-lg border border-slate-300 bg-white px-3 py-2 font-mono text-sm dark:border-slate-700 dark:bg-slate-950 dark:text-slate-100"
            />
          </div>
          <div className="space-y-1">
            <label htmlFor="smtp-from" className="block text-xs font-medium text-slate-700 dark:text-slate-300">
              {L('发件人地址', 'From address', '送信元アドレス')}
            </label>
            <input
              id="smtp-from"
              type="text"
              placeholder="no-reply@sn-verify.io"
              value={smtp.from}
              onChange={(e) => setSmtp({ ...smtp, from: e.target.value })}
              className="ergo-input block w-full rounded-lg border border-slate-300 bg-white px-3 py-2 font-mono text-sm dark:border-slate-700 dark:bg-slate-950 dark:text-slate-100"
            />
          </div>
          <div className="space-y-1">
            <label htmlFor="smtp-fromname" className="block text-xs font-medium text-slate-700 dark:text-slate-300">
              {L('发件人名称', 'From name', '送信元名')}
            </label>
            <input
              id="smtp-fromname"
              type="text"
              value={smtp.fromName}
              onChange={(e) => setSmtp({ ...smtp, fromName: e.target.value })}
              className="ergo-input block w-full rounded-lg border border-slate-300 bg-white px-3 py-2 text-sm dark:border-slate-700 dark:bg-slate-950 dark:text-slate-100"
            />
          </div>
        </div>

        <div className="flex flex-wrap items-center gap-5">
          <label className="inline-flex items-center gap-2 text-xs text-slate-700 dark:text-slate-300">
            <input
              type="checkbox"
              checked={smtp.starttls}
              onChange={(e) => setSmtp({ ...smtp, starttls: e.target.checked })}
              className="h-3.5 w-3.5 rounded border-slate-300 text-blue-600"
            />
            <span>{L('STARTTLS（587）', 'STARTTLS (587)', 'STARTTLS（587）')}</span>
          </label>
          <label className="inline-flex items-center gap-2 text-xs text-slate-700 dark:text-slate-300">
            <input
              type="checkbox"
              checked={smtp.implicitTls}
              onChange={(e) => setSmtp({ ...smtp, implicitTls: e.target.checked })}
              className="h-3.5 w-3.5 rounded border-slate-300 text-blue-600"
            />
            <span>{L('SMTPS 隐式 TLS（465）', 'SMTPS implicit TLS (465)', 'SMTPS 暗黙 TLS（465）')}</span>
          </label>
        </div>

        {/* Diagnostics */}
        <div className="rounded-lg border border-slate-200 bg-slate-50 p-4 dark:border-slate-700 dark:bg-slate-800/50 space-y-3">
          <div className="flex flex-wrap items-center gap-2">
            <button
              type="button"
              onClick={() => void testSmtp()}
              disabled={smtpTesting || !smtp.host.trim()}
              className="inline-flex items-center gap-1.5 rounded-lg border border-slate-300 bg-white px-3 py-1.5 text-xs font-medium text-slate-700 hover:border-blue-400 hover:text-blue-700 disabled:opacity-50 dark:border-slate-700 dark:bg-slate-950 dark:text-slate-200"
            >
              {smtpTesting ? t('loading') : L('测试连接', 'Test connection', '接続テスト')}
            </button>
            {smtpTestResult && (
              <span
                className={`rounded px-2 py-0.5 font-mono text-[10px] ${
                  smtpTestResult.ok
                    ? 'bg-emerald-100 text-emerald-800 dark:bg-emerald-950/60 dark:text-emerald-300'
                    : 'bg-rose-100 text-rose-800 dark:bg-rose-950/60 dark:text-rose-300'
                }`}
              >
                {smtpTestResult.ok
                  ? `${L('连接成功', 'Connected', '接続成功')} · ${smtpTestResult.transport || ''}`
                  : `${L('失败', 'Failed', '失敗')}: ${smtpTestResult.error || ''}`}
              </span>
            )}
          </div>

          <div className="flex flex-wrap items-end gap-2 border-t border-slate-200 pt-3 dark:border-slate-700">
            <div className="min-w-[12rem] flex-1 space-y-1">
              <label htmlFor="smtp-sendto" className="block text-[11px] font-medium text-slate-600 dark:text-slate-400">
                {L('发送测试邮件到', 'Send a test email to', 'テストメール送信先')}
              </label>
              <input
                id="smtp-sendto"
                type="email"
                placeholder="you@example.com"
                value={smtpSendTo}
                onChange={(e) => setSmtpSendTo(e.target.value)}
                className="ergo-input block w-full rounded-lg border border-slate-300 bg-white px-3 py-2 font-mono text-sm dark:border-slate-700 dark:bg-slate-950 dark:text-slate-100"
              />
            </div>
            <button
              type="button"
              onClick={() => void sendTestEmail()}
              disabled={smtpSending || !smtp.host.trim()}
              className="inline-flex items-center gap-1.5 rounded-lg bg-blue-700 px-3 py-2 text-xs font-medium text-white hover:bg-blue-800 disabled:opacity-50 dark:bg-blue-600 dark:hover:bg-blue-500"
            >
              <Send className="h-3.5 w-3.5" />
              {smtpSending ? t('loading') : L('发送测试邮件', 'Send test email', 'テストメール送信')}
            </button>
            {smtpSendResult && !smtpSendResult.ok && (
              <span className="font-mono text-[10px] text-rose-700 dark:text-rose-300">{smtpSendResult.error}</span>
            )}
          </div>
        </div>
      </section>

      {/* Code-format registry: custom prefix + configurable 8..20 length */}
      <section className="space-y-4 rounded-xl border border-slate-200 bg-white p-6 dark:border-slate-800 dark:bg-slate-900">
        <div className="flex items-center gap-2">
          <Boxes className="h-4 w-4 shrink-0 text-blue-600 dark:text-blue-400" />
          <h2 className="text-sm font-semibold text-slate-900 dark:text-slate-100">
            {L(
              '码制档案（自定义前缀 / 8–20 位）',
              'Code Format Registry (custom prefix / 8–20 chars)',
              'コード形式レジストリ（プレフィックス / 8〜20 桁）'
            )}
          </h2>
        </div>
        <p className="text-xs leading-relaxed text-slate-500 dark:text-slate-400">
          {L(
            '前缀 1–4 位（Crockford Base32，排除易混淆的 I / L / O / U），总长度 8–20 位，末 2 位为校验位。安装后不预置任何码制，需先在此创建首条才能生成防伪码。切换格式只影响新生成的码；档案只增不改，停用格式仍可用于核验。',
            'Prefix is 1–4 Crockford Base32 characters (no ambiguous I/L/O/U); total length 8–20 with 2 trailing check digits. No format is pre-configured after installation — create the first one here before generating codes. Switching only affects newly generated codes. The registry is append-only: inactive formats remain verifiable.',
            'プレフィックスは Crockford Base32 の 1〜4 文字（曖昧な I/L/O/U を除外）、総桁数 8〜20、末尾 2 桁がチェックディジットです。インストール直後は形式が未設定です。ここで最初の形式を作成してからコードを生成してください。切替は新規生成コードのみに影響し、停止済み形式も検証可能です。'
          )}
        </p>

        {noActiveScheme && (
          <div className="rounded-lg border border-amber-200 bg-amber-50 px-3 py-2.5 text-xs leading-relaxed text-amber-800 dark:border-amber-900/60 dark:bg-amber-950/40 dark:text-amber-300">
            {L(
              '尚未配置码制：生成防伪码与批量导入会被拒绝（409）。请在下方填写前缀与总长度，创建首条码制。',
              'No code format is configured: code generation and batch import are rejected (409). Fill in the prefix and total length below to create the first format.',
              'コード形式が未設定です。コード生成と一括インポートは拒否されます（409）。下記でプレフィックスと総桁数を入力し、最初の形式を作成してください。'
            )}
          </div>
        )}

        <div className="grid gap-3 sm:grid-cols-3">
          {[
            {
              label: L('当前前缀', 'Active prefix', '現在のプレフィックス'),
              value: settings.codePrefix || '—',
            },
            {
              label: L('总长度', 'Total length', '総桁数'),
              value: settings.codeLength ? String(settings.codeLength) : '—',
            },
            {
              label: L('已登记格式', 'Registered formats', '登録済み形式'),
              value: String(schemes.length || settings.codeSchemes?.length || 0),
            },
          ].map((x) => (
            <div
              key={x.label}
              className="rounded-lg border border-slate-200 bg-slate-50 px-3 py-2.5 dark:border-slate-700 dark:bg-slate-800/50"
            >
              <div className="text-[11px] text-slate-500 dark:text-slate-400">{x.label}</div>
              <div className="mt-1 font-mono text-lg font-semibold text-slate-900 dark:text-slate-100">
                {x.value}
              </div>
            </div>
          ))}
        </div>

        <div className="flex flex-wrap items-end gap-3">
          <div className="space-y-1">
            <label
              htmlFor="set-scheme-prefix"
              className="block text-xs font-medium text-slate-700 dark:text-slate-300"
            >
              {L('新前缀', 'New prefix', '新プレフィックス')}
            </label>
            <input
              id="set-scheme-prefix"
              type="text"
              maxLength={4}
              placeholder={L('如 SN / WX', 'e.g. SN / WX', '例: SN / WX')}
              value={schemeDraft.prefix}
              onChange={(e) => setSchemeDraft({ ...schemeDraft, prefix: e.target.value.toUpperCase() })}
              className="ergo-input block w-32 rounded-lg border border-slate-300 bg-white px-3 py-2 font-mono text-sm uppercase dark:border-slate-700 dark:bg-slate-950 dark:text-slate-100"
            />
          </div>
          <div className="space-y-1">
            <label
              htmlFor="set-scheme-len"
              className="block text-xs font-medium text-slate-700 dark:text-slate-300"
            >
              {L('总长度', 'Total length', '総桁数')} ({minLength}–{maxLength})
            </label>
            <input
              id="set-scheme-len"
              type="number"
              min={minLength}
              max={maxLength}
              value={schemeDraft.totalLength}
              onChange={(e) => setSchemeDraft({ ...schemeDraft, totalLength: Number(e.target.value) })}
              className="ergo-input block w-32 rounded-lg border border-slate-300 bg-white px-3 py-2 font-mono text-sm dark:border-slate-700 dark:bg-slate-950 dark:text-slate-100"
            />
          </div>
          <div className="space-y-1">
            <label
              htmlFor="set-scheme-owner"
              className="block text-xs font-medium text-slate-700 dark:text-slate-300"
            >
              {L('归属', 'Owner', '所有者')}
            </label>
            <select
              id="set-scheme-owner"
              value={schemeDraft.ownerGroupId}
              onChange={(e) => setSchemeDraft({ ...schemeDraft, ownerGroupId: e.target.value })}
              disabled={!canManageSchemes && schemeGroups.length === 0}
              className="ergo-input block w-48 rounded-lg border border-slate-300 bg-white px-3 py-2 text-sm dark:border-slate-700 dark:bg-slate-950 dark:text-slate-100"
            >
              <option value="">
                {L('全局（所有人可用）', 'Global (everyone)', 'グローバル（全員）')}
              </option>
              {schemeGroups.map((g) => (
                <option key={g.id} value={g.id}>
                  {L('用户组', 'Group', 'グループ')}: {g.name}
                </option>
              ))}
            </select>
          </div>
          <button
            type="button"
            onClick={() => void applyScheme()}
            disabled={schemeBusy}
            className="inline-flex items-center gap-2 rounded-lg bg-blue-700 px-4 py-2 text-xs font-medium text-white hover:bg-blue-800 disabled:opacity-50 dark:bg-blue-600 dark:hover:bg-blue-500"
          >
            {schemeBusy
              ? t('loading')
              : L(
                  noActiveScheme ? '创建首条码制' : '新建码制',
                  noActiveScheme ? 'Create first format' : 'Create format',
                  noActiveScheme ? '最初の形式を作成' : '形式を作成'
                )}
          </button>
        </div>

        {schemes.length > 0 && (
          <div className="overflow-x-auto rounded-lg border border-slate-200 dark:border-slate-700">
            <table className="w-full text-left text-xs">
              <thead className="bg-slate-50 text-slate-500 dark:bg-slate-800/60 dark:text-slate-400">
                <tr>
                  <th className="px-3 py-2 font-medium">ID</th>
                  <th className="px-3 py-2 font-medium">{L('前缀', 'Prefix', 'プレフィックス')}</th>
                  <th className="px-3 py-2 font-medium">{L('总长度', 'Length', '桁数')}</th>
                  <th className="px-3 py-2 font-medium">{L('状态', 'Status', 'ステータス')}</th>
                  <th className="px-3 py-2 font-medium">{L('归属', 'Owner', '所有者')}</th>
                  <th className="px-3 py-2 font-medium">{L('创建时间', 'Created', '作成日時')}</th>
                </tr>
              </thead>
              <tbody className="divide-y divide-slate-100 dark:divide-slate-800">
                {schemes.map((s) => (
                  <tr key={s.id}>
                    <td className="px-3 py-2 font-mono text-slate-500 dark:text-slate-400">{s.id}</td>
                    <td className="px-3 py-2 font-mono font-semibold text-slate-900 dark:text-slate-100">
                      {s.prefix}
                    </td>
                    <td className="px-3 py-2 font-mono tabular-nums text-slate-600 dark:text-slate-300">
                      {s.totalLength}
                    </td>
                    <td className="px-3 py-2">
                      <span
                        className={`rounded px-2 py-0.5 text-[10px] font-medium ${
                          s.status === 'active'
                            ? 'bg-emerald-100 text-emerald-800 dark:bg-emerald-950/60 dark:text-emerald-300'
                            : 'bg-slate-100 text-slate-600 dark:bg-slate-800 dark:text-slate-400'
                        }`}
                      >
                        {s.status === 'active'
                          ? L('生效中', 'Active', '有効')
                          : L('已停用（仅停止生成，仍可验）', 'Inactive (no new codes, still valid)', '停止（新規発行なし、検証可）')}
                      </span>
                    </td>
                    <td className="px-3 py-2">
                      <span className="rounded bg-slate-100 px-2 py-0.5 text-[10px] font-medium text-slate-700 dark:bg-slate-800 dark:text-slate-300">
                        {s.ownerGroupId
                          ? `${L('组', 'Group', 'グループ')}: ${schemeGroups.find((g) => g.id === s.ownerGroupId)?.name ?? s.ownerGroupId}`
                          : L('全局', 'Global', 'グローバル')}
                      </span>
                    </td>
                    <td className="px-3 py-2 text-slate-400">
                      {s.createdAt ? new Date(s.createdAt).toLocaleString() : '-'}
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        )}
      </section>

      {/* Legacy unsigned code -> official signed code mapping */}
      <section className="space-y-4 rounded-xl border border-slate-200 bg-white p-6 dark:border-slate-800 dark:bg-slate-900">
        <div className="flex items-center gap-2">
          <Link2 className="h-4 w-4 shrink-0 text-blue-600 dark:text-blue-400" />
          <h2 className="text-sm font-semibold text-slate-900 dark:text-slate-100">
            {L(
              '历史原码映射（无校验码）',
              'Legacy Unsigned Code Mapping',
              '旧コード（チェックディジットなし）マッピング'
            )}
          </h2>
        </div>
        <p className="text-xs leading-relaxed text-slate-500 dark:text-slate-400">
          {L(
            '原码不改动、不写入码主表，仅保存「原码 → 官方签名码」的精确映射。客户用原码查询时，产品、保修、经销商与溯源事件与官方码完全一致；原码本身不含校验位，只作查询别名，不能充当激活或保修登记等所有权凭证。',
            'The original code is never modified or stored in the codes table; only an exact "alias → official signed code" mapping is kept. Business results are identical to the official code. A legacy code has no check digits, works as a query alias only, and must never be used as an ownership credential for activation or warranty registration.',
            '元コードは変更せず、コード主表にも登録せず、「元コード → 公式署名コード」の完全一致マッピングのみ保存します。照会結果は公式コードと同一です。元コードにチェックディジットはなく、照会用エイリアスに限られ、アクティベートや保証登録の所有権証明には利用できません。'
          )}
        </p>

        <label className="inline-flex items-center gap-2 text-sm text-slate-700 dark:text-slate-300">
          <input
            type="checkbox"
            checked={settings.aliasLookupEnabled}
            onChange={(e) => void toggleAliasLookup(e.target.checked)}
            className="h-4 w-4 rounded border-slate-300 text-blue-600"
          />
          <span>
            {L(
              '启用历史码查询（过渡期双码并存）',
              'Enable legacy code lookup (dual-code transition period)',
              '旧コード照会を有効化（移行期の二コード併用）'
            )}
          </span>
        </label>
        <p className="text-[11px] leading-relaxed text-slate-400 dark:text-slate-500">
          {L(
            '关闭后原码立即回到 FORGED / UNKNOWN，映射表保留只读用于历史审计；退役时无需迁移任何业务数据。',
            'Turning this off makes legacy codes resolve to FORGED / UNKNOWN again. The mapping table stays read-only for audit; retiring the feature needs no data migration.',
            '無効化すると旧コードは FORGED / UNKNOWN に戻ります。マッピング表は監査用に読み取り専用で残り、機能退役時にデータ移行は不要です。'
          )}
        </p>

        <div className="grid gap-3 sm:grid-cols-2">
          <div className="space-y-1">
            <label
              htmlFor="alias-source"
              className="block text-xs font-medium text-slate-700 dark:text-slate-300"
            >
              {L('来源标记', 'Source tag', '出所タグ')}
            </label>
            <input
              id="alias-source"
              type="text"
              value={aliasSource}
              onChange={(e) => setAliasSource(e.target.value)}
              className="ergo-input block w-full rounded-lg border border-slate-300 bg-white px-3 py-2 font-mono text-xs dark:border-slate-700 dark:bg-slate-950 dark:text-slate-100"
            />
          </div>
          <div className="space-y-1">
            <label
              htmlFor="alias-note"
              className="block text-xs font-medium text-slate-700 dark:text-slate-300"
            >
              {L('备注', 'Note', '備考')}
            </label>
            <input
              id="alias-note"
              type="text"
              value={aliasNote}
              onChange={(e) => setAliasNote(e.target.value)}
              className="ergo-input block w-full rounded-lg border border-slate-300 bg-white px-3 py-2 text-xs dark:border-slate-700 dark:bg-slate-950 dark:text-slate-100"
            />
          </div>
        </div>

        <div className="space-y-1">
          <label
            htmlFor="alias-csv"
            className="block text-xs font-medium text-slate-700 dark:text-slate-300"
          >
            {L('映射 CSV（两列，含表头）', 'Mapping CSV (2 columns, with header)', 'マッピング CSV（2 列・ヘッダー必須）')}
          </label>
          <textarea
            id="alias-csv"
            rows={4}
            spellCheck={false}
            placeholder={'alias_code,official_code\nLEGACY-000001,SN-XXXX-XXXX-XXXX-CC'}
            value={aliasCsv}
            onChange={(e) => setAliasCsv(e.target.value)}
            className="ergo-input block w-full rounded-lg border border-slate-300 bg-white px-3 py-2 font-mono text-xs dark:border-slate-700 dark:bg-slate-950 dark:text-slate-100"
          />
          <p className="text-[11px] leading-relaxed text-slate-400 dark:text-slate-500">
            {L(
              '官方码可写带连字符的显示格式或纯字符串；重复原码、不存在的官方码会被跳过并回报。查询为精确匹配，禁止模糊或前缀匹配。',
              'Official codes may use the grouped display form or a plain string. Duplicate aliases and unknown official codes are skipped and reported. Lookup is exact — no fuzzy or prefix matching.',
              '公式コードはハイフン付き表示形式または純文字列で指定できます。重複する旧コードや存在しない公式コードはスキップされ報告されます。照会は完全一致のみで、曖昧・前方一致検索は行いません。'
            )}
          </p>
        </div>

        <button
          type="button"
          onClick={() => void importAliases()}
          disabled={aliasBusy || !aliasCsv.trim()}
          className="inline-flex items-center gap-2 rounded-lg bg-blue-700 px-4 py-2 text-xs font-medium text-white hover:bg-blue-800 disabled:opacity-50 dark:bg-blue-600 dark:hover:bg-blue-500"
        >
          <Upload className="h-3.5 w-3.5" />
          {aliasBusy ? t('loading') : L('导入映射', 'Import mappings', 'マッピングを登録')}
        </button>

        <div className="overflow-x-auto rounded-lg border border-slate-200 dark:border-slate-700">
          {aliases.length === 0 ? (
            <div className="px-4 py-6 text-center text-xs text-slate-400">{t('noData')}</div>
          ) : (
            <table className="w-full text-left text-xs">
              <thead className="bg-slate-50 text-slate-500 dark:bg-slate-800/60 dark:text-slate-400">
                <tr>
                  <th className="px-3 py-2 font-medium">{L('原码', 'Legacy code', '旧コード')}</th>
                  <th className="px-3 py-2 font-medium">{L('官方码', 'Official code', '公式コード')}</th>
                  <th className="px-3 py-2 font-medium">{L('来源', 'Source', '出所')}</th>
                  <th className="px-3 py-2 font-medium">{L('备注', 'Note', '備考')}</th>
                  <th className="px-3 py-2 text-right font-medium">{t('delete')}</th>
                </tr>
              </thead>
              <tbody className="divide-y divide-slate-100 dark:divide-slate-800">
                {aliases.slice(0, 100).map((a) => (
                  <tr key={a.aliasCode}>
                    <td className="px-3 py-2 font-mono text-slate-900 dark:text-slate-100">{a.aliasCode}</td>
                    <td className="px-3 py-2 font-mono text-blue-700 dark:text-blue-300">
                      {a.officialCode}
                    </td>
                    <td className="px-3 py-2 text-slate-500 dark:text-slate-400">{a.source}</td>
                    <td
                      className="max-w-[14rem] truncate px-3 py-2 text-slate-500 dark:text-slate-400"
                      title={a.note}
                    >
                      {a.note || '-'}
                    </td>
                    <td className="px-3 py-2 text-right">
                      <button
                        type="button"
                        onClick={() => void deleteAlias(a.aliasCode)}
                        className="inline-flex items-center gap-1 rounded border border-rose-200 px-2 py-1 text-[11px] text-rose-700 hover:bg-rose-50 dark:border-rose-900 dark:text-rose-300 dark:hover:bg-rose-950/40"
                      >
                        <Trash2 className="h-3 w-3" />
                      </button>
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          )}
        </div>
        {aliases.length > 100 && (
          <p className="text-[11px] text-slate-400 dark:text-slate-500">
            {L(
              `仅显示前 100 条，共 ${aliases.length} 条`,
              `Showing first 100 of ${aliases.length}`,
              `先頭 100 件を表示（全 ${aliases.length} 件）`
            )}
          </p>
        )}
      </section>
    </form>
  );
}
