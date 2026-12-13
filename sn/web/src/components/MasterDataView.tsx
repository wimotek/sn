import React, { useCallback, useEffect, useState } from 'react';
import { Boxes, CirclePause, CirclePlay, Download, History, Plus, ShieldCheck, Trash2, X } from 'lucide-react';
import { canDeleteDealer, canDeletePolicy, isUnrestrictedRegion } from '../core/masterDataRules';
import type { Dealer, Language, MasterDataChange, Organization, UserAccount, WarrantyPolicy } from '../core/types';
import { apiFetch, ApiError, downloadBlob } from '../lib/api';
import { ArchiveVaultView } from './ArchiveVaultView';
import { SkusView } from './SkusView';
import { useToast } from './ToastProvider';

type Tab = 'dealers' | 'policies' | 'skus' | 'changes' | 'archive';

const CHANNEL_OPTIONS = [
  { value: 'headquarters', zh: '总部 / 直营', en: 'Headquarters / Direct', ja: '本社・直営' },
  { value: 'distributor', zh: '经销商', en: 'Distributor', ja: '販売代理店' },
  { value: 'retailer', zh: '零售商', en: 'Retailer', ja: '小売店' },
  { value: 'service_center', zh: '服务中心', en: 'Service center', ja: 'サービスセンター' },
  { value: 'other', zh: '其他', en: 'Other', ja: 'その他' },
];

const START_RULE_OPTIONS = [
  { value: 'outbound', zh: '出库日', en: 'Outbound date', ja: '出庫日' },
  { value: 'activation', zh: '激活日', en: 'Activation date', ja: 'アクティベート日' },
  { value: 'invoice', zh: '开票日', en: 'Invoice date', ja: '請求日' },
];

interface Copy {
  title: string;
  subtitle: string;
  dealers: string;
  policies: string;
  skus: string;
  addDealer: string;
  addPolicy: string;
  name: string;
  region: string;
  channel: string;
  status: string;
  boundCodes: string;
  action: string;
  version: string;
  months: string;
  startRule: string;
  effectiveFrom: string;
  terms: string;
  termsPlaceholder: string;
  suspend: string;
  activate: string;
  retire: string;
  create: string;
  cancel: string;
  saving: string;
  empty: string;
  active: string;
  suspended: string;
  terminated: string;
  retired: string;
  dealerCreated: string;
  dealerUpdated: string;
  policyCreated: string;
  policyUpdated: string;
  loadFailed: string;
  saveFailed: string;
  confirmSuspendDealer: string;
  confirmRetirePolicy: string;
  /** Template: {batches} / {codes} are replaced with the live impact counts. */
  confirmRetireImpact: string;
  policyInUse: string;
  policyForceRetired: string;
  batchRefs: string;
  immutableHint: string;
  policyVersionHint: string;
  dealerHint: string;
  statusCol: string;
  nameRequired: string;
  changes: string;
  history: string;
  changeTime: string;
  changeObject: string;
  changeAction: string;
  changeFields: string;
  changeActor: string;
  changeNote: string;
  noChanges: string;
  filterHint: string;
  clearFilter: string;
  exportChanges: string;
  exportingChanges: string;
  exportChangesDone: string;
  exportChangesHint: string;
  dateFrom: string;
  dateTo: string;
  clearDates: string;
  actionCreate: string;
  actionUpdate: string;
  actionSuspend: string;
  actionReactivate: string;
  actionRetire: string;
  actionRetireBlocked: string;
  actionDelete: string;
  deleteBtn: string;
  confirmDeleteBtn: string;
  dealerDeleted: string;
  policyDeleted: string;
  fieldLabels: Record<string, string>;
}

