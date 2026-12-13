import React, { useCallback, useEffect, useState } from 'react';
import { Boxes, History, Plus, Trash2, X } from 'lucide-react';
import { canDeleteSku } from '../core/masterDataRules';
import type { Language, SKU } from '../core/types';
import { ApiError, apiFetch } from '../lib/api';
import { useToast } from './ToastProvider';

interface SkusViewProps {
  lang: Language;
  canManage?: boolean;
  onOpenHistory?: (type: 'sku', id: string, name: string) => void;
}

interface Copy {
  title: string;
  subtitle: string;
  add: string;
  skuCode: string;
  gtin: string;
  productName: string;
  brand: string;
  spec: string;
  category: string;
  note: string;
  version: string;
  status: string;
  refs: string;
  action: string;
  active: string;
  suspended: string;
  retired: string;
  create: string;
  cancel: string;
  saving: string;
  empty: string;
  loadFailed: string;
  saveFailed: string;
  created: string;
  updated: string;
  confirmRetire: string;
  confirmRetireImpact: string;
  inUse: string;
  forced: string;
  immutableHint: string;
  history: string;
  refresh: string;
  deleteBtn: string;
  confirmDeleteBtn: string;
  deleted: string;
}

const TEXT: Record<string, Copy> = {
  'zh-CN': {
    title: 'SKU 级产品主数据',
    subtitle: '产品身份的唯一权威来源：批次强引用一个 SKU 版本并快照产品字段，单码继承快照。',
    add: '新增 SKU',
    skuCode: 'SKU 编码',
    gtin: 'GS1 GTIN（选填）',
    productName: '产品名称',
    brand: '品牌',
    spec: '规格',
    category: '分类',
    note: '备注',
    version: '版本',
    status: '状态',
    refs: '引用（批次 / 码）',
    action: '操作',
    active: '生效中',
    suspended: '已暂停',
    retired: '已停用',
    create: '保存',
    cancel: '取消',
    saving: '提交中…',
    empty: '暂无 SKU：创建首条后即可生成防伪批次',
    loadFailed: '加载 SKU 失败',
    saveFailed: '操作失败',
    created: 'SKU 已创建',
    updated: 'SKU 状态已更新',
    confirmRetire: '停用后该 SKU 不能再用于新建批次，已绑定的批次与码保留历史快照。确认停用？',
    confirmRetireImpact: '该 SKU 仍被 {batches} 个批次、{codes} 枚码引用。停用后不能新建批次，历史码继续可验。确认强制停用？',
    inUse: 'SKU 仍被批次或码引用，请刷新后重试',
    forced: '已强制停用，影响面已写入审计日志',
    immutableHint: 'SKU 编码 / GTIN / 产品名 / 品牌不可原地修改：变更请新建同名 SKU，版本号自动递增，旧版本自动停用；规格、分类、备注可直接编辑。',
    history: '历史',
    refresh: '刷新',
    deleteBtn: '删除',
    confirmDeleteBtn: '确认删除',
    deleted: '空 SKU 记录已删除',
  },
  'en-US': {
    title: 'SKU product master',
    subtitle: 'Single source of product identity: a batch references one SKU version and snapshots its fields.',
    add: 'New SKU',
    skuCode: 'SKU code',
    gtin: 'GS1 GTIN (optional)',
    productName: 'Product name',
    brand: 'Brand',
    spec: 'Spec',
    category: 'Category',
    note: 'Note',
    version: 'Version',
    status: 'Status',
    refs: 'Refs (batches / codes)',
    action: 'Actions',
    active: 'Active',
    suspended: 'Suspended',
    retired: 'Retired',
    create: 'Save',
    cancel: 'Cancel',
    saving: 'Saving…',
    empty: 'No SKU yet — create the first one before generating a batch',
    loadFailed: 'Failed to load SKUs',
    saveFailed: 'Operation failed',
    created: 'SKU created',
    updated: 'SKU status updated',
    confirmRetire: 'A retired SKU cannot be used for new batches; existing batches and codes keep their snapshot. Continue?',
    confirmRetireImpact: 'This SKU is still referenced by {batches} batches and {codes} codes. Historical codes stay verifiable. Force retire?',
    inUse: 'SKU is still referenced; refresh and retry',
    forced: 'Force-retired; impact written to the audit log',
    immutableHint: 'SKU code / GTIN / product name / brand are immutable: create a new version of the same SKU code instead. Spec, category and note can be edited in place.',
    history: 'History',
    refresh: 'Refresh',
    deleteBtn: 'Delete',
    confirmDeleteBtn: 'Confirm',
    deleted: 'Unused SKU deleted',
  },
  'ja-JP': {
    title: 'SKU 製品マスタ',
    subtitle: '製品 identity の唯一の正本です。ロットは SKU バージョンを参照し、製品項目をスナップショットします。',
    add: 'SKU を追加',
    skuCode: 'SKU コード',
    gtin: 'GS1 GTIN（任意）',
    productName: '製品名',
    brand: 'ブランド',
    spec: '仕様',
    category: 'カテゴリ',
    note: '備考',
    version: 'バージョン',
    status: 'ステータス',
    refs: '参照（ロット / コード）',
    action: '操作',
    active: '有効',
    suspended: '一時停止',
    retired: '廃止',
    create: '保存',
    cancel: 'キャンセル',
    saving: '送信中…',
    empty: 'SKU がありません。最初の 1 件を作成してください',
    loadFailed: 'SKU の読み込みに失敗',
    saveFailed: '操作に失敗',
    created: 'SKU を作成しました',
    updated: 'SKU ステータスを更新しました',
    confirmRetire: '廃止すると新しいロットには使用できません。既存ロットとコードは履歴を保持します。続けますか？',
    confirmRetireImpact: 'この SKU は {batches} ロット / {codes} コードから参照されています。強制廃止しますか？',
    inUse: 'SKU はまだ参照されています。更新して再試行してください',
    forced: '強制廃止しました。影響範囲は監査ログに記録されます',
    immutableHint: 'SKU コード / GTIN / 製品名 / ブランドは直接編集できません。同一コードで新バージョンを作成してください。仕様・カテゴリ・備考は編集可能です。',
    history: '履歴',
    refresh: '更新',
    deleteBtn: '削除',
    confirmDeleteBtn: '削除確定',
    deleted: '未使用の SKU を削除しました',
  },
};

