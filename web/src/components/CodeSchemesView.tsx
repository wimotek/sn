import React, { useCallback, useEffect, useMemo, useState } from 'react';
import { Boxes, ChevronLeft, ChevronRight, Plus, RefreshCw, Search, Trash2 } from 'lucide-react';
import type { CodeScheme, Language, Organization } from '../core/types';
import { useT } from '../i18n/translations';
import { apiFetch } from '../lib/api';
import { useToast } from './ToastProvider';

interface RegistryResponse {
  schemes: CodeScheme[];
  allSchemes?: CodeScheme[];
  organizations?: Organization[];
  orgID?: string;
  canManageAll?: boolean;
  canCreate?: boolean;
  minLength?: number;
  maxLength?: number;
}

type StatusFilter = 'all' | 'active' | 'disabled' | 'retired';

const PAGE_SIZES = [20, 50, 100];

/** Dedicated console page for the code-format registry. A settings form cannot
 *  hold hundreds of append-only rows; this page adds search, filters, paging,
 *  lifecycle actions and safe deletion (only formats that issued 0 codes). */
export function CodeSchemesView({ lang }: { lang: Language }) {
  const t = useT(lang);
  const toast = useToast();
  const L = (zh: string, en: string, ja: string) =>
    lang === 'zh-CN' ? zh : lang === 'ja-JP' ? ja : en;

  const [rows, setRows] = useState<CodeScheme[]>([]);
  const [orgs, setOrgs] = useState<Organization[]>([]);
  const [orgID, setOrgID] = useState('');
  const [canManageAll, setCanManageAll] = useState(false);
  const [canCreate, setCanCreate] = useState(false);
  const [minLength, setMinLength] = useState(8);
  const [maxLength, setMaxLength] = useState(20);
  const [loading, setLoading] = useState(true);
  const [busy, setBusy] = useState(false);
  const [confirmDeleteId, setConfirmDeleteId] = useState<string | null>(null);

  const [query, setQuery] = useState('');
  const [statusFilter, setStatusFilter] = useState<StatusFilter>('all');
  const [ownerFilter, setOwnerFilter] = useState('all');
  const [pageSize, setPageSize] = useState(20);
  const [page, setPage] = useState(1);

  const [draft, setDraft] = useState({ prefix: '', totalLength: 16 });

  const load = useCallback(async () => {
    setLoading(true);
    try {
      const res = await apiFetch<RegistryResponse>('/api/code-schemes');
      setRows(res.allSchemes ?? res.schemes ?? []);
      setOrgs(res.organizations ?? []);
      setOrgID(res.orgID ?? '');
      setCanManageAll(res.canManageAll ?? false);
      setCanCreate(res.canCreate ?? (res.canManageAll ?? false));
      setMinLength(res.minLength ?? 8);
      setMaxLength(res.maxLength ?? 20);
    } catch (err: any) {
      toast.error(err.message);
    } finally {
      setLoading(false);
    }
  }, [toast]);

  useEffect(() => {
    void load();
  }, [load]);

  // The new scheme's destination is decided by the server from the caller's
  // role: a super admin creates GLOBAL schemes only, an operator creates for
  // their own organization and the row is bound to their account. So the
  // create form has no owner picker — it just states where the new scheme
  // will land.
  const ownerLabel = canManageAll
    ? L('全局（对所有人生效）', 'Global (applies to everyone)', 'グローバル（全員に適用）')
    : L('本组织 · 自动绑定到你的账号', 'Own organization · bound to your account', '自社組織・あなたのアカウントに紐付け');

  const ownerName = (id?: string) =>
    id ? orgs.find((o) => o.id === id)?.name ?? id : L('全局', 'Global', 'グローバル');

  const stats = useMemo(
    () => ({
      total: rows.length,
      active: rows.filter((s) => s.status === 'active').length,
      disabled: rows.filter((s) => s.status === 'disabled').length,
      retired: rows.filter((s) => s.status === 'retired').length,
    }),
    [rows]
  );

  const filtered = useMemo(() => {
    const q = query.trim().toUpperCase();
    return rows.filter((s) => {
      if (statusFilter !== 'all' && s.status !== statusFilter) return false;
      if (ownerFilter === 'global' && s.ownerOrgId) return false;
      if (ownerFilter === 'org' && !s.ownerOrgId) return false;
      if (ownerFilter.startsWith('id:') && s.ownerOrgId !== ownerFilter.slice(3)) return false;
      if (!q) return true;
      return (
        s.prefix.toUpperCase().includes(q) ||
        s.id.toUpperCase().includes(q) ||
        (s.createdBy ?? '').toUpperCase().includes(q)
      );
    });
  }, [rows, query, statusFilter, ownerFilter]);

  const totalPages = Math.max(1, Math.ceil(filtered.length / pageSize));
  const safePage = Math.min(page, totalPages);
  const visible = filtered.slice((safePage - 1) * pageSize, safePage * pageSize);

  const createScheme = async () => {
    if (!draft.prefix.trim()) return;
    setBusy(true);
    try {
      await apiFetch('/api/code-schemes', {
        method: 'POST',
        body: {
          prefix: draft.prefix.trim(),
          totalLength: Number(draft.totalLength),
        },
      });
      setDraft({ prefix: '', totalLength: 16 });
      toast.success(L('码制已创建', 'Code scheme created', 'コード形式を作成しました'));
      await load();
    } catch (err: any) {
      toast.error(err.message);
    } finally {
      setBusy(false);
    }
  };

  const changeStatus = async (s: CodeScheme, status: 'active' | 'disabled' | 'retired') => {
    setBusy(true);
    try {
      await apiFetch(`/api/code-schemes/${encodeURIComponent(s.id)}`, {
        method: 'PATCH',
        body: { status },
      });
      toast.success(
        L(
          `码制 ${s.prefix} 状态已更新`,
          `Scheme ${s.prefix} status updated`,
          `形式 ${s.prefix} のステータスを更新しました`
        )
      );
      await load();
    } catch (err: any) {
      toast.error(err.message);
    } finally {
      setBusy(false);
    }
  };

  const deleteScheme = async (s: CodeScheme) => {
    setBusy(true);
    try {
      await apiFetch(`/api/code-schemes/${encodeURIComponent(s.id)}`, { method: 'DELETE' });
      setConfirmDeleteId(null);
      toast.success(L('未使用的码制已删除', 'Unused scheme deleted', '未使用の形式を削除しました'));
      await load();
    } catch (err: any) {
      const msg =
        err.message === 'code_scheme_in_use'
          ? L('该码制已发出防伪码，只能禁用、不能删除', 'This scheme issued codes: disable it instead of deleting', '発行済みのため削除できません。無効化してください')
          : err.message;
      toast.error(msg);
    } finally {
      setBusy(false);
    }
  };

  const statusBadge = (status: CodeScheme['status']) => {
    const cls =
      status === 'active'
        ? 'bg-emerald-100 text-emerald-800 dark:bg-emerald-950/60 dark:text-emerald-300'
        : status === 'disabled'
          ? 'bg-amber-100 text-amber-800 dark:bg-amber-950/60 dark:text-amber-300'
          : 'bg-slate-100 text-slate-600 dark:bg-slate-800 dark:text-slate-400';
    const label =
      status === 'active'
        ? L('生效中', 'Active', '有効')
        : status === 'disabled'
          ? L('已禁用', 'Disabled', '無効')
          : L('已淘汰', 'Retired', '廃止');
    return <span className={`rounded px-2 py-0.5 text-[10px] font-medium ${cls}`}>{label}</span>;
  };

  return (
    <div className="space-y-6">
      <div className="flex flex-wrap items-center justify-between gap-3">
        <div>
          <h1 className="flex items-center gap-2 text-lg font-semibold text-slate-900 dark:text-slate-100">
            <Boxes className="h-5 w-5 text-blue-600 dark:text-blue-400" />
            {t('navSchemes')}
          </h1>
          <p className="mt-1 text-xs leading-relaxed text-slate-500 dark:text-slate-400">
            {L(
              '管理全部码制：前缀 1–4 位（Crockford Base32，排除 I/L/O/U），总长 8–20 位。禁用 / 淘汰只停止生成新码，历史码始终可验；仅从未发码的码制可删除。',
              'Manage every code format: 1–4 char Crockford Base32 prefix (no I/L/O/U), total length 8–20. Disabling/retiring only stops new codes; issued codes stay verifiable. Only formats with 0 issued codes can be deleted.',
              '全コード形式を管理します。無効化・廃止は新規発行のみ停止し、発行済みコードは常に検証可能です。未使用の形式のみ削除できます。'
            )}
          </p>
        </div>
        <button
          type="button"
          onClick={() => void load()}
          disabled={loading}
          className="inline-flex items-center gap-2 rounded-lg border border-slate-300 bg-white px-3 py-2 text-xs font-medium text-slate-700 hover:bg-slate-50 disabled:opacity-50 dark:border-slate-700 dark:bg-slate-900 dark:text-slate-300"
        >
          <RefreshCw className="h-3.5 w-3.5" />
          {L('刷新', 'Refresh', '更新')}
        </button>
      </div>

      <div className="grid gap-3 sm:grid-cols-4">
        {[
          { id: 'scheme-stat-total', label: L('已登记', 'Registered', '登録済み'), value: stats.total },
          { id: 'scheme-stat-active', label: L('生效中', 'Active', '有効'), value: stats.active },
          { id: 'scheme-stat-disabled', label: L('已禁用', 'Disabled', '無効'), value: stats.disabled },
          { id: 'scheme-stat-retired', label: L('已淘汰', 'Retired', '廃止'), value: stats.retired },
        ].map((x) => (
          <div key={x.id} className="rounded-xl border border-slate-200 bg-white px-4 py-3 dark:border-slate-800 dark:bg-slate-900">
            <div className="text-[11px] text-slate-500 dark:text-slate-400">{x.label}</div>
            <div id={x.id} className="mt-1 font-mono text-xl font-semibold text-slate-900 dark:text-slate-100">
              {x.value}
            </div>
          </div>
        ))}
      </div>

      <section className="space-y-4 rounded-xl border border-slate-200 bg-white p-5 dark:border-slate-800 dark:bg-slate-900">
        <h2 className="text-sm font-semibold text-slate-900 dark:text-slate-100">
          {L('新建码制', 'Create a scheme', '新しい形式を作成')}
        </h2>
        {canCreate ? (
          <>
            <div className="flex flex-wrap items-end gap-3">
              <div className="space-y-1">
                <label htmlFor="scheme-prefix" className="block text-xs font-medium text-slate-700 dark:text-slate-300">
                  {L('前缀', 'Prefix', 'プレフィックス')}
                </label>
                <input
                  id="scheme-prefix"
                  type="text"
                  maxLength={4}
                  placeholder={L('如 SN / WX', 'e.g. SN / WX', '例: SN / WX')}
                  value={draft.prefix}
                  onChange={(e) => setDraft({ ...draft, prefix: e.target.value.toUpperCase() })}
                  className="ergo-input block w-32 rounded-lg border border-slate-300 bg-white px-3 py-2 font-mono text-sm uppercase dark:border-slate-700 dark:bg-slate-950 dark:text-slate-100"
                />
              </div>
              <div className="space-y-1">
                <label htmlFor="scheme-length" className="block text-xs font-medium text-slate-700 dark:text-slate-300">
                  {L('总长度', 'Total length', '総桁数')} ({minLength}–{maxLength})
                </label>
                <input
                  id="scheme-length"
                  type="number"
                  min={minLength}
                  max={maxLength}
                  value={draft.totalLength}
                  onChange={(e) => setDraft({ ...draft, totalLength: Number(e.target.value) })}
                  className="ergo-input block w-32 rounded-lg border border-slate-300 bg-white px-3 py-2 font-mono text-sm dark:border-slate-700 dark:bg-slate-950 dark:text-slate-100"
                />
              </div>
              <div className="space-y-1">
                <span className="block text-xs font-medium text-slate-700 dark:text-slate-300">
                  {L('归属', 'Owner', '所有者')}
                </span>
                <span
                  id="scheme-owner"
                  className="block w-56 truncate rounded-lg border border-slate-200 bg-slate-50 px-3 py-2 text-xs text-slate-500 dark:border-slate-700 dark:bg-slate-800/50 dark:text-slate-400"
                  title={ownerLabel}
                >
                  {ownerLabel}
                </span>
              </div>
              <button
                id="scheme-create"
                type="button"
                onClick={() => void createScheme()}
                disabled={busy || !draft.prefix.trim()}
                className="inline-flex items-center gap-2 rounded-lg bg-blue-700 px-4 py-2 text-xs font-medium text-white hover:bg-blue-800 disabled:opacity-50 dark:bg-blue-600 dark:hover:bg-blue-500"
              >
                <Plus className="h-3.5 w-3.5" />
                {stats.total === 0
                  ? L('创建首条码制', 'Create first scheme', '最初の形式を作成')
                  : L('新建码制', 'Create scheme', '形式を作成')}
              </button>
            </div>
            <p className="text-[11px] leading-relaxed text-slate-500 dark:text-slate-400">
              {canManageAll
                ? L(
                    '你作为超级管理员只创建全局码制（对所有人生效）；各组织的私有码制由该组织成员自行创建，但你可管理全部。',
                    'As a super admin you create GLOBAL schemes (they apply to everyone); organization members create their own organization schemes, but you can manage all of them.',
                    'スーパー管理者として作成できるのはグローバル形式（全員に適用）のみ。各組織の形式は該当メンバーが作成しますが、すべて管理できます。'
                  )
                : L(
                    '你只能为本组织创建码制，新码制会自动绑定到你的账号：同组织其它成员看不到也用它生码，只有你能管理。全局码制由超级管理员创建。',
                    'You can only create schemes for your own organization, and each new one is bound to your account: other members of the organization cannot see it or generate under it — only you can manage it. Global schemes are created by a super admin.',
                    '作成できるのは自組織の形式のみで、新規形式はあなたのアカウントに自動紐付けられます。同組織の他のメンバーは閲覧・生成できず、管理もあなたのみ可能です。グローバル形式はスーパー管理者が作成します。'
                  )}
            </p>
          </>
        ) : (
          <p className="rounded-lg border border-slate-200 bg-slate-50 px-4 py-3 text-xs leading-relaxed text-slate-500 dark:border-slate-700 dark:bg-slate-800/40 dark:text-slate-400">
            {L(
              '你的角色没有创建码制的权限（需要 operator 或更高）。可在下方查看你有权使用的码制。',
              'Your role cannot create schemes (operator or higher required). You can review the schemes you are allowed to use below.',
              'あなたのロールには形式作成権限がありません（operator 以上が必要）。下方で利用可能な形式を確認できます。'
            )}
          </p>
        )}
      </section>

      <section className="space-y-4 rounded-xl border border-slate-200 bg-white p-5 dark:border-slate-800 dark:bg-slate-900">
        <div className="flex flex-wrap items-end gap-3">
          <div className="min-w-[200px] flex-1 space-y-1">
            <label htmlFor="scheme-search" className="block text-xs font-medium text-slate-700 dark:text-slate-300">
              {L('搜索', 'Search', '検索')}
            </label>
            <div className="relative">
              <Search className="pointer-events-none absolute left-2.5 top-2.5 h-3.5 w-3.5 text-slate-400" />
              <input
                id="scheme-search"
                type="text"
                value={query}
                onChange={(e) => {
                  setQuery(e.target.value);
                  setPage(1);
                }}
                placeholder={L('前缀 / ID / 创建人', 'Prefix / ID / creator', 'プレフィックス / ID / 作成者')}
                className="ergo-input block w-full rounded-lg border border-slate-300 bg-white py-2 pl-8 pr-3 text-sm dark:border-slate-700 dark:bg-slate-950 dark:text-slate-100"
              />
            </div>
          </div>
          <div className="space-y-1">
            <label htmlFor="scheme-filter-status" className="block text-xs font-medium text-slate-700 dark:text-slate-300">
              {L('状态', 'Status', 'ステータス')}
            </label>
            <select
              id="scheme-filter-status"
              value={statusFilter}
              onChange={(e) => {
                setStatusFilter(e.target.value as StatusFilter);
                setPage(1);
              }}
              className="ergo-input block w-36 rounded-lg border border-slate-300 bg-white px-3 py-2 text-sm dark:border-slate-700 dark:bg-slate-950 dark:text-slate-100"
            >
              <option value="all">{L('全部', 'All', 'すべて')}</option>
              <option value="active">{L('生效中', 'Active', '有効')}</option>
              <option value="disabled">{L('已禁用', 'Disabled', '無効')}</option>
              <option value="retired">{L('已淘汰', 'Retired', '廃止')}</option>
            </select>
          </div>
          <div className="space-y-1">
            <label htmlFor="scheme-filter-owner" className="block text-xs font-medium text-slate-700 dark:text-slate-300">
              {L('归属', 'Owner', '所有者')}
            </label>
            <select
              id="scheme-filter-owner"
              value={ownerFilter}
              onChange={(e) => {
                setOwnerFilter(e.target.value);
                setPage(1);
              }}
              className="ergo-input block w-44 rounded-lg border border-slate-300 bg-white px-3 py-2 text-sm dark:border-slate-700 dark:bg-slate-950 dark:text-slate-100"
            >
              <option value="all">{L('全部', 'All', 'すべて')}</option>
              <option value="global">{L('全局', 'Global', 'グローバル')}</option>
              <option value="org">{L('任意组织', 'Any organization', '任意の組織')}</option>
              {orgs.map((o) => (
                <option key={o.id} value={`id:${o.id}`}>
                  {o.name}
                </option>
              ))}
            </select>
          </div>
          <div className="space-y-1">
            <label htmlFor="scheme-page-size" className="block text-xs font-medium text-slate-700 dark:text-slate-300">
              {L('每页', 'Per page', '表示件数')}
            </label>
            <select
              id="scheme-page-size"
              value={pageSize}
              onChange={(e) => {
                setPageSize(Number(e.target.value));
                setPage(1);
              }}
              className="ergo-input block w-24 rounded-lg border border-slate-300 bg-white px-3 py-2 text-sm dark:border-slate-700 dark:bg-slate-950 dark:text-slate-100"
            >
              {PAGE_SIZES.map((n) => (
                <option key={n} value={n}>
                  {n}
                </option>
              ))}
            </select>
          </div>
        </div>

        <div className="flex flex-wrap items-center justify-between gap-2 text-xs text-slate-500 dark:text-slate-400">
          <span id="scheme-result-count">
            {L('共', 'Total', '合計')} {filtered.length} {L('条', 'rows', '件')}
            {filtered.length !== rows.length ? ` / ${rows.length}` : ''}
          </span>
          <div className="flex items-center gap-2">
            <button
              id="scheme-prev"
              type="button"
              disabled={safePage <= 1}
              onClick={() => setPage((p) => Math.max(1, p - 1))}
              className="inline-flex items-center gap-1 rounded-lg border border-slate-300 px-2.5 py-1.5 disabled:opacity-40 dark:border-slate-700"
            >
              <ChevronLeft className="h-3.5 w-3.5" />
              {L('上一页', 'Prev', '前へ')}
            </button>
            <span id="scheme-page-info">
              {safePage} / {totalPages}
            </span>
            <button
              id="scheme-next"
              type="button"
              disabled={safePage >= totalPages}
              onClick={() => setPage((p) => p + 1)}
              className="inline-flex items-center gap-1 rounded-lg border border-slate-300 px-2.5 py-1.5 disabled:opacity-40 dark:border-slate-700"
            >
              {L('下一页', 'Next', '次へ')}
              <ChevronRight className="h-3.5 w-3.5" />
            </button>
          </div>
        </div>

        {loading ? (
          <div className="py-10 text-center text-sm text-slate-500">{t('loading')}</div>
        ) : rows.length === 0 ? (
          <div className="rounded-lg border border-amber-200 bg-amber-50 px-4 py-6 text-center text-xs leading-relaxed text-amber-800 dark:border-amber-900/60 dark:bg-amber-950/40 dark:text-amber-300">
            {L(
              '尚未配置码制：生成防伪码与批量导入会被拒绝（409）。请在上方创建首条码制。',
              'No code format configured: generation and batch import are rejected (409). Create the first scheme above.',
              'コード形式が未設定です。コード生成と一括インポートは拒否されます。上で最初の形式を作成してください。'
            )}
          </div>
        ) : visible.length === 0 ? (
          <div className="py-10 text-center text-sm text-slate-500">
            {L('没有符合条件的码制', 'No schemes match the filters', '条件に一致する形式がありません')}
          </div>
        ) : (
          <div className="overflow-x-auto rounded-lg border border-slate-200 dark:border-slate-700">
            <table className="w-full text-left text-xs">
              <thead className="bg-slate-50 text-slate-500 dark:bg-slate-800/60 dark:text-slate-400">
                <tr>
                  <th className="px-3 py-2 font-medium">ID</th>
                  <th className="px-3 py-2 font-medium">{L('前缀', 'Prefix', 'プレフィックス')}</th>
                  <th className="px-3 py-2 font-medium">{L('总长度', 'Length', '桁数')}</th>
                  <th className="px-3 py-2 font-medium">{L('状态', 'Status', 'ステータス')}</th>
                  <th className="px-3 py-2 font-medium">{L('归属', 'Owner', '所有者')}</th>
                  <th className="px-3 py-2 font-medium">{L('已发码', 'Issued', '発行数')}</th>
                  <th className="px-3 py-2 font-medium">{L('创建人', 'Creator', '作成者')}</th>
                  <th className="px-3 py-2 font-medium">{L('创建时间', 'Created', '作成日時')}</th>
                  <th className="px-3 py-2 font-medium">{L('操作', 'Actions', '操作')}</th>
                </tr>
              </thead>
              <tbody className="divide-y divide-slate-100 dark:divide-slate-800">
                {visible.map((s) => {
                  const canManage = s.canManage ?? canManageAll;
                  const issued = s.issuedCount ?? 0;
                  const canDelete = canManage && issued === 0;
                  const isPrivate = !!s.ownerOrgId && !!s.ownerUserId;
                  return (
                    <tr key={s.id} data-scheme-id={s.id}>
                      <td className="px-3 py-2 font-mono text-slate-500 dark:text-slate-400">{s.id}</td>
                      <td className="px-3 py-2 font-mono font-semibold text-slate-900 dark:text-slate-100">
                        {s.prefix}
                      </td>
                      <td className="px-3 py-2 font-mono tabular-nums text-slate-600 dark:text-slate-300">
                        {s.totalLength}
                      </td>
                      <td className="px-3 py-2">{statusBadge(s.status)}</td>
                      <td className="px-3 py-2">
                        <span className="inline-flex flex-col gap-0.5">
                          <span className="rounded bg-slate-100 px-2 py-0.5 text-[10px] font-medium text-slate-700 dark:bg-slate-800 dark:text-slate-300">
                            {ownerName(s.ownerOrgId)}
                          </span>
                          {isPrivate && (
                            <span
                              className="rounded bg-indigo-50 px-2 py-0.5 text-[10px] font-medium text-indigo-700 dark:bg-indigo-950/50 dark:text-indigo-300"
                              title={L('私有：仅创建者可见可用', 'Private: visible to creator only', 'プライベート：作成者のみ')}
                            >
                              {L(`私有 · ${s.ownerUserId}`, `Private · ${s.ownerUserId}`, `プライベート · ${s.ownerUserId}`)}
                            </span>
                          )}
                          {!isPrivate && !s.ownerOrgId && (
                            <span className="rounded bg-emerald-50 px-2 py-0.5 text-[10px] font-medium text-emerald-700 dark:bg-emerald-950/40 dark:text-emerald-300">
                              {L('全员可用', 'Everyone', '全員利用可')}
                            </span>
                          )}
                          {!isPrivate && s.ownerOrgId && (
                            <span className="rounded bg-sky-50 px-2 py-0.5 text-[10px] font-medium text-sky-700 dark:bg-sky-950/40 dark:text-sky-300">
                              {L('组织内公共', 'Org shared', '組織共有')}
                            </span>
                          )}
                        </span>
                      </td>
                      <td className="px-3 py-2 font-mono tabular-nums" data-issued-count={issued}>
                        {issued}
                      </td>
                      <td className="px-3 py-2 text-slate-500 dark:text-slate-400">{s.createdBy || '-'}</td>
                      <td className="px-3 py-2 text-slate-400">
                        {s.createdAt ? new Date(s.createdAt).toLocaleString() : '-'}
                      </td>
                      <td className="px-3 py-2">
                        <div className="flex flex-wrap items-center gap-1.5">
                          {s.status !== 'active' && s.status !== 'retired' && (
                            <button
                              type="button"
                              data-action="enable"
                              disabled={busy || !canManage}
                              onClick={() => void changeStatus(s, 'active')}
                              className="rounded border border-emerald-300 px-2 py-1 text-[10px] font-medium text-emerald-700 hover:bg-emerald-50 disabled:opacity-40 dark:border-emerald-800 dark:text-emerald-300"
                            >
                              {L('启用', 'Enable', '有効化')}
                            </button>
                          )}
                          {s.status === 'active' && (
                            <button
                              type="button"
                              data-action="disable"
                              disabled={busy || !canManage}
                              onClick={() => void changeStatus(s, 'disabled')}
                              className="rounded border border-amber-300 px-2 py-1 text-[10px] font-medium text-amber-700 hover:bg-amber-50 disabled:opacity-40 dark:border-amber-800 dark:text-amber-300"
                            >
                              {L('禁用', 'Disable', '無効化')}
                            </button>
                          )}
                          {s.status !== 'retired' && (
                            <button
                              type="button"
                              data-action="retire"
                              disabled={busy || !canManage}
                              onClick={() => void changeStatus(s, 'retired')}
                              className="rounded border border-slate-300 px-2 py-1 text-[10px] font-medium text-slate-600 hover:bg-slate-50 disabled:opacity-40 dark:border-slate-700 dark:text-slate-300"
                            >
                              {L('淘汰', 'Retire', '廃止')}
                            </button>
                          )}
                          {confirmDeleteId === s.id ? (
                            <>
                              <button
                                type="button"
                                data-action="confirm-delete"
                                disabled={busy}
                                onClick={() => void deleteScheme(s)}
                                className="rounded bg-rose-600 px-2 py-1 text-[10px] font-medium text-white hover:bg-rose-700 disabled:opacity-40"
                              >
                                {L('确认删除', 'Confirm delete', '削除を確定')}
                              </button>
                              <button
                                type="button"
                                data-action="cancel-delete"
                                onClick={() => setConfirmDeleteId(null)}
                                className="rounded border border-slate-300 px-2 py-1 text-[10px] font-medium text-slate-600 dark:border-slate-700 dark:text-slate-300"
                              >
                                {L('取消', 'Cancel', 'キャンセル')}
                              </button>
                            </>
                          ) : (
                            <button
                              type="button"
                              data-action="delete"
                              disabled={!canDelete}
                              title={
                                !canManage
                                  ? L('你没有该码制的管理权限', 'You cannot manage this scheme', 'この形式の管理権限がありません')
                                  : issued > 0
                                    ? L('已发码，只能禁用不能删除', 'Issued codes: disable instead of deleting', '発行済みのため無効化のみ')
                                    : L('删除未使用的码制', 'Delete unused scheme', '未使用の形式を削除')
                              }
                              onClick={() => setConfirmDeleteId(s.id)}
                              className="inline-flex items-center gap-1 rounded border border-rose-300 px-2 py-1 text-[10px] font-medium text-rose-700 hover:bg-rose-50 disabled:opacity-40 dark:border-rose-800 dark:text-rose-300"
                            >
                              <Trash2 className="h-3 w-3" />
                              {L('删除', 'Delete', '削除')}
                            </button>
                          )}
                        </div>
                      </td>
                    </tr>
                  );
                })}
              </tbody>
            </table>
          </div>
        )}
      </section>
    </div>
  );
}