const COPY: Record<Language, Copy> = {
  'zh-CN': {
    title: '主数据管理',
    subtitle: 'SKU 产品主数据、经销商与保修政策是码的权威数据源；批次强引用 SKU 版本，单码只保存引用和快照。',
    dealers: '经销商',
    policies: '保修政策',
    skus: 'SKU 主数据',
    addDealer: '新增经销商',
    addPolicy: '新增保修政策',
    name: '名称',
    region: '授权区域',
    channel: '渠道类型',
    status: '状态',
    boundCodes: '绑定码数',
    action: '操作',
    version: '版本',
    months: '保修月数',
    startRule: '起算规则',
    effectiveFrom: '生效日期',
    terms: '条款说明',
    termsPlaceholder: '例如：自出库日起算，含主机与标准附件',
    suspend: '停用',
    activate: '启用',
    retire: '停用',
    create: '保存',
    cancel: '取消',
    saving: '提交中...',
    empty: '暂无记录',
    active: '生效中',
    suspended: '已停用',
    terminated: '已终止',
    retired: '已停用',
    dealerCreated: '经销商已创建',
    dealerUpdated: '经销商状态已更新',
    policyCreated: '保修政策已创建',
    policyUpdated: '保修政策状态已更新',
    loadFailed: '加载主数据失败',
    saveFailed: '操作失败',
    confirmSuspendDealer: '停用后该经销商不能再登记出库，已绑定的码保留历史记录。确认停用？',
    confirmRetirePolicy: '停用后该政策不能再被新出库引用，已绑定的码继续按原条款保修。确认停用？',
    confirmRetireImpact: '该政策仍被 {batches} 个在产批次、{codes} 个已绑定码引用。停用后新出库登记将被拦截，历史码继续按原条款保修。确认强制停用？',
    policyInUse: '政策仍被批次或码引用，请刷新后重试',
    policyForceRetired: '已强制停用，影响面已写入审计日志',
    batchRefs: '在产批次',
    immutableHint: '月数与条款不可直接修改，变更请新建版本；同名政策版本号自动递增。',
    policyVersionHint: '新建同名政策会自动生成下一个版本，老码继续绑定原版本。',
    dealerHint: '停用经销商只影响后续出库登记，不影响已绑定的码。',
    statusCol: '状态',
    nameRequired: '名称不能为空',
    changes: '变更记录',
    history: '历史',
    changeTime: '时间',
    changeObject: '对象',
    changeAction: '动作',
    changeFields: '变更内容',
    changeActor: '操作人',
    changeNote: '备注',
    noChanges: '暂无变更记录',
    filterHint: '仅显示该对象的变更',
    clearFilter: '查看全部',
    exportChanges: '导出 CSV',
    exportingChanges: '导出中…',
    exportChangesDone: '变更记录已导出',
    exportChangesHint: '页面仅显示最近 200 条，导出包含全部匹配记录',
    dateFrom: '起始日',
    dateTo: '结束日',
    clearDates: '清除日期',
    actionCreate: '新建',
    actionUpdate: '修改',
    actionSuspend: '停用',
    actionReactivate: '启用',
    actionRetire: '停用政策',
    actionRetireBlocked: '停用被拦截',
    actionDelete: '删除',
    deleteBtn: '删除',
    confirmDeleteBtn: '确认删除',
    dealerDeleted: '空经销商记录已删除',
    policyDeleted: '空保修政策已删除',
    fieldLabels: {
      name: '名称',
      authorizedRegion: '授权区域',
      channelType: '渠道类型',
      contractStatus: '合同状态',
      status: '状态',
      months: '保修月数',
      startRule: '起算规则',
      effectiveFrom: '生效日期',
      skuCode: 'SKU 编码',
      gtin: 'GTIN',
      productName: '产品名称',
      brand: '品牌',
      spec: '规格',
      category: '分类',
      note: '备注',
      version: '版本',
    },
  },
  'en-US': {
    title: 'Master Data',
    subtitle: 'SKU product master, dealers and warranty policies are the authoritative source; batches reference one SKU version.',
    dealers: 'Dealers',
    policies: 'Warranty policies',
    skus: 'SKU master',
    addDealer: 'New dealer',
    addPolicy: 'New policy',
    name: 'Name',
    region: 'Authorized region',
    channel: 'Channel',
    status: 'Status',
    boundCodes: 'Bound codes',
    action: 'Action',
    version: 'Version',
    months: 'Months',
    startRule: 'Start rule',
    effectiveFrom: 'Effective from',
    terms: 'Terms',
    termsPlaceholder: 'e.g. Starts on outbound date, covers unit and standard accessories',
    suspend: 'Suspend',
    activate: 'Activate',
    retire: 'Retire',
    create: 'Save',
    cancel: 'Cancel',
    saving: 'Saving...',
    empty: 'No records',
    active: 'Active',
    suspended: 'Suspended',
    terminated: 'Terminated',
    retired: 'Retired',
    dealerCreated: 'Dealer created',
    dealerUpdated: 'Dealer status updated',
    policyCreated: 'Warranty policy created',
    policyUpdated: 'Warranty policy status updated',
    loadFailed: 'Failed to load master data',
    saveFailed: 'Operation failed',
    confirmSuspendDealer: 'Suspending blocks new fulfillment for this dealer; already bound codes keep their history. Continue?',
    confirmRetirePolicy: 'Retiring blocks new fulfillment references; bound codes keep the original terms. Continue?',
    confirmRetireImpact: 'This policy is still referenced by {batches} production batches and {codes} bound codes. Retiring blocks new fulfillment; bound codes keep the original terms. Force retire?',
    policyInUse: 'Policy is still in use; refresh and try again',
    policyForceRetired: 'Force-retired; impact recorded in the audit log',
    batchRefs: 'Batches',
    immutableHint: 'Months and terms cannot be edited in place — create a new version instead.',
    policyVersionHint: 'Creating a policy with an existing name appends the next version; older codes stay on their version.',
    dealerHint: 'Suspending a dealer only blocks new fulfillment; already bound codes are unaffected.',
    statusCol: 'Status',
    nameRequired: 'Name is required',
    changes: 'Change log',
    history: 'History',
    changeTime: 'Time',
    changeObject: 'Record',
    changeAction: 'Action',
    changeFields: 'Changes',
    changeActor: 'Actor',
    changeNote: 'Note',
    noChanges: 'No changes recorded yet',
    filterHint: 'Showing changes for this record only',
    clearFilter: 'Show all',
    exportChanges: 'Export CSV',
    exportingChanges: 'Exporting…',
    exportChangesDone: 'Change log exported',
    exportChangesHint: 'The page shows the latest 200 entries; the export contains every matching record',
    dateFrom: 'From',
    dateTo: 'To',
    clearDates: 'Clear dates',
    actionCreate: 'Created',
    actionUpdate: 'Updated',
    actionSuspend: 'Suspended',
    actionReactivate: 'Reactivated',
    actionRetire: 'Policy retired',
    actionRetireBlocked: 'Retire blocked',
    actionDelete: 'Deleted',
    deleteBtn: 'Delete',
    confirmDeleteBtn: 'Confirm',
    dealerDeleted: 'Unused dealer deleted',
    policyDeleted: 'Unused warranty policy deleted',
    fieldLabels: {
      name: 'Name',
      authorizedRegion: 'Authorized region',
      channelType: 'Channel',
      contractStatus: 'Contract status',
      status: 'Status',
      months: 'Months',
      startRule: 'Start rule',
      effectiveFrom: 'Effective from',
      skuCode: 'SKU code',
      gtin: 'GTIN',
      productName: 'Product name',
      brand: 'Brand',
      spec: 'Spec',
      category: 'Category',
      note: 'Note',
      version: 'Version',
    },
  },
  'ja-JP': {
    title: 'マスタデータ管理',
    subtitle: 'SKU 製品マスタ・販売代理店・保証ポリシーが正となるデータです。ロットは SKU バージョンを参照します。',
    dealers: '販売代理店',
    policies: '保証ポリシー',
    skus: 'SKU マスタ',
    addDealer: '代理店を追加',
    addPolicy: 'ポリシーを追加',
    name: '名称',
    region: '認可地域',
    channel: 'チャネル',
    status: 'ステータス',
    boundCodes: '紐付コード数',
    action: '操作',
    version: 'バージョン',
    months: '保証月数',
    startRule: '起算ルール',
    effectiveFrom: '適用開始日',
    terms: '条項',
    termsPlaceholder: '例：出庫日から起算、本体と標準付属品を含む',
    suspend: '停止',
    activate: '有効化',
    retire: '停止',
    create: '保存',
    cancel: 'キャンセル',
    saving: '送信中...',
    empty: 'レコードなし',
    active: '有効',
    suspended: '停止中',
    terminated: '終了',
    retired: '停止中',
    dealerCreated: '代理店を作成しました',
    dealerUpdated: '代理店のステータスを更新しました',
    policyCreated: '保証ポリシーを作成しました',
    policyUpdated: '保証ポリシーのステータスを更新しました',
    loadFailed: 'マスタデータの読み込みに失敗しました',
    saveFailed: '操作に失敗しました',
    confirmSuspendDealer: '停止するとこの代理店の新規出庫登録ができなくなります。既存コードの履歴は保持されます。続行しますか？',
    confirmRetirePolicy: '停止すると新しい出庫で参照できなくなります。既存コードは元の条項で保証されます。続行しますか？',
    confirmRetireImpact: 'このポリシーは {batches} 件の生産バッチと {codes} 件のコードから参照されています。停止すると新規出庫は拒否され、既存コードは元の条項で保証されます。強制停止しますか？',
    policyInUse: 'ポリシーはまだ使用中です。更新して再試行してください',
    policyForceRetired: '強制停止しました（影響範囲は監査ログに記録）',
    batchRefs: 'バッチ',
    immutableHint: '月数と条項は直接変更できません。変更する場合は新しいバージョンを作成してください。',
    policyVersionHint: '同名ポリシーを作成すると次のバージョンが自動採番され、既存コードは元のバージョンに残ります。',
    dealerHint: '代理店の停止は新規出庫のみに影響し、既存コードには影響しません。',
    statusCol: 'ステータス',
    nameRequired: '名称は必須です',
    changes: '変更履歴',
    history: '履歴',
    changeTime: '日時',
    changeObject: '対象',
    changeAction: '操作',
    changeFields: '変更内容',
    changeActor: '実行者',
    changeNote: '備考',
    noChanges: '変更履歴はまだありません',
    filterHint: 'この対象の変更のみ表示しています',
    clearFilter: 'すべて表示',
    exportChanges: 'CSV 出力',
    exportingChanges: '出力中…',
    exportChangesDone: '変更履歴を出力しました',
    exportChangesHint: '画面には直近 200 件のみ表示、出力には一致する全件が含まれます',
    dateFrom: '開始日',
    dateTo: '終了日',
    clearDates: '日付をクリア',
    actionCreate: '新規作成',
    actionUpdate: '更新',
    actionSuspend: '停止',
    actionReactivate: '有効化',
    actionRetire: 'ポリシー停止',
    actionRetireBlocked: '停止を拒否',
    actionDelete: '削除',
    deleteBtn: '削除',
    confirmDeleteBtn: '削除確定',
    dealerDeleted: '未使用の代理店を削除しました',
    policyDeleted: '未使用の保証ポリシーを削除しました',
    fieldLabels: {
      name: '名称',
      authorizedRegion: '認可地域',
      channelType: 'チャネル',
      contractStatus: '契約ステータス',
      status: 'ステータス',
      months: '保証月数',
      startRule: '起算ルール',
      effectiveFrom: '適用開始日',
      skuCode: 'SKU コード',
      gtin: 'GTIN',
      productName: '製品名',
      brand: 'ブランド',
      spec: '仕様',
      category: 'カテゴリ',
      note: '備考',
      version: 'バージョン',
    },
  },
};

