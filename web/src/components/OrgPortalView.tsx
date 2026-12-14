import React, { useCallback, useEffect, useMemo, useState } from 'react';
import {
  CheckCircle2,
  Clock,
  Copy,
  ExternalLink,
  Globe,
  Lock,
  Palette,
  Plus,
  RefreshCw,
  Save,
  ShieldCheck,
  Sparkles,
  Trash2,
} from 'lucide-react';
import { buildDefaultPortalTemplate } from '../core/portalRules';
import type {
  Language,
  OrgPortalTemplate,
  Organization,
  PortalThemePreset,
  UserAccount,
} from '../core/types';
import { apiFetch } from '../lib/api';
import { useToast } from './ToastProvider';

interface OrgPortalViewProps {
  lang: Language;
  currentUser: UserAccount;
  simulationMode?: boolean;
  initialOrgId?: string | null;
  onPreviewPortal: (domain: string) => void;
}

const THEME_OPTIONS: Array<{
  id: PortalThemePreset;
  nameZh: string;
  nameEn: string;
  swatch: string;
  previewBg: string;
  previewAccent: string;
}> = [
  {
    id: 'cobalt-trust',
    nameZh: '深蓝信任',
    nameEn: 'Cobalt Trust',
    swatch: 'bg-blue-700',
    previewBg: 'bg-blue-50/70 border-blue-200 dark:bg-blue-950/30 dark:border-blue-900/70',
    previewAccent: 'text-blue-700 dark:text-blue-400',
  },
  {
    id: 'emerald-medical',
    nameZh: '医疗翠绿',
    nameEn: 'Emerald Medical',
    swatch: 'bg-emerald-700',
    previewBg: 'bg-emerald-50/70 border-emerald-200 dark:bg-emerald-950/30 dark:border-emerald-900/70',
    previewAccent: 'text-emerald-700 dark:text-emerald-400',
  },
  {
    id: 'obsidian-luxury',
    nameZh: '黑曜奢品',
    nameEn: 'Obsidian Luxury',
    swatch: 'bg-slate-900',
    previewBg: 'bg-stone-100/80 border-stone-300 dark:bg-slate-900 dark:border-slate-700',
    previewAccent: 'text-slate-900 dark:text-amber-300',
  },
  {
    id: 'slate-industrial',
    nameZh: '工业岩灰',
    nameEn: 'Slate Industrial',
    swatch: 'bg-slate-700',
    previewBg: 'bg-slate-100/80 border-slate-300 dark:bg-slate-900/70 dark:border-slate-700',
    previewAccent: 'text-slate-700 dark:text-slate-300',
  },
];