const EMPTY_DRAFT = { skuCode: '', gtin: '', productName: '', brand: '', spec: '', category: '', note: '' };

export function SkusView({ lang, canManage = true, onOpenHistory }: SkusViewProps) {
  const c = TEXT[lang] ?? TEXT['zh-CN'];
  const toast = useToast();
  const [skus, setSkus] = useState<SKU[]>([]);
  const [loading, setLoading] = useState(true);
  const [showForm, setShowForm] = useState(false);
  const [draft, setDraft] = useState(EMPTY_DRAFT);
  const [saving, setSaving] = useState(false);
  const [busyId, setBusyId] = useState<string | null>(null);
  const [confirmDeleteId, setConfirmDeleteId] = useState<string | null>(null);

  const load = useCallback(async () => {
    setLoading(true);
    try {
      const res = await apiFetch<{ skus: SKU[] }>('/api/reference/skus');
      setSkus(Array.isArray(res?.skus) ? res.skus : []);
    } catch (err) {
      toast.error(err instanceof Error ? err.message : c.loadFailed);
    } finally {
      setLoading(false);
    }
  }, [toast, c.loadFailed]);

  useEffect(() => {
    void load();
  }, [load]);

  const submit = async (e: React.FormEvent) => {
    e.preventDefault();
    setSaving(true);
    try {
      await apiFetch<{ sku: SKU }>('/api/reference/skus', {
        method: 'POST',
        body: {
          skuCode: draft.skuCode.trim().toUpperCase(),
          gtin: draft.gtin.trim(),
          productName: draft.productName.trim(),
          brand: draft.brand.trim(),
          spec: draft.spec.trim(),
          category: draft.category.trim(),
          note: draft.note.trim(),
        },
      });
      toast.success(c.created);
      setShowForm(false);
      setDraft(EMPTY_DRAFT);
      await load();
    } catch (err) {
      toast.error(err instanceof Error ? err.message : c.saveFailed);
    } finally {
      setSaving(false);
    }
  };

  const toggle = async (sku: SKU) => {
    const next = sku.status === 'active' ? 'retired' : 'active';
    let force = false;
    if (next === 'retired') {
      const batches = sku.batchRefs ?? 0;
      const codes = sku.codeRefs ?? 0;
      if (batches > 0 || codes > 0) {
        const message = c.confirmRetireImpact
          .replace('{batches}', String(batches))
          .replace('{codes}', String(codes));
        if (!window.confirm(message)) return;
        force = true;
      } else if (!window.confirm(c.confirmRetire)) {
        return;
      }
    }
    setBusyId(sku.id);
    try {
      await apiFetch(`/api/reference/skus/${encodeURIComponent(sku.id)}`, {
        method: 'PATCH',
        body: { status: next, ...(force ? { force: true } : {}) },
      });
      toast.success(force ? c.forced : c.updated);
      await load();
    } catch (err) {
      if (err instanceof ApiError && err.status === 409) {
        toast.error(c.inUse);
      } else {
        toast.error(err instanceof Error ? err.message : c.saveFailed);
      }
    } finally {
      setBusyId(null);
    }
  };

  const deleteSku = async (sku: SKU) => {
    setBusyId(sku.id);
    try {
      await apiFetch(`/api/reference/skus/${encodeURIComponent(sku.id)}`, {
        method: 'DELETE',
      });
      setConfirmDeleteId(null);
      toast.success(c.deleted);
      await load();
    } catch (err) {
      toast.error(err instanceof Error ? err.message : c.saveFailed);
    } finally {
      setBusyId(null);
    }
  };

  const statusLabel = (status: string) =>
    status === 'active' ? c.active : status === 'suspended' ? c.suspended : c.retired;

  const inputClass =
    'ergo-input block w-full rounded-lg border border-slate-300 bg-white px-3 py-2 text-xs text-slate-900 focus:border-blue-600 focus:outline-none dark:border-slate-700 dark:bg-slate-950 dark:text-slate-100';
  const labelClass = 'mb-1 block text-[11px] font-medium text-slate-500 dark:text-slate-400';

  return (
    <div className="space-y-4">
      <div className="flex flex-wrap items-start justify-between gap-3">
        <div>
          <h2 className="flex items-center gap-2 text-sm font-semibold text-slate-900 dark:text-slate-100">
            <Boxes className="h-4 w-4" />
            {c.title}
          </h2>
          <p className="mt-1 text-xs text-slate-500 dark:text-slate-400">{c.subtitle}</p>
        </div>
        <div className="flex items-center gap-2">
          <button
            type="button"
            onClick={() => void load()}
            className="rounded-lg border border-slate-300 px-3 py-2 text-xs font-medium text-slate-700 hover:bg-slate-50 dark:border-slate-700 dark:text-slate-200"
          >
            {c.refresh}
          </button>
          {canManage && (
            <button
              type="button"
              onClick={() => setShowForm((v) => !v)}
              className="inline-flex items-center gap-1.5 rounded-lg border border-slate-300 px-3 py-2 text-xs font-medium text-slate-700 hover:bg-slate-50 dark:border-slate-700 dark:text-slate-200"
            >
              {showForm ? <X className="h-3.5 w-3.5" /> : <Plus className="h-3.5 w-3.5" />}
              {showForm ? c.cancel : c.add}
            </button>
          )}
        </div>
      </div>

      {showForm && (
        <form onSubmit={submit} className="space-y-3 rounded-xl border border-slate-200 bg-slate-50/60 p-4 dark:border-slate-800 dark:bg-slate-900/60">
          <div className="grid grid-cols-2 gap-3 lg:grid-cols-4">
            <div>
              <label className={labelClass}>{c.skuCode} *</label>
              <input
                required
                value={draft.skuCode}
                onChange={(e) => setDraft({ ...draft, skuCode: e.target.value.toUpperCase() })}
                placeholder="SN-PRO-01"
                className={`${inputClass} font-mono`}
              />
            </div>
            <div>
              <label className={labelClass}>{c.gtin}</label>
              <input
                value={draft.gtin}
                onChange={(e) => setDraft({ ...draft, gtin: e.target.value })}
                placeholder="06971234567892（无 GS1 编码留空 = 内部标识）"
                className={`${inputClass} font-mono`}
              />
            </div>
            <div>
              <label className={labelClass}>{c.productName} *</label>
              <input
                required
                value={draft.productName}
                onChange={(e) => setDraft({ ...draft, productName: e.target.value })}
                className={inputClass}
              />
            </div>
            <div>
              <label className={labelClass}>{c.brand}</label>
              <input
                value={draft.brand}
                onChange={(e) => setDraft({ ...draft, brand: e.target.value })}
                className={inputClass}
              />
            </div>
            <div>
              <label className={labelClass}>{c.spec}</label>
              <input
                value={draft.spec}
                onChange={(e) => setDraft({ ...draft, spec: e.target.value })}
                className={inputClass}
              />
            </div>
            <div>
              <label className={labelClass}>{c.category}</label>
              <input
                value={draft.category}
                onChange={(e) => setDraft({ ...draft, category: e.target.value })}
                className={inputClass}
              />
            </div>
            <div className="col-span-2">
              <label className={labelClass}>{c.note}</label>
              <input
                value={draft.note}
                onChange={(e) => setDraft({ ...draft, note: e.target.value })}
                className={inputClass}
              />
            </div>
          </div>
          <div className="flex items-center gap-2">
            <button
              type="submit"
              disabled={saving}
              className="rounded-lg bg-blue-700 px-4 py-2 text-xs font-medium text-white hover:bg-blue-800 disabled:opacity-50 dark:bg-blue-600"
            >
              {saving ? c.saving : c.create}
            </button>
            <button
              type="button"
              onClick={() => setShowForm(false)}
              className="rounded-lg border border-slate-300 px-3 py-2 text-xs font-medium text-slate-700 hover:bg-slate-50 dark:border-slate-700 dark:text-slate-200"
            >
              {c.cancel}
            </button>
          </div>
        </form>
      )}

      <div className="overflow-hidden rounded-xl border border-slate-200 bg-white dark:border-slate-800 dark:bg-slate-900">
        {loading ? (
          <div className="px-5 py-10 text-center text-xs text-slate-500 dark:text-slate-400">...</div>
        ) : (
          <div className="overflow-x-auto">
            <table className="w-full text-left text-xs">
              <thead>
                <tr className="border-b border-slate-100 bg-slate-50/70 text-slate-500 dark:border-slate-800 dark:bg-slate-900/60 dark:text-slate-400">
                  <th className="px-4 py-2.5 font-medium whitespace-nowrap">{c.skuCode}</th>
                  <th className="px-3 py-2.5 font-medium whitespace-nowrap">{c.productName}</th>
                  <th className="px-3 py-2.5 font-medium whitespace-nowrap">{c.brand}</th>
                  <th className="px-3 py-2.5 font-medium whitespace-nowrap">{c.gtin}</th>
                  <th className="px-3 py-2.5 font-medium whitespace-nowrap">{c.version}</th>
                  <th className="px-3 py-2.5 font-medium text-right whitespace-nowrap">{c.refs}</th>
                  <th className="px-3 py-2.5 font-medium whitespace-nowrap">{c.status}</th>
                  <th className="px-4 py-2.5 text-right font-medium whitespace-nowrap">{c.action}</th>
                </tr>
              </thead>
              <tbody>
                {skus.length === 0 && (
                  <tr>
                    <td colSpan={8} className="px-5 py-10 text-center text-slate-500 dark:text-slate-400">
                      {c.empty}
                    </td>
                  </tr>
                )}
                {skus.map((k) => (
                  <tr key={k.id} className="border-b border-slate-100 last:border-0 dark:border-slate-800">
                    <td className="px-4 py-3 font-mono font-medium text-slate-800 dark:text-slate-200">
                      {k.skuCode}
                      <div className="mt-0.5 text-[10px] font-normal text-slate-400">
                        {k.spec || '—'} / {k.category || '—'}
                      </div>
                    </td>
                    <td className="px-3 py-3 text-slate-700 dark:text-slate-300">{k.productName}</td>
                    <td className="px-3 py-3 text-slate-600 dark:text-slate-400">{k.brand}</td>
                    <td className="px-3 py-3 font-mono whitespace-nowrap text-slate-600 dark:text-slate-400">
                      {k.gtin || (
                        <span className="inline-flex whitespace-nowrap rounded bg-amber-50 px-1.5 py-0.5 font-sans text-[11px] text-amber-700 dark:bg-amber-500/10 dark:text-amber-400">
                          {lang === 'zh-CN' ? '内部标识' : 'internal ID'}
                        </span>
                      )}
                    </td>
                    <td className="px-3 py-3 whitespace-nowrap">v{k.version}</td>
                    <td className="px-3 py-3 text-right tabular-nums whitespace-nowrap text-slate-600 dark:text-slate-400">
                      {k.batchRefs ?? 0} / {k.codeRefs ?? 0}
                    </td>
                    <td className="px-3 py-3 whitespace-nowrap">
                      <span
                        className={`inline-flex whitespace-nowrap rounded-full px-2 py-0.5 text-[11px] font-medium ${
                          k.status === 'active'
                            ? 'bg-emerald-50 text-emerald-700 dark:bg-emerald-950/40 dark:text-emerald-300'
                            : 'bg-slate-100 text-slate-600 dark:bg-slate-800 dark:text-slate-300'
                        }`}
                      >
                        {statusLabel(k.status)}
                      </span>
                    </td>
                    <td className="px-4 py-3 text-right whitespace-nowrap">
                      <div className="inline-flex items-center gap-1.5 whitespace-nowrap">
                        <button
                          type="button"
                          onClick={() => onOpenHistory?.('sku', k.id, k.skuCode)}
                          title={c.history}
                          className="inline-flex items-center gap-1 whitespace-nowrap rounded border border-slate-200 px-2 py-1 text-[11px] text-slate-600 hover:bg-slate-50 dark:border-slate-700 dark:text-slate-300 dark:hover:bg-slate-800"
                        >
                          <History className="h-3 w-3 shrink-0" />
                          {c.history}
                        </button>
                        {canManage && (
                          <button
                            type="button"
                            disabled={busyId === k.id}
                            onClick={() => void toggle(k)}
                            className="whitespace-nowrap rounded border border-slate-200 px-2 py-1 text-[11px] text-slate-700 hover:bg-slate-50 disabled:opacity-50 dark:border-slate-700 dark:text-slate-300 dark:hover:bg-slate-800"
                          >
                            {k.status === 'active'
                              ? lang === 'zh-CN' ? '停用' : lang === 'ja-JP' ? '廃止' : 'Retire'
                              : lang === 'zh-CN' ? '启用' : lang === 'ja-JP' ? '有効化' : 'Reactivate'}
                          </button>
                        )}
                        {canDeleteSku(k, canManage) && (
                          confirmDeleteId === k.id ? (
                            <div className="inline-flex items-center gap-1 whitespace-nowrap">
                              <button
                                type="button"
                                disabled={busyId === k.id}
                                onClick={() => void deleteSku(k)}
                                className="whitespace-nowrap rounded bg-rose-600 px-2 py-1 text-[11px] font-medium text-white hover:bg-rose-700 disabled:opacity-50"
                              >
                                {c.confirmDeleteBtn}
                              </button>
                              <button
                                type="button"
                                onClick={() => setConfirmDeleteId(null)}
                                className="whitespace-nowrap rounded border border-slate-200 px-2 py-1 text-[11px] text-slate-600 hover:bg-slate-50 dark:border-slate-700 dark:text-slate-300"
                              >
                                {c.cancel}
                              </button>
                            </div>
                          ) : (
                            <button
                              type="button"
                              disabled={busyId === k.id}
                              onClick={() => setConfirmDeleteId(k.id)}
                              className="inline-flex items-center gap-1 whitespace-nowrap rounded border border-rose-200 px-2 py-1 text-[11px] font-medium text-rose-600 hover:bg-rose-50 disabled:opacity-50 dark:border-rose-900 dark:text-rose-400 dark:hover:bg-rose-950/40"
                            >
                              <Trash2 className="h-3 w-3 shrink-0" />
                              {c.deleteBtn}
                            </button>
                          )
                        )}
                      </div>
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
            <p className="border-t border-slate-100 px-5 py-2.5 text-[11px] text-slate-500 dark:border-slate-800 dark:text-slate-400">
              {c.immutableHint}
            </p>
          </div>
        )}
      </div>
    </div>
  );
}