function optionLabel(
  options: Array<{ value: string; zh: string; en: string; ja: string }>,
  value: string,
  lang: Language
): string {
  const found = options.find((o) => o.value === value);
  if (!found) return value || '-';
  return lang === 'zh-CN' ? found.zh : lang === 'ja-JP' ? found.ja : found.en;
}

export function MasterDataView({
  lang,
  currentUser,
  initialTab,
  onInitialTabConsumed,
}: {
  lang: Language;
  currentUser?: UserAccount;
  initialTab?: Tab;
  onInitialTabConsumed?: () => void;
}) {
  const toast = useToast();
  const c = COPY[lang] ?? COPY['zh-CN'];

  const isSuperAdmin =
    !currentUser ||
    currentUser.role === 'super_admin' ||
    (currentUser.permissions as string[]).includes('*');
  const canManageDealers =
    isSuperAdmin ||
    (Boolean(currentUser?.orgId) &&
      (currentUser?.permissions.includes('codes:manage') || currentUser?.permissions.includes('orgs:manage')));
  const canManagePolicies =
    isSuperAdmin || Boolean(currentUser?.permissions.includes('codes:manage'));

  const [tab, setTab] = useState<Tab>(initialTab ?? 'dealers');
  const [dealers, setDealers] = useState<Dealer[]>([]);
  const [policies, setPolicies] = useState<WarrantyPolicy[]>([]);
  const [orgs, setOrgs] = useState<Organization[]>([]);
  const [loading, setLoading] = useState(true);
  const [busyId, setBusyId] = useState<string | null>(null);
  const [confirmDeleteId, setConfirmDeleteId] = useState<string | null>(null);

  // Master-data change log. entityFilter narrows the list to one record when the
  // operator arrived here through a row's "history" action.
  const [changes, setChanges] = useState<MasterDataChange[]>([]);
  const [changesLoading, setChangesLoading] = useState(false);
  const [exporting, setExporting] = useState(false);
  const [entityFilter, setEntityFilter] = useState<{ type: 'dealer' | 'policy' | 'sku'; id: string; name: string } | null>(null);
  // Inclusive calendar-day range; both the tab list and the CSV export send
  // these to the server, so the download never contains a different window.
  const [dateFrom, setDateFrom] = useState('');
  const [dateTo, setDateTo] = useState('');

  const [showDealerForm, setShowDealerForm] = useState(false);
  const [dealerName, setDealerName] = useState('');
  const [dealerRegion, setDealerRegion] = useState('CN / Shanghai');
  const [dealerChannel, setDealerChannel] = useState('distributor');
  const [dealerOrgId, setDealerOrgId] = useState('');
  const [dealerSubmitting, setDealerSubmitting] = useState(false);

  const activeOrgs = orgs.filter((o) => o.status !== 'archived');
  const activeDealers = dealers.filter((d) => d.contractStatus !== 'archived');
  const archivedDealers = dealers.filter((d) => d.contractStatus === 'archived');

  // Drill-down from the Dashboard four-layer model: the SKU tab is selected
  // on mount; clear the focus so later re-mounts don't stick to it.
  useEffect(() => {
    if (initialTab) {
      onInitialTabConsumed?.();
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, []);

  const [showPolicyForm, setShowPolicyForm] = useState(false);
  const [policyName, setPolicyName] = useState('');
  const [policyMonths, setPolicyMonths] = useState('12');
  const [policyStartRule, setPolicyStartRule] = useState('outbound');
  const [policyEffectiveFrom, setPolicyEffectiveFrom] = useState(new Date().toISOString().slice(0, 10));
  const [policyTerms, setPolicyTerms] = useState('');
  const [policySubmitting, setPolicySubmitting] = useState(false);

  const load = useCallback(async () => {
    setLoading(true);
    try {
      const [dealerRes, policyRes] = await Promise.all([
        apiFetch<{ dealers: Dealer[] }>('/api/reference/dealers'),
        apiFetch<{ policies: WarrantyPolicy[] }>('/api/reference/warranty-policies'),
      ]);
      setDealers(dealerRes.dealers ?? []);
      setPolicies(policyRes.policies ?? []);
      if (isSuperAdmin) {
        try {
          const oRes = await apiFetch<{ organizations: Organization[] }>('/api/organizations');
          const fetchedOrgs = oRes.organizations ?? [];
          setOrgs(fetchedOrgs);
          const firstActive = fetchedOrgs.find((o) => o.status !== 'archived');
          setDealerOrgId((prev) =>
            prev && fetchedOrgs.some((o) => o.id === prev && o.status !== 'archived')
              ? prev
              : (firstActive?.id ?? '')
          );
        } catch {
          setOrgs([]);
        }
      }
    } catch (err) {
      toast.error(err instanceof Error ? err.message : c.loadFailed);
    } finally {
      setLoading(false);
    }
    // c is derived from lang; toast is referentially stable.
  }, [toast, c.loadFailed, isSuperAdmin]);

  useEffect(() => {
    void load();
  }, [load]);

  const loadChanges = useCallback(
    async (entity: { type: 'dealer' | 'policy' | 'sku'; id: string } | null) => {
      setChangesLoading(true);
      try {
        const params = new URLSearchParams({ limit: '200' });
        if (entity) {
          params.set('entityType', entity.type);
          params.set('entityId', entity.id);
        }
        if (dateFrom) params.set('from', dateFrom);
        if (dateTo) params.set('to', dateTo);
        const res = await apiFetch<{ changes: MasterDataChange[] }>(`/api/reference/changes?${params.toString()}`);
        setChanges(res.changes ?? []);
      } catch (err) {
        toast.error(err instanceof Error ? err.message : c.loadFailed);
      } finally {
        setChangesLoading(false);
      }
    },
    [toast, c.loadFailed, dateFrom, dateTo]
  );

  // The log is only fetched when its tab is visible: master data is small but
  // there is no reason to load a growing history on every page visit.
  useEffect(() => {
    if (tab === 'changes') void loadChanges(entityFilter);
  }, [tab, entityFilter, loadChanges]);

  const openHistory = (type: 'dealer' | 'policy' | 'sku', id: string, name: string) => {
    setEntityFilter({ type, id, name });
    setTab('changes');
  };

  // The export reuses the server-side filters (rather than dumping the loaded
  // 200 rows), so a filtered view downloads exactly the history it shows.
  const handleExportChanges = async () => {
    setExporting(true);
    try {
      const params = new URLSearchParams();
      if (entityFilter) {
        params.set('entityType', entityFilter.type);
        params.set('entityId', entityFilter.id);
      }
      if (dateFrom) params.set('from', dateFrom);
      if (dateTo) params.set('to', dateTo);
      const qs = params.toString();
      await downloadBlob(
        `/api/reference/changes/export${qs ? `?${qs}` : ''}`,
        `sn-master-data-changes-${new Date().toISOString().slice(0, 10)}.csv`
      );
      toast.success(c.exportChangesDone);
    } catch (err) {
      toast.error(err instanceof Error ? err.message : c.loadFailed);
    } finally {
      setExporting(false);
    }
  };

  const submitDealer = async (e: React.FormEvent) => {
    e.preventDefault();
    const name = dealerName.trim();
    if (!name) {
      toast.error(c.nameRequired);
      return;
    }
    const targetOrgId = dealerOrgId || activeOrgs[0]?.id || '';
    if (isSuperAdmin && !targetOrgId) {
      toast.error(
        lang === 'zh-CN'
          ? '请先选择一个活跃组织（经销商按组织严格隔离，不支持无归属共享渠道）'
          : 'Select an active organization first (dealers are strictly tenant-scoped)'
      );
      return;
    }
    setDealerSubmitting(true);
    try {
      await apiFetch('/api/reference/dealers', {
        method: 'POST',
        body: {
          name,
          authorizedRegion: dealerRegion.trim(),
          channelType: dealerChannel,
          ...(isSuperAdmin ? { orgId: targetOrgId } : {}),
        },
      });
      toast.success(c.dealerCreated);
      setDealerName('');
      setShowDealerForm(false);
      await load();
    } catch (err) {
      toast.error(err instanceof Error ? err.message : c.saveFailed);
    } finally {
      setDealerSubmitting(false);
    }
  };

  const toggleDealer = async (dealer: Dealer) => {
    const next = dealer.contractStatus === 'active' ? 'suspended' : 'active';
    if (next === 'suspended' && !window.confirm(c.confirmSuspendDealer)) return;
    setBusyId(dealer.id);
    try {
      await apiFetch(`/api/reference/dealers/${encodeURIComponent(dealer.id)}`, {
        method: 'PATCH',
        body: { contractStatus: next },
      });
      toast.success(c.dealerUpdated);
      await load();
    } catch (err) {
      toast.error(err instanceof Error ? err.message : c.saveFailed);
    } finally {
      setBusyId(null);
    }
  };

  const deleteDealer = async (dealer: Dealer) => {
    setBusyId(dealer.id);
    try {
      await apiFetch(`/api/reference/dealers/${encodeURIComponent(dealer.id)}`, {
        method: 'DELETE',
      });
      setConfirmDeleteId(null);
      toast.success(c.dealerDeleted);
      await load();
    } catch (err) {
      toast.error(err instanceof Error ? err.message : c.saveFailed);
    } finally {
      setBusyId(null);
    }
  };

  const submitPolicy = async (e: React.FormEvent) => {
    e.preventDefault();
    const name = policyName.trim();
    if (!name) {
      toast.error(c.nameRequired);
      return;
    }
    setPolicySubmitting(true);
    try {
      await apiFetch('/api/reference/warranty-policies', {
        method: 'POST',
        body: {
          name,
          months: Number(policyMonths),
          startRule: policyStartRule,
          effectiveFrom: policyEffectiveFrom,
          terms: policyTerms.trim(),
        },
      });
      toast.success(c.policyCreated);
      setPolicyName('');
      setPolicyTerms('');
      setShowPolicyForm(false);
      await load();
    } catch (err) {
      toast.error(err instanceof Error ? err.message : c.saveFailed);
    } finally {
      setPolicySubmitting(false);
    }
  };

  const togglePolicy = async (policy: WarrantyPolicy) => {
    const next = policy.status === 'active' ? 'retired' : 'active';
    let force = false;
    if (next === 'retired') {
      const batchRefs = policy.batchRefs ?? 0;
      const codeRefs = policy.codeCount ?? 0;
      if (batchRefs > 0 || codeRefs > 0) {
        // Show the live impact surface before retiring; the backend also
        // returns 409 so a stale client can never silently force it through.
        const message = c.confirmRetireImpact
          .replace('{batches}', String(batchRefs))
          .replace('{codes}', String(codeRefs));
        if (!window.confirm(message)) return;
        force = true;
      } else if (!window.confirm(c.confirmRetirePolicy)) {
        return;
      }
    }
    setBusyId(policy.id);
    try {
      await apiFetch(`/api/reference/warranty-policies/${encodeURIComponent(policy.id)}`, {
        method: 'PATCH',
        body: { status: next, ...(force ? { force: true } : {}) },
      });
      toast.success(force ? c.policyForceRetired : c.policyUpdated);
      await load();
    } catch (err) {
      if (err instanceof ApiError && err.status === 409) {
        toast.error(c.policyInUse);
      } else {
        toast.error(err instanceof Error ? err.message : c.saveFailed);
      }
    } finally {
      setBusyId(null);
    }
  };

  const deletePolicy = async (policy: WarrantyPolicy) => {
    setBusyId(policy.id);
    try {
      await apiFetch(`/api/reference/warranty-policies/${encodeURIComponent(policy.id)}`, {
        method: 'DELETE',
      });
      setConfirmDeleteId(null);
      toast.success(c.policyDeleted);
      await load();
    } catch (err) {
      toast.error(err instanceof Error ? err.message : c.saveFailed);
    } finally {
      setBusyId(null);
    }
  };

  const dealerStatusLabel = (status: string) =>
    status === 'active' ? c.active : status === 'terminated' ? c.terminated : c.suspended;
  const policyStatusLabel = (status: string) => (status === 'active' ? c.active : c.retired);

  const actionLabel = (action: string) => {
    switch (action) {
      case 'create':
        return c.actionCreate;
      case 'suspend':
        return c.actionSuspend;
      case 'reactivate':
        return c.actionReactivate;
      case 'retire':
        return c.actionRetire;
      case 'retire_blocked':
        return c.actionRetireBlocked;
      case 'delete':
        return c.actionDelete;
      default:
        return c.actionUpdate;
    }
  };
  const fieldLabel = (field: string) => c.fieldLabels[field] ?? field;

  const inputClass =
    'w-full rounded-lg border border-slate-300 bg-white px-2.5 py-1.5 text-xs text-slate-900 dark:border-slate-700 dark:bg-slate-950 dark:text-slate-100';
  const labelClass = 'mb-1 block text-[11px] font-medium text-slate-500 dark:text-slate-400';

  return (
    <div className="space-y-5">
      <header className="flex flex-wrap items-start justify-between gap-3">
        <div>
          <h2 className="text-base font-semibold text-slate-900 dark:text-slate-100">{c.title}</h2>
          <p className="mt-0.5 text-xs text-slate-500 dark:text-slate-400">{c.subtitle}</p>
        </div>
        <div className="flex gap-2">
          {canManageDealers && (
            <button
              type="button"
              onClick={() => setShowDealerForm((v) => !v)}
              className="inline-flex items-center gap-1.5 rounded-lg bg-slate-900 px-3 py-2 text-xs font-medium text-white transition-colors hover:bg-slate-800 dark:bg-slate-100 dark:text-slate-900 dark:hover:bg-white"
            >
              <Plus className="h-3.5 w-3.5" />
              {c.addDealer}
            </button>
          )}
          {canManagePolicies && (
            <button
              type="button"
              onClick={() => setShowPolicyForm((v) => !v)}
              className="inline-flex items-center gap-1.5 rounded-lg border border-slate-300 px-3 py-2 text-xs font-medium text-slate-700 transition-colors hover:bg-slate-50 dark:border-slate-700 dark:text-slate-200 dark:hover:bg-slate-800"
            >
              <ShieldCheck className="h-3.5 w-3.5" />
              {c.addPolicy}
            </button>
          )}
        </div>
      </header>

      {/* Tabs */}
      <div className="flex flex-wrap gap-1 border-b border-slate-200 dark:border-slate-800">
        {(
          [
            { key: 'dealers' as Tab, label: `${c.dealers} (${activeDealers.length})` },
            { key: 'policies' as Tab, label: `${c.policies} (${policies.length})` },
            { key: 'skus' as Tab, label: c.skus },
            { key: 'changes' as Tab, label: c.changes },
            ...(isSuperAdmin
              ? [
                  {
                    key: 'archive' as Tab,
                    label:
                      lang === 'zh-CN'
                        ? archivedDealers.length > 0
                          ? `归档托管与清理 (${archivedDealers.length})`
                          : '归档托管与清理'
                        : lang === 'ja-JP'
                          ? archivedDealers.length > 0
                            ? `アーカイブ保管 (${archivedDealers.length})`
                            : 'アーカイブ保管'
                          : archivedDealers.length > 0
                            ? `Archive & Cleanup (${archivedDealers.length})`
                            : 'Archive & Cleanup',
                  },
                ]
              : []),
          ]
        ).map((item) => (
          <button
            key={item.key}
            type="button"
            onClick={() => setTab(item.key)}
            className={`-mb-px border-b-2 px-3 py-2 text-xs font-medium transition-colors ${
              tab === item.key
                ? 'border-slate-900 text-slate-900 dark:border-slate-100 dark:text-slate-100'
                : 'border-transparent text-slate-500 hover:text-slate-700 dark:text-slate-400 dark:hover:text-slate-200'
            }`}
          >
            {item.label}
          </button>
        ))}
      </div>

      {/* Dealer creation form */}
      {showDealerForm && (
        <form
          onSubmit={submitDealer}
          className="rounded-xl border border-slate-200 bg-white p-4 dark:border-slate-800 dark:bg-slate-900"
        >
          <div className="mb-3 flex items-center justify-between">
            <div className="text-xs font-semibold text-slate-700 dark:text-slate-300">{c.addDealer}</div>
            <button
              type="button"
              onClick={() => setShowDealerForm(false)}
              aria-label={c.cancel}
              className="rounded p-1 text-slate-400 hover:bg-slate-100 hover:text-slate-700 dark:hover:bg-slate-800"
            >
              <X className="h-3.5 w-3.5" />
            </button>
          </div>
          <div className={`grid gap-3 ${isSuperAdmin ? 'sm:grid-cols-4' : 'sm:grid-cols-3'}`}>
            <div>
              <label className={labelClass} htmlFor="dealer-name">
                {c.name}
              </label>
              <input
                id="dealer-name"
                type="text"
                value={dealerName}
                onChange={(e) => setDealerName(e.target.value)}
                placeholder={lang === 'zh-CN' ? '例如：华东区总代理 / 总部直营' : 'e.g. East China Distributor'}
                className={inputClass}
                required
              />
            </div>
            <div>
              <label className={labelClass} htmlFor="dealer-region">
                {c.region}
                <span className="ml-1 font-normal text-slate-400">
                  {dealerChannel === 'headquarters'
                    ? lang === 'zh-CN'
                      ? '（可留空 = 全域）'
                      : ' (optional = global)'
                    : lang === 'zh-CN'
                      ? '（选填）'
                      : ' (optional)'}
                </span>
              </label>
              <input
                id="dealer-region"
                type="text"
                value={dealerRegion}
                onChange={(e) => setDealerRegion(e.target.value)}
                placeholder={
                  dealerChannel === 'headquarters'
                    ? lang === 'zh-CN'
                      ? '留空表示全域（不限区域），或填 GLOBAL / CN / ALL'
                      : 'Leave blank for global/all regions, or GLOBAL'
                    : 'CN / Shanghai'
                }
                className={inputClass}
              />
            </div>
            <div>
              <label className={labelClass} htmlFor="dealer-channel">
                {c.channel}
              </label>
              <select
                id="dealer-channel"
                value={dealerChannel}
                onChange={(e) => {
                  const next = e.target.value;
                  setDealerChannel(next);
                  if (next === 'headquarters' && dealerRegion === 'CN / Shanghai') {
                    setDealerRegion('');
                  } else if (next !== 'headquarters' && !dealerRegion) {
                    setDealerRegion('CN / Shanghai');
                  }
                }}
                className={inputClass}
              >
                {CHANNEL_OPTIONS.map((o) => (
                  <option key={o.value} value={o.value}>
                    {optionLabel(CHANNEL_OPTIONS, o.value, lang)}
                  </option>
                ))}
              </select>
            </div>
            {isSuperAdmin && (
              <div>
                <label className={labelClass} htmlFor="dealer-org">
                  {lang === 'zh-CN' ? '所属组织（必选）' : 'Organization (required)'}
                </label>
                <select
                  id="dealer-org"
                  value={dealerOrgId}
                  onChange={(e) => setDealerOrgId(e.target.value)}
                  className={inputClass}
                  required
                >
                  {activeOrgs.length === 0 ? (
                    <option value="">
                      {lang === 'zh-CN' ? '请先在「组织与用户」创建组织' : 'Create an organization first'}
                    </option>
                  ) : (
                    activeOrgs.map((o) => (
                      <option key={o.id} value={o.id}>{o.name}</option>
                    ))
                  )}
                </select>
              </div>
            )}
          </div>
          <div className="mt-3 flex items-center justify-between gap-3">
            <p className="text-[11px] text-slate-500 dark:text-slate-400">
              {dealerChannel === 'headquarters'
                ? lang === 'zh-CN'
                  ? '总部 / 直营渠道留空或填 GLOBAL 时表示全域不限销售区域，风控自动跳过跨区串货告警（仍保留多设备防伪风控）。'
                  : 'Headquarters/direct channels with blank or GLOBAL region are unrestricted and skip cross-region diversion alerts.'
                : c.dealerHint}
            </p>
            <div className="flex shrink-0 gap-2">
              <button
                type="button"
                onClick={() => setShowDealerForm(false)}
                className="rounded-lg border border-slate-300 px-3 py-1.5 text-xs font-medium text-slate-700 dark:border-slate-700 dark:text-slate-300"
              >
                {c.cancel}
              </button>
              <button
                type="submit"
                disabled={dealerSubmitting || (isSuperAdmin && activeOrgs.length === 0)}
                className="rounded-lg bg-slate-900 px-3 py-1.5 text-xs font-medium text-white disabled:opacity-50 dark:bg-slate-100 dark:text-slate-900"
              >
                {dealerSubmitting ? c.saving : c.create}
              </button>
            </div>
          </div>
        </form>
      )}

      {/* Policy creation form */}
      {showPolicyForm && (
        <form
          onSubmit={submitPolicy}
          className="rounded-xl border border-slate-200 bg-white p-4 dark:border-slate-800 dark:bg-slate-900"
        >
          <div className="mb-3 flex items-center justify-between">
            <div className="text-xs font-semibold text-slate-700 dark:text-slate-300">{c.addPolicy}</div>
            <button
              type="button"
              onClick={() => setShowPolicyForm(false)}
              aria-label={c.cancel}
              className="rounded p-1 text-slate-400 hover:bg-slate-100 hover:text-slate-700 dark:hover:bg-slate-800"
            >
              <X className="h-3.5 w-3.5" />
            </button>
          </div>
          <div className="grid gap-3 sm:grid-cols-4">
            <div className="sm:col-span-2">
              <label className={labelClass} htmlFor="policy-name">
                {c.name}
              </label>
              <input
                id="policy-name"
                type="text"
                value={policyName}
                onChange={(e) => setPolicyName(e.target.value)}
                placeholder={lang === 'zh-CN' ? '例如：标准保修' : 'e.g. Standard warranty'}
                className={inputClass}
                required
              />
            </div>
            <div>
              <label className={labelClass} htmlFor="policy-months">
                {c.months}
              </label>
              <input
                id="policy-months"
                type="number"
                min={1}
                max={600}
                value={policyMonths}
                onChange={(e) => setPolicyMonths(e.target.value)}
                className={inputClass}
              />
            </div>
            <div>
              <label className={labelClass} htmlFor="policy-start-rule">
                {c.startRule}
              </label>
              <select
                id="policy-start-rule"
                value={policyStartRule}
                onChange={(e) => setPolicyStartRule(e.target.value)}
                className={inputClass}
              >
                {START_RULE_OPTIONS.map((o) => (
                  <option key={o.value} value={o.value}>
                    {optionLabel(START_RULE_OPTIONS, o.value, lang)}
                  </option>
                ))}
              </select>
            </div>
            <div>
              <label className={labelClass} htmlFor="policy-effective">
                {c.effectiveFrom}
              </label>
              <input
                id="policy-effective"
                type="date"
                value={policyEffectiveFrom}
                onChange={(e) => setPolicyEffectiveFrom(e.target.value)}
                className={inputClass}
              />
            </div>
            <div className="sm:col-span-3">
              <label className={labelClass} htmlFor="policy-terms">
                {c.terms}
              </label>
              <input
                id="policy-terms"
                type="text"
                value={policyTerms}
                onChange={(e) => setPolicyTerms(e.target.value)}
                placeholder={c.termsPlaceholder}
                maxLength={512}
                className={inputClass}
              />
            </div>
          </div>
          <div className="mt-3 flex items-center justify-between gap-3">
            <p className="text-[11px] text-slate-500 dark:text-slate-400">{c.policyVersionHint}</p>
            <div className="flex shrink-0 gap-2">
              <button
                type="button"
                onClick={() => setShowPolicyForm(false)}
                className="rounded-lg border border-slate-300 px-3 py-1.5 text-xs font-medium text-slate-700 dark:border-slate-700 dark:text-slate-300"
              >
                {c.cancel}
              </button>
              <button
                type="submit"
                disabled={policySubmitting}
                className="rounded-lg bg-slate-900 px-3 py-1.5 text-xs font-medium text-white disabled:opacity-50 dark:bg-slate-100 dark:text-slate-900"
              >
                {policySubmitting ? c.saving : c.create}
              </button>
            </div>
          </div>
        </form>
      )}

      {/* Tables */}
      {tab === 'skus' ? (
        <SkusView lang={lang} canManage={canManagePolicies} onOpenHistory={openHistory} />
      ) : tab === 'archive' && isSuperAdmin ? (
        <ArchiveVaultView
          lang={lang}
          archivedDealers={archivedDealers}
          activeOrgs={activeOrgs}
          onChanged={load}
        />
      ) : (
      <div className="overflow-hidden rounded-xl border border-slate-200 bg-white dark:border-slate-800 dark:bg-slate-900">
        {loading ? (
          <div className="px-5 py-10 text-center text-xs text-slate-500 dark:text-slate-400">...</div>
        ) : tab === 'dealers' ? (
          <div className="overflow-x-auto">
            <table className="w-full text-left text-xs">
              <thead>
                <tr className="border-b border-slate-100 bg-slate-50/70 text-slate-500 dark:border-slate-800 dark:bg-slate-900/60 dark:text-slate-400">
                  <th className="px-5 py-2.5 font-medium">{c.name}</th>
                  {isSuperAdmin && (
                    <th className="px-3 py-2.5 font-medium">{lang === 'zh-CN' ? '所属组织' : 'Organization'}</th>
                  )}
                  <th className="px-3 py-2.5 font-medium">{c.region}</th>
                  <th className="px-3 py-2.5 font-medium">{c.channel}</th>
                  <th className="px-3 py-2.5 font-medium text-right">{c.boundCodes}</th>
                  <th className="px-3 py-2.5 font-medium">{c.statusCol}</th>
                  <th className="px-5 py-2.5 text-right font-medium">{c.action}</th>
                </tr>
              </thead>
              <tbody>
                {activeDealers.length === 0 && (
                  <tr>
                    <td colSpan={isSuperAdmin ? 7 : 6} className="px-5 py-10 text-center text-slate-500 dark:text-slate-400">
                      {c.empty}
                    </td>
                  </tr>
                )}
                {activeDealers.map((d) => {
                  const canEditRow = d.canManage !== undefined ? d.canManage : canManageDealers;
                  const unrestricted = isUnrestrictedRegion(d.authorizedRegion, d.channelType);
                  return (
                    <tr
                      key={d.id}
                      className="border-b border-slate-50 align-middle last:border-0 hover:bg-slate-50/60 dark:border-slate-800 dark:hover:bg-slate-800/40"
                    >
                      <td className="px-5 py-3">
                        <div className="flex items-center gap-2 font-medium text-slate-900 dark:text-slate-100">
                          <Boxes className="h-3.5 w-3.5 shrink-0 text-slate-400" />
                          <span className="truncate">{d.name}</span>
                        </div>
                        <div className="mt-0.5 font-mono text-[10px] text-slate-400">{d.id}</div>
                      </td>
                      {isSuperAdmin && (
                        <td className="px-3 py-3 text-slate-600 dark:text-slate-300">
                          {d.orgName || d.orgId || '—'}
                        </td>
                      )}
                      <td className="px-3 py-3 text-slate-600 dark:text-slate-300">
                        {d.authorizedRegion ? (
                          <span>{d.authorizedRegion}</span>
                        ) : unrestricted ? (
                          <span className="rounded bg-sky-50 px-1.5 py-0.5 text-[10px] font-medium text-sky-700 dark:bg-sky-950/50 dark:text-sky-300">
                            {lang === 'zh-CN' ? '全域（不限区域）' : 'Global / Unrestricted'}
                          </span>
                        ) : (
                          '-'
                        )}
                      </td>
                      <td className="px-3 py-3 text-slate-600 dark:text-slate-300">
                        {optionLabel(CHANNEL_OPTIONS, d.channelType, lang)}
                      </td>
                      <td className="px-3 py-3 text-right font-mono tabular-nums text-slate-600 dark:text-slate-300">
                        {d.codeCount ?? 0}
                      </td>
                      <td className="px-3 py-3">
                        <StatusBadge
                          active={d.contractStatus === 'active'}
                          label={dealerStatusLabel(d.contractStatus)}
                        />
                      </td>
                      <td className="px-5 py-3 text-right">
                        <div className="flex items-center justify-end gap-1.5">
                          <button
                            type="button"
                            onClick={() => openHistory('dealer', d.id, d.name)}
                            title={c.history}
                            className="inline-flex items-center gap-1 rounded-lg border border-slate-200 px-2 py-1 text-[11px] font-medium text-slate-500 transition-colors hover:bg-slate-50 hover:text-slate-700 dark:border-slate-700 dark:text-slate-400 dark:hover:bg-slate-800"
                          >
                            <History className="h-3.5 w-3.5" />
                            {c.history}
                          </button>
                          {canEditRow && (
                            <button
                              type="button"
                              disabled={busyId === d.id}
                              onClick={() => void toggleDealer(d)}
                              className={`inline-flex items-center gap-1 rounded-lg border px-2.5 py-1 text-[11px] font-medium transition-colors disabled:opacity-50 ${
                                d.contractStatus === 'active'
                                  ? 'border-amber-200 text-amber-700 hover:bg-amber-50 dark:border-amber-800 dark:text-amber-300 dark:hover:bg-amber-950/40'
                                  : 'border-emerald-200 text-emerald-700 hover:bg-emerald-50 dark:border-emerald-800 dark:text-emerald-300 dark:hover:bg-emerald-950/40'
                              }`}
                            >
                              {d.contractStatus === 'active' ? (
                                <CirclePause className="h-3.5 w-3.5" />
                              ) : (
                                <CirclePlay className="h-3.5 w-3.5" />
                              )}
                              {d.contractStatus === 'active' ? c.suspend : c.activate}
                            </button>
                          )}
                          {canDeleteDealer(d, canEditRow) && (
                            confirmDeleteId === d.id ? (
                              <div className="inline-flex items-center gap-1">
                                <button
                                  type="button"
                                  disabled={busyId === d.id}
                                  onClick={() => void deleteDealer(d)}
                                  className="inline-flex items-center gap-1 rounded-lg bg-rose-600 px-2 py-1 text-[11px] font-medium text-white hover:bg-rose-700 disabled:opacity-50"
                                >
                                  {c.confirmDeleteBtn}
                                </button>
                                <button
                                  type="button"
                                  onClick={() => setConfirmDeleteId(null)}
                                  className="rounded-lg border border-slate-200 px-2 py-1 text-[11px] text-slate-600 hover:bg-slate-50 dark:border-slate-700 dark:text-slate-300"
                                >
                                  {c.cancel}
                                </button>
                              </div>
                            ) : (
                              <button
                                type="button"
                                disabled={busyId === d.id}
                                onClick={() => setConfirmDeleteId(d.id)}
                                className="inline-flex items-center gap-1 rounded-lg border border-rose-200 px-2 py-1 text-[11px] font-medium text-rose-600 transition-colors hover:bg-rose-50 disabled:opacity-50 dark:border-rose-900 dark:text-rose-400 dark:hover:bg-rose-950/40"
                              >
                                <Trash2 className="h-3.5 w-3.5" />
                                {c.deleteBtn}
                              </button>
                            )
                          )}
                        </div>
                      </td>
                    </tr>
                  );
                })}
              </tbody>
            </table>
          </div>
        ) : tab === 'policies' ? (
          <div className="overflow-x-auto">
            <table className="w-full text-left text-xs">
              <thead>
                <tr className="border-b border-slate-100 bg-slate-50/70 text-slate-500 dark:border-slate-800 dark:bg-slate-900/60 dark:text-slate-400">
                  <th className="px-5 py-2.5 font-medium">{c.name}</th>
                  <th className="px-3 py-2.5 font-medium">{c.version}</th>
                  <th className="px-3 py-2.5 font-medium text-right">{c.months}</th>
                  <th className="px-3 py-2.5 font-medium">{c.startRule}</th>
                  <th className="px-3 py-2.5 font-medium">{c.effectiveFrom}</th>
                  <th className="px-3 py-2.5 font-medium text-right">{c.boundCodes}</th>
                  <th className="px-3 py-2.5 font-medium">{c.statusCol}</th>
                  <th className="px-5 py-2.5 text-right font-medium">{c.action}</th>
                </tr>
              </thead>
              <tbody>
                {policies.length === 0 && (
                  <tr>
                    <td colSpan={8} className="px-5 py-10 text-center text-slate-500 dark:text-slate-400">
                      {c.empty}
                    </td>
                  </tr>
                )}
                {policies.map((p) => (
                  <tr
                    key={p.id}
                    className="border-b border-slate-50 align-middle last:border-0 hover:bg-slate-50/60 dark:border-slate-800 dark:hover:bg-slate-800/40"
                  >
                    <td className="px-5 py-3">
                      <div className="font-medium text-slate-900 dark:text-slate-100">{p.name}</div>
                      {p.terms && (
                        <div className="mt-0.5 max-w-[22rem] truncate text-[11px] text-slate-400" title={p.terms}>
                          {p.terms}
                        </div>
                      )}
                    </td>
                    <td className="px-3 py-3 font-mono text-slate-600 dark:text-slate-300">v{p.version}</td>
                    <td className="px-3 py-3 text-right font-mono tabular-nums text-slate-600 dark:text-slate-300">
                      {p.months}
                    </td>
                    <td className="px-3 py-3 text-slate-600 dark:text-slate-300">
                      {optionLabel(START_RULE_OPTIONS, p.startRule, lang)}
                    </td>
                    <td className="px-3 py-3 font-mono text-slate-600 dark:text-slate-300">{p.effectiveFrom || '-'}</td>
                    <td className="px-3 py-3 text-right font-mono tabular-nums text-slate-600 dark:text-slate-300">
                      {p.codeCount ?? 0}
                      {(p.batchRefs ?? 0) > 0 && (
                        <div className="mt-0.5 whitespace-nowrap text-[10px] text-amber-600 dark:text-amber-400">
                          {p.batchRefs} {c.batchRefs}
                        </div>
                      )}
                    </td>
                    <td className="px-3 py-3">
                      <StatusBadge active={p.status === 'active'} label={policyStatusLabel(p.status)} />
                    </td>
                    <td className="px-5 py-3 text-right">
                      <div className="flex items-center justify-end gap-1.5">
                        <button
                          type="button"
                          onClick={() => openHistory('policy', p.id, `${p.name} v${p.version}`)}
                          title={c.history}
                          className="inline-flex items-center gap-1 rounded-lg border border-slate-200 px-2 py-1 text-[11px] font-medium text-slate-500 transition-colors hover:bg-slate-50 hover:text-slate-700 dark:border-slate-700 dark:text-slate-400 dark:hover:bg-slate-800"
                        >
                          <History className="h-3.5 w-3.5" />
                          {c.history}
                        </button>
                        {canManagePolicies && (
                          <button
                            type="button"
                            disabled={busyId === p.id}
                            onClick={() => void togglePolicy(p)}
                            className={`inline-flex items-center gap-1 rounded-lg border px-2.5 py-1 text-[11px] font-medium transition-colors disabled:opacity-50 ${
                              p.status === 'active'
                                ? 'border-amber-200 text-amber-700 hover:bg-amber-50 dark:border-amber-800 dark:text-amber-300 dark:hover:bg-amber-950/40'
                                : 'border-emerald-200 text-emerald-700 hover:bg-emerald-50 dark:border-emerald-800 dark:text-emerald-300 dark:hover:bg-emerald-950/40'
                            }`}
                          >
                            {p.status === 'active' ? (
                              <CirclePause className="h-3.5 w-3.5" />
                            ) : (
                              <CirclePlay className="h-3.5 w-3.5" />
                            )}
                            {p.status === 'active' ? c.retire : c.activate}
                          </button>
                        )}
                        {canDeletePolicy(p, canManagePolicies) && (
                          confirmDeleteId === p.id ? (
                            <div className="inline-flex items-center gap-1">
                              <button
                                type="button"
                                disabled={busyId === p.id}
                                onClick={() => void deletePolicy(p)}
                                className="inline-flex items-center gap-1 rounded-lg bg-rose-600 px-2 py-1 text-[11px] font-medium text-white hover:bg-rose-700 disabled:opacity-50"
                              >
                                {c.confirmDeleteBtn}
                              </button>
                              <button
                                type="button"
                                onClick={() => setConfirmDeleteId(null)}
                                className="rounded-lg border border-slate-200 px-2 py-1 text-[11px] text-slate-600 hover:bg-slate-50 dark:border-slate-700 dark:text-slate-300"
                              >
                                {c.cancel}
                              </button>
                            </div>
                          ) : (
                            <button
                              type="button"
                              disabled={busyId === p.id}
                              onClick={() => setConfirmDeleteId(p.id)}
                              className="inline-flex items-center gap-1 rounded-lg border border-rose-200 px-2 py-1 text-[11px] font-medium text-rose-600 transition-colors hover:bg-rose-50 disabled:opacity-50 dark:border-rose-900 dark:text-rose-400 dark:hover:bg-rose-950/40"
                            >
                              <Trash2 className="h-3.5 w-3.5" />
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
        ) : (
          <div>
            <div className="flex flex-wrap items-center justify-between gap-2 border-b border-slate-100 bg-slate-50/60 px-5 py-2.5 dark:border-slate-800 dark:bg-slate-900/60">
              <span className="text-[11px] text-slate-600 dark:text-slate-300">
                {entityFilter
                  ? `${entityFilter.type === 'dealer' ? c.dealers : entityFilter.type === 'policy' ? c.policies : c.skus} · ${entityFilter.name} — ${c.filterHint}`
                  : c.exportChangesHint}
              </span>
              <div className="flex flex-wrap items-center gap-2">
                <label className="flex items-center gap-1 text-[11px] text-slate-500 dark:text-slate-400">
                  {c.dateFrom}
                  <input
                    type="date"
                    value={dateFrom}
                    max={dateTo || undefined}
                    onChange={(e) => setDateFrom(e.target.value)}
                    className="rounded-lg border border-slate-300 bg-white px-1.5 py-1 text-[11px] text-slate-700 focus:border-blue-600 focus:outline-none dark:border-slate-700 dark:bg-slate-900 dark:text-slate-200"
                  />
                </label>
                <label className="flex items-center gap-1 text-[11px] text-slate-500 dark:text-slate-400">
                  {c.dateTo}
                  <input
                    type="date"
                    value={dateTo}
                    min={dateFrom || undefined}
                    onChange={(e) => setDateTo(e.target.value)}
                    className="rounded-lg border border-slate-300 bg-white px-1.5 py-1 text-[11px] text-slate-700 focus:border-blue-600 focus:outline-none dark:border-slate-700 dark:bg-slate-900 dark:text-slate-200"
                  />
                </label>
                {(dateFrom || dateTo) && (
                  <button
                    type="button"
                    onClick={() => {
                      setDateFrom('');
                      setDateTo('');
                    }}
                    className="rounded-lg border border-slate-300 px-2 py-1 text-[11px] font-medium text-slate-700 hover:bg-slate-50 dark:border-slate-700 dark:text-slate-300 dark:hover:bg-slate-800"
                  >
                    {c.clearDates}
                  </button>
                )}
                {entityFilter && (
                  <button
                    type="button"
                    onClick={() => setEntityFilter(null)}
                    className="rounded-lg border border-slate-300 px-2 py-1 text-[11px] font-medium text-slate-700 hover:bg-slate-50 dark:border-slate-700 dark:text-slate-300 dark:hover:bg-slate-800"
                  >
                    {c.clearFilter}
                  </button>
                )}
                <button
                  type="button"
                  disabled={exporting}
                  onClick={() => void handleExportChanges()}
                  className="inline-flex items-center gap-1.5 rounded-lg border border-slate-300 bg-white px-2.5 py-1 text-[11px] font-medium text-slate-700 transition-colors hover:bg-slate-50 disabled:opacity-50 dark:border-slate-700 dark:bg-slate-900 dark:text-slate-200 dark:hover:bg-slate-800"
                >
                  <Download className="h-3.5 w-3.5" />
                  {exporting ? c.exportingChanges : c.exportChanges}
                </button>
              </div>
            </div>
            <div className="overflow-x-auto">
              <table className="w-full text-left text-xs">
                <thead>
                  <tr className="border-b border-slate-100 bg-slate-50/70 text-slate-500 dark:border-slate-800 dark:bg-slate-900/60 dark:text-slate-400">
                    <th className="px-5 py-2.5 font-medium">{c.changeTime}</th>
                    <th className="px-3 py-2.5 font-medium">{c.changeObject}</th>
                    <th className="px-3 py-2.5 font-medium">{c.changeAction}</th>
                    <th className="px-3 py-2.5 font-medium">{c.changeFields}</th>
                    <th className="px-3 py-2.5 font-medium">{c.changeActor}</th>
                  </tr>
                </thead>
                <tbody>
                  {changesLoading && (
                    <tr>
                      <td colSpan={5} className="px-5 py-10 text-center text-slate-500 dark:text-slate-400">
                        ...
                      </td>
                    </tr>
                  )}
                  {!changesLoading && changes.length === 0 && (
                    <tr>
                      <td colSpan={5} className="px-5 py-10 text-center text-slate-500 dark:text-slate-400">
                        {c.noChanges}
                      </td>
                    </tr>
                  )}
                  {!changesLoading &&
                    changes.map((entry) => (
                      <tr
                        key={entry.id}
                        className="border-b border-slate-50 align-top last:border-0 hover:bg-slate-50/60 dark:border-slate-800 dark:hover:bg-slate-800/40"
                      >
                        <td className="whitespace-nowrap px-5 py-3 font-mono text-[11px] text-slate-500 dark:text-slate-400">
                          {entry.createdAt.replace('T', ' ').replace('Z', '')}
                        </td>
                        <td className="px-3 py-3">
                          <div className="font-medium text-slate-800 dark:text-slate-200">
                            {entry.entityName}
                            {entry.entityVersion > 0 ? ` v${entry.entityVersion}` : ''}
                          </div>
                          <div className="mt-0.5 text-[10px] text-slate-400">
                            {entry.entityType === 'dealer' ? c.dealers : entry.entityType === 'policy' ? c.policies : c.skus}
                          </div>
                        </td>
                        <td className="px-3 py-3">
                          <span
                            className={`inline-flex items-center rounded-full px-2 py-0.5 text-[11px] font-medium ${
                              entry.action === 'retire_blocked' || entry.action === 'delete'
                                ? 'bg-rose-50 text-rose-700 dark:bg-rose-950/50 dark:text-rose-300'
                                : entry.action === 'create' || entry.action === 'reactivate'
                                  ? 'bg-emerald-50 text-emerald-700 dark:bg-emerald-950/50 dark:text-emerald-300'
                                  : 'bg-amber-50 text-amber-700 dark:bg-amber-950/50 dark:text-amber-300'
                            }`}
                          >
                            {actionLabel(entry.action)}
                          </span>
                        </td>
                        <td className="px-3 py-3">
                          <div className="space-y-0.5">
                            {entry.changes.length === 0 && <span className="text-slate-400">-</span>}
                            {entry.changes.map((field) => (
                              <div key={`${entry.id}-${field.field}`} className="text-[11px] text-slate-600 dark:text-slate-300">
                                <span className="text-slate-500 dark:text-slate-400">{fieldLabel(field.field)}: </span>
                                <span className="font-mono line-through decoration-slate-300 dark:decoration-slate-600">
                                  {field.from || '—'}
                                </span>
                                <span className="mx-1 text-slate-400">→</span>
                                <span className="font-mono font-medium text-slate-800 dark:text-slate-100">{field.to || '—'}</span>
                              </div>
                            ))}
                            {entry.note && (
                              <div className="pt-0.5 text-[10px] text-slate-400" title={entry.note}>
                                {c.changeNote}: {entry.note}
                              </div>
                            )}
                          </div>
                        </td>
                        <td className="px-3 py-3 text-[11px] text-slate-600 dark:text-slate-300">
                          {entry.actor}
                          <div className="text-[10px] text-slate-400">{entry.actorRole}</div>
                        </td>
                      </tr>
                    ))}
                </tbody>
              </table>
            </div>
          </div>
        )}
      </div>
      )}
    </div>
  );
}

function StatusBadge({ active, label }: { active: boolean; label: string }) {
  return (
    <span
      className={`inline-flex items-center rounded-full px-2 py-0.5 text-[11px] font-medium ${
        active
          ? 'bg-emerald-50 text-emerald-700 dark:bg-emerald-950/50 dark:text-emerald-300'
          : 'bg-slate-100 text-slate-500 dark:bg-slate-800 dark:text-slate-400'
      }`}
    >
      {label}
    </span>
  );
}
