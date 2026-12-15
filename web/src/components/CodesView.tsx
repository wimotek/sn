import React, { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import QRCode from 'qrcode';
import {
  Boxes,
  CheckCircle2,
  Cpu,
  Database,
  Download,
  FileSpreadsheet,
  GitBranch,
  Link2,
  Plus,
  QrCode,
  Search,
  ShieldAlert,
  Truck,
  Upload,
  X,
  XCircle,
} from 'lucide-react';
import type {
  CodeScheme,
  Dealer,
  EpcisBizStep,
  EpcisDisposition,
  EpcisEvent,
  Language,
  ProductBatch,
  ScanLogRecord,
  SerialCodeRecord,
  SKU,
  WarrantyPolicy,
} from '../core/types';
import { normalizeOptionalGtin } from '../core/masterDataRules';
import { addMonthsToIsoDate } from '../core/skuCatalog';
import { useT } from '../i18n/translations';
import { ApiError, apiFetch, downloadBlob } from '../lib/api';
import { SearchableCombobox } from './SearchableCombobox';
import { SnBindingPanel } from './SnBindingPanel';
import { useToast } from './ToastProvider';
import { TraceabilityTimeline } from './TraceabilityTimeline';

interface CodeDetailResponse {
  record: SerialCodeRecord;
  gs1DigitalLink: string;
  qrDataUrl: string;
  epcisEvents: EpcisEvent[];
  scanLogs: ScanLogRecord[];
}

export function CodesView({
  lang,
  initialFocus,
  onFocusConsumed,
}: {
  lang: Language;
  /** Drill-down focus from the Dashboard four-layer model panel. */
  initialFocus?: 'batch' | 'code' | 'epcis' | null;
  onFocusConsumed?: () => void;
}) {
  const t = useT(lang);
  const toast = useToast();

  const [codes, setCodes] = useState<SerialCodeRecord[]>([]);
  const [batches, setBatches] = useState<ProductBatch[]>([]);
  const [dealers, setDealers] = useState<Dealer[]>([]);
  const [policies, setPolicies] = useState<WarrantyPolicy[]>([]);
  const [loading, setLoading] = useState(true);
  const [loadError, setLoadError] = useState<string | null>(null);

  // Guards against request storms: a failed request used to re-trigger itself
  // endlessly (toast context value was unstable), producing "×8" style noise.
  const requestSeqRef = useRef(0);
  const lastErrorAtRef = useRef(0);

  // Filters & Selection
  const [query, setQuery] = useState('');
  const [debouncedQuery, setDebouncedQuery] = useState('');
  const [statusFilter, setStatusFilter] = useState('all');
  const [batchFilter, setBatchFilter] = useState('all');
  const [snFilter, setSnFilter] = useState<'all' | 'bound' | 'unbound'>('all');
  const [riskOnly, setRiskOnly] = useState(false);
  const [selected, setSelected] = useState<Set<string>>(new Set());

  // Expandable panels (normal card forms obey .ergo-input!)
  const [activePanel, setActivePanel] = useState<
    'none' | 'generate' | 'batches' | 'sn_bind' | 'import' | 'outbound' | 'batch_epcis'
  >('none');
  // Batch rows whose code list is expanded (batch-list panel).
  const [expandedBatchId, setExpandedBatchId] = useState<string | null>(null);

  // Generate Batch Form: product identity comes from one active SKU version,
  // never from free-text fields on the batch form. Server-side search supports
  // catalogs with thousands or tens of thousands of SKUs without UI lag.
  const [skus, setSkus] = useState<SKU[]>([]);
  const [skuTotalActive, setSkuTotalActive] = useState(0);
  const [skuSearchQuery, setSkuSearchQuery] = useState('');
  const [skuSearching, setSkuSearching] = useState(false);
  const [skuId, setSkuId] = useState('');
  const [selectedSkuObj, setSelectedSkuObj] = useState<SKU | null>(null);
  const [showSkuForm, setShowSkuForm] = useState(false);
  const [skuDraft, setSkuDraft] = useState({ skuCode: '', gtin: '', productName: '', brand: '' });
  const skuSearchSeqRef = useRef(0);

  // Code formats available to this account (global + own organization/personal).
  // Managed on the top-level 「码制管理」 page; the generate panel lets the
  // operator pick or search in a single unified combobox.
  const [codeSchemes, setCodeSchemes] = useState<CodeScheme[]>([]);
  const [schemeOrgs, setSchemeOrgs] = useState<Array<{ id: string; name: string }>>([]);
  const [selectedSchemeId, setSelectedSchemeId] = useState('');
  const selectedScheme = codeSchemes.find((s) => s.id === selectedSchemeId) ?? codeSchemes[0] ?? null;
  const schemeScopeLabel = useCallback(
    (sc: CodeScheme) => {
      if (sc.ownerOrgId) {
        const name = schemeOrgs.find((o) => o.id === sc.ownerOrgId)?.name ?? sc.ownerOrgId;
        if (sc.ownerUserId) {
          return lang === 'zh-CN' ? `${name} · 私有` : `${name} · Private`;
        }
        return name;
      }
      if (sc.ownerUserId) {
        return lang === 'zh-CN' ? '个人专属' : 'Personal';
      }
      return lang === 'zh-CN' ? '归档托管' : 'Archived custody';
    },
    [schemeOrgs, lang]
  );
  const schemeComboboxOptions = useMemo(
    () =>
      codeSchemes.map((sc) => ({
        value: sc.id,
        label: `${sc.prefix} · ${sc.totalLength} ${lang === 'zh-CN' ? '位' : 'chars'} · ${schemeScopeLabel(sc)}`,
        sublabel:
          lang === 'zh-CN'
            ? `前缀 ${sc.prefix} · 总长 ${sc.totalLength} 位（含末 2 位校验位）`
            : `Prefix ${sc.prefix} · ${sc.totalLength} chars (last 2 = check digits)`,
        keywords: `${sc.prefix} ${sc.totalLength} ${schemeScopeLabel(sc)} ${sc.createdBy ?? ''}`,
      })),
    [codeSchemes, lang, schemeScopeLabel]
  );
  const [skuSaving, setSkuSaving] = useState(false);
  const [batchNo, setBatchNo] = useState(`B202612-${Math.floor(10 + Math.random() * 89)}`);
  const [origin, setOrigin] = useState('Hangzhou, CN');
  const [mfgDate, setMfgDate] = useState(new Date().toISOString().slice(0, 10));
  const [expDate, setExpDate] = useState('');
  const [warrantyMonths, setWarrantyMonths] = useState('12');
  const [quantity, setQuantity] = useState('15');
  const [autoActivate, setAutoActivate] = useState(true);
  const [genError, setGenError] = useState<string | null>(null);
  const [generating, setGenerating] = useState(false);

  // Import CSV / Excel State
  const [csvText, setCsvText] = useState('');
  const [importing, setImporting] = useState(false);
  const [importError, setImportError] = useState<string | null>(null);
  /** Which importer the panel is wired to: batch generation, outbound sheet, or EPCIS events. */
  const [importMode, setImportMode] = useState<'batches' | 'outbound' | 'epcis'>('batches');
  /** A filled-in .xlsx is sent as base64 and parsed by the backend. */
  const [xlsxBase64, setXlsxBase64] = useState('');
  const [xlsxFileName, setXlsxFileName] = useState('');

  // Batch outbound (ship a whole production batch to one dealer)
  const [outboundBatchNo, setOutboundBatchNo] = useState('');
  const [outboundDealerId, setOutboundDealerId] = useState('');
  const [outboundPolicyId, setOutboundPolicyId] = useState('');
  const [outboundDate, setOutboundDate] = useState(new Date().toISOString().slice(0, 10));
  const [outboundStatus, setOutboundStatus] = useState('active');
  const [outboundSubmitting, setOutboundSubmitting] = useState(false);
  const [outboundError, setOutboundError] = useState<string | null>(null);

  // Batch EPCIS append (selected codes or whole batch)
  const [batchEpcisScope, setBatchEpcisScope] = useState<'selected' | 'batch'>('batch');
  const [batchEpcisBatchNo, setBatchEpcisBatchNo] = useState('');
  const [batchEpcisStep, setBatchEpcisStep] = useState<EpcisBizStep>('shipping');
  const [batchEpcisDisp, setBatchEpcisDisp] = useState<EpcisDisposition>('in_transit');
  const [batchEpcisLoc, setBatchEpcisLoc] = useState('Regional Distribution Hub');
  const [batchEpcisNote, setBatchEpcisNote] = useState('');
  const [batchEpcisSubmitting, setBatchEpcisSubmitting] = useState(false);
  const [batchEpcisError, setBatchEpcisError] = useState<string | null>(null);

  // Detail Modal (centered dialog: full-width inputs allowed)
  const [detail, setDetail] = useState<CodeDetailResponse | null>(null);
  const [clientQrDataUrl, setClientQrDataUrl] = useState('');
  const [epcisStep, setEpcisStep] = useState<EpcisBizStep>('receiving');
  const [epcisDisp, setEpcisDisp] = useState<EpcisDisposition>('sellable_accessible');
  const [epcisLoc, setEpcisLoc] = useState('Shanghai Flagship Store');
  const [epcisNote, setEpcisNote] = useState('');

  // Generate a client-side scannable QR fallback when the backend omits qrDataUrl (e.g. Go binary).
  useEffect(() => {
    let cancelled = false;
    if (!detail || detail.qrDataUrl || !detail.gs1DigitalLink) {
      setClientQrDataUrl('');
      return;
    }
    QRCode.toDataURL(detail.gs1DigitalLink, { width: 280, margin: 1 })
      .then((url) => {
        if (!cancelled) setClientQrDataUrl(url);
      })
      .catch(() => {
        if (!cancelled) setClientQrDataUrl('');
      });
    return () => {
      cancelled = true;
    };
  }, [detail]);

  // Fulfillment / warranty registration inside detail dialog (P1: by master-data id)
  const [fulfillmentOutbound, setFulfillmentOutbound] = useState('');
  const [fulfillmentDealerId, setFulfillmentDealerId] = useState('');
  const [fulfillmentPolicyId, setFulfillmentPolicyId] = useState('');
  const [fulfillmentStatus, setFulfillmentStatus] = useState('active');
  const [detailSnDraft, setDetailSnDraft] = useState('');
  const [detailSnSaving, setDetailSnSaving] = useState(false);

  // Authorized region and warranty terms are derived from the selected records.
  const selectedDealer = dealers.find((d) => d.id === fulfillmentDealerId);
  const selectedPolicy = policies.find((p) => p.id === fulfillmentPolicyId);

  // Debounce the free-text search so typing N characters does not fire N
  // requests (and N identical error toasts when the backend is unavailable).
  useEffect(() => {
    const timer = window.setTimeout(() => setDebouncedQuery(query.trim()), 300);
    return () => window.clearTimeout(timer);
  }, [query]);

  const loadSkus = useCallback(async (q: string = '') => {
    const seq = ++skuSearchSeqRef.current;
    setSkuSearching(true);
    try {
      const params = new URLSearchParams({
        status: 'active',
        page: '1',
        pageSize: '30',
      });
      if (q.trim()) params.set('q', q.trim());
      const res = await apiFetch<{ skus: SKU[]; total?: number }>(`/api/reference/skus?${params.toString()}`);
      if (seq !== skuSearchSeqRef.current) return;
      const list = Array.isArray(res?.skus) ? res.skus : [];
      setSkus(list);
      setSkuTotalActive(typeof res?.total === 'number' ? res.total : list.length);
    } catch {
      if (seq !== skuSearchSeqRef.current) return;
      // An empty list renders a clear "create the first SKU" hint instead.
      setSkus([]);
      setSkuTotalActive(0);
    } finally {
      if (seq === skuSearchSeqRef.current) setSkuSearching(false);
    }
  }, []);

  // Debounced server-side SKU search for the generate-batch combobox
  useEffect(() => {
    const timer = window.setTimeout(() => {
      void loadSkus(skuSearchQuery);
    }, skuSearchQuery.trim() ? 180 : 0);
    return () => window.clearTimeout(timer);
  }, [skuSearchQuery, loadSkus]);

  // Load code formats available to this account for the generate panel (picker
  // + submit guard). A failed fetch is non-fatal: the panel renders the
  // "unknown" state and the backend still enforces configuration.
  useEffect(() => {
    void (async () => {
      try {
        const res = await apiFetch<{
          schemes?: CodeScheme[];
          scheme?: CodeScheme | null;
          organizations?: Array<{ id: string; name: string }>;
        }>('/api/code-schemes');
        const list = res?.schemes ?? (res?.scheme ? [res.scheme] : []);
        setCodeSchemes(list);
        setSchemeOrgs(res?.organizations ?? []);
        setSelectedSchemeId((prev) => (prev && list.some((s) => s.id === prev) ? prev : (list[0]?.id ?? '')));
      } catch {
        setCodeSchemes([]);
        setSchemeOrgs([]);
      }
    })();
  }, []);

  const activeSkus = skus.filter((k) => k.status === 'active');
  const selectedSku = useMemo(
    () => activeSkus.find((k) => k.id === skuId) ?? (selectedSkuObj?.id === skuId ? selectedSkuObj : undefined),
    [activeSkus, skuId, selectedSkuObj]
  );
  const skuComboboxOptions = useMemo(
    () =>
      activeSkus.map((k) => ({
        value: k.id,
        label: `${k.skuCode} v${k.version} · ${k.productName}`,
        sublabel: [
          k.brand || (lang === 'zh-CN' ? '未填品牌' : 'No brand'),
          normalizeOptionalGtin(k.gtin) || (lang === 'zh-CN' ? '内部标识' : 'Internal ID'),
          k.spec,
          k.category,
        ]
          .filter(Boolean)
          .join(' · '),
        keywords: `${k.skuCode} ${k.productName} ${k.brand} ${k.gtin} ${k.spec} ${k.category}`,
      })),
    [activeSkus, lang]
  );

  const handleCreateSku = async () => {
    setSkuSaving(true);
    try {
      const res = await apiFetch<{ sku: SKU }>('/api/reference/skus', {
        method: 'POST',
        body: {
          skuCode: skuDraft.skuCode.trim().toUpperCase(),
          gtin: skuDraft.gtin,
          productName: skuDraft.productName,
          brand: skuDraft.brand,
        },
      });
      toast.success(
        lang === 'zh-CN'
          ? `SKU ${res.sku.skuCode} v${res.sku.version} 已创建`
          : `SKU ${res.sku.skuCode} v${res.sku.version} created`
      );
      setShowSkuForm(false);
      setSkuDraft({ skuCode: '', gtin: '', productName: '', brand: '' });
      setSkuId(res.sku.id);
      setSelectedSkuObj(res.sku);
      setSkuSearchQuery('');
      await loadSkus('');
    } catch (err: any) {
      toast.error(err?.message || 'Failed to create SKU');
    } finally {
      setSkuSaving(false);
    }
  };

  const loadCodes = useCallback(async () => {
    const seq = ++requestSeqRef.current;
    setLoading(true);
    try {
      const params = new URLSearchParams();
      if (statusFilter !== 'all') params.set('status', statusFilter);
      if (batchFilter !== 'all') params.set('batchNo', batchFilter);
      if (snFilter !== 'all') params.set('snFilter', snFilter);
      if (riskOnly) params.set('riskOnly', 'true');
      if (debouncedQuery) params.set('q', debouncedQuery);

      const res = await apiFetch<{ batches: ProductBatch[]; codes: SerialCodeRecord[] }>(
        `/api/codes?${params.toString()}`
      );
      // Ignore a superseded response (filters changed while in flight).
      if (seq !== requestSeqRef.current) return;
      setCodes(Array.isArray(res?.codes) ? res.codes : []);
      setBatches(Array.isArray(res?.batches) ? res.batches : []);
      setLoadError(null);
    } catch (err: any) {
      if (seq !== requestSeqRef.current) return;
      const isZh = lang === 'zh-CN';
      let reason = String(err?.message || 'Network error');
      if (err instanceof ApiError && err.status === 401) {
        reason = isZh ? '登录状态已失效，请重新登录' : 'Session expired, please sign in again';
      } else if (err instanceof ApiError && err.status >= 500) {
        reason = isZh ? `服务端异常 (HTTP ${err.status})` : `Server error (HTTP ${err.status})`;
      }
      const message = isZh ? `加载防伪码失败：${reason}` : `Failed to load codes: ${reason}`;
      setCodes([]);
      setBatches([]);
      setLoadError(message);
      // One toast per failure burst; ToastProvider already dedupes identical
      // messages, this guard additionally suppresses rapid re-fires.
      const now = Date.now();
      if (now - lastErrorAtRef.current > 4000) {
        lastErrorAtRef.current = now;
        toast.error(message);
      }
    } finally {
      if (seq === requestSeqRef.current) setLoading(false);
    }
  }, [statusFilter, batchFilter, snFilter, riskOnly, debouncedQuery, lang, toast]);

  const loadReference = useCallback(async () => {
    try {
      const [dealerRes, policyRes] = await Promise.all([
        apiFetch<{ dealers: Dealer[] }>('/api/reference/dealers'),
        apiFetch<{ policies: WarrantyPolicy[] }>('/api/reference/warranty-policies'),
      ]);
      setDealers(Array.isArray(dealerRes?.dealers) ? dealerRes.dealers : []);
      setPolicies(Array.isArray(policyRes?.policies) ? policyRes.policies : []);
    } catch {
      // Reference data is optional for read-only views; fulfillment will show
      // a clear error if the user tries to save without selectable options.
      setDealers([]);
      setPolicies([]);
    }
  }, []);

  useEffect(() => {
    void loadCodes();
    void loadReference();
  }, [loadCodes, loadReference]);

  // Drill-down from the Dashboard four-layer model: open the matching region
  // once, then clear the focus so later data loads don't re-trigger it.
  useEffect(() => {
    if (!initialFocus || codes.length === 0 || batches.length === 0) return;
    if (initialFocus === 'batch') {
      setActivePanel('batches');
      setExpandedBatchId(batches[0]?.id ?? null);
    } else if (initialFocus === 'code') {
      const latest = codes[codes.length - 1];
      if (latest) void openDetail(latest.code);
    } else if (initialFocus === 'epcis') {
      const first = codes[0];
      if (first) void openDetail(first.code);
    }
    onFocusConsumed?.();
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [initialFocus, codes.length, batches.length]);

  const toggleSelect = (code: string) => {
    setSelected((prev) => {
      const next = new Set(prev);
      if (next.has(code)) next.delete(code);
      else next.add(code);
      return next;
    });
  };

  const toggleSelectAll = () => {
    if (selected.size === codes.length && codes.length > 0) {
      setSelected(new Set());
    } else {
      setSelected(new Set(codes.map((c) => c.code)));
    }
  };

  const handleGenerate = async (e: React.FormEvent) => {
    e.preventDefault();
    setGenError(null);
    if (!skuId) {
      setGenError(lang === 'zh-CN' ? '请先选择 SKU（产品主数据）' : 'Select a SKU first');
      return;
    }
    setGenerating(true);
    try {
      const res = await apiFetch<{ count: number; batchNo: string }>('/api/codes/generate', {
        method: 'POST',
        body: {
          skuId,
          batchNo,
          origin,
          mfgDate,
          expDate,
          warrantyMonths: Number(warrantyMonths),
          quantity: Number(quantity),
          autoActivate,
          schemeId: selectedScheme?.id || undefined,
        },
      });
      toast.success(
        lang === 'zh-CN'
          ? `已成功生成 ${res.count} 枚加密防伪码（批次 ${res.batchNo}）`
          : `Generated ${res.count} cryptographic codes (Batch ${res.batchNo})`
      );
      setBatchNo(`B202612-${Math.floor(10 + Math.random() * 89)}`);
      setActivePanel('none');
      await loadCodes();
    } catch (err: any) {
      setGenError(err.message || 'Generation failed');
    } finally {
      setGenerating(false);
    }
  };

  const handleBatchStatus = async (action: 'activate' | 'revoke') => {
    if (selected.size === 0) {
      toast.warning(lang === 'zh-CN' ? '请先勾选需要操作的防伪码' : 'Select at least one code first');
      return;
    }
    try {
      const res = await apiFetch<{ updated: number }>('/api/codes/batch-status', {
        method: 'PATCH',
        body: {
          codes: Array.from(selected),
          action,
          reason: action === 'revoke' ? 'Batch revoked via console' : undefined,
        },
      });
      toast.success(
        lang === 'zh-CN'
          ? `已${action === 'activate' ? '激活' : '作废'} ${res.updated} 枚防伪码`
          : `${action === 'activate' ? 'Activated' : 'Revoked'} ${res.updated} codes`
      );
      setSelected(new Set());
      await loadCodes();
    } catch (err: any) {
      toast.error(err.message);
    }
  };

  const handleExport = async (format: 'csv' | 'json') => {
    try {
      await downloadBlob(`/api/codes/export`, `sn-codes-export.${format}`, {
        method: 'POST',
        body: {
          format,
          selectedCodes: Array.from(selected),
          status: statusFilter,
          batchNo: batchFilter,
          riskOnly,
          query,
        },
      });
      toast.success(
        lang === 'zh-CN'
          ? `已按当前${selected.size > 0 ? '勾选' : '筛选'}条件导出 ${format.toUpperCase()} 文件`
          : `Exported ${format.toUpperCase()} successfully`
      );
    } catch (err: any) {
      toast.error(err.message);
    }
  };

  const handleDownloadTemplate = async (
    type: 'batches' | 'codes_activate' | 'epcis_events' | 'codes_outbound' | 'codes_outbound_xlsx'
  ) => {
    const isXlsx = type === 'codes_outbound_xlsx';
    try {
      await downloadBlob(
        `/api/import/template/${type}`,
        isXlsx ? 'sn_outbound_template.xlsx' : `sn_${type}_template.csv`
      );
      toast.success(lang === 'zh-CN' ? '导入模板已下载' : 'Import template downloaded');
    } catch (err: any) {
      toast.error(err.message);
    }
  };

  const handleImportSubmit = async (e: React.FormEvent) => {
    e.preventDefault();
    setImportError(null);
    if (!csvText.trim() && !xlsxBase64) {
      setImportError(lang === 'zh-CN' ? '请先上传 CSV / Excel 文件或粘贴模板内容' : 'Upload or paste CSV/Excel content');
      return;
    }
    if (xlsxBase64 && importMode !== 'outbound') {
      setImportError(
        lang === 'zh-CN'
          ? 'Excel 出库模板仅用于「出库登记」，请切换导入类型或改用 CSV'
          : 'The Excel outbound template only works with the "Outbound" import type'
      );
      return;
    }
    setImporting(true);
    try {
      if (importMode === 'outbound') {
        const res = await apiFetch<{ rows: number; updatedCodes: number; failedRows: number; errors?: string[] }>(
          '/api/import/outbound',
          { method: 'POST', body: xlsxBase64 ? { xlsxBase64 } : { csvText } }
        );
        const suffix = res.failedRows > 0 ? `，${res.failedRows} 行失败` : '';
        toast.success(
          lang === 'zh-CN'
            ? `出库导入完成：${res.rows} 行，更新 ${res.updatedCodes} 枚码${suffix}`
            : `Outbound import: ${res.rows} rows, ${res.updatedCodes} codes updated${suffix}`
        );
        if (res.errors && res.errors.length > 0) {
          setImportError(res.errors.slice(0, 5).join(' / '));
        }
        if (xlsxBase64) {
          setXlsxBase64('');
          setXlsxFileName('');
          setCsvText('');
        }
      } else if (importMode === 'epcis') {
        const res = await apiFetch<{ appended: number; skipped?: string[] }>(
          '/api/import/epcis',
          { method: 'POST', body: { csvText } }
        );
        const skippedCount = res.skipped?.length ?? 0;
        const suffix = skippedCount > 0 ? (lang === 'zh-CN' ? `，跳过 ${skippedCount} 行` : `, ${skippedCount} skipped`) : '';
        toast.success(
          lang === 'zh-CN'
            ? `EPCIS 批量导入完成：成功追加 ${res.appended} 条溯源事件${suffix}`
            : `EPCIS import complete: ${res.appended} events appended${suffix}`
        );
        if (res.skipped && res.skipped.length > 0) {
          setImportError(res.skipped.slice(0, 5).join(' / '));
        } else {
          setCsvText('');
          setActivePanel('none');
        }
      } else {
        const res = await apiFetch<{ importedBatches: number; generatedCodes: number }>(
          '/api/import/batches',
          { method: 'POST', body: { csvText } }
        );
        toast.success(
          lang === 'zh-CN'
            ? `导入完成：新增 ${res.importedBatches} 个批次，共 ${res.generatedCodes} 枚防伪码`
            : `Imported ${res.importedBatches} batches (${res.generatedCodes} codes)`
        );
        setCsvText('');
        setActivePanel('none');
      }
      await loadCodes();
    } catch (err: any) {
      setImportError(err.message || 'CSV import failed');
    } finally {
      setImporting(false);
    }
  };

  const handleBatchEpcisSubmit = async (e: React.FormEvent) => {
    e.preventDefault();
    setBatchEpcisError(null);
    if (batchEpcisScope === 'selected' && selected.size === 0) {
      setBatchEpcisError(lang === 'zh-CN' ? '请先在下方列表勾选防伪码，或切换为「按整批追加」' : 'Select codes in the table or switch to batch mode');
      return;
    }
    if (batchEpcisScope === 'batch' && !batchEpcisBatchNo) {
      setBatchEpcisError(lang === 'zh-CN' ? '请选择要追加溯源事件的批次' : 'Select a batch first');
      return;
    }
    setBatchEpcisSubmitting(true);
    try {
      const payload =
        batchEpcisScope === 'selected'
          ? {
              codes: Array.from(selected),
              eventType: 'ObjectEvent',
              bizStep: batchEpcisStep,
              disposition: batchEpcisDisp,
              bizLocation: batchEpcisLoc.trim() || 'Regional Distribution Hub',
              note: batchEpcisNote.trim(),
            }
          : {
              batchNo: batchEpcisBatchNo,
              eventType: 'ObjectEvent',
              bizStep: batchEpcisStep,
              disposition: batchEpcisDisp,
              bizLocation: batchEpcisLoc.trim() || 'Regional Distribution Hub',
              note: batchEpcisNote.trim(),
            };
      const res = await apiFetch<{ appended: number }>('/api/codes/batch-epcis', {
        method: 'POST',
        body: payload,
      });
      toast.success(
        lang === 'zh-CN'
          ? `已批量写入 ${res.appended} 条 OpenEPCIS 溯源事件`
          : `Appended ${res.appended} EPCIS traceability events`
      );
      setBatchEpcisNote('');
      setActivePanel('none');
      await loadCodes();
    } catch (err: any) {
      setBatchEpcisError(err.message || 'Batch EPCIS failed');
    } finally {
      setBatchEpcisSubmitting(false);
    }
  };

  const handleBatchOutbound = async (e: React.FormEvent) => {
    e.preventDefault();
    setOutboundError(null);
    if (!outboundBatchNo) {
      setOutboundError(lang === 'zh-CN' ? '请选择要出库的批次' : 'Select a batch to ship');
      return;
    }
    if (!outboundDealerId) {
      setOutboundError(lang === 'zh-CN' ? '请选择经销商' : 'Select a dealer');
      return;
    }
    setOutboundSubmitting(true);
    try {
      const res = await apiFetch<{ updated: number; skipped: number; dealerName: string; warrantyEnd: string }>(
        '/api/codes/batch-fulfillment',
        {
          method: 'POST',
          body: {
            batchNo: outboundBatchNo,
            dealerId: outboundDealerId,
            policyId: outboundPolicyId,
            outboundDate: outboundDate,
            warrantyStatus: outboundStatus,
          },
        }
      );
      const skipped = res.skipped > 0 ? `，跳过 ${res.skipped} 枚（作废/不存在）` : '';
      toast.success(
        lang === 'zh-CN'
          ? `批次 ${outboundBatchNo} 已出库 ${res.updated} 枚码至 ${res.dealerName}${skipped}`
          : `Shipped ${res.updated} codes to ${res.dealerName}${skipped}`
      );
      setActivePanel('none');
      await loadCodes();
    } catch (err: any) {
      setOutboundError(err.message || 'Batch outbound failed');
    } finally {
      setOutboundSubmitting(false);
    }
  };

  const openDetail = async (code: string) => {
    try {
      const res = await apiFetch<CodeDetailResponse>(`/api/codes/${encodeURIComponent(code)}/detail`);
      setDetail(res);
      setDetailSnDraft(res.record.productSn || '');
      setFulfillmentOutbound(res.record.outboundDate || new Date().toISOString().slice(0, 10));
      setFulfillmentDealerId(res.record.dealerId || '');
      setFulfillmentPolicyId(res.record.policyId || `wrp-${res.record.warrantyMonths || 12}m-v1`);
      setFulfillmentStatus(res.record.warrantyStatus || 'active');
    } catch (err: any) {
      toast.error(err.message);
    }
  };

  const handleSaveProductSn = async (e: React.FormEvent) => {
    e.preventDefault();
    if (!detail) return;
    setDetailSnSaving(true);
    try {
      await apiFetch(`/api/codes/${encodeURIComponent(detail.record.code)}/product-sn`, {
        method: 'PUT',
        body: { productSn: detailSnDraft.trim() },
      });
      toast.success(
        detailSnDraft.trim()
          ? lang === 'zh-CN'
            ? `已绑定产品 SN：${detailSnDraft.trim()}`
            : `Product SN saved: ${detailSnDraft.trim()}`
          : lang === 'zh-CN'
            ? '已解绑产品 SN（公开查询时将不显示 SN）'
            : 'Product SN cleared'
      );
      await openDetail(detail.record.code);
      await loadCodes();
    } catch (err: any) {
      toast.error(err?.message || (lang === 'zh-CN' ? '保存产品 SN 失败' : 'Failed to save product SN'));
    } finally {
      setDetailSnSaving(false);
    }
  };

  const handleClearProductSn = async () => {
    if (!detail || !detail.record.productSn) return;
    setDetailSnSaving(true);
    try {
      await apiFetch(`/api/codes/${encodeURIComponent(detail.record.code)}/product-sn`, {
        method: 'PUT',
        body: { productSn: '' },
      });
      setDetailSnDraft('');
      toast.success(lang === 'zh-CN' ? '已解除产品 SN 绑定' : 'Product SN unbound');
      await openDetail(detail.record.code);
      await loadCodes();
    } catch (err: any) {
      toast.error(err?.message || 'Failed to unbind product SN');
    } finally {
      setDetailSnSaving(false);
    }
  };

  const handleSaveFulfillment = async (e: React.FormEvent) => {
    e.preventDefault();
    if (!detail) return;
    if (!fulfillmentDealerId) {
      toast.error(lang === 'zh-CN' ? '请选择已登记的经销商' : 'Please select a registered dealer');
      return;
    }
    try {
      await apiFetch(`/api/codes/${encodeURIComponent(detail.record.code)}/fulfillment`, {
        method: 'PATCH',
        body: {
          outboundDate: fulfillmentOutbound,
          dealerId: fulfillmentDealerId,
          policyId: fulfillmentPolicyId,
          warrantyStatus: fulfillmentStatus,
        },
      });
      toast.success(lang === 'zh-CN' ? '出库与保修信息已登记' : 'Fulfillment and warranty saved');
      await openDetail(detail.record.code);
      await loadCodes();
    } catch (err: any) {
      toast.error(err.message);
    }
  };

  const handleAppendEpcis = async (e: React.FormEvent) => {
    e.preventDefault();
    if (!detail) return;
    try {
      await apiFetch(`/api/codes/${encodeURIComponent(detail.record.code)}/epcis`, {
        method: 'POST',
        body: {
          eventType: 'ObjectEvent',
          bizStep: epcisStep,
          disposition: epcisDisp,
          bizLocation: epcisLoc,
          note: epcisNote,
        },
      });
      toast.success(lang === 'zh-CN' ? 'OpenEPCIS 溯源事件已写入' : 'EPCIS event recorded');
      setEpcisNote('');
      await openDetail(detail.record.code);
    } catch (err: any) {
      toast.error(err.message);
    }
  };

  return (
    <div className="space-y-6">
      {/* Header & Action Bar */}
      <div className="flex flex-wrap items-center justify-between gap-4">
        <div>
          <h1 className="text-xl font-bold tracking-tight text-slate-900 dark:text-slate-100">
            {t('navCodes')}
          </h1>
          <p className="mt-0.5 text-sm text-slate-500 dark:text-slate-400">
            {lang === 'zh-CN'
              ? '加密不可推算生码（含防伪校验位）、GS1 Digital Link 二维码、OpenEPCIS 溯源与按条件导入导出'
              : 'Cryptographic unpredictable serial generation, GS1 Digital Link QR codes, EPCIS provenance, and CSV import/export'}
          </p>
        </div>

        <div className="flex flex-wrap items-center gap-2">
          <button
            type="button"
            onClick={() => setActivePanel(activePanel === 'generate' ? 'none' : 'generate')}
            className="inline-flex items-center gap-1.5 rounded-lg bg-blue-700 px-3.5 py-2 text-xs font-medium text-white transition-colors hover:bg-blue-800 whitespace-nowrap dark:bg-blue-600 dark:hover:bg-blue-500"
          >
            <Plus className="h-3.5 w-3.5" />
            {t('generateBatch')}
          </button>
          <button
            type="button"
            onClick={() => setActivePanel(activePanel === 'batches' ? 'none' : 'batches')}
            className="inline-flex items-center gap-1.5 rounded-lg border border-slate-300 bg-white px-3.5 py-2 text-xs font-medium text-slate-800 transition-colors hover:bg-slate-50 whitespace-nowrap dark:border-slate-700 dark:bg-slate-900 dark:text-slate-200 dark:hover:bg-slate-800"
          >
            <Database className="h-3.5 w-3.5" />
            {lang === 'zh-CN' ? '批次清单' : 'Batch list'}
          </button>
          <button
            type="button"
            onClick={() => setActivePanel(activePanel === 'sn_bind' ? 'none' : 'sn_bind')}
            className={`inline-flex items-center gap-1.5 rounded-lg border px-3.5 py-2 text-xs font-medium transition-colors whitespace-nowrap ${
              activePanel === 'sn_bind'
                ? 'border-blue-600 bg-blue-50 text-blue-700 dark:border-blue-500 dark:bg-blue-950/50 dark:text-blue-300'
                : 'border-slate-300 bg-white text-slate-800 hover:bg-slate-50 dark:border-slate-700 dark:bg-slate-900 dark:text-slate-200 dark:hover:bg-slate-800'
            }`}
          >
            <Link2 className="h-3.5 w-3.5" />
            {lang === 'zh-CN' ? 'SN 绑定台' : 'Bind Product SN'}
          </button>
          <button
            type="button"
            onClick={() => setActivePanel(activePanel === 'import' ? 'none' : 'import')}
            className="inline-flex items-center gap-1.5 rounded-lg border border-slate-300 bg-white px-3.5 py-2 text-xs font-medium text-slate-800 transition-colors hover:bg-slate-50 whitespace-nowrap dark:border-slate-700 dark:bg-slate-900 dark:text-slate-200 dark:hover:bg-slate-800"
          >
            <Upload className="h-3.5 w-3.5" />
            {t('importCsv')}
          </button>
          <button
            type="button"
            onClick={() => {
              const next = activePanel === 'outbound' ? 'none' : 'outbound';
              // Reuse the active list filter so "filter to a batch, then ship it"
              // does not require picking the same batch twice.
              if (next === 'outbound' && !outboundBatchNo && batchFilter !== 'all') {
                setOutboundBatchNo(batchFilter);
              }
              setActivePanel(next);
            }}
            className="inline-flex items-center gap-1.5 rounded-lg border border-slate-300 bg-white px-3.5 py-2 text-xs font-medium text-slate-800 transition-colors hover:bg-slate-50 whitespace-nowrap dark:border-slate-700 dark:bg-slate-900 dark:text-slate-200 dark:hover:bg-slate-800"
          >
            <Truck className="h-3.5 w-3.5" />
            {lang === 'zh-CN' ? '批量出库' : 'Batch outbound'}
          </button>
          <button
            id="btn-open-batch-epcis"
            type="button"
            onClick={() => {
              const next = activePanel === 'batch_epcis' ? 'none' : 'batch_epcis';
              if (next === 'batch_epcis') {
                if (selected.size > 0) {
                  setBatchEpcisScope('selected');
                } else {
                  setBatchEpcisScope('batch');
                  if (!batchEpcisBatchNo) {
                    setBatchEpcisBatchNo(batchFilter !== 'all' ? batchFilter : (batches[0]?.batchNo ?? ''));
                  }
                }
                setBatchEpcisError(null);
              }
              setActivePanel(next);
            }}
            className={`inline-flex items-center gap-1.5 rounded-lg border px-3.5 py-2 text-xs font-medium transition-colors whitespace-nowrap ${
              activePanel === 'batch_epcis'
                ? 'border-blue-600 bg-blue-50 text-blue-700 dark:border-blue-500 dark:bg-blue-950/50 dark:text-blue-300'
                : 'border-slate-300 bg-white text-slate-800 hover:bg-slate-50 dark:border-slate-700 dark:bg-slate-900 dark:text-slate-200 dark:hover:bg-slate-800'
            }`}
          >
            <GitBranch className="h-3.5 w-3.5" />
            {lang === 'zh-CN' ? '批量 EPCIS' : 'Batch EPCIS'}
          </button>
          <button
            type="button"
            onClick={() => void handleExport('csv')}
            className="inline-flex items-center gap-1.5 rounded-lg border border-slate-300 bg-white px-3.5 py-2 text-xs font-medium text-slate-800 transition-colors hover:bg-slate-50 whitespace-nowrap dark:border-slate-700 dark:bg-slate-900 dark:text-slate-200 dark:hover:bg-slate-800"
          >
            <Download className="h-3.5 w-3.5" />
            CSV ({selected.size > 0 ? selected.size : codes.length})
          </button>
          <button
            type="button"
            onClick={() => void handleExport('json')}
            className="inline-flex items-center gap-1.5 rounded-lg border border-slate-300 bg-white px-3 py-2 text-xs font-medium text-slate-700 transition-colors hover:bg-slate-50 whitespace-nowrap dark:border-slate-700 dark:bg-slate-900 dark:text-slate-300 dark:hover:bg-slate-800"
          >
            JSON
          </button>
        </div>
      </div>

      {/* Collapsible Panel: 1:1 Product SN Binding Workbench */}
      {activePanel === 'sn_bind' && (
        <SnBindingPanel
          lang={lang}
          batches={batches}
          codes={codes}
          onClose={() => setActivePanel('none')}
          onBoundSuccess={() => void loadCodes()}
        />
      )}

      {/* Collapsible Panel: Generate Cryptographic Batch (ergo-input strictly applied) */}
      {activePanel === 'generate' && (
        <form
          onSubmit={handleGenerate}
          className="rounded-xl border border-slate-200 bg-white p-6 dark:border-slate-800 dark:bg-slate-900 space-y-4"
        >
          <div className="flex items-center justify-between border-b border-slate-100 pb-3 dark:border-slate-800">
            <h2 className="text-base font-semibold text-slate-900 dark:text-slate-100">
              {lang === 'zh-CN' ? '新建加密防伪批次（Crockford Base32 + HMAC 校验位）' : 'Generate Cryptographic Serial Batch'}
            </h2>
            <button
              type="button"
              aria-label={t('close')}
              onClick={() => setActivePanel('none')}
              className="rounded p-1 text-slate-400 hover:bg-slate-100 dark:hover:bg-slate-800"
            >
              <X className="h-4 w-4" />
            </button>
          </div>

          {genError && (
            <div className="rounded-lg border border-rose-200 bg-rose-50 px-3.5 py-2 text-xs text-rose-700 dark:border-rose-900 dark:bg-rose-950/40 dark:text-rose-300">
              {genError}
            </div>
          )}

          {/* Code-format picker: unified single-box searchable combobox (click to pick or type to auto-filter). */}
          {codeSchemes.length > 0 && selectedScheme ? (
            <div className="space-y-2 rounded-lg border border-emerald-200 bg-emerald-50/70 px-3.5 py-3 text-xs text-emerald-900 dark:border-emerald-900/60 dark:bg-emerald-950/35 dark:text-emerald-200">
              <div className="flex flex-wrap items-center justify-between gap-2">
                <label htmlFor="gen-scheme" className="inline-flex items-center gap-1.5 font-medium">
                  <Boxes className="h-3.5 w-3.5 shrink-0 text-emerald-700 dark:text-emerald-400" />
                  {lang === 'zh-CN' ? '码制（可点击选择，也可直接输入搜索）' : 'Code format (click to select or type to filter)'}
                </label>
                <span className="font-mono text-[11px] text-emerald-700 dark:text-emerald-400">
                  {lang === 'zh-CN'
                    ? `前缀 ${selectedScheme.prefix} · 总长 ${selectedScheme.totalLength} 位（末 2 位校验位）`
                    : `Prefix ${selectedScheme.prefix} · ${selectedScheme.totalLength} chars (last 2 = check)`}
                </span>
              </div>
              <div className="flex flex-wrap items-center gap-3">
                <SearchableCombobox
                  id="gen-scheme"
                  size="sm"
                  value={selectedScheme.id}
                  options={schemeComboboxOptions}
                  onChange={(val) => {
                    if (val) setSelectedSchemeId(val);
                  }}
                  placeholder={
                    lang === 'zh-CN'
                      ? '选择或输入前缀 / 长度 / 归属组织自动过滤…'
                      : 'Select or type prefix / length / org to filter…'
                  }
                  emptyText={lang === 'zh-CN' ? '未找到匹配的码制' : 'No matching code formats'}
                  className="min-w-[260px] flex-1 max-w-lg"
                  inputClassName="font-mono border-emerald-300 dark:border-emerald-700"
                />
                <span className="text-[11px] text-emerald-700/80 dark:text-emerald-400/80">
                  {lang === 'zh-CN'
                    ? `共 ${codeSchemes.length} 个可用码制 · 新建码制请前往「码制管理」`
                    : `${codeSchemes.length} available · manage formats in Code Schemes`}
                </span>
              </div>
            </div>
          ) : (
            <div className="rounded-lg border border-amber-200 bg-amber-50 px-3.5 py-2 text-xs leading-relaxed text-amber-800 dark:border-amber-900/60 dark:bg-amber-950/40 dark:text-amber-300">
              <span className="font-medium">
                {lang === 'zh-CN' ? '尚未配置码制，无法生成防伪码。' : 'No code format configured — generation is disabled.'}
              </span>
              {lang === 'zh-CN'
                ? '请在「码制管理」创建首条码制（前缀 1–4 位 + 总长度 8–20 位）后再提交。'
                : 'Create the first format in Code Schemes (prefix 1–4 chars + total length 8–20) before submitting.'}
            </div>
          )}

          <div className="space-y-4">
            <div className="space-y-2">
              <div className="flex flex-wrap items-baseline justify-between gap-2">
                <label htmlFor="gen-sku" className="block text-sm font-medium text-slate-700 dark:text-slate-300">
                  {lang === 'zh-CN' ? '产品主数据 (SKU)' : 'Product master (SKU)'}
                </label>
                <span className="text-[11px] text-slate-500 dark:text-slate-400">
                  {lang === 'zh-CN'
                    ? '同框支持手动下拉选择，或直接输入 SKU 编码 / 产品名 / 品牌 / GTIN 实时过滤'
                    : 'Click to pick or type SKU code / product / brand / GTIN to filter live'}
                </span>
              </div>
              <div className="flex flex-wrap items-center gap-2">
                <SearchableCombobox
                  id="gen-sku"
                  required
                  clearable
                  value={skuId}
                  selectedLabel={
                    selectedSku ? `${selectedSku.skuCode} v${selectedSku.version} · ${selectedSku.productName}` : ''
                  }
                  options={skuComboboxOptions}
                  totalCount={skuTotalActive}
                  loading={skuSearching}
                  onSearchChange={(q) => setSkuSearchQuery(q)}
                  onChange={(val) => {
                    setSkuId(val);
                    const found = activeSkus.find((k) => k.id === val) ?? null;
                    setSelectedSkuObj(found);
                  }}
                  placeholder={
                    lang === 'zh-CN'
                      ? '点击选择 SKU，或输入编码 / 名称 / 品牌 / GTIN 自动过滤…'
                      : 'Click to select SKU, or type code / name / brand / GTIN…'
                  }
                  loadingText={lang === 'zh-CN' ? '正在检索 SKU…' : 'Searching SKUs…'}
                  emptyText={
                    skuSearchQuery.trim()
                      ? lang === 'zh-CN'
                        ? `未找到包含「${skuSearchQuery.trim()}」的生效 SKU`
                        : `No active SKU matching "${skuSearchQuery.trim()}"`
                      : lang === 'zh-CN'
                        ? '暂无生效 SKU，请点击右侧「新建 SKU」创建'
                        : 'No active SKU yet — click "New SKU"'
                  }
                  moreHintText={(shown, total) =>
                    lang === 'zh-CN'
                      ? `已显示前 ${shown} 条，共 ${total.toLocaleString()} 个生效 SKU — 继续输入关键词精准过滤`
                      : `Showing ${shown} of ${total.toLocaleString()} active SKUs — type more to narrow`
                  }
                  className="ergo-input min-w-[260px] flex-1"
                />
                <button
                  type="button"
                  onClick={() => setShowSkuForm((v) => !v)}
                  className="whitespace-nowrap rounded-lg border border-blue-300 bg-blue-50 px-3 py-2 text-xs font-medium text-blue-800 hover:bg-blue-100 dark:border-blue-800 dark:bg-blue-950/40 dark:text-blue-200"
                >
                  {showSkuForm ? t('cancel') : lang === 'zh-CN' ? '新建 SKU' : 'New SKU'}
                </button>
              </div>
              {!skuSearching && skuTotalActive === 0 && !skuSearchQuery.trim() && (
                <p className="text-xs text-amber-700 dark:text-amber-400">
                  {lang === 'zh-CN'
                    ? '尚无启用的 SKU：请到「主数据管理」创建，或点「新建 SKU」在此创建首条。'
                    : 'No active SKU yet: create one in Master Data or use "New SKU".'}
                </p>
              )}

              {selectedSku && (
                <div className="rounded-lg border border-slate-200 bg-slate-50 px-3.5 py-3 text-xs text-slate-700 dark:border-slate-700 dark:bg-slate-800/60 dark:text-slate-300">
                  <div className="grid grid-cols-2 gap-x-4 gap-y-1">
                    <span>{lang === 'zh-CN' ? '产品名称' : 'Product'}: <b className="font-medium">{selectedSku.productName}</b></span>
                    <span>{lang === 'zh-CN' ? '品牌' : 'Brand'}: <b className="font-medium">{selectedSku.brand}</b></span>
                    <span>
                      GTIN:{' '}
                      {normalizeOptionalGtin(selectedSku.gtin) ? (
                        <b className="font-mono font-medium">{normalizeOptionalGtin(selectedSku.gtin)}</b>
                      ) : (
                        <span className="rounded bg-amber-50 px-1.5 py-0.5 font-sans text-[11px] font-normal text-amber-700 dark:bg-amber-500/10 dark:text-amber-400">
                          {lang === 'zh-CN' ? '内部标识（无 GTIN）' : 'internal ID (no GTIN)'}
                        </span>
                      )}
                    </span>
                    <span>{lang === 'zh-CN' ? '规格 / 分类' : 'Spec / Category'}: <b className="font-medium">{selectedSku.spec || '—'} / {selectedSku.category || '—'}</b></span>
                  </div>
                  <p className="mt-2 text-[11px] text-slate-500 dark:text-slate-400">
                    {lang === 'zh-CN'
                      ? '产品信息由 SKU 主数据带出并快照到批次与单码，此处只读；修订请在主数据页新建版本。'
                      : 'Product identity is snapshotted from the SKU master row (read-only); revise it by creating a new version in Master Data.'}
                  </p>
                </div>
              )}
            </div>

            {showSkuForm && (
              <div className="space-y-3 rounded-lg border border-blue-200 bg-blue-50/40 p-4 dark:border-blue-900 dark:bg-blue-950/20">
                <p className="text-xs font-medium text-blue-900 dark:text-blue-200">
                  {lang === 'zh-CN'
                    ? '新建 SKU（同名 skuCode 会自动生成下一版本，旧版本自动停用）'
                    : 'New SKU (same skuCode appends the next version and retires the old one)'}
                </p>
                <div className="grid grid-cols-2 gap-3">
                  <input
                    type="text"
                    value={skuDraft.skuCode}
                    onChange={(e) => setSkuDraft({ ...skuDraft, skuCode: e.target.value.toUpperCase() })}
                    placeholder={lang === 'zh-CN' ? 'SKU 编码，如 SN-PRO-01' : 'SKU code, e.g. SN-PRO-01'}
                    className="ergo-input rounded-lg border border-slate-300 bg-white px-3 py-2 text-xs dark:border-slate-700 dark:bg-slate-950 dark:text-slate-100"
                  />
                  <input
                    type="text"
                    value={skuDraft.gtin}
                    onChange={(e) => setSkuDraft({ ...skuDraft, gtin: e.target.value })}
                    placeholder="GS1 GTIN, optional (8-14 digits)"
                    className="ergo-input rounded-lg border border-slate-300 bg-white px-3 py-2 font-mono text-xs dark:border-slate-700 dark:bg-slate-950 dark:text-slate-100"
                  />
                  <input
                    type="text"
                    value={skuDraft.productName}
                    onChange={(e) => setSkuDraft({ ...skuDraft, productName: e.target.value })}
                    placeholder={lang === 'zh-CN' ? '产品名称' : 'Product name'}
                    className="ergo-input rounded-lg border border-slate-300 bg-white px-3 py-2 text-xs dark:border-slate-700 dark:bg-slate-950 dark:text-slate-100"
                  />
                  <input
                    type="text"
                    value={skuDraft.brand}
                    onChange={(e) => setSkuDraft({ ...skuDraft, brand: e.target.value })}
                    placeholder={lang === 'zh-CN' ? '品牌' : 'Brand'}
                    className="ergo-input rounded-lg border border-slate-300 bg-white px-3 py-2 text-xs dark:border-slate-700 dark:bg-slate-950 dark:text-slate-100"
                  />
                </div>
                <button
                  type="button"
                  disabled={skuSaving || !skuDraft.skuCode.trim() || !skuDraft.productName.trim()}
                  onClick={() => void handleCreateSku()}
                  className="rounded-lg bg-blue-700 px-3.5 py-2 text-xs font-medium text-white hover:bg-blue-800 disabled:opacity-50 dark:bg-blue-600"
                >
                  {skuSaving ? t('loading') : lang === 'zh-CN' ? '创建并选中' : 'Create & select'}
                </button>
              </div>
            )}

            <div className="space-y-1">
              <label htmlFor="gen-batch" className="block text-sm font-medium text-slate-700 dark:text-slate-300">
                {lang === 'zh-CN' ? '生产批次号' : 'Batch Number'}
              </label>
              <input
                id="gen-batch"
                type="text"
                required
                value={batchNo}
                onChange={(e) => setBatchNo(e.target.value)}
                className="ergo-input block rounded-lg border border-slate-300 bg-white px-3.5 py-2 font-mono text-sm text-slate-900 focus:border-blue-600 focus:outline-none dark:border-slate-700 dark:bg-slate-950 dark:text-slate-100"
              />
            </div>

            <div className="space-y-1">
              <label htmlFor="gen-origin" className="block text-sm font-medium text-slate-700 dark:text-slate-300">
                {lang === 'zh-CN' ? '产地 / 工厂' : 'Origin / Facility'}
              </label>
              <input
                id="gen-origin"
                type="text"
                value={origin}
                onChange={(e) => setOrigin(e.target.value)}
                className="ergo-input block rounded-lg border border-slate-300 bg-white px-3.5 py-2 text-sm text-slate-900 focus:border-blue-600 focus:outline-none dark:border-slate-700 dark:bg-slate-950 dark:text-slate-100"
              />
            </div>

            <div className="grid grid-cols-2 gap-3">
              <div className="space-y-1">
                <label htmlFor="gen-mfg" className="block text-sm font-medium text-slate-700 dark:text-slate-300">
                  {lang === 'zh-CN' ? '生产日期' : 'Manufacture date'}
                </label>
                <input
                  id="gen-mfg"
                  type="date"
                  value={mfgDate}
                  onChange={(e) => setMfgDate(e.target.value)}
                  className="ergo-input block w-full rounded-lg border border-slate-300 bg-white px-3.5 py-2 text-sm text-slate-900 focus:border-blue-600 focus:outline-none dark:border-slate-700 dark:bg-slate-950 dark:text-slate-100"
                />
              </div>
              <div className="space-y-1.5">
                <div className="flex items-center justify-between gap-2">
                  <label htmlFor="gen-exp" className="block text-sm font-medium text-slate-700 dark:text-slate-300">
                    {lang === 'zh-CN' ? '产品保质期至（选填）' : 'Product shelf-life / expiry (optional)'}
                  </label>
                  {expDate && (
                    <button
                      type="button"
                      onClick={() => setExpDate('')}
                      className="text-[11px] text-slate-500 hover:text-slate-800 dark:text-slate-400 dark:hover:text-slate-200"
                    >
                      {lang === 'zh-CN' ? '清空' : 'Clear'}
                    </button>
                  )}
                </div>
                <input
                  id="gen-exp"
                  type="date"
                  value={expDate}
                  onChange={(e) => setExpDate(e.target.value)}
                  className="ergo-input block w-full rounded-lg border border-slate-300 bg-white px-3.5 py-2 text-sm text-slate-900 focus:border-blue-600 focus:outline-none dark:border-slate-700 dark:bg-slate-950 dark:text-slate-100"
                />
                <div className="flex flex-wrap items-center gap-1.5">
                  {[
                    { months: 6, zh: '6月', en: '6M' },
                    { months: 12, zh: '1年', en: '1Y' },
                    { months: 24, zh: '2年', en: '2Y' },
                    { months: 36, zh: '3年', en: '3Y' },
                    { months: 60, zh: '5年', en: '5Y' },
                  ].map((preset) => {
                    const targetDate = addMonthsToIsoDate(mfgDate, preset.months);
                    const active = expDate === targetDate;
                    return (
                      <button
                        key={preset.months}
                        type="button"
                        onClick={() => setExpDate(targetDate)}
                        className={`rounded-md border px-2 py-0.5 text-xs font-medium transition-colors ${
                          active
                            ? 'border-blue-600 bg-blue-50 text-blue-700 dark:border-blue-500 dark:bg-blue-950/60 dark:text-blue-300'
                            : 'border-slate-200 bg-slate-50 text-slate-600 hover:border-slate-300 hover:bg-slate-100 dark:border-slate-700 dark:bg-slate-800/60 dark:text-slate-300 dark:hover:bg-slate-800'
                        }`}
                      >
                        {lang === 'zh-CN' ? preset.zh : preset.en}
                      </button>
                    );
                  })}
                </div>
              </div>
            </div>

            <div className="space-y-1.5">
              <label htmlFor="gen-warranty" className="block text-sm font-medium text-slate-700 dark:text-slate-300">
                {lang === 'zh-CN' ? '保修期（月，0 表示不保修）' : 'Warranty months (0 = none)'}
              </label>
              <div className="flex flex-wrap items-center gap-2">
                <input
                  id="gen-warranty"
                  type="number"
                  min={0}
                  max={600}
                  value={warrantyMonths}
                  onChange={(e) => setWarrantyMonths(e.target.value)}
                  className="ergo-input block rounded-lg border border-slate-300 bg-white px-3.5 py-2 font-mono text-sm text-slate-900 focus:border-blue-600 focus:outline-none dark:border-slate-700 dark:bg-slate-950 dark:text-slate-100"
                />
                <div className="flex flex-wrap items-center gap-1.5">
                  {[24, 36, 60].map((m) => {
                    const active = warrantyMonths === String(m);
                    return (
                      <button
                        key={m}
                        type="button"
                        onClick={() => setWarrantyMonths(String(m))}
                        className={`rounded-md border px-2.5 py-1 font-mono text-xs font-medium transition-colors ${
                          active
                            ? 'border-blue-600 bg-blue-50 text-blue-700 dark:border-blue-500 dark:bg-blue-950/60 dark:text-blue-300'
                            : 'border-slate-200 bg-slate-50 text-slate-600 hover:border-slate-300 hover:bg-slate-100 dark:border-slate-700 dark:bg-slate-800/60 dark:text-slate-300 dark:hover:bg-slate-800'
                        }`}
                      >
                        {lang === 'zh-CN' ? `${m} 月` : `${m}m`}
                      </button>
                    );
                  })}
                </div>
              </div>
            </div>

            <div className="space-y-1">
              <label htmlFor="gen-qty" className="block text-sm font-medium text-slate-700 dark:text-slate-300">
                {lang === 'zh-CN' ? '生码数量 (1-500)' : 'Quantity (1-500)'}
              </label>
              <input
                id="gen-qty"
                type="number"
                min={1}
                max={500}
                required
                value={quantity}
                onChange={(e) => setQuantity(e.target.value)}
                className="ergo-input block rounded-lg border border-slate-300 bg-white px-3.5 py-2 font-mono text-sm text-slate-900 focus:border-blue-600 focus:outline-none dark:border-slate-700 dark:bg-slate-950 dark:text-slate-100"
              />
            </div>

            <label className="inline-flex items-center gap-2 text-sm text-slate-700 dark:text-slate-300">
              <input
                type="checkbox"
                checked={autoActivate}
                onChange={(e) => setAutoActivate(e.target.checked)}
                className="h-4 w-4 rounded border-slate-300 text-blue-600"
              />
              <span>
                {lang === 'zh-CN'
                  ? '生码后立即激活（取消勾选则处于未激活库存态）'
                  : 'Activate codes immediately upon generation'}
              </span>
            </label>
          </div>

          <div className="flex items-center gap-3 pt-2">
            <button
              type="submit"
              disabled={generating || !selectedScheme}
              className="rounded-lg bg-blue-700 px-5 py-2 text-sm font-medium text-white hover:bg-blue-800 disabled:opacity-50 dark:bg-blue-600 dark:hover:bg-blue-500"
            >
              {generating ? t('loading') : t('generateBatch')}
            </button>
            <button
              type="button"
              onClick={() => setActivePanel('none')}
              className="rounded-lg border border-slate-300 px-4 py-2 text-sm font-medium text-slate-700 hover:bg-slate-50 dark:border-slate-700 dark:text-slate-300 dark:hover:bg-slate-800"
            >
              {t('cancel')}
            </button>
          </div>
        </form>
      )}

      {/* Collapsible Panel: Batch list (production layer of the four-layer model) */}
      {activePanel === 'batches' && (
        <div className="rounded-xl border border-slate-200 bg-white p-6 dark:border-slate-800 dark:bg-slate-900">
          <div className="flex items-center justify-between border-b border-slate-100 pb-3 dark:border-slate-800">
            <div>
              <h2 className="text-base font-semibold text-slate-900 dark:text-slate-100">
                {lang === 'zh-CN' ? '批次清单 · 生产级' : 'Batch List · Production Layer'}
              </h2>
              <p className="mt-0.5 text-xs text-slate-500 dark:text-slate-400">
                {lang === 'zh-CN'
                  ? '每行一个批次（强引用 SKU · 产品字段快照）；点击行展开该批次的防伪码。'
                  : 'One row per batch (strong SKU reference · product snapshot); click a row to expand its serial codes.'}
              </p>
            </div>
            <button
              type="button"
              aria-label={t('close')}
              onClick={() => setActivePanel('none')}
              className="rounded p-1 text-slate-400 hover:bg-slate-100 dark:hover:bg-slate-800"
            >
              <X className="h-4 w-4" />
            </button>
          </div>

          <div className="mt-4 overflow-x-auto">
            <table className="w-full text-left text-xs">
              <thead>
                <tr className="border-b border-slate-100 bg-slate-50/70 text-slate-500 dark:border-slate-800 dark:bg-slate-900/60 dark:text-slate-400">
                  <th className="w-8 px-3 py-2.5" />
                  <th className="px-3 py-2.5 font-medium">{lang === 'zh-CN' ? '批次号' : 'Batch No'}</th>
                  <th className="px-3 py-2.5 font-medium">{lang === 'zh-CN' ? '产品（SKU 快照）' : 'Product (SKU snapshot)'}</th>
                  <th className="px-3 py-2.5 font-medium">{lang === 'zh-CN' ? 'SKU 编码' : 'SKU Code'}</th>
                  <th className="px-3 py-2.5 font-medium">{lang === 'zh-CN' ? 'GTIN' : 'GTIN'}</th>
                  <th className="px-3 py-2.5 font-medium text-right">{lang === 'zh-CN' ? '码数（已激活）' : 'Codes (activated)'}</th>
                  <th className="px-3 py-2.5 font-medium">{lang === 'zh-CN' ? '生产 / 失效' : 'Mfg / Exp'}</th>
                  <th className="px-3 py-2.5 font-medium">{lang === 'zh-CN' ? '创建时间' : 'Created'}</th>
                </tr>
              </thead>
              <tbody className="divide-y divide-slate-100 dark:divide-slate-800/80">
                {batches.length === 0 ? (
                  <tr>
                    <td colSpan={8} className="px-4 py-8 text-center text-slate-500">
                      {t('noData')}
                    </td>
                  </tr>
                ) : (
                  batches.map((b) => {
                    const batchCodes = codes.filter((c) => c.batchNo === b.batchNo);
                    const expanded = expandedBatchId === b.id;
                    return (
                      <React.Fragment key={b.id}>
                        <tr
                          onClick={() => setExpandedBatchId(expanded ? null : b.id)}
                          className="cursor-pointer hover:bg-slate-50/70 dark:hover:bg-slate-800/40"
                        >
                          <td className="px-3 py-2.5 text-slate-400">
                            {expanded ? '▾' : '▸'}
                          </td>
                          <td className="px-3 py-2.5 font-mono font-medium text-slate-900 dark:text-slate-100 whitespace-nowrap">
                            {b.batchNo}
                          </td>
                          <td className="px-3 py-2.5 text-slate-700 dark:text-slate-300">
                            {b.productName}
                            <span className="ml-1 text-slate-400 dark:text-slate-500">{b.brand}</span>
                          </td>
                          <td className="px-3 py-2.5 font-mono text-slate-700 dark:text-slate-300">{b.sku}</td>
                          <td className="px-3 py-2.5 font-mono text-slate-700 dark:text-slate-300">
                            {normalizeOptionalGtin(b.gtin) || (lang === 'zh-CN' ? '—（内部标识）' : '— (internal ID)')}
                          </td>
                          <td className="px-3 py-2.5 text-right font-mono tabular-nums text-slate-700 dark:text-slate-300">
                            {b.totalCodes}
                            <span className="text-slate-400 dark:text-slate-500">（{b.activatedCount}）</span>
                          </td>
                          <td className="px-3 py-2.5 whitespace-nowrap text-slate-600 dark:text-slate-400">
                            {b.mfgDate || '—'} / {b.expDate || '—'}
                          </td>
                          <td className="px-3 py-2.5 whitespace-nowrap text-slate-600 dark:text-slate-400">
                            {b.createdAt ? b.createdAt.slice(0, 10) : '—'}
                          </td>
                        </tr>
                        {expanded && (
                          <tr className="bg-slate-50/60 dark:bg-slate-900/40">
                            <td colSpan={8} className="px-6 py-3">
                              {batchCodes.length === 0 ? (
                                <p className="text-xs text-slate-500">
                                  {lang === 'zh-CN'
                                    ? '该批次的码未包含在当前列表（受筛选影响），请在主列表中按批次号筛选。'
                                    : 'This batch has no codes in the current list (filtered out); use the batch filter in the main list.'}
                                </p>
                              ) : (
                                <ul className="space-y-1">
                                  {batchCodes.map((c) => (
                                    <li
                                      key={c.code}
                                      className="flex flex-wrap items-center gap-x-4 gap-y-1 text-[11px] text-slate-700 dark:text-slate-300"
                                    >
                                      <code className="font-mono font-medium">{c.code}</code>
                                      <span className="text-slate-500 dark:text-slate-400">
                                        {c.status === 'active'
                                          ? lang === 'zh-CN' ? '已激活' : 'active'
                                          : c.status === 'revoked'
                                            ? lang === 'zh-CN' ? '已作废' : 'revoked'
                                            : lang === 'zh-CN' ? '未激活' : 'unactivated'}
                                      </span>
                                      <span className="text-slate-500 dark:text-slate-400 tabular-nums">
                                        {lang === 'zh-CN' ? `${c.scanCount} 次扫码` : `${c.scanCount} scans`}
                                      </span>
                                      <button
                                        type="button"
                                        onClick={(e) => {
                                          e.stopPropagation();
                                          void openDetail(c.code);
                                        }}
                                        className="font-medium text-blue-600 hover:underline dark:text-blue-400"
                                      >
                                        {lang === 'zh-CN' ? '详情' : 'Detail'}
                                      </button>
                                    </li>
                                  ))}
                                </ul>
                              )}
                            </td>
                          </tr>
                        )}
                      </React.Fragment>
                    );
                  })
                )}
              </tbody>
            </table>
          </div>
        </div>
      )}

      {/* Collapsible Panel: Batch outbound (whole batch -> one dealer) */}
      {activePanel === 'outbound' && (
        <form
          onSubmit={handleBatchOutbound}
          className="rounded-xl border border-slate-200 bg-white p-6 dark:border-slate-800 dark:bg-slate-900 space-y-4"
        >
          <div className="flex items-center justify-between border-b border-slate-100 pb-3 dark:border-slate-800">
            <div>
              <h2 className="text-base font-semibold text-slate-900 dark:text-slate-100">
                {lang === 'zh-CN' ? '按批次批量出库' : 'Batch outbound'}
              </h2>
              <p className="mt-0.5 text-xs text-slate-500 dark:text-slate-400">
                {lang === 'zh-CN'
                  ? '整批一次性出库给同一经销商与保修政策；每枚码写入独立的 EPCIS 出库事件，已作废的码自动跳过。'
                  : 'Ships an entire batch to one dealer and policy; each code gets its own EPCIS event and revoked codes are skipped.'}
              </p>
            </div>
            <button
              type="button"
              aria-label={t('close')}
              onClick={() => setActivePanel('none')}
              className="rounded p-1 text-slate-400 hover:bg-slate-100 dark:hover:bg-slate-800"
            >
              <X className="h-4 w-4" />
            </button>
          </div>

          {outboundError && (
            <div className="rounded-lg border border-rose-200 bg-rose-50 px-3.5 py-2 text-xs text-rose-700 dark:border-rose-900 dark:bg-rose-950/40 dark:text-rose-300">
              {outboundError}
            </div>
          )}

          <div className="grid gap-3 sm:grid-cols-2 lg:grid-cols-3">
            <div className="space-y-1">
              <label htmlFor="outbound-batch" className="block text-xs font-medium text-slate-600 dark:text-slate-400">
                {lang === 'zh-CN' ? '生产批次' : 'Batch'}
              </label>
              <select
                id="outbound-batch"
                value={outboundBatchNo}
                onChange={(e) => setOutboundBatchNo(e.target.value)}
                className="ergo-input block w-full rounded-lg border border-slate-300 bg-white px-3 py-2 text-xs text-slate-900 dark:border-slate-700 dark:bg-slate-950 dark:text-slate-100"
                required
              >
                <option value="">{lang === 'zh-CN' ? '请选择批次' : 'Select a batch'}</option>
                {batches.map((b) => (
                  <option key={b.id} value={b.batchNo}>
                    {b.batchNo} ({b.totalCodes})
                  </option>
                ))}
              </select>
            </div>

            <div className="space-y-1">
              <label htmlFor="outbound-dealer" className="block text-xs font-medium text-slate-600 dark:text-slate-400">
                {lang === 'zh-CN' ? '经销商' : 'Dealer'}
              </label>
              <select
                id="outbound-dealer"
                value={outboundDealerId}
                onChange={(e) => setOutboundDealerId(e.target.value)}
                className="ergo-input block w-full rounded-lg border border-slate-300 bg-white px-3 py-2 text-xs text-slate-900 dark:border-slate-700 dark:bg-slate-950 dark:text-slate-100"
                required
              >
                <option value="">{lang === 'zh-CN' ? '请选择经销商' : 'Select a dealer'}</option>
                {dealers
                  .filter((d) => d.contractStatus === 'active')
                  .map((d) => (
                    <option key={d.id} value={d.id}>
                      {d.name}
                      {d.authorizedRegion ? ` · ${d.authorizedRegion}` : ''}
                    </option>
                  ))}
              </select>
            </div>

            <div className="space-y-1">
              <label htmlFor="outbound-policy" className="block text-xs font-medium text-slate-600 dark:text-slate-400">
                {lang === 'zh-CN' ? '保修政策' : 'Warranty policy'}
              </label>
              <select
                id="outbound-policy"
                value={outboundPolicyId}
                onChange={(e) => setOutboundPolicyId(e.target.value)}
                className="ergo-input block w-full rounded-lg border border-slate-300 bg-white px-3 py-2 text-xs text-slate-900 dark:border-slate-700 dark:bg-slate-950 dark:text-slate-100"
              >
                <option value="">{lang === 'zh-CN' ? '使用批次默认政策' : 'Use the batch default'}</option>
                {policies
                  .filter((p) => p.status === 'active')
                  .map((p) => (
                    <option key={p.id} value={p.id}>
                      {p.name} v{p.version} · {p.months}m
                    </option>
                  ))}
              </select>
            </div>

            <div className="space-y-1">
              <label htmlFor="outbound-date" className="block text-xs font-medium text-slate-600 dark:text-slate-400">
                {lang === 'zh-CN' ? '出库日期' : 'Outbound date'}
              </label>
              <input
                id="outbound-date"
                type="date"
                value={outboundDate}
                onChange={(e) => setOutboundDate(e.target.value)}
                className="ergo-input block w-full rounded-lg border border-slate-300 bg-white px-3 py-2 text-xs text-slate-900 dark:border-slate-700 dark:bg-slate-950 dark:text-slate-100"
              />
            </div>

            <div className="space-y-1">
              <label htmlFor="outbound-status" className="block text-xs font-medium text-slate-600 dark:text-slate-400">
                {lang === 'zh-CN' ? '保修状态' : 'Warranty status'}
              </label>
              <select
                id="outbound-status"
                value={outboundStatus}
                onChange={(e) => setOutboundStatus(e.target.value)}
                className="ergo-input block w-full rounded-lg border border-slate-300 bg-white px-3 py-2 text-xs text-slate-900 dark:border-slate-700 dark:bg-slate-950 dark:text-slate-100"
              >
                <option value="active">{lang === 'zh-CN' ? '生效中' : 'Active'}</option>
                <option value="pending">{lang === 'zh-CN' ? '待生效' : 'Pending'}</option>
                <option value="expired">{lang === 'zh-CN' ? '已过期' : 'Expired'}</option>
                <option value="void">{lang === 'zh-CN' ? '已作废' : 'Void'}</option>
              </select>
            </div>
          </div>

          <div className="flex items-center gap-3">
            <button
              type="submit"
              disabled={outboundSubmitting}
              className="rounded-lg bg-blue-700 px-4 py-2 text-xs font-medium text-white hover:bg-blue-800 disabled:opacity-50 dark:bg-blue-600"
            >
              {outboundSubmitting ? t('loading') : lang === 'zh-CN' ? '确认出库' : 'Ship batch'}
            </button>
            <button
              type="button"
              onClick={() => setActivePanel('none')}
              className="rounded-lg border border-slate-300 px-3 py-2 text-xs font-medium text-slate-700 hover:bg-slate-50 dark:border-slate-700 dark:text-slate-300"
            >
              {t('cancel')}
            </button>
          </div>
        </form>
      )}

      {/* Collapsible Panel: Batch Append EPCIS Traceability Events */}
      {activePanel === 'batch_epcis' && (
        <form
          onSubmit={handleBatchEpcisSubmit}
          className="rounded-xl border border-slate-200 bg-white p-6 dark:border-slate-800 dark:bg-slate-900 space-y-4"
        >
          <div className="flex items-center justify-between border-b border-slate-100 pb-3 dark:border-slate-800">
            <div>
              <h2 className="text-base font-semibold text-slate-900 dark:text-slate-100">
                {lang === 'zh-CN' ? '批量追加 OpenEPCIS 2.0 溯源事件' : 'Batch Append OpenEPCIS 2.0 Events'}
              </h2>
              <p className="mt-0.5 text-xs text-slate-500 dark:text-slate-400">
                {lang === 'zh-CN'
                  ? '无需逐枚点开修改：可一键为已勾选防伪码或整个批次统一写入物流、质检、收货、上架等溯源节点；也可在「批量导入 → EPCIS 溯源」通过 CSV 批量导入。'
                  : 'Append a traceability milestone to selected codes or an entire batch at once, or upload a CSV under Import -> EPCIS.'}
              </p>
            </div>
            <button
              type="button"
              aria-label={t('close')}
              onClick={() => setActivePanel('none')}
              className="rounded p-1 text-slate-400 hover:bg-slate-100 dark:hover:bg-slate-800"
            >
              <X className="h-4 w-4" />
            </button>
          </div>

          {batchEpcisError && (
            <div className="rounded-lg border border-rose-200 bg-rose-50 px-3.5 py-2 text-xs text-rose-700 dark:border-rose-900 dark:bg-rose-950/40 dark:text-rose-300">
              {batchEpcisError}
            </div>
          )}

          <div className="flex flex-wrap items-center gap-2">
            <span className="text-xs font-medium text-slate-600 dark:text-slate-400">
              {lang === 'zh-CN' ? '目标范围' : 'Target scope'}
            </span>
            <div className="flex items-center rounded-lg bg-slate-100 p-0.5 dark:bg-slate-800">
              <button
                type="button"
                onClick={() => setBatchEpcisScope('selected')}
                className={`rounded-md px-2.5 py-1 text-xs font-medium transition-colors whitespace-nowrap ${
                  batchEpcisScope === 'selected'
                    ? 'bg-white text-slate-900 shadow-xs dark:bg-slate-700 dark:text-white'
                    : 'text-slate-600 hover:text-slate-900 dark:text-slate-400'
                }`}
              >
                {lang === 'zh-CN' ? `已勾选防伪码 (${selected.size})` : `Selected codes (${selected.size})`}
              </button>
              <button
                type="button"
                onClick={() => setBatchEpcisScope('batch')}
                className={`rounded-md px-2.5 py-1 text-xs font-medium transition-colors whitespace-nowrap ${
                  batchEpcisScope === 'batch'
                    ? 'bg-white text-slate-900 shadow-xs dark:bg-slate-700 dark:text-white'
                    : 'text-slate-600 hover:text-slate-900 dark:text-slate-400'
                }`}
              >
                {lang === 'zh-CN' ? '按整批追加' : 'Whole batch'}
              </button>
            </div>
          </div>

          <div className="grid grid-cols-1 gap-4 sm:grid-cols-2 lg:grid-cols-4">
            {batchEpcisScope === 'batch' && (
              <div className="space-y-1">
                <label htmlFor="batch-epcis-batch" className="block text-xs font-medium text-slate-600 dark:text-slate-400">
                  {lang === 'zh-CN' ? '选择批次' : 'Batch'}
                </label>
                <select
                  id="batch-epcis-batch"
                  value={batchEpcisBatchNo}
                  onChange={(e) => setBatchEpcisBatchNo(e.target.value)}
                  className="ergo-input block w-full rounded-lg border border-slate-300 bg-white px-3 py-2 text-xs text-slate-900 dark:border-slate-700 dark:bg-slate-950 dark:text-slate-100"
                >
                  <option value="">{lang === 'zh-CN' ? '请选择批次' : 'Select a batch'}</option>
                  {batches.map((b) => (
                    <option key={b.id} value={b.batchNo}>
                      {b.batchNo} · {b.productName} ({b.totalCodes})
                    </option>
                  ))}
                </select>
              </div>
            )}

            <div className="space-y-1">
              <label htmlFor="batch-epcis-step" className="block text-xs font-medium text-slate-600 dark:text-slate-400">
                {lang === 'zh-CN' ? '业务环节 (bizStep)' : 'Business step (bizStep)'}
              </label>
              <select
                id="batch-epcis-step"
                value={batchEpcisStep}
                onChange={(e) => setBatchEpcisStep(e.target.value as EpcisBizStep)}
                className="ergo-input block w-full rounded-lg border border-slate-300 bg-white px-3 py-2 text-xs text-slate-900 dark:border-slate-700 dark:bg-slate-950 dark:text-slate-100"
              >
                <option value="commissioning">commissioning（赋码生产）</option>
                <option value="packing">packing（装箱聚合）</option>
                <option value="inspecting">inspecting（质检抽检）</option>
                <option value="shipping">shipping（出库发运）</option>
                <option value="receiving">receiving（渠道收货）</option>
                <option value="stocking">stocking（门店上架）</option>
                <option value="retail_selling">retail_selling（终端售出）</option>
              </select>
            </div>

            <div className="space-y-1">
              <label htmlFor="batch-epcis-disp" className="block text-xs font-medium text-slate-600 dark:text-slate-400">
                {lang === 'zh-CN' ? '流转状态 (disposition)' : 'Disposition'}
              </label>
              <select
                id="batch-epcis-disp"
                value={batchEpcisDisp}
                onChange={(e) => setBatchEpcisDisp(e.target.value as EpcisDisposition)}
                className="ergo-input block w-full rounded-lg border border-slate-300 bg-white px-3 py-2 text-xs text-slate-900 dark:border-slate-700 dark:bg-slate-950 dark:text-slate-100"
              >
                <option value="active">active（有效）</option>
                <option value="in_transit">in_transit（在途）</option>
                <option value="sellable_accessible">sellable_accessible（可售）</option>
                <option value="retail_sold">retail_sold（已售）</option>
                <option value="recalled">recalled（召回）</option>
              </select>
            </div>

            <div className="space-y-1">
              <label htmlFor="batch-epcis-loc" className="block text-xs font-medium text-slate-600 dark:text-slate-400">
                {lang === 'zh-CN' ? '业务节点 / 仓库地点' : 'Business location'}
              </label>
              <input
                id="batch-epcis-loc"
                type="text"
                value={batchEpcisLoc}
                onChange={(e) => setBatchEpcisLoc(e.target.value)}
                placeholder={lang === 'zh-CN' ? '如：华东仓 / 上海旗舰店' : 'e.g. East China Hub'}
                className="ergo-input block w-full rounded-lg border border-slate-300 bg-white px-3 py-2 text-xs text-slate-900 dark:border-slate-700 dark:bg-slate-950 dark:text-slate-100"
              />
            </div>

            <div className="space-y-1 sm:col-span-2">
              <label htmlFor="batch-epcis-note" className="block text-xs font-medium text-slate-600 dark:text-slate-400">
                {lang === 'zh-CN' ? '备注说明（可选）' : 'Note (optional)'}
              </label>
              <input
                id="batch-epcis-note"
                type="text"
                value={batchEpcisNote}
                onChange={(e) => setBatchEpcisNote(e.target.value)}
                placeholder={lang === 'zh-CN' ? '如：顺丰冷链发往华南总代，运单号 SF123456' : 'e.g. Dispatched via cold-chain carrier'}
                className="ergo-input block w-full rounded-lg border border-slate-300 bg-white px-3 py-2 text-xs text-slate-900 dark:border-slate-700 dark:bg-slate-950 dark:text-slate-100"
              />
            </div>
          </div>

          <div className="flex items-center gap-3">
            <button
              id="btn-submit-batch-epcis"
              type="submit"
              disabled={batchEpcisSubmitting}
              className="rounded-lg bg-blue-700 px-4 py-2 text-xs font-medium text-white hover:bg-blue-800 disabled:opacity-50 dark:bg-blue-600"
            >
              {batchEpcisSubmitting ? t('loading') : lang === 'zh-CN' ? '确认批量追加 EPCIS' : 'Append EPCIS Events'}
            </button>
            <button
              type="button"
              onClick={() => setActivePanel('none')}
              className="rounded-lg border border-slate-300 px-3 py-2 text-xs font-medium text-slate-700 hover:bg-slate-50 dark:border-slate-700 dark:text-slate-300"
            >
              {t('cancel')}
            </button>
          </div>
        </form>
      )}

      {/* Collapsible Panel: CSV Import & Templates */}
      {activePanel === 'import' && (
        <form
          onSubmit={handleImportSubmit}
          className="rounded-xl border border-slate-200 bg-white p-6 dark:border-slate-800 dark:bg-slate-900 space-y-4"
        >
          <div className="flex items-center justify-between border-b border-slate-100 pb-3 dark:border-slate-800">
            <h2 className="text-base font-semibold text-slate-900 dark:text-slate-100">
              {lang === 'zh-CN' ? '下载导入模板 & CSV / Excel 批量导入' : 'Import Templates & CSV / Excel Import'}
            </h2>
            <button
              type="button"
              aria-label={t('close')}
              onClick={() => setActivePanel('none')}
              className="rounded p-1 text-slate-400 hover:bg-slate-100 dark:hover:bg-slate-800"
            >
              <X className="h-4 w-4" />
            </button>
          </div>

          <div className="flex flex-wrap items-center gap-2">
            <span className="text-xs font-medium text-slate-600 dark:text-slate-400">
              {lang === 'zh-CN' ? '导入类型' : 'Import type'}
            </span>
            <div className="flex items-center rounded-lg bg-slate-100 p-0.5 dark:bg-slate-800">
              {(
                [
                  { key: 'batches' as const, zh: '批次生码', en: 'Batch generation' },
                  { key: 'outbound' as const, zh: '出库登记', en: 'Outbound' },
                  { key: 'epcis' as const, zh: 'EPCIS 溯源', en: 'EPCIS events' },
                ]
              ).map((mode) => (
                <button
                  key={mode.key}
                  type="button"
                  onClick={() => {
                    setImportMode(mode.key);
                    setXlsxBase64('');
                    setXlsxFileName('');
                    setImportError(null);
                  }}
                  className={`rounded-md px-2.5 py-1 text-xs font-medium transition-colors whitespace-nowrap ${
                    importMode === mode.key
                      ? 'bg-white text-slate-900 shadow-xs dark:bg-slate-700 dark:text-white'
                      : 'text-slate-600 hover:text-slate-900 dark:text-slate-400'
                  }`}
                >
                  {lang === 'zh-CN' ? mode.zh : mode.en}
                </button>
              ))}
            </div>
          </div>

          <div className="flex flex-wrap gap-2">
            <button
              type="button"
              onClick={() => void handleDownloadTemplate('batches')}
              className="inline-flex items-center gap-1.5 rounded-lg border border-slate-300 bg-slate-50 px-3 py-1.5 text-xs font-medium text-slate-800 hover:bg-slate-100 dark:border-slate-700 dark:bg-slate-800 dark:text-slate-200"
            >
              <FileSpreadsheet className="h-3.5 w-3.5 text-emerald-600" />
              {lang === 'zh-CN' ? '批次生码模板 (.csv)' : 'Batch Template (.csv)'}
            </button>
            <button
              type="button"
              onClick={() => void handleDownloadTemplate('codes_outbound')}
              className="inline-flex items-center gap-1.5 rounded-lg border border-slate-300 bg-slate-50 px-3 py-1.5 text-xs font-medium text-slate-800 hover:bg-slate-100 dark:border-slate-700 dark:bg-slate-800 dark:text-slate-200"
            >
              <FileSpreadsheet className="h-3.5 w-3.5 text-indigo-600" />
              {lang === 'zh-CN' ? '出库单模板 (.csv)' : 'Outbound Template (.csv)'}
            </button>
            <button
              type="button"
              onClick={() => void handleDownloadTemplate('codes_outbound_xlsx')}
              className="inline-flex items-center gap-1.5 rounded-lg border border-emerald-300 bg-emerald-50 px-3 py-1.5 text-xs font-medium text-emerald-800 hover:bg-emerald-100 dark:border-emerald-800 dark:bg-emerald-950/40 dark:text-emerald-300"
            >
              <FileSpreadsheet className="h-3.5 w-3.5 text-emerald-600" />
              {lang === 'zh-CN' ? '出库单模板 (.xlsx)' : 'Outbound Template (.xlsx)'}
            </button>
            <button
              type="button"
              onClick={() => void handleDownloadTemplate('codes_activate')}
              className="inline-flex items-center gap-1.5 rounded-lg border border-slate-300 bg-slate-50 px-3 py-1.5 text-xs font-medium text-slate-800 hover:bg-slate-100 dark:border-slate-700 dark:bg-slate-800 dark:text-slate-200"
            >
              <FileSpreadsheet className="h-3.5 w-3.5 text-blue-600" />
              {lang === 'zh-CN' ? '激活/作废模板 (.csv)' : 'Status Template (.csv)'}
            </button>
            <button
              type="button"
              onClick={() => void handleDownloadTemplate('epcis_events')}
              className="inline-flex items-center gap-1.5 rounded-lg border border-slate-300 bg-slate-50 px-3 py-1.5 text-xs font-medium text-slate-800 hover:bg-slate-100 dark:border-slate-700 dark:bg-slate-800 dark:text-slate-200"
            >
              <FileSpreadsheet className="h-3.5 w-3.5 text-amber-600" />
              {lang === 'zh-CN' ? 'EPCIS 溯源模板 (.csv)' : 'EPCIS Template (.csv)'}
            </button>
          </div>

          {importError && (
            <div className="rounded-lg border border-rose-200 bg-rose-50 px-3.5 py-2 text-xs text-rose-700 dark:border-rose-900 dark:bg-rose-950/40 dark:text-rose-300">
              {importError}
            </div>
          )}

          <div className="space-y-2">
            <label htmlFor="csv-file-upload" className="block text-xs font-medium text-slate-600 dark:text-slate-400">
              {lang === 'zh-CN' ? '选择本地 CSV / Excel 文件或直接粘贴 CSV 内容：' : 'Choose a CSV / Excel file or paste CSV below:'}
            </label>
            <input
              id="csv-file-upload"
              type="file"
              accept=".csv,.xlsx,text/csv,application/vnd.openxmlformats-officedocument.spreadsheetml.sheet"
              onChange={(e) => {
                const file = e.target.files?.[0];
                if (!file) return;
                const isXlsx = /\.xlsx$/i.test(file.name);
                if (isXlsx && importMode !== 'outbound') {
                  setImportError(
                    lang === 'zh-CN'
                      ? 'Excel 出库模板仅用于「出库登记」，请切换导入类型'
                      : 'The Excel outbound template only works with the "Outbound" import type'
                  );
                  e.target.value = '';
                  return;
                }
                const reader = new FileReader();
                reader.onload = () => {
                  if (isXlsx) {
                    // The backend strips the data-URL prefix itself.
                    setXlsxBase64(String(reader.result || ''));
                    setXlsxFileName(file.name);
                    setCsvText('');
                  } else {
                    setCsvText(String(reader.result || ''));
                    setXlsxBase64('');
                    setXlsxFileName('');
                  }
                  setImportError(null);
                };
                if (isXlsx) reader.readAsDataURL(file);
                else reader.readAsText(file);
              }}
              className="ergo-input block text-xs text-slate-600 file:mr-3 file:rounded-md file:border-0 file:bg-slate-100 file:px-3 file:py-1.5 file:text-xs file:font-medium file:text-slate-800 dark:text-slate-300 dark:file:bg-slate-800 dark:file:text-slate-200"
            />
            {xlsxFileName && (
              <div className="flex flex-wrap items-center gap-2 text-[11px] text-emerald-700 dark:text-emerald-300">
                <span>
                  {lang === 'zh-CN'
                    ? `已选择 Excel：${xlsxFileName}（提交时直接解析，无需粘贴 CSV）`
                    : `Excel selected: ${xlsxFileName} (parsed on submit)`}
                </span>
                <button
                  type="button"
                  onClick={() => {
                    setXlsxBase64('');
                    setXlsxFileName('');
                  }}
                  className="rounded border border-emerald-300 px-1.5 py-0.5 hover:bg-emerald-50 dark:border-emerald-800 dark:hover:bg-emerald-950/40"
                >
                  {lang === 'zh-CN' ? '移除' : 'Remove'}
                </button>
              </div>
            )}
            <textarea
              rows={4}
              value={csvText}
              disabled={Boolean(xlsxBase64)}
              onChange={(e) => setCsvText(e.target.value)}
              placeholder={
                importMode === 'outbound'
                  ? 'batch_no,code,dealer_id,policy_id,outbound_date'
                  : importMode === 'epcis'
                    ? 'code,batch_no,event_type,biz_step,disposition,read_point,biz_location,note'
                    : 'sku_id,gtin,sku,product_name,brand,batch_no,origin,mfg_date,exp_date,quantity,auto_activate'
              }
              className="ergo-input block rounded-lg border border-slate-300 bg-white px-3.5 py-2 font-mono text-xs text-slate-900 focus:border-blue-600 focus:outline-none dark:border-slate-700 dark:bg-slate-950 dark:text-slate-100"
            />
            {importMode === 'outbound' && (
              <p className="text-[11px] text-slate-500 dark:text-slate-400">
                {lang === 'zh-CN'
                  ? 'code 留空表示整批出库；每行必须带 dealer_id，policy_id 可留空沿用批次默认政策。'
                  : 'Leave code empty to ship the whole batch; dealer_id is required and policy_id falls back to the batch default.'}
              </p>
            )}
            {importMode === 'epcis' && (
              <p className="text-[11px] text-slate-500 dark:text-slate-400">
                {lang === 'zh-CN'
                  ? '每行填写 code（针对单枚防伪码）或 batch_no（针对整批防伪码）即可批量追加 OpenEPCIS 2.0 溯源事件。'
                  : 'Provide either code (single serial) or batch_no (whole batch) on each row to bulk-append OpenEPCIS 2.0 events.'}
              </p>
            )}
          </div>

          <div className="flex items-center gap-3">
            <button
              type="submit"
              disabled={importing}
              className="rounded-lg bg-blue-700 px-4 py-2 text-xs font-medium text-white hover:bg-blue-800 disabled:opacity-50 dark:bg-blue-600"
            >
              {importing ? t('loading') : t('importCsv')}
            </button>
            <button
              type="button"
              onClick={() =>
                setCsvText(
                  importMode === 'outbound'
                    ? 'batch_no,dealer_id,policy_id,outbound_date\nB202612-IMP,dlr-1a2b3c,,2026-12-08'
                    : importMode === 'epcis'
                      ? `code,batch_no,event_type,biz_step,disposition,read_point,biz_location,note\n,${batches[0]?.batchNo || 'B202612-01'},ObjectEvent,shipping,in_transit,urn:epc:id:sgln:0697123.00001.0,Shanghai Logistics Hub,Bulk CSV dispatch`
                      : 'sku_id,gtin,sku,product_name,brand,batch_no,origin,mfg_date,exp_date,quantity,auto_activate\n,06971234567991,SN-IMP-01,Imported Smart Watch Seal,Chronos Lab,B202612-IMP,Shenzhen CN,2026-12-01,2029-12-01,8,true'
                )
              }
              className="rounded-lg border border-slate-300 px-3 py-2 text-xs font-medium text-slate-700 hover:bg-slate-50 dark:border-slate-700 dark:text-slate-300"
            >
              {lang === 'zh-CN' ? '填入示例 CSV' : 'Fill Sample CSV'}
            </button>
          </div>
        </form>
      )}

      {/* Filter & Bulk Action Toolbar */}
      <div className="rounded-xl border border-slate-200 bg-white dark:border-slate-800 dark:bg-slate-900 overflow-hidden">
        <div className="flex flex-wrap items-center justify-between gap-3 border-b border-slate-200 px-4 py-3 dark:border-slate-800">
          <div className="flex flex-wrap items-center gap-2">
            <input
              type="search"
              aria-label={t('search')}
              value={query}
              onChange={(e) => setQuery(e.target.value)}
              placeholder={
                lang === 'zh-CN'
                  ? '搜索防伪码 / 产品 SN / 产品 / 批次 / GTIN'
                  : 'Search code, product SN, product, batch...'
              }
              className="w-64 rounded-lg border border-slate-300 bg-white px-3 py-1.5 text-xs text-slate-900 focus:border-blue-600 focus:outline-none dark:border-slate-700 dark:bg-slate-950 dark:text-slate-100"
            />

            <div className="flex items-center rounded-lg bg-slate-100 p-0.5 dark:bg-slate-800">
              {(['all', 'active', 'unactivated', 'revoked'] as const).map((st) => (
                <button
                  key={st}
                  type="button"
                  onClick={() => setStatusFilter(st)}
                  className={`rounded-md px-2.5 py-1 text-xs font-medium transition-colors whitespace-nowrap ${
                    statusFilter === st
                      ? 'bg-white text-slate-900 shadow-xs dark:bg-slate-700 dark:text-white'
                      : 'text-slate-600 hover:text-slate-900 dark:text-slate-400'
                  }`}
                >
                  {t(st)}
                </button>
              ))}
            </div>

            <select
              aria-label="Filter by batch"
              value={batchFilter}
              onChange={(e) => setBatchFilter(e.target.value)}
              className="rounded-lg border border-slate-300 bg-white px-2.5 py-1.5 text-xs text-slate-800 dark:border-slate-700 dark:bg-slate-950 dark:text-slate-200"
            >
              <option value="all">{lang === 'zh-CN' ? '全部批次' : 'All Batches'}</option>
              {batches.map((b) => (
                <option key={b.id} value={b.batchNo}>
                  {b.batchNo} ({b.totalCodes})
                </option>
              ))}
            </select>

            <select
              aria-label={lang === 'zh-CN' ? '按产品 SN 绑定状态筛选' : 'Filter by Product SN binding'}
              value={snFilter}
              onChange={(e) => setSnFilter(e.target.value as 'all' | 'bound' | 'unbound')}
              className="rounded-lg border border-slate-300 bg-white px-2.5 py-1.5 text-xs text-slate-800 dark:border-slate-700 dark:bg-slate-950 dark:text-slate-200"
            >
              <option value="all">{lang === 'zh-CN' ? '全部 SN 状态' : 'All SN'}</option>
              <option value="bound">{lang === 'zh-CN' ? '已绑产品 SN' : 'SN Bound'}</option>
              <option value="unbound">{lang === 'zh-CN' ? '未绑产品 SN' : 'Unbound'}</option>
            </select>

            <label className="inline-flex items-center gap-1.5 text-xs text-slate-600 dark:text-slate-300">
              <input
                type="checkbox"
                checked={riskOnly}
                onChange={(e) => setRiskOnly(e.target.checked)}
                className="h-3.5 w-3.5 rounded border-slate-300 text-rose-600"
              />
              <span>{lang === 'zh-CN' ? '仅看高危码' : 'Risk Flagged'}</span>
            </label>
          </div>

          {selected.size > 0 && (
            <div className="flex items-center gap-2">
              <span className="font-mono text-xs text-slate-500 tabular-nums">
                {selected.size} {lang === 'zh-CN' ? '项已选' : 'selected'}
              </span>
              <button
                type="button"
                onClick={() => void handleBatchStatus('activate')}
                className="inline-flex items-center gap-1 rounded-md border border-emerald-300 bg-emerald-50 px-2.5 py-1 text-xs font-medium text-emerald-800 hover:bg-emerald-100 dark:border-emerald-900 dark:bg-emerald-950/40 dark:text-emerald-300"
              >
                <CheckCircle2 className="h-3.5 w-3.5" />
                {t('batchActivate')}
              </button>
              <button
                type="button"
                onClick={() => {
                  setBatchEpcisScope('selected');
                  setBatchEpcisError(null);
                  setActivePanel('batch_epcis');
                }}
                className="inline-flex items-center gap-1 rounded-md border border-blue-300 bg-blue-50 px-2.5 py-1 text-xs font-medium text-blue-800 hover:bg-blue-100 dark:border-blue-900 dark:bg-blue-950/40 dark:text-blue-300"
              >
                <GitBranch className="h-3.5 w-3.5" />
                {lang === 'zh-CN' ? '批量追加 EPCIS' : 'Batch EPCIS'}
              </button>
              <button
                type="button"
                onClick={() => void handleBatchStatus('revoke')}
                className="inline-flex items-center gap-1 rounded-md border border-rose-300 bg-rose-50 px-2.5 py-1 text-xs font-medium text-rose-800 hover:bg-rose-100 dark:border-rose-900 dark:bg-rose-950/40 dark:text-rose-300"
              >
                <XCircle className="h-3.5 w-3.5" />
                {t('batchRevoke')}
              </button>
            </div>
          )}
        </div>

        {/* Data Grid */}
        <div className="overflow-x-auto">
          <table className="w-full text-left text-xs">
            <thead>
              <tr className="border-b border-slate-100 bg-slate-50/70 text-slate-500 dark:border-slate-800 dark:bg-slate-900/60 dark:text-slate-400">
                <th className="w-10 px-4 py-2.5">
                  <input
                    type="checkbox"
                    aria-label="Select all codes"
                    checked={codes.length > 0 && selected.size === codes.length}
                    onChange={toggleSelectAll}
                    className="h-3.5 w-3.5 rounded border-slate-300"
                  />
                </th>
                <th className="px-3 py-2.5 font-medium">{lang === 'zh-CN' ? '加密防伪码' : 'Serial Code'}</th>
                <th className="px-3 py-2.5 font-medium">{lang === 'zh-CN' ? '产品 SN' : 'Product SN'}</th>
                <th className="px-3 py-2.5 font-medium">{lang === 'zh-CN' ? '产品与批次' : 'Product / Batch'}</th>
                <th className="px-3 py-2.5 font-medium">{lang === 'zh-CN' ? '状态' : 'Status'}</th>
                <th className="px-3 py-2.5 font-medium text-right">{lang === 'zh-CN' ? '扫码次数' : 'Scans'}</th>
                <th className="px-3 py-2.5 font-medium">{lang === 'zh-CN' ? '首次扫码地域' : 'First Region'}</th>
                <th className="px-4 py-2.5 font-medium text-right">{lang === 'zh-CN' ? '操作' : 'Action'}</th>
              </tr>
            </thead>
            <tbody className="divide-y divide-slate-100 dark:divide-slate-800/80">
              {loading ? (
                <tr>
                  <td colSpan={8} className="px-4 py-8 text-center text-slate-500">
                    {t('loading')}
                  </td>
                </tr>
              ) : loadError ? (
                <tr>
                  <td colSpan={8} className="px-4 py-8 text-center">
                    <div className="text-rose-600 dark:text-rose-400">{loadError}</div>
                    <button
                      type="button"
                      onClick={() => void loadCodes()}
                      className="mt-3 inline-flex items-center gap-1.5 rounded-lg border border-slate-300 bg-white px-3 py-1.5 text-xs font-medium text-slate-700 transition-colors hover:bg-slate-50 dark:border-slate-700 dark:bg-slate-800 dark:text-slate-200 dark:hover:bg-slate-700"
                    >
                      {lang === 'zh-CN' ? '重新加载' : 'Retry'}
                    </button>
                  </td>
                </tr>
              ) : codes.length === 0 ? (
                <tr>
                  <td colSpan={8} className="px-4 py-8 text-center text-slate-500">
                    {t('noData')}
                  </td>
                </tr>
              ) : (
                codes.map((c) => (
                  <tr key={c.code} className="hover:bg-slate-50/70 dark:hover:bg-slate-800/40">
                    <td className="px-4 py-2.5">
                      <input
                        type="checkbox"
                        aria-label={`Select ${c.code}`}
                        checked={selected.has(c.code)}
                        onChange={() => toggleSelect(c.code)}
                        className="h-3.5 w-3.5 rounded border-slate-300"
                      />
                    </td>
                    <td className="px-3 py-2.5 font-mono font-medium text-slate-900 dark:text-slate-100 whitespace-nowrap">
                      <div className="flex items-center gap-1.5">
                        <span>{c.code}</span>
                        {c.riskFlagged && (
                          <ShieldAlert
                            className="h-3.5 w-3.5 text-rose-600 dark:text-rose-400"
                            aria-label="High Risk"
                          />
                        )}
                      </div>
                    </td>
                    <td className="px-3 py-2.5 font-mono whitespace-nowrap">
                      {c.productSn ? (
                        <span className="font-medium text-blue-700 dark:text-blue-300">{c.productSn}</span>
                      ) : (
                        <span className="text-slate-400 dark:text-slate-600">-</span>
                      )}
                    </td>
                    <td className="px-3 py-2.5">
                      <div className="font-medium text-slate-900 dark:text-slate-100">{c.productName}</div>
                      <div className="font-mono text-[11px] text-slate-500 dark:text-slate-400">
                        {c.batchNo} ·{' '}
                        {normalizeOptionalGtin(c.gtin) ? (
                          <>GTIN {normalizeOptionalGtin(c.gtin)}</>
                        ) : (
                          <span className="rounded bg-amber-50 px-1 py-0.5 font-sans text-[10px] text-amber-700 dark:bg-amber-500/10 dark:text-amber-400">
                            {lang === 'zh-CN' ? '内部标识（无 GTIN）' : 'Internal ID (no GTIN)'}
                          </span>
                        )}
                      </div>
                      {(c.dealerName || c.outboundDate) && (
                        <div className="mt-0.5 text-[11px] text-slate-500 dark:text-slate-400">
                          {c.dealerName || '-'} · {c.outboundDate || '-'} · {c.warrantyStatus || 'pending'}
                        </div>
                      )}
                    </td>
                    <td className="px-3 py-2.5 whitespace-nowrap">
                      <span
                        className={
                          c.status === 'active'
                            ? 'font-medium text-emerald-700 dark:text-emerald-400'
                            : c.status === 'revoked'
                              ? 'font-medium text-rose-700 dark:text-rose-400'
                              : 'font-medium text-slate-500 dark:text-slate-400'
                        }
                      >
                        {t(c.status)}
                      </span>
                    </td>
                    <td className="px-3 py-2.5 text-right font-mono text-slate-800 dark:text-slate-200 tabular-nums">
                      {c.scanCount}
                    </td>
                    <td className="px-3 py-2.5 text-slate-600 dark:text-slate-300 whitespace-nowrap">
                      {c.firstScanRegion || '-'}
                    </td>
                    <td className="px-4 py-2.5 text-right whitespace-nowrap">
                      <button
                        type="button"
                        onClick={() => void openDetail(c.code)}
                        className="inline-flex items-center gap-1 rounded-md border border-slate-200 bg-white px-2.5 py-1 text-xs font-medium text-slate-700 hover:border-blue-400 hover:text-blue-700 dark:border-slate-700 dark:bg-slate-800 dark:text-slate-200"
                      >
                        <QrCode className="h-3.5 w-3.5" />
                        {t('inspectDetail')}
                      </button>
                    </td>
                  </tr>
                ))
              )}
            </tbody>
          </table>
        </div>
      </div>

      {/* Centered Modal Dialog: QR Code, GS1 Digital Link & OpenEPCIS 2.0 Timeline */}
      {detail && (
        <div
          role="dialog"
          aria-modal="true"
          aria-label={`Details for ${detail.record.code}`}
          className="fixed inset-0 z-50 flex items-center justify-center bg-slate-950/60 p-4 backdrop-blur-xs"
        >
          <div className="max-h-[90vh] w-full max-w-2xl overflow-y-auto rounded-xl border border-slate-200 bg-white p-6 shadow-2xl dark:border-slate-800 dark:bg-slate-900">
            <div className="flex items-start justify-between gap-4 border-b border-slate-200 pb-4 dark:border-slate-800">
              <div>
                <h2 className="font-mono text-lg font-bold text-slate-900 dark:text-slate-100">
                  {detail.record.code}
                </h2>
                <p className="mt-0.5 text-xs text-slate-500 dark:text-slate-400">
                  {detail.record.productName} · {detail.record.batchNo} ·{' '}
                  {normalizeOptionalGtin(detail.record.gtin) ? (
                    <>GTIN {normalizeOptionalGtin(detail.record.gtin)}</>
                  ) : (
                    <span className="rounded bg-amber-50 px-1.5 py-0.5 font-sans text-[11px] text-amber-700 dark:bg-amber-500/10 dark:text-amber-400">
                      {lang === 'zh-CN' ? '内部标识（无 GTIN）' : 'internal ID (no GTIN)'}
                    </span>
                  )}
                </p>
              </div>
              <button
                type="button"
                aria-label={t('close')}
                onClick={() => setDetail(null)}
                className="rounded-lg p-1.5 text-slate-400 hover:bg-slate-100 dark:hover:bg-slate-800"
              >
                <X className="h-5 w-5" />
              </button>
            </div>

            <div className="mt-5 grid grid-cols-1 gap-6 sm:grid-cols-12">
              <div className="flex flex-col items-center justify-center rounded-lg border border-slate-200 bg-slate-50 p-4 sm:col-span-5 dark:border-slate-800 dark:bg-slate-950">
                {detail.qrDataUrl || clientQrDataUrl ? (
                  <img
                    src={detail.qrDataUrl || clientQrDataUrl}
                    alt={`QR code for ${detail.record.code}`}
                    className="h-44 w-44 rounded bg-white p-2"
                  />
                ) : (
                  <QrCode className="h-24 w-24 text-slate-400" />
                )}
                <div className="mt-3 w-full break-all text-center font-mono text-[11px] text-slate-600 dark:text-slate-400">
                  {detail.gs1DigitalLink}
                </div>
                <div className="mt-2.5 flex flex-wrap items-center justify-center gap-2">
                  <button
                    type="button"
                    onClick={() => {
                      void navigator.clipboard.writeText(detail.gs1DigitalLink);
                      toast.success(t('copied'));
                    }}
                    className="rounded-md border border-slate-300 bg-white px-3 py-1 text-xs font-medium text-slate-700 hover:bg-slate-50 dark:border-slate-700 dark:bg-slate-800 dark:text-slate-200"
                  >
                    {lang === 'zh-CN'
                      ? normalizeOptionalGtin(detail.record.gtin)
                        ? '复制 GS1 查验链接'
                        : '复制扫码查验链接'
                      : normalizeOptionalGtin(detail.record.gtin)
                        ? 'Copy GS1 Link'
                        : 'Copy Verify Link'}
                  </button>
                  {(detail.qrDataUrl || clientQrDataUrl) && (
                    <a
                      href={detail.qrDataUrl || clientQrDataUrl}
                      download={`${detail.record.code}-qr.png`}
                      className="inline-flex items-center gap-1 rounded-md border border-blue-300 bg-blue-50 px-3 py-1 text-xs font-medium text-blue-700 hover:bg-blue-100 dark:border-blue-800 dark:bg-blue-950/40 dark:text-blue-300"
                    >
                      <Download className="h-3 w-3" />
                      {lang === 'zh-CN' ? '下载二维码' : 'Download QR'}
                    </a>
                  )}
                </div>
              </div>

              <div className="space-y-4 sm:col-span-7">
                {/* 1:1 Product SN Binding Card */}
                <div className="rounded-lg border border-blue-200/80 bg-blue-50/40 p-3 dark:border-blue-900/60 dark:bg-blue-950/20">
                  <div className="flex items-center justify-between gap-2">
                    <div className="flex items-center gap-1.5 text-xs font-semibold text-blue-900 dark:text-blue-200">
                      <Cpu className="h-3.5 w-3.5 text-blue-600 dark:text-blue-400" />
                      <span>{lang === 'zh-CN' ? '产品 SN（一对一追踪）' : 'Product SN (1:1 Tracking)'}</span>
                    </div>
                    {detail.record.productSn ? (
                      <span className="font-mono text-xs font-semibold text-blue-700 dark:text-blue-300">
                        {detail.record.productSn}
                      </span>
                    ) : (
                      <span className="text-[11px] text-slate-400 dark:text-slate-500">
                        {lang === 'zh-CN' ? '未绑定（查询时不显示）' : 'Unbound (hidden on verify)'}
                      </span>
                    )}
                  </div>
                  <form onSubmit={handleSaveProductSn} className="mt-2 flex flex-wrap items-center gap-2">
                    <input
                      type="text"
                      aria-label={lang === 'zh-CN' ? '产品 SN 号' : 'Product SN'}
                      spellCheck={false}
                      value={detailSnDraft}
                      onChange={(e) => setDetailSnDraft(e.target.value)}
                      disabled={detail.record.status === 'revoked'}
                      placeholder={lang === 'zh-CN' ? '输入机身 SN 号（留空即不显示）' : 'Enter physical SN (leave blank to hide)'}
                      className="min-w-0 flex-1 rounded-lg border border-slate-300 bg-white px-2.5 py-1.5 font-mono text-xs text-slate-900 focus:border-blue-600 focus:outline-none disabled:opacity-50 dark:border-slate-700 dark:bg-slate-950 dark:text-slate-100"
                    />
                    <button
                      type="submit"
                      disabled={detailSnSaving || detail.record.status === 'revoked'}
                      className="rounded-lg bg-blue-700 px-3 py-1.5 text-xs font-medium text-white hover:bg-blue-800 disabled:opacity-50 dark:bg-blue-600 dark:hover:bg-blue-500"
                    >
                      {detailSnSaving ? t('loading') : lang === 'zh-CN' ? '保存 SN' : 'Save SN'}
                    </button>
                    {detail.record.productSn && (
                      <button
                        type="button"
                        disabled={detailSnSaving}
                        onClick={() => void handleClearProductSn()}
                        className="rounded-lg border border-rose-200 bg-white px-2.5 py-1.5 text-xs font-medium text-rose-700 hover:bg-rose-50 disabled:opacity-50 dark:border-rose-900 dark:bg-slate-900 dark:text-rose-300"
                      >
                        {lang === 'zh-CN' ? '解绑' : 'Unbind'}
                      </button>
                    )}
                  </form>
                </div>

                <div className="rounded-lg border border-slate-200 p-3 dark:border-slate-800">
                  <div className="mb-2 text-xs font-semibold text-slate-700 dark:text-slate-300">
                    {lang === 'zh-CN' ? '履约与保修' : 'Fulfillment & warranty'}
                  </div>
                  <div className="grid grid-cols-2 gap-x-4 gap-y-2 text-xs sm:grid-cols-3">
                    <div>
                      <div className="text-slate-500 dark:text-slate-400">{lang === 'zh-CN' ? '出库日期' : 'Outbound'}</div>
                      <div className="mt-0.5 font-medium text-slate-900 dark:text-slate-100">{detail.record.outboundDate || '-'}</div>
                    </div>
                    <div>
                      <div className="text-slate-500 dark:text-slate-400">{lang === 'zh-CN' ? '经销商' : 'Dealer'}</div>
                      <div className="mt-0.5 font-medium text-slate-900 dark:text-slate-100">{detail.record.dealerName || '-'}</div>
                    </div>
                    <div>
                      <div className="text-slate-500 dark:text-slate-400">{lang === 'zh-CN' ? '授权区域' : 'Authorized region'}</div>
                      <div className="mt-0.5 font-medium text-slate-900 dark:text-slate-100">{detail.record.authorizedRegion || '-'}</div>
                    </div>
                    <div>
                      <div className="text-slate-500 dark:text-slate-400">{lang === 'zh-CN' ? '保修起算' : 'Warranty start'}</div>
                      <div className="mt-0.5 font-medium text-slate-900 dark:text-slate-100">{detail.record.warrantyStart || '-'}</div>
                    </div>
                    <div>
                      <div className="text-slate-500 dark:text-slate-400">{lang === 'zh-CN' ? '保修截止' : 'Warranty end'}</div>
                      <div className="mt-0.5 font-medium text-slate-900 dark:text-slate-100">{detail.record.warrantyEnd || '-'}</div>
                    </div>
                    <div>
                      <div className="text-slate-500 dark:text-slate-400">{lang === 'zh-CN' ? '保修状态' : 'Warranty status'}</div>
                      <div className="mt-0.5 font-medium text-slate-900 dark:text-slate-100">{detail.record.warrantyStatus || 'pending'}</div>
                    </div>
                    <div>
                      <div className="text-slate-500 dark:text-slate-400">{lang === 'zh-CN' ? '保修政策' : 'Policy'}</div>
                      <div className="mt-0.5 font-medium text-slate-900 dark:text-slate-100">
                        {detail.record.policyId || '-'}
                      </div>
                    </div>
                  </div>
                  <form onSubmit={handleSaveFulfillment} className="mt-3 grid grid-cols-2 gap-2 border-t border-slate-100 pt-3 dark:border-slate-800">
                    <input
                      type="date"
                      aria-label={lang === 'zh-CN' ? '出库日期' : 'Outbound date'}
                      value={fulfillmentOutbound}
                      onChange={(e) => setFulfillmentOutbound(e.target.value)}
                      className="w-full rounded-lg border border-slate-300 bg-white px-2.5 py-1.5 text-xs dark:border-slate-700 dark:bg-slate-950 dark:text-slate-100"
                    />
                    <select
                      aria-label={lang === 'zh-CN' ? '经销商' : 'Dealer'}
                      value={fulfillmentDealerId}
                      onChange={(e) => setFulfillmentDealerId(e.target.value)}
                      className="w-full rounded-lg border border-slate-300 bg-white px-2.5 py-1.5 text-xs dark:border-slate-700 dark:bg-slate-950 dark:text-slate-100"
                    >
                      <option value="">{lang === 'zh-CN' ? '选择经销商' : 'Select dealer'}</option>
                      {dealers.filter((d) => d.contractStatus === 'active').map((d) => (
                        <option key={d.id} value={d.id}>
                          {d.name}{d.authorizedRegion ? ` · ${d.authorizedRegion}` : ''}
                        </option>
                      ))}
                    </select>
                    <select
                      aria-label={lang === 'zh-CN' ? '保修政策' : 'Warranty policy'}
                      value={fulfillmentPolicyId}
                      onChange={(e) => setFulfillmentPolicyId(e.target.value)}
                      className="w-full rounded-lg border border-slate-300 bg-white px-2.5 py-1.5 text-xs dark:border-slate-700 dark:bg-slate-950 dark:text-slate-100"
                    >
                      <option value="">{lang === 'zh-CN' ? '选择保修政策' : 'Select policy'}</option>
                      {policies.filter((p) => p.status === 'active').map((p) => (
                        <option key={p.id} value={p.id}>
                          {p.name} · v{p.version} · {p.months}{lang === 'zh-CN' ? '个月' : 'mo'}
                        </option>
                      ))}
                    </select>
                    <div className="col-span-2 rounded-lg bg-slate-50 px-2.5 py-1.5 text-[11px] text-slate-500 dark:bg-slate-900 dark:text-slate-400">
                      {lang === 'zh-CN' ? '授权区域' : 'Authorized region'}: {selectedDealer?.authorizedRegion || '-'}
                      {' · '}
                      {lang === 'zh-CN' ? '保修起算' : 'Warranty starts'}: {selectedPolicy?.startRule || '-'}
                      {' · '}
                      {lang === 'zh-CN' ? '条款' : 'Terms'}: {selectedPolicy?.terms || '-'}
                    </div>
                    <select
                      aria-label={lang === 'zh-CN' ? '保修状态' : 'Warranty status'}
                      value={fulfillmentStatus}
                      onChange={(e) => setFulfillmentStatus(e.target.value)}
                      className="w-full rounded-lg border border-slate-300 bg-white px-2.5 py-1.5 text-xs dark:border-slate-700 dark:bg-slate-950 dark:text-slate-100"
                    >
                      <option value="pending">pending</option>
                      <option value="active">active</option>
                      <option value="expired">expired</option>
                      <option value="void">void</option>
                    </select>
                    <button
                      type="submit"
                      className="rounded-lg bg-blue-700 px-3 py-1.5 text-xs font-medium text-white hover:bg-blue-800 dark:bg-blue-600 dark:hover:bg-blue-500"
                    >
                      {lang === 'zh-CN' ? '保存出库与保修' : 'Save fulfillment'}
                    </button>
                  </form>
                </div>

                <div className="max-h-56 overflow-y-auto pr-1">
                  <TraceabilityTimeline events={detail.epcisEvents} lang={lang} compact />
                </div>

                {/* Append EPCIS Event inside centered dialog (full-width inputs allowed per ergonomic rule) */}
                <form onSubmit={handleAppendEpcis} className="space-y-2.5 border-t border-slate-200 pt-4 dark:border-slate-800">
                  <div className="text-xs font-semibold text-slate-700 dark:text-slate-300">
                    {lang === 'zh-CN' ? '追加 OpenEPCIS 流转事件' : 'Record New EPCIS Event'}
                  </div>
                  <div className="flex flex-wrap gap-1.5">
                    {([
                      { step: 'shipping', disposition: 'in_transit', loc: 'Regional Distribution Hub', zh: '出库', en: 'Ship' },
                      { step: 'receiving', disposition: 'sellable_accessible', loc: 'Distributor Warehouse', zh: '收货', en: 'Receive' },
                      { step: 'retail_selling', disposition: 'sellable_accessible', loc: 'Retail Store', zh: '零售', en: 'Sell' },
                    ] as Array<{ step: EpcisBizStep; disposition: EpcisDisposition; loc: string; zh: string; en: string }>).map((item) => (
                      <button
                        key={item.step}
                        type="button"
                        onClick={() => {
                          setEpcisStep(item.step);
                          setEpcisDisp(item.disposition);
                          setEpcisLoc(item.loc);
                        }}
                        className="rounded-md border border-slate-200 bg-slate-50 px-2 py-1 text-[11px] font-medium text-slate-600 hover:border-blue-400 hover:text-blue-700 dark:border-slate-700 dark:bg-slate-800 dark:text-slate-300"
                      >
                        {lang === 'zh-CN' ? item.zh : item.en}
                      </button>
                    ))}
                  </div>
                  <div className="grid grid-cols-2 gap-2">
                    <select
                      aria-label="Business step"
                      value={epcisStep}
                      onChange={(e) => setEpcisStep(e.target.value as EpcisBizStep)}
                      className="w-full rounded-lg border border-slate-300 bg-white px-2.5 py-1.5 text-xs dark:border-slate-700 dark:bg-slate-950 dark:text-slate-100"
                    >
                      <option value="packing">packing</option>
                      <option value="shipping">shipping</option>
                      <option value="receiving">receiving</option>
                      <option value="retail_selling">retail_selling</option>
                      <option value="inspecting">inspecting</option>
                    </select>
                    <select
                      aria-label="Disposition"
                      value={epcisDisp}
                      onChange={(e) => setEpcisDisp(e.target.value as EpcisDisposition)}
                      className="w-full rounded-lg border border-slate-300 bg-white px-2.5 py-1.5 text-xs dark:border-slate-700 dark:bg-slate-950 dark:text-slate-100"
                    >
                      <option value="active">active</option>
                      <option value="in_transit">in_transit</option>
                      <option value="sellable_accessible">sellable_accessible</option>
                      <option value="recalled">recalled</option>
                    </select>
                  </div>
                  <input
                    type="text"
                    required
                    value={epcisLoc}
                    onChange={(e) => setEpcisLoc(e.target.value)}
                    placeholder={lang === 'zh-CN' ? '业务节点地点' : 'Business location'}
                    className="w-full rounded-lg border border-slate-300 bg-white px-3 py-1.5 text-xs dark:border-slate-700 dark:bg-slate-950 dark:text-slate-100"
                  />
                  <input
                    type="text"
                    value={epcisNote}
                    onChange={(e) => setEpcisNote(e.target.value)}
                    placeholder={lang === 'zh-CN' ? '备注说明（可选）' : 'Optional note'}
                    className="w-full rounded-lg border border-slate-300 bg-white px-3 py-1.5 text-xs dark:border-slate-700 dark:bg-slate-950 dark:text-slate-100"
                  />
                  <button
                    type="submit"
                    className="w-full rounded-lg bg-blue-700 py-2 text-xs font-medium text-white hover:bg-blue-800 dark:bg-blue-600"
                  >
                    {lang === 'zh-CN' ? '写入溯源事件' : 'Append EPCIS Event'}
                  </button>
                </form>
              </div>
            </div>
          </div>
        </div>
      )}
    </div>
  );
}