export function OrgPortalView({
  lang,
  currentUser,
  simulationMode,
  initialOrgId,
  onPreviewPortal,
}: OrgPortalViewProps) {
  const toast = useToast();
  const isZh = lang === 'zh-CN';
  const isSuperAdmin =
    currentUser.role === 'super_admin' || (currentUser.permissions as string[]).includes('*');

  const [orgs, setOrgs] = useState<Organization[]>([]);
  const [loading, setLoading] = useState(true);
  const [selectedOrgId, setSelectedOrgId] = useState<string>(initialOrgId || currentUser.orgId || '');

  // Domain config draft
  const [domainInput, setDomainInput] = useState('');
  const [dnsRecordType, setDnsRecordType] = useState<'TXT' | 'CNAME'>('TXT');
  const [savingDomain, setSavingDomain] = useState(false);
  const [verifyingDns, setVerifyingDns] = useState(false);
  const [togglingAccess, setTogglingAccess] = useState(false);
  const [domainError, setDomainError] = useState<string | null>(null);

  // Template config draft
  const [template, setTemplate] = useState<OrgPortalTemplate>(() =>
    buildDefaultPortalTemplate('Brand')
  );
  const [savingTemplate, setSavingTemplate] = useState(false);
  const [templateError, setTemplateError] = useState<string | null>(null);

  const activeOrgs = useMemo(
    () => orgs.filter((o) => o.status !== 'archived' && (isSuperAdmin || o.canManage)),
    [orgs, isSuperAdmin]
  );

  const selectedOrg = useMemo(
    () => activeOrgs.find((o) => o.id === selectedOrgId) || activeOrgs[0] || null,
    [activeOrgs, selectedOrgId]
  );

  const syncFormFromOrg = useCallback((org: Organization | null) => {
    if (!org) return;
    const portal = org.customPortal;
    setDomainInput(portal?.customDomain || '');
    setDnsRecordType(portal?.dnsRecordType === 'CNAME' ? 'CNAME' : 'TXT');
    setTemplate(
      portal?.template
        ? {
            ...buildDefaultPortalTemplate(org.name),
            ...portal.template,
            customFaq: Array.isArray(portal.template.customFaq)
              ? portal.template.customFaq.map((f) => ({ q: f.q, a: f.a }))
              : [],
          }
        : buildDefaultPortalTemplate(org.name)
    );
    setDomainError(null);
    setTemplateError(null);
  }, []);

  const loadOrgs = useCallback(async () => {
    setLoading(true);
    try {
      const res = await apiFetch<{ organizations: Organization[] }>('/api/organizations');
      setOrgs(res.organizations);
    } catch (err: any) {
      toast.error(err.message || (isZh ? '加载组织列表失败' : 'Failed to load organizations'));
    } finally {
      setLoading(false);
    }
  }, [isZh, toast]);

  useEffect(() => {
    void loadOrgs();
  }, [loadOrgs]);

  useEffect(() => {
    if (initialOrgId) setSelectedOrgId(initialOrgId);
  }, [initialOrgId]);

  useEffect(() => {
    if (!selectedOrg && activeOrgs.length > 0) {
      setSelectedOrgId(activeOrgs[0].id);
    }
  }, [activeOrgs, selectedOrg]);

  useEffect(() => {
    syncFormFromOrg(selectedOrg);
  }, [selectedOrg, syncFormFromOrg]);

  const applyUpdatedOrg = (updated: Organization) => {
    setOrgs((prev) => prev.map((o) => (o.id === updated.id ? updated : o)));
    syncFormFromOrg(updated);
  };

  const handleTogglePortalAccess = async () => {
    if (!selectedOrg || !isSuperAdmin) return;
    const nextEnabled = !selectedOrg.customPortal?.enabled;
    setTogglingAccess(true);
    try {
      const res = await apiFetch<{ organization: Organization }>(
        `/api/organizations/${encodeURIComponent(selectedOrg.id)}/portal-access`,
        {
          method: 'PATCH',
          body: { enabled: nextEnabled },
        }
      );
      applyUpdatedOrg(res.organization);
      toast.success(
        nextEnabled
          ? isZh
            ? `已为「${selectedOrg.name}」开通专属域名与首页配置权限`
            : `Enabled custom domain portal for ${selectedOrg.name}`
          : isZh
            ? `已关闭「${selectedOrg.name}」的专属域名与首页权限`
            : `Disabled custom domain portal for ${selectedOrg.name}`
      );
    } catch (err: any) {
      toast.error(err.message || (isZh ? '权限切换失败' : 'Failed to update access'));
    } finally {
      setTogglingAccess(false);
    }
  };

  const handleSaveDomain = async (e: React.FormEvent) => {
    e.preventDefault();
    if (!selectedOrg) return;
    setDomainError(null);
    setSavingDomain(true);
    try {
      const res = await apiFetch<{ organization: Organization }>(
        `/api/organizations/${encodeURIComponent(selectedOrg.id)}/portal`,
        {
          method: 'PUT',
          body: {
            customDomain: domainInput.trim(),
            dnsRecordType,
          },
        }
      );
      applyUpdatedOrg(res.organization);
      toast.success(
        domainInput.trim()
          ? isZh
            ? '域名配置已保存，请按下方记录完成 DNS 解析并验证'
            : 'Domain saved. Add the DNS record below and run verification.'
          : isZh
            ? '已解绑自定义域名'
            : 'Custom domain cleared'
      );
    } catch (err: any) {
      setDomainError(err.message || (isZh ? '域名配置保存失败' : 'Failed to save domain'));
    } finally {
      setSavingDomain(false);
    }
  };

  const handleVerifyDns = async (simulateDnsPass = false) => {
    if (!selectedOrg) return;
    setDomainError(null);
    setVerifyingDns(true);
    try {
      const res = await apiFetch<{
        verified: boolean;
        message: string;
        organization: Organization;
      }>(`/api/organizations/${encodeURIComponent(selectedOrg.id)}/portal/verify-dns`, {
        method: 'POST',
        body: simulateDnsPass ? { simulateDnsPass: true } : {},
      });
      applyUpdatedOrg(res.organization);
      if (res.verified) {
        toast.success(
          isZh
            ? `域名 ${res.organization.customPortal?.customDomain} 验证通过并已生效`
            : `Domain ${res.organization.customPortal?.customDomain} verified and active`
        );
      } else {
        toast.warning(res.message || (isZh ? '尚未检测到匹配的 DNS 解析记录' : 'DNS record not matched yet'));
      }
    } catch (err: any) {
      setDomainError(err.message || (isZh ? 'DNS 验证请求失败' : 'DNS verification failed'));
    } finally {
      setVerifyingDns(false);
    }
  };

  const handleSaveTemplate = async (e: React.FormEvent) => {
    e.preventDefault();
    if (!selectedOrg) return;
    setTemplateError(null);
    setSavingTemplate(true);
    try {
      const res = await apiFetch<{ organization: Organization }>(
        `/api/organizations/${encodeURIComponent(selectedOrg.id)}/portal`,
        {
          method: 'PUT',
          body: { template },
        }
      );
      applyUpdatedOrg(res.organization);
      toast.success(
        isZh ? '专属首页模板已保存并同步生效' : 'Dedicated homepage template saved'
      );
    } catch (err: any) {
      setTemplateError(err.message || (isZh ? '模板保存失败' : 'Failed to save template'));
    } finally {
      setSavingTemplate(false);
    }
  };

  const copyText = (text: string) => {
    if (!text) return;
    void navigator.clipboard?.writeText(text);
    toast.success(isZh ? '已复制到剪贴板' : 'Copied to clipboard');
  };

  const portal = selectedOrg?.customPortal;
  const portalEnabled = Boolean(portal?.enabled);
  const isVerified = portal?.domainStatus === 'verified' && Boolean(portal.customDomain);
  const activeThemeMeta =
    THEME_OPTIONS.find((item) => item.id === template.accentPreset) || THEME_OPTIONS[0];

  if (loading) {
    return (
      <div className="rounded-xl border border-slate-200 bg-white p-8 text-center text-sm text-slate-500 dark:border-slate-800 dark:bg-slate-900 dark:text-slate-400">
        {isZh ? '正在加载专属官网与域名配置…' : 'Loading custom portal settings…'}
      </div>
    );
  }

  if (!selectedOrg) {
    return (
      <div className="rounded-xl border border-slate-200 bg-white p-8 text-center dark:border-slate-800 dark:bg-slate-900">
        <Globe className="mx-auto h-8 w-8 text-slate-400" />
        <h2 className="mt-3 text-base font-semibold text-slate-900 dark:text-slate-100">
          {isZh ? '暂无可管理的组织' : 'No Manageable Organization'}
        </h2>
        <p className="mt-1 text-xs text-slate-500 dark:text-slate-400">
          {isZh
            ? '请先创建或加入组织，并由组织管理员配置专属域名与防伪首页。'
            : 'Create or join an organization first to configure a custom branded portal.'}
        </p>
      </div>
    );
  }

  return (
    <div className="space-y-6">
      {/* Page Header */}
      <div className="flex flex-wrap items-start justify-between gap-4">
        <div>
          <h1 className="text-xl font-bold tracking-tight text-slate-900 dark:text-slate-100">
            {isZh ? '专属官网与自定义域名' : 'Custom Domain & Branded Portal'}
          </h1>
          <p className="mt-1 text-sm text-slate-500 dark:text-slate-400">
            {isZh
              ? '为组织绑定独立域名并定制专属防伪查验首页，验证 DNS 解析生效后访问该域名即可呈现独立品牌官网。'
              : 'Bind a dedicated domain and customize an independent anti-counterfeit homepage for your organization.'}
          </p>
        </div>

        <div className="flex flex-wrap items-center gap-2.5">
          {isSuperAdmin && activeOrgs.length > 0 && (
            <div className="flex items-center gap-2">
              <label
                htmlFor="portal-org-select"
                className="text-xs font-medium text-slate-500 dark:text-slate-400"
              >
                {isZh ? '选择组织' : 'Organization'}
              </label>
              <select
                id="portal-org-select"
                value={selectedOrg.id}
                onChange={(e) => setSelectedOrgId(e.target.value)}
                className="rounded-lg border border-slate-300 bg-white px-3 py-1.5 text-xs font-medium text-slate-800 dark:border-slate-700 dark:bg-slate-900 dark:text-slate-100"
              >
                {activeOrgs.map((o) => (
                  <option key={o.id} value={o.id}>
                    {o.name} ·{' '}
                    {o.customPortal?.enabled
                      ? isZh
                        ? '已开通'
                        : 'Enabled'
                      : isZh
                        ? '未开通'
                        : 'Locked'}
                  </option>
                ))}
              </select>
            </div>
          )}

          {isSuperAdmin && (
            <button
              type="button"
              disabled={togglingAccess}
              onClick={() => void handleTogglePortalAccess()}
              className={`inline-flex items-center gap-1.5 rounded-lg border px-3.5 py-2 text-xs font-semibold transition-colors whitespace-nowrap disabled:opacity-50 ${
                portalEnabled
                  ? 'border-emerald-300 bg-emerald-50 text-emerald-800 hover:bg-emerald-100 dark:border-emerald-800 dark:bg-emerald-950/40 dark:text-emerald-300'
                  : 'border-blue-600 bg-blue-700 text-white hover:bg-blue-800 dark:border-blue-500 dark:bg-blue-600'
              }`}
            >
              <ShieldCheck className="h-3.5 w-3.5" />
              {portalEnabled
                ? isZh
                  ? '权限已开通（点击关闭）'
                  : 'Portal Enabled (Disable)'
                : isZh
                  ? '为该组织开通专属官网权限'
                  : 'Enable Portal for Organization'}
            </button>
          )}

          {portalEnabled && isVerified && portal?.customDomain && (
            <button
              type="button"
              onClick={() => onPreviewPortal(portal.customDomain)}
              className="inline-flex items-center gap-1.5 rounded-lg bg-slate-900 px-3.5 py-2 text-xs font-semibold text-white transition-colors hover:bg-slate-800 whitespace-nowrap dark:bg-blue-600 dark:hover:bg-blue-500"
            >
              <ExternalLink className="h-3.5 w-3.5" />
              {isZh ? '进入专属首页预览' : 'Preview Branded Site'}
            </button>
          )}
        </div>
      </div>

      {/* Organization Status Summary Strip */}
      <div className="grid grid-cols-1 gap-4 rounded-xl border border-slate-200 bg-white p-5 sm:grid-cols-3 dark:border-slate-800 dark:bg-slate-900">
        <div>
          <div className="text-xs text-slate-500 dark:text-slate-400">
            {isZh ? '当前配置组织' : 'Target Organization'}
          </div>
          <div className="mt-1 text-sm font-semibold text-slate-900 dark:text-slate-100">
            {selectedOrg.name}
          </div>
          <div className="mt-0.5 text-xs text-slate-500 dark:text-slate-400">
            {portalEnabled
              ? isZh
                ? '超管已开通专属域名与模板权限'
                : 'Custom portal access granted by Super Admin'
              : isZh
                ? '尚未开通权限（需平台超管开启）'
                : 'Disabled (Super Admin activation required)'}
          </div>
        </div>

        <div>
          <div className="text-xs text-slate-500 dark:text-slate-400">
            {isZh ? '绑定域名状态' : 'Domain Status'}
          </div>
          <div className="mt-1 flex items-center gap-1.5 text-sm font-semibold">
            {isVerified ? (
              <>
                <CheckCircle2 className="h-4 w-4 text-emerald-600 dark:text-emerald-400" />
                <span className="text-emerald-700 dark:text-emerald-400">
                  {isZh ? 'DNS 已验证生效' : 'Verified & Active'}
                </span>
              </>
            ) : portal?.domainStatus === 'pending' ? (
              <>
                <Clock className="h-4 w-4 text-amber-600 dark:text-amber-400" />
                <span className="text-amber-700 dark:text-amber-400">
                  {isZh ? '待验证 DNS 解析' : 'Pending DNS Verification'}
                </span>
              </>
            ) : (
              <span className="text-slate-500 dark:text-slate-400">
                {isZh ? '未配置自定义域名' : 'No Domain Configured'}
              </span>
            )}
          </div>
          <div className="mt-0.5 font-mono text-xs text-slate-600 dark:text-slate-300">
            {portal?.customDomain ? `https://${portal.customDomain}` : '—'}
          </div>
        </div>

        <div>
          <div className="text-xs text-slate-500 dark:text-slate-400">
            {isZh ? '当前主题模板' : 'Active Template'}
          </div>
          <div className="mt-1 flex items-center gap-2 text-sm font-semibold text-slate-900 dark:text-slate-100">
            <span className={`inline-block h-3 w-3 rounded-full ${activeThemeMeta.swatch}`} />
            <span>{isZh ? activeThemeMeta.nameZh : activeThemeMeta.nameEn}</span>
          </div>
          <div className="mt-0.5 truncate text-xs text-slate-500 dark:text-slate-400">
            {template.brandTitle}
          </div>
        </div>
      </div>

      {/* Locked State when Super Admin has not enabled portal access */}
      {!portalEnabled ? (
        <section className="rounded-xl border border-slate-200 bg-white p-8 text-center dark:border-slate-800 dark:bg-slate-900">
          <div className="mx-auto flex h-12 w-12 items-center justify-center rounded-full bg-slate-100 text-slate-500 dark:bg-slate-800 dark:text-slate-400">
            <Lock className="h-5 w-5" />
          </div>
          <h2 className="mt-4 text-base font-semibold text-slate-900 dark:text-slate-100">
            {isZh ? '该组织尚未开通专属域名与独立首页功能' : 'Custom Domain Portal Not Enabled'}
          </h2>
          <p className="mx-auto mt-2 max-w-lg text-xs leading-relaxed text-slate-500 dark:text-slate-400">
            {isSuperAdmin
              ? isZh
                ? `您当前是平台超级管理员。点击上方「为该组织开通专属官网权限」按钮后，「${selectedOrg.name}」的组织管理员即可绑定自有域名、验证 DNS 解析并定制专属防伪官网模板。`
                : `As platform Super Admin, click "Enable Portal for Organization" above to grant ${selectedOrg.name} access to custom domains and homepage templates.`
              : isZh
                ? '专属域名解析与品牌首页定制功能需由平台超级管理员为本组织开通。开通后您可在此配置企业专属域名、验证解析并自定义官网品牌信息。'
                : 'Custom domain binding and dedicated homepage branding must be enabled by the platform Super Admin. Please contact your platform administrator.'}
          </p>
        </section>
      ) : (
        <div className="space-y-6">
          {/* Card 1: Custom Domain & DNS Verification */}
          <section className="rounded-xl border border-slate-200 bg-white p-6 dark:border-slate-800 dark:bg-slate-900 space-y-5">
            <div className="flex flex-wrap items-center justify-between gap-3 border-b border-slate-100 pb-4 dark:border-slate-800">
              <div className="flex items-center gap-2">
                <Globe className="h-4 w-4 text-blue-700 dark:text-blue-400" />
                <h2 className="text-sm font-semibold text-slate-900 dark:text-slate-100">
                  {isZh ? '1. 自定义域名绑定与 DNS 解析验证' : '1. Custom Domain & DNS Verification'}
                </h2>
              </div>
              {isVerified && portal?.verifiedAt && (
                <span className="text-xs text-emerald-700 dark:text-emerald-400">
                  {isZh ? '验证生效时间：' : 'Verified at '}
                  {new Date(portal.verifiedAt).toLocaleString()}
                </span>
              )}
            </div>

            {domainError && (
              <div
                role="alert"
                className="rounded-lg border border-rose-200 bg-rose-50 px-3.5 py-2.5 text-xs text-rose-700 dark:border-rose-900/70 dark:bg-rose-950/40 dark:text-rose-300"
              >
                {domainError}
              </div>
            )}

            <form onSubmit={handleSaveDomain} className="grid grid-cols-1 gap-4 md:grid-cols-12 md:items-end">
              <div className="md:col-span-6 space-y-1.5">
                <label
                  htmlFor="portal-custom-domain"
                  className="block text-xs font-medium text-slate-700 dark:text-slate-300"
                >
                  {isZh ? '组织专属域名（主机名）' : 'Custom Domain (Hostname)'}
                </label>
                <input
                  id="portal-custom-domain"
                  type="text"
                  value={domainInput}
                  onChange={(e) => setDomainInput(e.target.value)}
                  placeholder="verify.yourbrand.com"
                  className="w-full rounded-lg border border-slate-300 bg-white px-3.5 py-2 font-mono text-sm text-slate-900 focus:border-blue-600 focus:outline-none dark:border-slate-700 dark:bg-slate-950 dark:text-slate-100"
                />
                <p className="text-[11px] text-slate-500 dark:text-slate-400">
                  {isZh
                    ? '仅填写域名本身（不要包含 https:// 或路径），例如 verify.novamed.io。留空保存可解绑。'
                    : 'Enter hostname only (no https:// or path), e.g. verify.novamed.io. Leave blank to unbind.'}
                </p>
              </div>

              <div className="md:col-span-3 space-y-1.5">
                <label
                  htmlFor="portal-dns-type"
                  className="block text-xs font-medium text-slate-700 dark:text-slate-300"
                >
                  {isZh ? 'DNS 验证方式' : 'Verification Method'}
                </label>
                <select
                  id="portal-dns-type"
                  value={dnsRecordType}
                  onChange={(e) => setDnsRecordType(e.target.value as 'TXT' | 'CNAME')}
                  className="w-full rounded-lg border border-slate-300 bg-white px-3 py-2 text-sm text-slate-900 dark:border-slate-700 dark:bg-slate-950 dark:text-slate-100"
                >
                  <option value="TXT">{isZh ? 'TXT 所有权验证（推荐）' : 'TXT Ownership Record'}</option>
                  <option value="CNAME">{isZh ? 'CNAME 解析验证' : 'CNAME Record'}</option>
                </select>
                <p className="text-[11px] text-slate-500 dark:text-slate-400">
                  {isZh ? '修改域名或方式会重新生成验证值' : 'Changing domain or type refreshes token'}
                </p>
              </div>

              <div className="md:col-span-3 pb-5">
                <button
                  type="submit"
                  disabled={savingDomain}
                  className="inline-flex w-full items-center justify-center gap-1.5 rounded-lg bg-blue-700 px-4 py-2 text-xs font-semibold text-white transition-colors hover:bg-blue-800 disabled:opacity-50 dark:bg-blue-600 dark:hover:bg-blue-500"
                >
                  <Save className="h-3.5 w-3.5" />
                  {savingDomain
                    ? isZh
                      ? '保存中…'
                      : 'Saving…'
                    : isZh
                      ? '保存域名配置'
                      : 'Save Domain'}
                </button>
              </div>
            </form>

            {/* DNS Records Instructions */}
            {portal?.customDomain && (
              <div className="space-y-4 rounded-xl border border-slate-200/90 bg-slate-50/70 p-4 dark:border-slate-800 dark:bg-slate-950/60">
                <div className="flex flex-wrap items-center justify-between gap-2">
                  <div className="text-xs font-semibold text-slate-800 dark:text-slate-200">
                    {isZh
                      ? '请在您的域名 DNS 服务商控制台添加以下解析记录：'
                      : 'Add the following DNS records at your domain registrar:'}
                  </div>
                  <div className="flex flex-wrap items-center gap-2">
                    <button
                      type="button"
                      disabled={verifyingDns}
                      onClick={() => void handleVerifyDns(false)}
                      className="inline-flex items-center gap-1.5 rounded-lg border border-blue-300 bg-white px-3 py-1.5 text-xs font-semibold text-blue-700 transition-colors hover:bg-blue-50 disabled:opacity-50 dark:border-blue-800 dark:bg-slate-900 dark:text-blue-300 dark:hover:bg-blue-950/40"
                    >
                      <RefreshCw className={`h-3.5 w-3.5 ${verifyingDns ? 'animate-spin' : ''}`} />
                      {isZh ? '验证 DNS 解析' : 'Verify DNS Now'}
                    </button>

                    {simulationMode && !isVerified && (
                      <button
                        type="button"
                        disabled={verifyingDns}
                        onClick={() => void handleVerifyDns(true)}
                        className="inline-flex items-center gap-1.5 rounded-lg bg-emerald-700 px-3 py-1.5 text-xs font-semibold text-white transition-colors hover:bg-emerald-800 disabled:opacity-50 dark:bg-emerald-600"
                      >
                        <Sparkles className="h-3.5 w-3.5" />
                        {isZh ? '模拟 DNS 解析生效' : 'Simulate DNS Verified'}
                      </button>
                    )}
                  </div>
                </div>

                <div className="overflow-x-auto">
                  <table className="w-full text-left text-xs">
                    <thead>
                      <tr className="border-b border-slate-200 text-slate-500 dark:border-slate-800 dark:text-slate-400">
                        <th className="py-2 pr-3 font-medium">{isZh ? '用途' : 'Purpose'}</th>
                        <th className="py-2 pr-3 font-medium">{isZh ? '记录类型' : 'Type'}</th>
                        <th className="py-2 pr-3 font-medium">{isZh ? '主机记录 (Host)' : 'Host'}</th>
                        <th className="py-2 pr-3 font-medium">{isZh ? '记录值 (Value)' : 'Value'}</th>
                        <th className="py-2 text-right font-medium">{isZh ? '复制' : 'Copy'}</th>
                      </tr>
                    </thead>
                    <tbody className="divide-y divide-slate-200/70 dark:divide-slate-800/80">
                      <tr>
                        <td className="py-2.5 pr-3 font-medium text-slate-800 dark:text-slate-200">
                          {isZh ? '域名归属验证' : 'Ownership Verify'}
                        </td>
                        <td className="py-2.5 pr-3 font-mono font-semibold text-blue-700 dark:text-blue-400">
                          {portal.dnsRecordType}
                        </td>
                        <td className="py-2.5 pr-3 font-mono text-slate-700 dark:text-slate-300">
                          {portal.dnsRecordHost}
                        </td>
                        <td className="py-2.5 pr-3 font-mono text-slate-700 break-all dark:text-slate-300">
                          {portal.dnsRecordValue}
                        </td>
                        <td className="py-2.5 text-right">
                          <button
                            type="button"
                            onClick={() => copyText(portal.dnsRecordValue)}
                            className="inline-flex items-center gap-1 rounded border border-slate-300 bg-white px-2 py-1 text-[11px] font-medium text-slate-700 hover:bg-slate-100 dark:border-slate-700 dark:bg-slate-900 dark:text-slate-200"
                          >
                            <Copy className="h-3 w-3" />
                            {isZh ? '复制值' : 'Copy'}
                          </button>
                        </td>
                      </tr>
                      {portal.dnsRecordType === 'TXT' && (
                        <tr>
                          <td className="py-2.5 pr-3 font-medium text-slate-800 dark:text-slate-200">
                            {isZh ? '访问流量指向' : 'Traffic Routing'}
                          </td>
                          <td className="py-2.5 pr-3 font-mono font-semibold text-slate-700 dark:text-slate-300">
                            CNAME
                          </td>
                          <td className="py-2.5 pr-3 font-mono text-slate-700 dark:text-slate-300">
                            {portal.customDomain}
                          </td>
                          <td className="py-2.5 pr-3 font-mono text-slate-700 dark:text-slate-300">
                            {portal.cnameTarget}
                          </td>
                          <td className="py-2.5 text-right">
                            <button
                              type="button"
                              onClick={() => copyText(portal.cnameTarget)}
                              className="inline-flex items-center gap-1 rounded border border-slate-300 bg-white px-2 py-1 text-[11px] font-medium text-slate-700 hover:bg-slate-100 dark:border-slate-700 dark:bg-slate-900 dark:text-slate-200"
                            >
                              <Copy className="h-3 w-3" />
                              {isZh ? '复制值' : 'Copy'}
                            </button>
                          </td>
                        </tr>
                      )}
                    </tbody>
                  </table>
                </div>

                {portal.lastCheckMessage && (
                  <div
                    className={`rounded-lg border px-3 py-2 text-xs ${
                      isVerified
                        ? 'border-emerald-200 bg-emerald-50/70 text-emerald-800 dark:border-emerald-900/70 dark:bg-emerald-950/30 dark:text-emerald-300'
                        : 'border-amber-200 bg-amber-50/70 text-amber-800 dark:border-amber-900/70 dark:bg-amber-950/30 dark:text-amber-300'
                    }`}
                  >
                    <span className="font-semibold">
                      {isZh ? '最近检测结果：' : 'Latest DNS check: '}
                    </span>
                    <span>{portal.lastCheckMessage}</span>
                  </div>
                )}
              </div>
            )}
          </section>

          {/* Card 2: Dedicated Homepage Template Configuration */}
          <form
            onSubmit={handleSaveTemplate}
            className="rounded-xl border border-slate-200 bg-white p-6 dark:border-slate-800 dark:bg-slate-900 space-y-6"
          >
            <div className="flex flex-wrap items-center justify-between gap-3 border-b border-slate-100 pb-4 dark:border-slate-800">
              <div className="flex items-center gap-2">
                <Palette className="h-4 w-4 text-blue-700 dark:text-blue-400" />
                <h2 className="text-sm font-semibold text-slate-900 dark:text-slate-100">
                  {isZh ? '2. 专属首页模板与品牌信息配置' : '2. Branded Homepage Template'}
                </h2>
              </div>
              <button
                type="submit"
                disabled={savingTemplate}
                className="inline-flex items-center gap-1.5 rounded-lg bg-blue-700 px-4 py-2 text-xs font-semibold text-white transition-colors hover:bg-blue-800 disabled:opacity-50 dark:bg-blue-600 dark:hover:bg-blue-500"
              >
                <Save className="h-3.5 w-3.5" />
                {savingTemplate
                  ? isZh
                    ? '保存中…'
                    : 'Saving…'
                  : isZh
                    ? '保存首页模板'
                    : 'Save Template'}
              </button>
            </div>

            {templateError && (
              <div
                role="alert"
                className="rounded-lg border border-rose-200 bg-rose-50 px-3.5 py-2.5 text-xs text-rose-700 dark:border-rose-900/70 dark:bg-rose-950/40 dark:text-rose-300"
              >
                {templateError}
              </div>
            )}

            {/* Live Compact Branded Preview Card */}
            <div className={`rounded-xl border p-5 transition-colors ${activeThemeMeta.previewBg}`}>
              <div className="flex flex-wrap items-center justify-between gap-2 border-b border-slate-200/70 pb-3 dark:border-slate-800/80">
                <div className="flex items-center gap-2">
                  <span className={`inline-block h-2.5 w-2.5 rounded-full ${activeThemeMeta.swatch}`} />
                  <span className="text-xs font-bold text-slate-900 dark:text-white">
                    {template.brandTitle || selectedOrg.name}
                  </span>
                </div>
                <span className="font-mono text-[11px] text-slate-500 dark:text-slate-400">
                  {portal?.customDomain || 'verify.yourbrand.com'}
                </span>
              </div>
              {template.bannerNotice && (
                <div className="mt-3 rounded-lg bg-white/80 px-3 py-1.5 text-xs font-medium text-slate-700 dark:bg-slate-950/70 dark:text-slate-200">
                  {template.bannerNotice}
                </div>
              )}
              <div className="mt-3">
                <div className={`text-[11px] font-semibold ${activeThemeMeta.previewAccent}`}>
                  {template.tagline || 'GS1 Digital Link · OpenEPCIS 2.0'}
                </div>
                <div className="mt-1 font-display text-lg font-bold text-slate-950 dark:text-white">
                  {template.heroTitle || selectedOrg.name}
                </div>
                <p className="mt-1 text-xs text-slate-600 dark:text-slate-400">
                  {template.heroSubtitle}
                </p>
              </div>
            </div>

            {/* Theme Preset Selector */}
            <div className="space-y-2">
              <div className="text-xs font-medium text-slate-700 dark:text-slate-300">
                {isZh ? '官网主题配色方案' : 'Portal Theme Accent'}
              </div>
              <div className="grid grid-cols-2 gap-3 sm:grid-cols-4">
                {THEME_OPTIONS.map((opt) => {
                  const active = template.accentPreset === opt.id;
                  return (
                    <button
                      key={opt.id}
                      type="button"
                      onClick={() => setTemplate((prev) => ({ ...prev, accentPreset: opt.id }))}
                      className={`flex items-center gap-2.5 rounded-lg border px-3 py-2.5 text-left text-xs font-medium transition-all ${
                        active
                          ? 'border-blue-600 bg-blue-50/70 text-slate-950 ring-2 ring-blue-600/15 dark:border-blue-400 dark:bg-blue-950/30 dark:text-white'
                          : 'border-slate-200 bg-white text-slate-700 hover:border-slate-300 dark:border-slate-700 dark:bg-slate-950 dark:text-slate-300'
                      }`}
                    >
                      <span className={`h-4 w-4 shrink-0 rounded-full ${opt.swatch}`} />
                      <span>{isZh ? opt.nameZh : opt.nameEn}</span>
                    </button>
                  );
                })}
              </div>
            </div>

            {/* Brand & Hero Copy Fields */}
            <div className="grid grid-cols-1 gap-4 md:grid-cols-2">
              <div className="space-y-1.5">
                <label htmlFor="tpl-brand-title" className="block text-xs font-medium text-slate-700 dark:text-slate-300">
                  {isZh ? '官网品牌名称（顶栏与页签标题）' : 'Portal Brand Title'}
                </label>
                <input
                  id="tpl-brand-title"
                  type="text"
                  required
                  maxLength={80}
                  value={template.brandTitle}
                  onChange={(e) => setTemplate((prev) => ({ ...prev, brandTitle: e.target.value }))}
                  className="w-full rounded-lg border border-slate-300 bg-white px-3 py-2 text-sm dark:border-slate-700 dark:bg-slate-950 dark:text-slate-100"
                />
              </div>

              <div className="space-y-1.5">
                <label htmlFor="tpl-tagline" className="block text-xs font-medium text-slate-700 dark:text-slate-300">
                  {isZh ? '品牌副标 / 认证标语' : 'Top Tagline'}
                </label>
                <input
                  id="tpl-tagline"
                  type="text"
                  maxLength={120}
                  value={template.tagline}
                  onChange={(e) => setTemplate((prev) => ({ ...prev, tagline: e.target.value }))}
                  className="w-full rounded-lg border border-slate-300 bg-white px-3 py-2 text-sm dark:border-slate-700 dark:bg-slate-950 dark:text-slate-100"
                />
              </div>

              <div className="space-y-1.5 md:col-span-2">
                <label htmlFor="tpl-hero-title" className="block text-xs font-medium text-slate-700 dark:text-slate-300">
                  {isZh ? '首页主标题 (Hero Title)' : 'Hero Headline'}
                </label>
                <input
                  id="tpl-hero-title"
                  type="text"
                  required
                  maxLength={100}
                  value={template.heroTitle}
                  onChange={(e) => setTemplate((prev) => ({ ...prev, heroTitle: e.target.value }))}
                  className="w-full rounded-lg border border-slate-300 bg-white px-3 py-2 text-sm dark:border-slate-700 dark:bg-slate-950 dark:text-slate-100"
                />
              </div>

              <div className="space-y-1.5 md:col-span-2">
                <label htmlFor="tpl-hero-sub" className="block text-xs font-medium text-slate-700 dark:text-slate-300">
                  {isZh ? '首页引导说明文案' : 'Hero Subtitle'}
                </label>
                <textarea
                  id="tpl-hero-sub"
                  rows={2}
                  maxLength={260}
                  value={template.heroSubtitle}
                  onChange={(e) => setTemplate((prev) => ({ ...prev, heroSubtitle: e.target.value }))}
                  className="w-full rounded-lg border border-slate-300 bg-white px-3 py-2 text-sm dark:border-slate-700 dark:bg-slate-950 dark:text-slate-100"
                />
              </div>

              <div className="space-y-1.5">
                <label htmlFor="tpl-placeholder" className="block text-xs font-medium text-slate-700 dark:text-slate-300">
                  {isZh ? '查验输入框提示语' : 'Search Input Placeholder'}
                </label>
                <input
                  id="tpl-placeholder"
                  type="text"
                  maxLength={120}
                  value={template.searchPlaceholder}
                  onChange={(e) =>
                    setTemplate((prev) => ({ ...prev, searchPlaceholder: e.target.value }))
                  }
                  className="w-full rounded-lg border border-slate-300 bg-white px-3 py-2 text-sm dark:border-slate-700 dark:bg-slate-950 dark:text-slate-100"
                />
              </div>

              <div className="space-y-1.5">
                <label htmlFor="tpl-banner" className="block text-xs font-medium text-slate-700 dark:text-slate-300">
                  {isZh ? '顶部公告横幅（可选）' : 'Announcement Banner (optional)'}
                </label>
                <input
                  id="tpl-banner"
                  type="text"
                  maxLength={160}
                  value={template.bannerNotice || ''}
                  onChange={(e) => setTemplate((prev) => ({ ...prev, bannerNotice: e.target.value }))}
                  placeholder={isZh ? '如：2026 新版激光防伪封签已全面启用' : 'e.g. Official verification hotline notice'}
                  className="w-full rounded-lg border border-slate-300 bg-white px-3 py-2 text-sm dark:border-slate-700 dark:bg-slate-950 dark:text-slate-100"
                />
              </div>

              <div className="space-y-1.5">
                <label htmlFor="tpl-logo-url" className="block text-xs font-medium text-slate-700 dark:text-slate-300">
                  {isZh ? '品牌 Logo 链接（仅限 https://，可选）' : 'Brand Logo URL (https:// only, optional)'}
                </label>
                <input
                  id="tpl-logo-url"
                  type="url"
                  value={template.logoUrl || ''}
                  onChange={(e) => setTemplate((prev) => ({ ...prev, logoUrl: e.target.value }))}
                  placeholder="https://cdn.example.com/logo.png"
                  className="w-full rounded-lg border border-slate-300 bg-white px-3 py-2 text-sm dark:border-slate-700 dark:bg-slate-950 dark:text-slate-100"
                />
              </div>

              <div className="space-y-1.5">
                <label htmlFor="tpl-website" className="block text-xs font-medium text-slate-700 dark:text-slate-300">
                  {isZh ? '企业官网链接（仅限 https://，可选）' : 'Official Website (https:// only, optional)'}
                </label>
                <input
                  id="tpl-website"
                  type="url"
                  value={template.officialWebsite || ''}
                  onChange={(e) =>
                    setTemplate((prev) => ({ ...prev, officialWebsite: e.target.value }))
                  }
                  placeholder="https://www.example.com"
                  className="w-full rounded-lg border border-slate-300 bg-white px-3 py-2 text-sm dark:border-slate-700 dark:bg-slate-950 dark:text-slate-100"
                />
              </div>

              <div className="space-y-1.5">
                <label htmlFor="tpl-email" className="block text-xs font-medium text-slate-700 dark:text-slate-300">
                  {isZh ? '官方售后邮箱（显示于页脚）' : 'Support Email'}
                </label>
                <input
                  id="tpl-email"
                  type="email"
                  maxLength={120}
                  value={template.supportEmail || ''}
                  onChange={(e) => setTemplate((prev) => ({ ...prev, supportEmail: e.target.value }))}
                  placeholder="support@example.com"
                  className="w-full rounded-lg border border-slate-300 bg-white px-3 py-2 text-sm dark:border-slate-700 dark:bg-slate-950 dark:text-slate-100"
                />
              </div>

              <div className="space-y-1.5">
                <label htmlFor="tpl-phone" className="block text-xs font-medium text-slate-700 dark:text-slate-300">
                  {isZh ? '官方客服热线（显示于页脚）' : 'Support Phone'}
                </label>
                <input
                  id="tpl-phone"
                  type="text"
                  maxLength={60}
                  value={template.supportPhone || ''}
                  onChange={(e) => setTemplate((prev) => ({ ...prev, supportPhone: e.target.value }))}
                  placeholder="400-880-0000"
                  className="w-full rounded-lg border border-slate-300 bg-white px-3 py-2 text-sm dark:border-slate-700 dark:bg-slate-950 dark:text-slate-100"
                />
              </div>

              <div className="space-y-1.5 md:col-span-2">
                <label htmlFor="tpl-copyright" className="block text-xs font-medium text-slate-700 dark:text-slate-300">
                  {isZh ? '页脚版权声明' : 'Footer Copyright'}
                </label>
                <input
                  id="tpl-copyright"
                  type="text"
                  maxLength={140}
                  value={template.footerCopyright || ''}
                  onChange={(e) =>
                    setTemplate((prev) => ({ ...prev, footerCopyright: e.target.value }))
                  }
                  className="w-full rounded-lg border border-slate-300 bg-white px-3 py-2 text-sm dark:border-slate-700 dark:bg-slate-950 dark:text-slate-100"
                />
              </div>
            </div>

            {/* Section Visibility Toggles */}
            <div className="space-y-2 border-t border-slate-100 pt-5 dark:border-slate-800">
              <div className="text-xs font-medium text-slate-700 dark:text-slate-300">
                {isZh ? '首页内容板块展示控制' : 'Homepage Section Visibility'}
              </div>
              <div className="flex flex-wrap gap-5 text-xs text-slate-700 dark:text-slate-300">
                <label className="inline-flex items-center gap-2 cursor-pointer">
                  <input
                    type="checkbox"
                    checked={template.showGuideSection}
                    onChange={(e) =>
                      setTemplate((prev) => ({ ...prev, showGuideSection: e.target.checked }))
                    }
                    className="h-4 w-4 rounded border-slate-300 text-blue-600"
                  />
                  <span>{isZh ? '显示查验指南板块' : 'Show Verification Guide'}</span>
                </label>
                <label className="inline-flex items-center gap-2 cursor-pointer">
                  <input
                    type="checkbox"
                    checked={template.showStandardsSection}
                    onChange={(e) =>
                      setTemplate((prev) => ({ ...prev, showStandardsSection: e.target.checked }))
                    }
                    className="h-4 w-4 rounded border-slate-300 text-blue-600"
                  />
                  <span>{isZh ? '显示技术标准板块' : 'Show Technical Standards'}</span>
                </label>
                <label className="inline-flex items-center gap-2 cursor-pointer">
                  <input
                    type="checkbox"
                    checked={template.showFaqSection}
                    onChange={(e) =>
                      setTemplate((prev) => ({ ...prev, showFaqSection: e.target.checked }))
                    }
                    className="h-4 w-4 rounded border-slate-300 text-blue-600"
                  />
                  <span>{isZh ? '显示常见问题板块' : 'Show FAQ Section'}</span>
                </label>
              </div>
            </div>

            {/* Custom Brand FAQ Editor */}
            <div className="space-y-3 border-t border-slate-100 pt-5 dark:border-slate-800">
              <div className="flex items-center justify-between gap-2">
                <div>
                  <div className="text-xs font-medium text-slate-700 dark:text-slate-300">
                    {isZh ? '组织专属常见问题（可选，最多 8 条）' : 'Custom Organization FAQ (optional, max 8)'}
                  </div>
                  <p className="text-[11px] text-slate-500 dark:text-slate-400">
                    {isZh
                      ? '填写后将替代默认平台问答，展示您自己的售后与防伪说明。'
                      : 'When provided, these Q&A entries replace the default platform FAQ on your domain.'}
                  </p>
                </div>
                <button
                  type="button"
                  disabled={(template.customFaq?.length || 0) >= 8}
                  onClick={() =>
                    setTemplate((prev) => ({
                      ...prev,
                      customFaq: [...(prev.customFaq || []), { q: '', a: '' }],
                    }))
                  }
                  className="inline-flex items-center gap-1 rounded-lg border border-slate-300 bg-white px-2.5 py-1.5 text-xs font-medium text-slate-700 hover:bg-slate-50 disabled:opacity-40 dark:border-slate-700 dark:bg-slate-950 dark:text-slate-200"
                >
                  <Plus className="h-3.5 w-3.5" />
                  {isZh ? '新增问答' : 'Add FAQ'}
                </button>
              </div>

              {(template.customFaq || []).length > 0 && (
                <div className="space-y-3">
                  {(template.customFaq || []).map((item, idx) => (
                    <div
                      key={idx}
                      className="rounded-lg border border-slate-200 bg-slate-50/60 p-3.5 space-y-2 dark:border-slate-800 dark:bg-slate-950/60"
                    >
                      <div className="flex items-center justify-between gap-2">
                        <span className="text-[11px] font-semibold text-slate-500 dark:text-slate-400">
                          FAQ #{idx + 1}
                        </span>
                        <button
                          type="button"
                          aria-label={isZh ? '删除此问答' : 'Remove FAQ'}
                          onClick={() =>
                            setTemplate((prev) => ({
                              ...prev,
                              customFaq: (prev.customFaq || []).filter((_, i) => i !== idx),
                            }))
                          }
                          className="rounded p-1 text-slate-400 hover:bg-rose-50 hover:text-rose-600 dark:hover:bg-rose-950/40"
                        >
                          <Trash2 className="h-3.5 w-3.5" />
                        </button>
                      </div>
                      <input
                        type="text"
                        maxLength={160}
                        value={item.q}
                        onChange={(e) =>
                          setTemplate((prev) => ({
                            ...prev,
                            customFaq: (prev.customFaq || []).map((entry, i) =>
                              i === idx ? { ...entry, q: e.target.value } : entry
                            ),
                          }))
                        }
                        placeholder={isZh ? '问题标题，例如：如何核实授权医院或渠道？' : 'Question title'}
                        className="w-full rounded-lg border border-slate-300 bg-white px-3 py-1.5 text-xs dark:border-slate-700 dark:bg-slate-900 dark:text-slate-100"
                      />
                      <textarea
                        rows={2}
                        maxLength={600}
                        value={item.a}
                        onChange={(e) =>
                          setTemplate((prev) => ({
                            ...prev,
                            customFaq: (prev.customFaq || []).map((entry, i) =>
                              i === idx ? { ...entry, a: e.target.value } : entry
                            ),
                          }))
                        }
                        placeholder={isZh ? '详细解答说明…' : 'Answer details…'}
                        className="w-full rounded-lg border border-slate-300 bg-white px-3 py-1.5 text-xs dark:border-slate-700 dark:bg-slate-900 dark:text-slate-100"
                      />
                    </div>
                  ))}
                </div>
              )}
            </div>
          </form>
        </div>
      )}
    </div>
  );
}
