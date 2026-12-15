import React, { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import {
  Boxes,
  ChevronLeft,
  ChevronRight,
  CopyPlus,
  Download,
  FileSpreadsheet,
  History,
  Pencil,
  Plus,
  RotateCcw,
  Search,
  Trash2,
  Upload,
  X,
} from 'lucide-react';
import { canDeleteSku, normalizeOptionalGtin } from '../core/masterDataRules';
import type { SkuCatalogFacets, SkuSortDir, SkuSortField } from '../core/skuCatalog';
import type { Language, SKU } from '../core/types';
import { ApiError, apiFetch, downloadBlob } from '../lib/api';
import { SearchableCombobox } from './SearchableCombobox';
import { useToast } from './ToastProvider';

interface SkusViewProps {
  lang: Language;
  canManage?: boolean;
  onOpenHistory?: (type: 'sku', id: string, name: string) => void;
}

interface SkusPageResponse {
  skus: SKU[];
  total: number;
  page: number;
  pageSize: number;
  totalPages: number;
  facets?: SkuCatalogFacets;
}

interface Copy {
  title: string;
  subtitle: string;
  add: string;
  importBtn: string;
  exportBtn: string;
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
  all: string;
  active: string;
  suspended: string;
  retired: string;
  create: string;
  saveChanges: string;
  cancel: string;
  saving: string;
  empty: string;
  emptyFiltered: string;
  loadFailed: string;
  saveFailed: string;
  created: string;
  updated: string;
  edited: string;
  retireBtn: string;
  reactivateBtn: string;
  confirmRetireBtn: string;
  inUse: string;
  forced: string;
  immutableHint: string;
  history: string;
  editBtn: string;
  newVersionBtn: string;
  refresh: string;
  deleteBtn: string;
  confirmDeleteBtn: string;
  deleted: string;
  searchPlaceholder: string;
  allBrands: string;
  allCategories: string;
  resetFilters: string;
  sortLatest: string;
  sortCodeAsc: string;
  sortNameAsc: string;
  sortBatchesDesc: string;
  sortCodesDesc: string;
  importTitle: string;
  importSubtitle: string;
  downloadTemplate: string;
  importModeSkip: string;
  importModeVersion: string;
  importSubmit: string;
  importing: string;
  importPlaceholder: string;
  selectedCount: string;
  batchRetire: string;
  batchReactivate: string;
  batchDelete: string;
  exportSelected: string;
  clearSelection: string;
  pageSummary: string;
  perPage: string;
  prevPage: string;
  nextPage: string;
  newVersionBanner: string;
}

const TEXT: Record<string, Copy> = {
  'zh-CN': {
    title: 'SKU 级产品主数据',
    subtitle: '产品身份的唯一权威来源：支持海量 SKU 服务端检索、筛选分页、在线修订与 CSV 批量导入导出。',
    add: '新增 SKU',
    importBtn: '批量导入 CSV',
    exportBtn: '导出 CSV',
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
    all: '全部',
    active: '生效中',
    suspended: '已暂停',
    retired: '已停用',
    create: '保存',
    saveChanges: '保存修订',
    cancel: '取消',
    saving: '提交中…',
    empty: '暂无 SKU：点击「新增 SKU」或「批量导入 CSV」建立产品目录',
    emptyFiltered: '没有匹配的 SKU，请调整搜索词或筛选条件',
    loadFailed: '加载 SKU 失败',
    saveFailed: '操作失败',
    created: 'SKU 已创建',
    updated: 'SKU 状态已更新',
    edited: 'SKU 规格 / 分类 / 备注已更新',
    retireBtn: '停用',
    reactivateBtn: '启用',
    confirmRetireBtn: '确认停用',
    inUse: 'SKU 仍被批次或码引用，请刷新后重试',
    forced: '已停用，影响面已写入审计日志',
    immutableHint: 'SKU 编码 / GTIN / 产品名 / 品牌不可原地修改：点击「新版本」自动递增版本号并停用旧版；规格、分类、备注可直接点「编辑」原地修改。',
    history: '历史',
    editBtn: '编辑',
    newVersionBtn: '新版本',
    refresh: '刷新',
    deleteBtn: '删除',
    confirmDeleteBtn: '确认删除',
    deleted: '空 SKU 记录已删除',
    searchPlaceholder: '搜索 SKU 编码 / 产品名 / 品牌 / GTIN / 规格 / 分类（支持多词空格分隔）…',
    allBrands: '全部品牌（可输入过滤）',
    allCategories: '全部分类（可输入过滤）',
    resetFilters: '重置筛选',
    sortLatest: '排序：最新创建',
    sortCodeAsc: '排序：SKU 编码 A-Z',
    sortNameAsc: '排序：产品名称 A-Z',
    sortBatchesDesc: '排序：引用批次最多',
    sortCodesDesc: '排序：引用码数最多',
    importTitle: '批量导入 SKU（单次支持最多 10,000 条）',
    importSubtitle: '上传 CSV 文件或粘贴表格内容，支持中英文表头（sku_code, product_name, brand, gtin, spec, category, note）。',
    downloadTemplate: '下载导入模板 (.csv)',
    importModeSkip: '遇到同名 SKU 编码：跳过保留原版',
    importModeVersion: '遇到同名 SKU 编码：追加新版本并停用旧版',
    importSubmit: '开始导入',
    importing: '导入中…',
    importPlaceholder: '粘贴 CSV / 制表符文本，或点击上方选择本地 .csv 文件…',
    selectedCount: '已选 {count} 项',
    batchRetire: '批量停用',
    batchReactivate: '批量启用',
    batchDelete: '批量删除未引用',
    exportSelected: '导出已选',
    clearSelection: '取消选择',
    pageSummary: '显示第 {start}–{end} 条，共 {total} 条',
    perPage: '每页',
    prevPage: '上一页',
    nextPage: '下一页',
    newVersionBanner: '正在为 {code} 创建下一版本（提交后旧生效版本将自动停用，历史批次与防伪码快照不受影响）',
  },
  'en-US': {
    title: 'SKU product master',
    subtitle: 'Authoritative product catalog with server-side search, faceted filtering, pagination, inline edits, and bulk CSV import/export.',
    add: 'New SKU',
    importBtn: 'Import CSV',
    exportBtn: 'Export CSV',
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
    all: 'All',
    active: 'Active',
    suspended: 'Suspended',
    retired: 'Retired',
    create: 'Save',
    saveChanges: 'Save changes',
    cancel: 'Cancel',
    saving: 'Saving…',
    empty: 'No SKU yet — create one or bulk import a CSV catalog',
    emptyFiltered: 'No SKUs match the current search or filters',
    loadFailed: 'Failed to load SKUs',
    saveFailed: 'Operation failed',
    created: 'SKU created',
    updated: 'SKU status updated',
    edited: 'SKU spec / category / note updated',
    retireBtn: 'Retire',
    reactivateBtn: 'Reactivate',
    confirmRetireBtn: 'Confirm retire',
    inUse: 'SKU is still referenced; refresh and retry',
    forced: 'Retired; impact written to the audit log',
    immutableHint: 'SKU code / GTIN / product name / brand are immutable: click "New version" to append v(n+1) and retire the previous version. Spec, category, and note can be edited in place.',
    history: 'History',
    editBtn: 'Edit',
    newVersionBtn: 'New ver',
    refresh: 'Refresh',
    deleteBtn: 'Delete',
    confirmDeleteBtn: 'Confirm',
    deleted: 'Unused SKU deleted',
    searchPlaceholder: 'Search SKU code / product / brand / GTIN / spec / category…',
    allBrands: 'All brands (type to filter)',
    allCategories: 'All categories (type to filter)',
    resetFilters: 'Reset filters',
    sortLatest: 'Sort: Newest',
    sortCodeAsc: 'Sort: SKU code A-Z',
    sortNameAsc: 'Sort: Product A-Z',
    sortBatchesDesc: 'Sort: Most batches',
    sortCodesDesc: 'Sort: Most codes',
    importTitle: 'Bulk import SKUs (up to 10,000 rows per batch)',
    importSubtitle: 'Upload a CSV file or paste rows with headers: sku_code, product_name, brand, gtin, spec, category, note.',
    downloadTemplate: 'Download CSV template',
    importModeSkip: 'Duplicate sku_code: skip existing',
    importModeVersion: 'Duplicate sku_code: create next version',
    importSubmit: 'Run import',
    importing: 'Importing…',
    importPlaceholder: 'Paste CSV / TSV rows here or pick a local .csv file above…',
    selectedCount: '{count} selected',
    batchRetire: 'Retire selected',
    batchReactivate: 'Reactivate selected',
    batchDelete: 'Delete unused',
    exportSelected: 'Export selected',
    clearSelection: 'Clear',
    pageSummary: 'Showing {start}–{end} of {total}',
    perPage: 'Per page',
    prevPage: 'Prev',
    nextPage: 'Next',
    newVersionBanner: 'Creating the next version of {code} (current active version will be retired automatically; existing batches keep their snapshot)',
  },
  'ja-JP': {
    title: 'SKU 製品マスタ',
    subtitle: '大規模 SKU 向けのサーバー側検索・絞り込み・ページネーション・インライン編集・CSV 一括入出力に対応しています。',
    add: 'SKU を追加',
    importBtn: 'CSV 一括取込',
    exportBtn: 'CSV 出力',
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
    all: 'すべて',
    active: '有効',
    suspended: '一時停止',
    retired: '廃止',
    create: '保存',
    saveChanges: '変更を保存',
    cancel: 'キャンセル',
    saving: '送信中…',
    empty: 'SKU がありません。追加または CSV 取込で登録してください',
    emptyFiltered: '検索・絞り込み条件に一致する SKU がありません',
    loadFailed: 'SKU の読み込みに失敗',
    saveFailed: '操作に失敗',
    created: 'SKU を作成しました',
    updated: 'SKU ステータスを更新しました',
    edited: '仕様・カテゴリ・備考を更新しました',
    retireBtn: '廃止',
    reactivateBtn: '有効化',
    confirmRetireBtn: '廃止確定',
    inUse: 'SKU はまだ参照されています。更新して再試行してください',
    forced: '廃止しました。影響範囲は監査ログに記録されます',
    immutableHint: 'SKU コード / GTIN / 製品名 / ブランドは直接編集できません。「新バージョン」で次版を作成してください。仕様・カテゴリ・備考は「編集」で更新可能です。',
    history: '履歴',
    editBtn: '編集',
    newVersionBtn: '新バージョン',
    refresh: '更新',
    deleteBtn: '削除',
    confirmDeleteBtn: '削除確定',
    deleted: '未使用の SKU を削除しました',
    searchPlaceholder: 'SKU コード / 製品名 / ブランド / GTIN / 仕様 / カテゴリで検索…',
    allBrands: 'すべてのブランド',
    allCategories: 'すべてのカテゴリ',
    resetFilters: '条件リセット',
    sortLatest: '並び順：作成日新しい順',
    sortCodeAsc: '並び順：SKU コード昇順',
    sortNameAsc: '並び順：製品名昇順',
    sortBatchesDesc: '並び順：ロット参照数多い順',
    sortCodesDesc: '並び順：コード参照数多い順',
    importTitle: 'SKU 一括インポート（最大 10,000 件）',
    importSubtitle: 'CSV ファイルをアップロードまたは貼り付け（sku_code, product_name, brand, gtin, spec, category, note）。',
    downloadTemplate: 'テンプレート (.csv)',
    importModeSkip: '既存 SKU コード：スキップ',
    importModeVersion: '既存 SKU コード：新バージョン作成',
    importSubmit: 'インポート実行',
    importing: '取込中…',
    importPlaceholder: 'CSV / TSV テキストを貼り付けるかファイルを選択…',
    selectedCount: '{count} 件選択中',
    batchRetire: '一括廃止',
    batchReactivate: '一括有効化',
    batchDelete: '未使用を一括削除',
    exportSelected: '選択を出力',
    clearSelection: '選択解除',
    pageSummary: '{start}–{end} 件を表示（全 {total} 件）',
    perPage: '表示件数',
    prevPage: '前へ',
    nextPage: '次へ',
    newVersionBanner: '{code} の新バージョンを作成しています（現行版は自動的に廃止されます）',
  },
};

const EMPTY_DRAFT = { skuCode: '', gtin: '', productName: '', brand: '', spec: '', category: '', note: '' };

const DEFAULT_FACETS: SkuCatalogFacets = {
  brands: [],
  categories: [],
  statusCounts: { all: 0, active: 0, suspended: 0, retired: 0 },
};

export function SkusView({ lang, canManage = true, onOpenHistory }: SkusViewProps) {
  const c = TEXT[lang] ?? TEXT['zh-CN'];
  const toast = useToast();

  // Server-driven paginated catalog state
  const [skus, setSkus] = useState<SKU[]>([]);
  const [total, setTotal] = useState(0);
  const [page, setPage] = useState(1);
  const [pageSize, setPageSize] = useState(20);
  const [totalPages, setTotalPages] = useState(1);
  const [facets, setFacets] = useState<SkuCatalogFacets>(DEFAULT_FACETS);
  const [loading, setLoading] = useState(true);

  // Search, filters & sorting
  const [searchInput, setSearchInput] = useState('');
  const [debouncedQ, setDebouncedQ] = useState('');
  const [statusFilter, setStatusFilter] = useState<'all' | 'active' | 'retired'>('all');
  const [brandFilter, setBrandFilter] = useState('');
  const [categoryFilter, setCategoryFilter] = useState('');
  const [sortOption, setSortOption] = useState<string>('createdAt:desc');

  // Create / New version panel
  const [showForm, setShowForm] = useState(false);
  const [versionSourceCode, setVersionSourceCode] = useState<string | null>(null);
  const [draft, setDraft] = useState(EMPTY_DRAFT);
  const [saving, setSaving] = useState(false);

  // Bulk CSV Import panel
  const [showImport, setShowImport] = useState(false);
  const [importCsv, setImportCsv] = useState('');
  const [importMode, setImportMode] = useState<'skip_existing' | 'new_version'>('skip_existing');
  const [importing, setImporting] = useState(false);
  const [importErrors, setImportErrors] = useState<string[]>([]);

  // Inline mutable-field edit state
  const [editingId, setEditingId] = useState<string | null>(null);
  const [editDraft, setEditDraft] = useState({ spec: '', category: '', note: '' });

  // Row & batch actions
  const [busyId, setBusyId] = useState<string | null>(null);
  const [confirmRetireId, setConfirmRetireId] = useState<string | null>(null);
  const [confirmDeleteId, setConfirmDeleteId] = useState<string | null>(null);
  const [selectedIds, setSelectedIds] = useState<Set<string>>(new Set());
  const [batchBusy, setBatchBusy] = useState(false);

  const reqSeqRef = useRef(0);

  // Debounce search text
  useEffect(() => {
    const timer = window.setTimeout(() => {
      setDebouncedQ(searchInput.trim());
      setPage(1);
    }, 220);
    return () => window.clearTimeout(timer);
  }, [searchInput]);

  const [sortBy, sortDir] = useMemo(() => {
    const [f, d] = sortOption.split(':') as [SkuSortField, SkuSortDir];
    return [f || 'createdAt', d || 'desc'] as const;
  }, [sortOption]);

  const load = useCallback(async () => {
    const seq = ++reqSeqRef.current;
    setLoading(true);
    try {
      const params = new URLSearchParams();
      if (debouncedQ) params.set('q', debouncedQ);
      if (statusFilter !== 'all') params.set('status', statusFilter);
      if (brandFilter) params.set('brand', brandFilter);
      if (categoryFilter) params.set('category', categoryFilter);
      params.set('sortBy', sortBy);
      params.set('sortDir', sortDir);
      params.set('page', String(page));
      params.set('pageSize', String(pageSize));

      const res = await apiFetch<SkusPageResponse>(`/api/reference/skus?${params.toString()}`);
      if (seq !== reqSeqRef.current) return;
      setSkus(Array.isArray(res?.skus) ? res.skus : []);
      setTotal(res?.total ?? 0);
      setTotalPages(res?.totalPages ?? 1);
      setFacets(res?.facets ?? DEFAULT_FACETS);
    } catch (err) {
      if (seq !== reqSeqRef.current) return;
      toast.error(err instanceof Error ? err.message : c.loadFailed);
    } finally {
      if (seq === reqSeqRef.current) setLoading(false);
    }
  }, [debouncedQ, statusFilter, brandFilter, categoryFilter, sortBy, sortDir, page, pageSize, toast, c.loadFailed]);

  useEffect(() => {
    void load();
  }, [load]);

  const hasActiveFilters = Boolean(debouncedQ || statusFilter !== 'all' || brandFilter || categoryFilter);

  const resetFilters = () => {
    setSearchInput('');
    setDebouncedQ('');
    setStatusFilter('all');
    setBrandFilter('');
    setCategoryFilter('');
    setSortOption('createdAt:desc');
    setPage(1);
  };

  const openNewSkuForm = () => {
    setVersionSourceCode(null);
    setDraft(EMPTY_DRAFT);
    setShowImport(false);
    setShowForm(true);
  };

  const openNewVersionForm = (sku: SKU) => {
    setVersionSourceCode(sku.skuCode);
    setDraft({
      skuCode: sku.skuCode,
      gtin: normalizeOptionalGtin(sku.gtin),
      productName: sku.productName,
      brand: sku.brand,
      spec: sku.spec,
      category: sku.category,
      note: sku.note,
    });
    setShowImport(false);
    setShowForm(true);
  };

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
      setVersionSourceCode(null);
      setDraft(EMPTY_DRAFT);
      setPage(1);
      await load();
    } catch (err) {
      toast.error(err instanceof Error ? err.message : c.saveFailed);
    } finally {
      setSaving(false);
    }
  };

  const startInlineEdit = (sku: SKU) => {
    setEditingId(sku.id);
    setEditDraft({ spec: sku.spec || '', category: sku.category || '', note: sku.note || '' });
  };

  const saveInlineEdit = async (sku: SKU) => {
    setBusyId(sku.id);
    try {
      await apiFetch(`/api/reference/skus/${encodeURIComponent(sku.id)}`, {
        method: 'PATCH',
        body: {
          spec: editDraft.spec.trim(),
          category: editDraft.category.trim(),
          note: editDraft.note.trim(),
        },
      });
      toast.success(c.edited);
      setEditingId(null);
      await load();
    } catch (err) {
      toast.error(err instanceof Error ? err.message : c.saveFailed);
    } finally {
      setBusyId(null);
    }
  };

  const performToggle = async (sku: SKU, force: boolean) => {
    const next = sku.status === 'active' ? 'retired' : 'active';
    setBusyId(sku.id);
    try {
      await apiFetch(`/api/reference/skus/${encodeURIComponent(sku.id)}`, {
        method: 'PATCH',
        body: { status: next, ...(force ? { force: true } : {}) },
      });
      setConfirmRetireId(null);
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
      setSelectedIds((prev) => {
        const next = new Set(prev);
        next.delete(sku.id);
        return next;
      });
      toast.success(c.deleted);
      await load();
    } catch (err) {
      toast.error(err instanceof Error ? err.message : c.saveFailed);
    } finally {
      setBusyId(null);
    }
  };

  const handleImportSubmit = async (e: React.FormEvent) => {
    e.preventDefault();
    if (!importCsv.trim()) {
      toast.warning(lang === 'zh-CN' ? '请先上传 CSV 文件或粘贴内容' : 'Upload or paste CSV content first');
      return;
    }
    setImporting(true);
    setImportErrors([]);
    try {
      const res = await apiFetch<{
        created: number;
        versioned: number;
        skipped: number;
        errors?: string[];
      }>('/api/reference/skus/import', {
        method: 'POST',
        body: { csvText: importCsv, mode: importMode },
      });
      const summary =
        lang === 'zh-CN'
          ? `导入完成：新增 ${res.created} 条，升版 ${res.versioned} 条，跳过 ${res.skipped} 条`
          : `Import done: ${res.created} created, ${res.versioned} versioned, ${res.skipped} skipped`;
      toast.success(summary);
      if (res.errors && res.errors.length > 0) {
        setImportErrors(res.errors);
      } else {
        setImportCsv('');
        setShowImport(false);
      }
      setPage(1);
      await load();
    } catch (err: any) {
      toast.error(err?.message || c.saveFailed);
    } finally {
      setImporting(false);
    }
  };

  const handleExport = async (onlySelected: boolean) => {
    try {
      const params = new URLSearchParams();
      if (onlySelected && selectedIds.size > 0) {
        params.set('ids', Array.from(selectedIds).join(','));
      } else {
        if (debouncedQ) params.set('q', debouncedQ);
        if (statusFilter !== 'all') params.set('status', statusFilter);
        if (brandFilter) params.set('brand', brandFilter);
        if (categoryFilter) params.set('category', categoryFilter);
      }
      await downloadBlob(`/api/reference/skus/export?${params.toString()}`, 'sn-skus-export.csv');
      toast.success(lang === 'zh-CN' ? 'SKU 目录 CSV 已导出' : 'SKU catalog exported');
    } catch (err) {
      toast.error(err instanceof Error ? err.message : c.saveFailed);
    }
  };

  const handleBatchAction = async (action: 'retire' | 'reactivate' | 'delete') => {
    if (selectedIds.size === 0) return;
    setBatchBusy(true);
    try {
      const res = await apiFetch<{ updated: number; skipped: number }>('/api/reference/skus/batch-action', {
        method: 'POST',
        body: {
          ids: Array.from(selectedIds),
          action,
          force: action === 'retire',
        },
      });
      const label =
        action === 'retire'
          ? lang === 'zh-CN' ? '停用' : 'retired'
          : action === 'reactivate'
            ? lang === 'zh-CN' ? '启用' : 'reactivated'
            : lang === 'zh-CN' ? '删除' : 'deleted';
      toast.success(
        lang === 'zh-CN'
          ? `批量${label}完成：成功 ${res.updated} 条${res.skipped > 0 ? `，跳过 ${res.skipped} 条` : ''}`
          : `Batch ${label}: ${res.updated} updated${res.skipped > 0 ? `, ${res.skipped} skipped` : ''}`
      );
      setSelectedIds(new Set());
      await load();
    } catch (err) {
      toast.error(err instanceof Error ? err.message : c.saveFailed);
    } finally {
      setBatchBusy(false);
    }
  };

  const pageAllSelected = skus.length > 0 && skus.every((k) => selectedIds.has(k.id));
  const toggleSelectPage = () => {
    setSelectedIds((prev) => {
      const next = new Set(prev);
      if (pageAllSelected) {
        for (const k of skus) next.delete(k.id);
      } else {
        for (const k of skus) next.add(k.id);
      }
      return next;
    });
  };
  const toggleSelectRow = (id: string) => {
    setSelectedIds((prev) => {
      const next = new Set(prev);
      if (next.has(id)) next.delete(id);
      else next.add(id);
      return next;
    });
  };

  const brandOptions = useMemo(
    () => facets.brands.map((b) => ({ value: b, label: b })),
    [facets.brands]
  );
  const categoryOptions = useMemo(
    () => facets.categories.map((cat) => ({ value: cat, label: cat })),
    [facets.categories]
  );

  const statusLabel = (status: string) =>
    status === 'active' ? c.active : status === 'suspended' ? c.suspended : c.retired;

  const startIdx = total === 0 ? 0 : (page - 1) * pageSize + 1;
  const endIdx = Math.min(total, page * pageSize);

  const inputClass =
    'ergo-input block w-full rounded-lg border border-slate-300 bg-white px-3 py-2 text-xs text-slate-900 focus:border-blue-600 focus:outline-none dark:border-slate-700 dark:bg-slate-950 dark:text-slate-100';
  const labelClass = 'mb-1 block text-[11px] font-medium text-slate-500 dark:text-slate-400';

  return (
    <div className="space-y-4">
      {/* Header row */}
      <div className="flex flex-wrap items-start justify-between gap-3">
        <div>
          <div className="flex flex-wrap items-baseline gap-2.5">
            <h2 className="flex items-center gap-2 text-sm font-semibold text-slate-900 dark:text-slate-100">
              <Boxes className="h-4 w-4 text-blue-600 dark:text-blue-400" />
              {c.title}
            </h2>
            <span className="text-xs text-slate-500 tabular-nums dark:text-slate-400">
              {lang === 'zh-CN'
                ? `共 ${facets.statusCounts.all.toLocaleString()} 条 · 生效 ${facets.statusCounts.active.toLocaleString()} · 已停用 ${facets.statusCounts.retired.toLocaleString()}`
                : `${facets.statusCounts.all.toLocaleString()} total · ${facets.statusCounts.active.toLocaleString()} active · ${facets.statusCounts.retired.toLocaleString()} retired`}
            </span>
          </div>
          <p className="mt-1 text-xs text-slate-500 dark:text-slate-400">{c.subtitle}</p>
        </div>

        <div className="flex flex-wrap items-center gap-2">
          <button
            type="button"
            onClick={() => void load()}
            className="whitespace-nowrap rounded-lg border border-slate-300 bg-white px-3 py-2 text-xs font-medium text-slate-700 hover:bg-slate-50 dark:border-slate-700 dark:bg-slate-900 dark:text-slate-200 dark:hover:bg-slate-800"
          >
            {c.refresh}
          </button>
          <button
            type="button"
            onClick={() => void handleExport(false)}
            className="inline-flex items-center gap-1.5 whitespace-nowrap rounded-lg border border-slate-300 bg-white px-3 py-2 text-xs font-medium text-slate-700 hover:bg-slate-50 dark:border-slate-700 dark:bg-slate-900 dark:text-slate-200 dark:hover:bg-slate-800"
          >
            <Download className="h-3.5 w-3.5" />
            {c.exportBtn}
          </button>
          {canManage && (
            <>
              <button
                type="button"
                onClick={() => {
                  setShowForm(false);
                  setShowImport((v) => !v);
                }}
                className={`inline-flex items-center gap-1.5 whitespace-nowrap rounded-lg border px-3 py-2 text-xs font-medium transition-colors ${
                  showImport
                    ? 'border-blue-600 bg-blue-50 text-blue-700 dark:border-blue-500 dark:bg-blue-950/40 dark:text-blue-300'
                    : 'border-slate-300 bg-white text-slate-700 hover:bg-slate-50 dark:border-slate-700 dark:bg-slate-900 dark:text-slate-200 dark:hover:bg-slate-800'
                }`}
              >
                <Upload className="h-3.5 w-3.5" />
                {c.importBtn}
              </button>
              <button
                type="button"
                onClick={() => (showForm ? setShowForm(false) : openNewSkuForm())}
                className="inline-flex items-center gap-1.5 whitespace-nowrap rounded-lg bg-blue-700 px-3.5 py-2 text-xs font-medium text-white hover:bg-blue-800 dark:bg-blue-600 dark:hover:bg-blue-500"
              >
                {showForm ? <X className="h-3.5 w-3.5" /> : <Plus className="h-3.5 w-3.5" />}
                {showForm ? c.cancel : c.add}
              </button>
            </>
          )}
        </div>
      </div>

      {/* Bulk CSV Import Panel */}
      {showImport && canManage && (
        <form
          onSubmit={handleImportSubmit}
          className="space-y-3 rounded-xl border border-slate-200 bg-slate-50/70 p-4 dark:border-slate-800 dark:bg-slate-900/70"
        >
          <div className="flex flex-wrap items-start justify-between gap-2">
            <div>
              <h3 className="text-xs font-semibold text-slate-900 dark:text-slate-100">{c.importTitle}</h3>
              <p className="mt-0.5 text-[11px] text-slate-500 dark:text-slate-400">{c.importSubtitle}</p>
            </div>
            <div className="flex items-center gap-2">
              <button
                type="button"
                onClick={() => void downloadBlob('/api/import/template/skus', 'sn_sku_import_template.csv')}
                className="inline-flex items-center gap-1.5 whitespace-nowrap rounded-lg border border-slate-300 bg-white px-2.5 py-1.5 text-[11px] font-medium text-slate-700 hover:bg-slate-50 dark:border-slate-700 dark:bg-slate-950 dark:text-slate-200"
              >
                <FileSpreadsheet className="h-3.5 w-3.5 text-emerald-600" />
                {c.downloadTemplate}
              </button>
              <button
                type="button"
                aria-label={c.cancel}
                onClick={() => setShowImport(false)}
                className="rounded p-1 text-slate-400 hover:bg-slate-200/70 dark:hover:bg-slate-800"
              >
                <X className="h-3.5 w-3.5" />
              </button>
            </div>
          </div>

          <div className="flex flex-wrap items-center gap-4 text-xs text-slate-700 dark:text-slate-300">
            <label className="inline-flex items-center gap-1.5 cursor-pointer">
              <input
                type="radio"
                name="sku-import-mode"
                checked={importMode === 'skip_existing'}
                onChange={() => setImportMode('skip_existing')}
              />
              <span>{c.importModeSkip}</span>
            </label>
            <label className="inline-flex items-center gap-1.5 cursor-pointer">
              <input
                type="radio"
                name="sku-import-mode"
                checked={importMode === 'new_version'}
                onChange={() => setImportMode('new_version')}
              />
              <span>{c.importModeVersion}</span>
            </label>
          </div>

          <div className="flex flex-wrap items-center gap-2">
            <input
              type="file"
              accept=".csv,.tsv,.txt,text/csv"
              aria-label={c.importBtn}
              onChange={(e) => {
                const file = e.target.files?.[0];
                if (!file) return;
                const reader = new FileReader();
                reader.onload = () => setImportCsv(String(reader.result || ''));
                reader.readAsText(file);
              }}
              className="text-xs text-slate-600 file:mr-2.5 file:rounded-md file:border file:border-slate-300 file:bg-white file:px-2.5 file:py-1 file:text-xs file:font-medium file:text-slate-700 dark:text-slate-300 dark:file:border-slate-700 dark:file:bg-slate-900 dark:file:text-slate-200"
            />
          </div>

          <textarea
            rows={5}
            value={importCsv}
            onChange={(e) => setImportCsv(e.target.value)}
            placeholder={c.importPlaceholder}
            className="block w-full rounded-lg border border-slate-300 bg-white p-2.5 font-mono text-xs text-slate-900 focus:border-blue-600 focus:outline-none dark:border-slate-700 dark:bg-slate-950 dark:text-slate-100"
          />

          {importErrors.length > 0 && (
            <div className="rounded-lg border border-amber-200 bg-amber-50 px-3 py-2 text-[11px] text-amber-800 dark:border-amber-900/60 dark:bg-amber-950/40 dark:text-amber-300">
              {importErrors.slice(0, 6).map((err, i) => (
                <div key={i}>{err}</div>
              ))}
              {importErrors.length > 6 && <div>… +{importErrors.length - 6}</div>}
            </div>
          )}

          <div className="flex items-center gap-2">
            <button
              type="submit"
              disabled={importing || !importCsv.trim()}
              className="rounded-lg bg-blue-700 px-4 py-2 text-xs font-medium text-white hover:bg-blue-800 disabled:opacity-50 dark:bg-blue-600"
            >
              {importing ? c.importing : c.importSubmit}
            </button>
            <button
              type="button"
              onClick={() => setShowImport(false)}
              className="rounded-lg border border-slate-300 px-3 py-2 text-xs font-medium text-slate-700 hover:bg-slate-50 dark:border-slate-700 dark:text-slate-200"
            >
              {c.cancel}
            </button>
          </div>
        </form>
      )}

      {/* Create / New Version Form */}
      {showForm && canManage && (
        <form onSubmit={submit} className="space-y-3 rounded-xl border border-slate-200 bg-slate-50/60 p-4 dark:border-slate-800 dark:bg-slate-900/60">
          {versionSourceCode && (
            <div className="rounded-lg border border-blue-200 bg-blue-50/80 px-3 py-2 text-xs text-blue-800 dark:border-blue-900/60 dark:bg-blue-950/40 dark:text-blue-200">
              {c.newVersionBanner.replace('{code}', versionSourceCode)}
            </div>
          )}
          <div className="grid grid-cols-2 gap-3 lg:grid-cols-4">
            <div>
              <label htmlFor="sku-form-code" className={labelClass}>{c.skuCode} *</label>
              <input
                id="sku-form-code"
                required
                value={draft.skuCode}
                onChange={(e) => setDraft({ ...draft, skuCode: e.target.value.toUpperCase() })}
                placeholder="SN-PRO-01"
                className={`${inputClass} font-mono`}
              />
            </div>
            <div>
              <label htmlFor="sku-form-gtin" className={labelClass}>{c.gtin}</label>
              <input
                id="sku-form-gtin"
                value={draft.gtin}
                onChange={(e) => setDraft({ ...draft, gtin: e.target.value })}
                placeholder="06971234567892（无 GS1 编码留空 = 内部标识）"
                className={`${inputClass} font-mono`}
              />
            </div>
            <div>
              <label htmlFor="sku-form-name" className={labelClass}>{c.productName} *</label>
              <input
                id="sku-form-name"
                required
                value={draft.productName}
                onChange={(e) => setDraft({ ...draft, productName: e.target.value })}
                className={inputClass}
              />
            </div>
            <div>
              <label htmlFor="sku-form-brand" className={labelClass}>{c.brand}</label>
              <input
                id="sku-form-brand"
                value={draft.brand}
                onChange={(e) => setDraft({ ...draft, brand: e.target.value })}
                className={inputClass}
              />
            </div>
            <div>
              <label htmlFor="sku-form-spec" className={labelClass}>{c.spec}</label>
              <input
                id="sku-form-spec"
                value={draft.spec}
                onChange={(e) => setDraft({ ...draft, spec: e.target.value })}
                className={inputClass}
              />
            </div>
            <div>
              <label htmlFor="sku-form-category" className={labelClass}>{c.category}</label>
              <input
                id="sku-form-category"
                value={draft.category}
                onChange={(e) => setDraft({ ...draft, category: e.target.value })}
                className={inputClass}
              />
            </div>
            <div className="col-span-2">
              <label htmlFor="sku-form-note" className={labelClass}>{c.note}</label>
              <input
                id="sku-form-note"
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
              onClick={() => {
                setShowForm(false);
                setVersionSourceCode(null);
              }}
              className="rounded-lg border border-slate-300 px-3 py-2 text-xs font-medium text-slate-700 hover:bg-slate-50 dark:border-slate-700 dark:text-slate-200"
            >
              {c.cancel}
            </button>
          </div>
        </form>
      )}

      {/* Search, Facet Filter & Sort Toolbar */}
      <div className="space-y-2.5 rounded-xl border border-slate-200 bg-white p-3.5 dark:border-slate-800 dark:bg-slate-900">
        <div className="flex flex-wrap items-center gap-2.5">
          {/* Primary keyword search */}
          <div className="relative min-w-[240px] flex-1">
            <Search
              aria-hidden="true"
              className="pointer-events-none absolute left-3 top-1/2 h-3.5 w-3.5 -translate-y-1/2 text-slate-400"
            />
            <input
              id="sku-search-input"
              type="text"
              value={searchInput}
              onChange={(e) => setSearchInput(e.target.value)}
              placeholder={c.searchPlaceholder}
              aria-label={c.searchPlaceholder}
              className="block w-full rounded-lg border border-slate-300 bg-white py-1.5 pl-9 pr-8 text-xs text-slate-900 placeholder:text-slate-400 focus:border-blue-600 focus:outline-none dark:border-slate-700 dark:bg-slate-950 dark:text-slate-100 dark:placeholder:text-slate-500"
            />
            {searchInput && (
              <button
                type="button"
                aria-label="Clear search"
                onClick={() => setSearchInput('')}
                className="absolute right-2 top-1/2 -translate-y-1/2 rounded p-0.5 text-slate-400 hover:bg-slate-100 hover:text-slate-700 dark:hover:bg-slate-800 dark:hover:text-slate-200"
              >
                <X className="h-3.5 w-3.5" />
              </button>
            )}
          </div>

          {/* Segmented status filter */}
          <div className="flex items-center rounded-lg bg-slate-100 p-0.5 dark:bg-slate-800">
            {(
              [
                { key: 'all' as const, label: c.all, count: facets.statusCounts.all },
                { key: 'active' as const, label: c.active, count: facets.statusCounts.active },
                { key: 'retired' as const, label: c.retired, count: facets.statusCounts.retired },
              ]
            ).map((item) => (
              <button
                key={item.key}
                type="button"
                onClick={() => {
                  setStatusFilter(item.key);
                  setPage(1);
                }}
                className={`whitespace-nowrap rounded-md px-2.5 py-1 text-xs font-medium transition-colors tabular-nums ${
                  statusFilter === item.key
                    ? 'bg-white text-slate-900 shadow-xs dark:bg-slate-700 dark:text-white'
                    : 'text-slate-600 hover:text-slate-900 dark:text-slate-400 dark:hover:text-slate-200'
                }`}
              >
                {item.label} ({item.count})
              </button>
            ))}
          </div>
        </div>

        <div className="flex flex-wrap items-center gap-2.5">
          {brandOptions.length > 0 && (
            <SearchableCombobox
              id="sku-brand-filter"
              size="sm"
              clearable
              value={brandFilter}
              options={brandOptions}
              onChange={(val) => {
                setBrandFilter(val);
                setPage(1);
              }}
              placeholder={c.allBrands}
              ariaLabel={c.brand}
              emptyText={c.emptyFiltered}
              className="w-48"
            />
          )}

          {categoryOptions.length > 0 && (
            <SearchableCombobox
              id="sku-category-filter"
              size="sm"
              clearable
              value={categoryFilter}
              options={categoryOptions}
              onChange={(val) => {
                setCategoryFilter(val);
                setPage(1);
              }}
              placeholder={c.allCategories}
              ariaLabel={c.category}
              emptyText={c.emptyFiltered}
              className="w-48"
            />
          )}

          <select
            aria-label="Sort SKUs"
            value={sortOption}
            onChange={(e) => {
              setSortOption(e.target.value);
              setPage(1);
            }}
            className="rounded-lg border border-slate-300 bg-white px-2.5 py-1.5 text-xs text-slate-700 focus:border-blue-600 focus:outline-none dark:border-slate-700 dark:bg-slate-950 dark:text-slate-200"
          >
            <option value="createdAt:desc">{c.sortLatest}</option>
            <option value="skuCode:asc">{c.sortCodeAsc}</option>
            <option value="productName:asc">{c.sortNameAsc}</option>
            <option value="batchRefs:desc">{c.sortBatchesDesc}</option>
            <option value="codeRefs:desc">{c.sortCodesDesc}</option>
          </select>

          {hasActiveFilters && (
            <button
              type="button"
              onClick={resetFilters}
              className="inline-flex items-center gap-1 whitespace-nowrap rounded-lg border border-slate-200 px-2.5 py-1.5 text-xs font-medium text-slate-600 hover:bg-slate-50 dark:border-slate-700 dark:text-slate-300 dark:hover:bg-slate-800"
            >
              <RotateCcw className="h-3 w-3" />
              {c.resetFilters}
            </button>
          )}
        </div>
      </div>

      {/* Bulk action bar when rows are selected */}
      {selectedIds.size > 0 && (
        <div className="flex flex-wrap items-center justify-between gap-2 rounded-xl border border-blue-200 bg-blue-50/70 px-4 py-2.5 text-xs dark:border-blue-900/60 dark:bg-blue-950/30">
          <span className="font-medium text-blue-900 tabular-nums dark:text-blue-200">
            {c.selectedCount.replace('{count}', String(selectedIds.size))}
          </span>
          <div className="flex flex-wrap items-center gap-2">
            {canManage && (
              <>
                <button
                  type="button"
                  disabled={batchBusy}
                  onClick={() => void handleBatchAction('reactivate')}
                  className="whitespace-nowrap rounded-md border border-slate-300 bg-white px-2.5 py-1 font-medium text-slate-700 hover:bg-slate-50 disabled:opacity-50 dark:border-slate-700 dark:bg-slate-900 dark:text-slate-200"
                >
                  {c.batchReactivate}
                </button>
                <button
                  type="button"
                  disabled={batchBusy}
                  onClick={() => void handleBatchAction('retire')}
                  className="whitespace-nowrap rounded-md border border-slate-300 bg-white px-2.5 py-1 font-medium text-slate-700 hover:bg-slate-50 disabled:opacity-50 dark:border-slate-700 dark:bg-slate-900 dark:text-slate-200"
                >
                  {c.batchRetire}
                </button>
                <button
                  type="button"
                  disabled={batchBusy}
                  onClick={() => void handleBatchAction('delete')}
                  className="whitespace-nowrap rounded-md border border-rose-200 bg-white px-2.5 py-1 font-medium text-rose-600 hover:bg-rose-50 disabled:opacity-50 dark:border-rose-900 dark:bg-slate-900 dark:text-rose-400"
                >
                  {c.batchDelete}
                </button>
              </>
            )}
            <button
              type="button"
              onClick={() => void handleExport(true)}
              className="whitespace-nowrap rounded-md border border-slate-300 bg-white px-2.5 py-1 font-medium text-slate-700 hover:bg-slate-50 dark:border-slate-700 dark:bg-slate-900 dark:text-slate-200"
            >
              {c.exportSelected}
            </button>
            <button
              type="button"
              onClick={() => setSelectedIds(new Set())}
              className="whitespace-nowrap px-2 py-1 text-slate-500 hover:text-slate-800 dark:text-slate-400 dark:hover:text-slate-200"
            >
              {c.clearSelection}
            </button>
          </div>
        </div>
      )}

      {/* SKU Data Table */}
      <div className="overflow-hidden rounded-xl border border-slate-200 bg-white dark:border-slate-800 dark:bg-slate-900">
        {loading && skus.length === 0 ? (
          <div className="px-5 py-10 text-center text-xs text-slate-500 dark:text-slate-400">...</div>
        ) : (
          <div className="overflow-x-auto">
            <table className="w-full text-left text-xs">
              <thead>
                <tr className="border-b border-slate-100 bg-slate-50/70 text-slate-500 dark:border-slate-800 dark:bg-slate-900/60 dark:text-slate-400">
                  <th className="w-9 px-3 py-2.5">
                    <input
                      type="checkbox"
                      aria-label={lang === 'zh-CN' ? '全选本页 SKU' : 'Select all SKUs on page'}
                      checked={pageAllSelected}
                      onChange={toggleSelectPage}
                      className="h-3.5 w-3.5 rounded border-slate-300 text-blue-600"
                    />
                  </th>
                  <th className="px-3 py-2.5 font-medium whitespace-nowrap">{c.skuCode}</th>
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
                    <td colSpan={9} className="px-5 py-10 text-center text-slate-500 dark:text-slate-400">
                      {hasActiveFilters ? c.emptyFiltered : c.empty}
                    </td>
                  </tr>
                )}
                {skus.map((k) => {
                  const isEditing = editingId === k.id;
                  const isConfirmingRetire = confirmRetireId === k.id;
                  return (
                    <React.Fragment key={k.id}>
                      <tr className="border-b border-slate-100 last:border-0 hover:bg-slate-50/60 dark:border-slate-800 dark:hover:bg-slate-800/30">
                        <td className="px-3 py-3">
                          <input
                            type="checkbox"
                            aria-label={`Select ${k.skuCode}`}
                            checked={selectedIds.has(k.id)}
                            onChange={() => toggleSelectRow(k.id)}
                            className="h-3.5 w-3.5 rounded border-slate-300 text-blue-600"
                          />
                        </td>
                        <td className="px-3 py-3 font-mono font-medium text-slate-900 dark:text-slate-100">
                          {k.skuCode}
                          <div className="mt-0.5 font-sans text-[11px] font-normal text-slate-500 dark:text-slate-400">
                            <span>{k.spec || '—'}</span>
                            <span aria-hidden="true"> · </span>
                            <span>{k.category || '—'}</span>
                          </div>
                        </td>
                        <td className="px-3 py-3 text-slate-800 dark:text-slate-200">
                          <div>{k.productName}</div>
                          {k.note && (
                            <div className="mt-0.5 max-w-[260px] truncate text-[11px] text-slate-400 dark:text-slate-500">
                              {k.note}
                            </div>
                          )}
                        </td>
                        <td className="px-3 py-3 text-slate-600 dark:text-slate-400 whitespace-nowrap">{k.brand || '—'}</td>
                        <td className="px-3 py-3 font-mono whitespace-nowrap text-slate-600 dark:text-slate-400">
                          {normalizeOptionalGtin(k.gtin) || (
                            <span className="font-sans text-[11px] text-amber-700 dark:text-amber-400">
                              {lang === 'zh-CN' ? '内部标识' : 'Internal ID'}
                            </span>
                          )}
                        </td>
                        <td className="px-3 py-3 font-mono tabular-nums whitespace-nowrap text-slate-700 dark:text-slate-300">
                          v{k.version}
                        </td>
                        <td className="px-3 py-3 text-right font-mono tabular-nums whitespace-nowrap text-slate-600 dark:text-slate-400">
                          {k.batchRefs ?? 0} / {k.codeRefs ?? 0}
                        </td>
                        <td className="px-3 py-3 whitespace-nowrap">
                          <span
                            className={`text-xs font-medium ${
                              k.status === 'active'
                                ? 'text-emerald-700 dark:text-emerald-400'
                                : 'text-slate-500 dark:text-slate-400'
                            }`}
                          >
                            {statusLabel(k.status)}
                          </span>
                        </td>
                        <td className="px-4 py-3 text-right whitespace-nowrap">
                          <div className="inline-flex items-center gap-1.5 whitespace-nowrap">
                            {canManage && (
                              <>
                                <button
                                  type="button"
                                  onClick={() => (isEditing ? setEditingId(null) : startInlineEdit(k))}
                                  aria-label={`${c.editBtn} ${k.skuCode}`}
                                  className={`inline-flex items-center gap-1 whitespace-nowrap rounded border px-2 py-1 text-[11px] ${
                                    isEditing
                                      ? 'border-blue-500 bg-blue-50 text-blue-700 dark:border-blue-500 dark:bg-blue-950/40 dark:text-blue-300'
                                      : 'border-slate-200 text-slate-600 hover:bg-slate-50 dark:border-slate-700 dark:text-slate-300 dark:hover:bg-slate-800'
                                  }`}
                                >
                                  <Pencil className="h-3 w-3 shrink-0" />
                                  {c.editBtn}
                                </button>
                                <button
                                  type="button"
                                  onClick={() => openNewVersionForm(k)}
                                  aria-label={`${c.newVersionBtn} ${k.skuCode}`}
                                  className="inline-flex items-center gap-1 whitespace-nowrap rounded border border-slate-200 px-2 py-1 text-[11px] text-slate-600 hover:bg-slate-50 dark:border-slate-700 dark:text-slate-300 dark:hover:bg-slate-800"
                                >
                                  <CopyPlus className="h-3 w-3 shrink-0" />
                                  {c.newVersionBtn}
                                </button>
                              </>
                            )}
                            <button
                              type="button"
                              onClick={() => onOpenHistory?.('sku', k.id, k.skuCode)}
                              aria-label={`${c.history} ${k.skuCode}`}
                              className="inline-flex items-center gap-1 whitespace-nowrap rounded border border-slate-200 px-2 py-1 text-[11px] text-slate-600 hover:bg-slate-50 dark:border-slate-700 dark:text-slate-300 dark:hover:bg-slate-800"
                            >
                              <History className="h-3 w-3 shrink-0" />
                              {c.history}
                            </button>
                            {canManage && (
                              k.status === 'active' ? (
                                isConfirmingRetire ? (
                                  <div className="inline-flex items-center gap-1 whitespace-nowrap">
                                    <button
                                      type="button"
                                      disabled={busyId === k.id}
                                      onClick={() => void performToggle(k, (k.batchRefs ?? 0) > 0 || (k.codeRefs ?? 0) > 0)}
                                      className="whitespace-nowrap rounded bg-amber-600 px-2 py-1 text-[11px] font-medium text-white hover:bg-amber-700 disabled:opacity-50"
                                    >
                                      {c.confirmRetireBtn}
                                    </button>
                                    <button
                                      type="button"
                                      onClick={() => setConfirmRetireId(null)}
                                      className="whitespace-nowrap rounded border border-slate-200 px-2 py-1 text-[11px] text-slate-600 hover:bg-slate-50 dark:border-slate-700 dark:text-slate-300"
                                    >
                                      {c.cancel}
                                    </button>
                                  </div>
                                ) : (
                                  <button
                                    type="button"
                                    disabled={busyId === k.id}
                                    onClick={() => {
                                      setConfirmDeleteId(null);
                                      setConfirmRetireId(k.id);
                                    }}
                                    className="whitespace-nowrap rounded border border-slate-200 px-2 py-1 text-[11px] text-slate-700 hover:bg-slate-50 disabled:opacity-50 dark:border-slate-700 dark:text-slate-300 dark:hover:bg-slate-800"
                                  >
                                    {c.retireBtn}
                                  </button>
                                )
                              ) : (
                                <button
                                  type="button"
                                  disabled={busyId === k.id}
                                  onClick={() => void performToggle(k, false)}
                                  className="whitespace-nowrap rounded border border-slate-200 px-2 py-1 text-[11px] text-slate-700 hover:bg-slate-50 disabled:opacity-50 dark:border-slate-700 dark:text-slate-300 dark:hover:bg-slate-800"
                                >
                                  {c.reactivateBtn}
                                </button>
                              )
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
                                  onClick={() => {
                                    setConfirmRetireId(null);
                                    setConfirmDeleteId(k.id);
                                  }}
                                  aria-label={`${c.deleteBtn} ${k.skuCode}`}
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
                      {isEditing && (
                        <tr className="border-b border-slate-100 bg-blue-50/40 dark:border-slate-800 dark:bg-blue-950/20">
                          <td colSpan={9} className="px-4 py-3">
                            <div className="grid grid-cols-1 gap-3 sm:grid-cols-4 items-end">
                              <div>
                                <label className={labelClass}>{c.spec}</label>
                                <input
                                  value={editDraft.spec}
                                  onChange={(e) => setEditDraft({ ...editDraft, spec: e.target.value })}
                                  className={inputClass}
                                />
                              </div>
                              <div>
                                <label className={labelClass}>{c.category}</label>
                                <input
                                  value={editDraft.category}
                                  onChange={(e) => setEditDraft({ ...editDraft, category: e.target.value })}
                                  className={inputClass}
                                />
                              </div>
                              <div>
                                <label className={labelClass}>{c.note}</label>
                                <input
                                  value={editDraft.note}
                                  onChange={(e) => setEditDraft({ ...editDraft, note: e.target.value })}
                                  className={inputClass}
                                />
                              </div>
                              <div className="flex items-center gap-2">
                                <button
                                  type="button"
                                  disabled={busyId === k.id}
                                  onClick={() => void saveInlineEdit(k)}
                                  className="whitespace-nowrap rounded-lg bg-blue-700 px-3 py-2 text-xs font-medium text-white hover:bg-blue-800 disabled:opacity-50 dark:bg-blue-600"
                                >
                                  {c.saveChanges}
                                </button>
                                <button
                                  type="button"
                                  onClick={() => setEditingId(null)}
                                  className="whitespace-nowrap rounded-lg border border-slate-300 bg-white px-3 py-2 text-xs font-medium text-slate-700 hover:bg-slate-50 dark:border-slate-700 dark:bg-slate-900 dark:text-slate-200"
                                >
                                  {c.cancel}
                                </button>
                              </div>
                            </div>
                          </td>
                        </tr>
                      )}
                    </React.Fragment>
                  );
                })}
              </tbody>
            </table>

            {/* Pagination Footer */}
            <div className="flex flex-wrap items-center justify-between gap-3 border-t border-slate-100 bg-slate-50/50 px-4 py-2.5 text-xs text-slate-600 dark:border-slate-800 dark:bg-slate-900/50 dark:text-slate-400">
              <div className="tabular-nums">
                {c.pageSummary
                  .replace('{start}', String(startIdx))
                  .replace('{end}', String(endIdx))
                  .replace('{total}', total.toLocaleString())}
              </div>
              <div className="flex flex-wrap items-center gap-3">
                <label className="inline-flex items-center gap-1.5">
                  <span>{c.perPage}</span>
                  <select
                    aria-label={c.perPage}
                    value={pageSize}
                    onChange={(e) => {
                      setPageSize(Number(e.target.value));
                      setPage(1);
                    }}
                    className="rounded border border-slate-300 bg-white px-2 py-1 text-xs text-slate-700 dark:border-slate-700 dark:bg-slate-950 dark:text-slate-200"
                  >
                    <option value={20}>20</option>
                    <option value={50}>50</option>
                    <option value={100}>100</option>
                  </select>
                </label>
                <div className="inline-flex items-center gap-1.5 tabular-nums">
                  <button
                    type="button"
                    disabled={page <= 1}
                    onClick={() => setPage((p) => Math.max(1, p - 1))}
                    className="inline-flex items-center gap-1 whitespace-nowrap rounded border border-slate-300 bg-white px-2.5 py-1 text-xs font-medium text-slate-700 hover:bg-slate-50 disabled:opacity-40 dark:border-slate-700 dark:bg-slate-950 dark:text-slate-200"
                  >
                    <ChevronLeft className="h-3.5 w-3.5" />
                    {c.prevPage}
                  </button>
                  <span className="px-1 font-mono text-xs text-slate-700 dark:text-slate-300">
                    {page} / {totalPages}
                  </span>
                  <button
                    type="button"
                    disabled={page >= totalPages}
                    onClick={() => setPage((p) => Math.min(totalPages, p + 1))}
                    className="inline-flex items-center gap-1 whitespace-nowrap rounded border border-slate-300 bg-white px-2.5 py-1 text-xs font-medium text-slate-700 hover:bg-slate-50 disabled:opacity-40 dark:border-slate-700 dark:bg-slate-950 dark:text-slate-200"
                  >
                    {c.nextPage}
                    <ChevronRight className="h-3.5 w-3.5" />
                  </button>
                </div>
              </div>
            </div>

            <p className="border-t border-slate-100 px-4 py-2.5 text-[11px] text-slate-500 dark:border-slate-800 dark:text-slate-400">
              {c.immutableHint}
            </p>
          </div>
        )}
      </div>
    </div>
  );
}
