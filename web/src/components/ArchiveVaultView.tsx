import React, { useCallback, useEffect, useState } from 'react';
import { Archive, ArrowRightLeft, RefreshCw, ShieldAlert, Trash2 } from 'lucide-react';
import type { CleanupPreview, CodeScheme, Dealer, Language, Organization } from '../core/types';
import { apiFetch } from '../lib/api';
import { useToast } from './ToastProvider';

interface ArchiveVaultViewProps {
  lang: Language;
  archivedDealers: Dealer[];
  activeOrgs: Organization[];
  onChanged: () => Promise<void>;
}

export function ArchiveVaultView({
  lang,
  archivedDealers,
  activeOrgs,
  onChanged,
}: ArchiveVaultViewProps) {
  const toast = useToast();
  const L = (zh: string, en: string, ja: string) =>
    lang === 'zh-CN' ? zh : lang === 'ja-JP' ? ja : en;

  const [archivedSchemes, setArchivedSchemes] = useState<CodeScheme[]>([]);
  const [preview, setPreview] = useState<CleanupPreview | null>(null);
  const [olderThanDays, setOlderThanDays] = useState<number>(90);
  const [loading, setLoading] = useState(true);
  const [busyId, setBusyId] = useState<string | null>(null);
  const [targetOrgByAsset, setTargetOrgByAsset] = useState<Record<string, string>>({});
  const [confirmCleanupKey, setConfirmCleanupKey] = useState<string | null>(null);

  const defaultOrgId = activeOrgs[0]?.id ?? '';

  const loadVaultExtras = useCallback(async (days: number) => {
    setLoading(true);
    try {
      const [schemeRes, previewRes] = await Promise.all([
        apiFetch<{ allSchemes?: CodeScheme[]; schemes?: CodeScheme[] }>('/api/code-schemes'),
        apiFetch<CleanupPreview>(`/api/admin/cleanup/preview?olderThanDays=${encodeURIComponent(String(days))}`),
      ]);
      const all = schemeRes.allSchemes ?? schemeRes.schemes ?? [];
      setArchivedSchemes(all.filter((s) => s.status === 'archived'));
      setPreview(previewRes);
    } catch (err) {
      toast.error(err instanceof Error ? err.message : L('加载归档托管池失败', 'Failed to load archive vault', 'アーカイブの読み込みに失敗しました'));
    } finally {
      setLoading(false);
    }
  }, [toast, lang]);

  useEffect(() => {
    void loadVaultExtras(olderThanDays);
  }, [loadVaultExtras, olderThanDays]);

  const selectedOrgFor = (assetId: string) => targetOrgByAsset[assetId] || defaultOrgId;

  const reassignDealer = async (dealer: Dealer) => {
    const orgId = selectedOrgFor(dealer.id);
    if (!orgId) {
      toast.error(L('请先选择一个活跃目标组织', 'Select an active target organization first', '移行先の有効な組織を選択してください'));
      return;
    }
    setBusyId(dealer.id);
    try {
      await apiFetch(`/api/reference/dealers/${encodeURIComponent(dealer.id)}/reassign`, {
        method: 'POST',
        body: { orgId, contractStatus: 'active' },
      });
      toast.success(L(`经销商「${dealer.name}」已启用并划转至新组织`, `Dealer "${dealer.name}" restored and reassigned`, `代理店「${dealer.name}」を再有効化しました`));
      await Promise.all([onChanged(), loadVaultExtras(olderThanDays)]);
    } catch (err) {
      toast.error(err instanceof Error ? err.message : L('划转失败', 'Reassignment failed', '移行に失敗しました'));
    } finally {
      setBusyId(null);
    }
  };

  const deleteArchivedDealer = async (dealer: Dealer) => {
    setBusyId(dealer.id);
    try {
      await apiFetch(`/api/reference/dealers/${encodeURIComponent(dealer.id)}`, { method: 'DELETE' });
      toast.success(L('已删除无绑定的归档经销商', 'Unused archived dealer deleted', '未使用のアーカイブ代理店を削除しました'));
      await Promise.all([onChanged(), loadVaultExtras(olderThanDays)]);
    } catch (err) {
      toast.error(err instanceof Error ? err.message : L('删除失败', 'Delete failed', '削除に失敗しました'));
    } finally {
      setBusyId(null);
    }
  };

  const reassignScheme = async (scheme: CodeScheme) => {
    const ownerOrgId = selectedOrgFor(scheme.id);
    if (!ownerOrgId) {
      toast.error(L('请先选择一个活跃目标组织', 'Select an active target organization first', '移行先の有効な組織を選択してください'));
      return;
    }
    setBusyId(scheme.id);
    try {
      await apiFetch(`/api/code-schemes/${encodeURIComponent(scheme.id)}/reassign`, {
        method: 'POST',
        body: { ownerOrgId, status: 'active' },
      });
      toast.success(L(`码制 ${scheme.prefix} 已启用并划转至新组织`, `Code scheme ${scheme.prefix} restored and reassigned`, `コード形式 ${scheme.prefix} を移行しました`));
      await Promise.all([onChanged(), loadVaultExtras(olderThanDays)]);
    } catch (err) {
      toast.error(err instanceof Error ? err.message : L('划转失败', 'Reassignment failed', '移行に失敗しました'));
    } finally {
      setBusyId(null);
    }
  };

  const deleteArchivedScheme = async (scheme: CodeScheme) => {
    setBusyId(scheme.id);
    try {
      await apiFetch(`/api/code-schemes/${encodeURIComponent(scheme.id)}`, { method: 'DELETE' });
      toast.success(L('已删除零发码的归档码制', 'Unused archived scheme deleted', '未使用のアーカイブ形式を削除しました'));
      await Promise.all([onChanged(), loadVaultExtras(olderThanDays)]);
    } catch (err) {
      toast.error(err instanceof Error ? err.message : L('删除失败', 'Delete failed', '削除に失敗しました'));
    } finally {
      setBusyId(null);
    }
  };

  const executeDraftCleanup = async (batchId?: string) => {
    const key = batchId ? `batch:${batchId}` : 'all';
    setBusyId(key);
    try {
      const res = await apiFetch<{ purgedCodes: number; remainingCodes: number }>('/api/admin/cleanup/draft-codes', {
        method: 'POST',
        body: {
          olderThanDays,
          ...(batchId ? { batchId } : {}),
          confirm: true,
        },
      });
      setConfirmCleanupKey(null);
      toast.success(
        L(
          `安全清理完成：已清除 ${res.purgedCodes} 枚未流通草稿码（已写入审计日志）`,
          `Cleanup complete: purged ${res.purgedCodes} uncirculated draft codes (audit logged)`,
          `クリーンアップ完了：未流通ドラフトコード ${res.purgedCodes} 件を削除しました`
        )
      );
      await loadVaultExtras(olderThanDays);
    } catch (err) {
      toast.error(err instanceof Error ? err.message : L('清理失败', 'Cleanup failed', 'クリーンアップに失敗しました'));
    } finally {
      setBusyId(null);
    }
  };

  return (
    <div className="space-y-6">
      <div className="rounded-xl border border-violet-200 bg-violet-50/60 p-4 text-xs leading-relaxed text-violet-900 dark:border-violet-900/60 dark:bg-violet-950/30 dark:text-violet-200">
        <div className="flex items-center gap-2 font-semibold">
          <Archive className="h-4 w-4 shrink-0" />
          {L('超管归档托管池与合规清理', 'Super-Admin Archive Vault & Safe Retention Cleanup', 'スーパー管理者アーカイブ保管庫・クリーンアップ')}
        </div>
        <p className="mt-1 text-[11px] text-violet-800/90 dark:text-violet-300/90">
          {L(
            '组织关闭或创建者注销后，其经销商与私有码制均进入此归档托管池，对其他组织 100% 不可见，绝不降级为「平台共享」。历史已发防伪码依然可验真；超管可将归档资产重新启用并划转至新组织，或按留存规则安全清理无引用资产及未流通草稿码。',
            'When an organization is archived, its dealers and private code schemes move here under super-admin custody—strictly hidden from other tenants (never downgraded to platform-shared). Historical issued codes remain verifiable. Super admins can reassign archived assets to another active organization or safely purge unused records and uncirculated draft codes.',
            '組織アーカイブ時、代理店と独自コード形式は他の組織から完全に隔離された保管庫へ移動します。スーパー管理者は別組織へ移行・再有効化、または未使用資産と未流通ドラフトコードを安全に削除できます。'
          )}
        </p>
      </div>

      {/* Section A: Archived Dealers */}
      <section className="overflow-hidden rounded-xl border border-slate-200 bg-white dark:border-slate-800 dark:bg-slate-900">
        <div className="flex items-center justify-between border-b border-slate-100 px-5 py-3 dark:border-slate-800">
          <div>
            <h3 className="text-xs font-semibold text-slate-900 dark:text-slate-100">
              {L(`归档经销商 (${archivedDealers.length})`, `Archived Dealers (${archivedDealers.length})`, `アーカイブ済み代理店 (${archivedDealers.length})`)}
            </h3>
            <p className="mt-0.5 text-[11px] text-slate-500 dark:text-slate-400">
              {L('仅超管可见；启用时必须指定一个新的活跃组织。', 'Visible only to super admins; specify an active target organization to restore.', 'スーパー管理者のみ閲覧可能。再有効化時は移行先組織を指定してください。')}
            </p>
          </div>
        </div>
        <div className="overflow-x-auto">
          <table className="w-full text-left text-xs">
            <thead>
              <tr className="border-b border-slate-100 bg-slate-50/70 text-slate-500 dark:border-slate-800 dark:bg-slate-900/60 dark:text-slate-400">
                <th className="px-5 py-2.5 font-medium">{L('经销商名称', 'Dealer', '代理店名')}</th>
                <th className="px-3 py-2.5 font-medium">{L('原所属组织', 'Former Organization', '旧所属組織')}</th>
                <th className="px-3 py-2.5 font-medium">{L('归档时间', 'Archived At', 'アーカイブ日時')}</th>
                <th className="px-3 py-2.5 text-right font-medium">{L('绑定码数', 'Bound Codes', '紐付数')}</th>
                <th className="px-5 py-2.5 text-right font-medium">{L('划转 / 清理', 'Reassign / Purge', '移行・削除')}</th>
              </tr>
            </thead>
            <tbody>
              {archivedDealers.length === 0 ? (
                <tr>
                  <td colSpan={5} className="px-5 py-8 text-center text-slate-400 dark:text-slate-500">
                    {L('归档池中暂无经销商', 'No archived dealers in custody', 'アーカイブ済みの代理店はありません')}
                  </td>
                </tr>
              ) : (
                archivedDealers.map((d) => (
                  <tr key={d.id} className="border-b border-slate-50 last:border-0 dark:border-slate-800">
                    <td className="px-5 py-3">
                      <div className="font-medium text-slate-900 dark:text-slate-100">{d.name}</div>
                      <div className="font-mono text-[10px] text-slate-400">{d.id}</div>
                    </td>
                    <td className="px-3 py-3 text-slate-600 dark:text-slate-300">
                      {d.archivedFromOrgName || d.archivedFromOrgId || L('未归属旧记录', 'Unassigned legacy', '旧未割当')}
                    </td>
                    <td className="px-3 py-3 text-slate-500 dark:text-slate-400">
                      {d.archivedAt ? new Date(d.archivedAt).toLocaleString() : '—'}
                    </td>
                    <td className="px-3 py-3 text-right font-mono tabular-nums text-slate-600 dark:text-slate-300">
                      {d.codeCount ?? 0}
                    </td>
                    <td className="px-5 py-3 text-right">
                      <div className="flex flex-wrap items-center justify-end gap-1.5">
                        <select
                          aria-label={L(`选择 ${d.name} 的目标组织`, `Target organization for ${d.name}`, `${d.name} の移行先組織`)}
                          value={selectedOrgFor(d.id)}
                          onChange={(e) => setTargetOrgByAsset((prev) => ({ ...prev, [d.id]: e.target.value }))}
                          className="rounded-lg border border-slate-300 bg-white px-2 py-1 text-[11px] text-slate-800 dark:border-slate-700 dark:bg-slate-950 dark:text-slate-100"
                        >
                          {activeOrgs.length === 0 && (
                            <option value="">{L('无活跃组织', 'No active orgs', '有効な組織なし')}</option>
                          )}
                          {activeOrgs.map((o) => (
                            <option key={o.id} value={o.id}>
                              {o.name}
                            </option>
                          ))}
                        </select>
                        <button
                          type="button"
                          disabled={busyId === d.id || activeOrgs.length === 0}
                          onClick={() => void reassignDealer(d)}
                          className="inline-flex items-center gap-1 rounded-lg border border-emerald-300 bg-emerald-50 px-2.5 py-1 text-[11px] font-medium text-emerald-700 hover:bg-emerald-100 disabled:opacity-40 dark:border-emerald-800 dark:bg-emerald-950/40 dark:text-emerald-300"
                        >
                          <ArrowRightLeft className="h-3 w-3" />
                          {L('划转并启用', 'Reassign & Activate', '移行して有効化')}
                        </button>
                        {(d.codeCount ?? 0) === 0 && (
                          <button
                            type="button"
                            disabled={busyId === d.id}
                            onClick={() => void deleteArchivedDealer(d)}
                            className="inline-flex items-center gap-1 rounded-lg border border-rose-200 px-2 py-1 text-[11px] font-medium text-rose-600 hover:bg-rose-50 disabled:opacity-40 dark:border-rose-900 dark:text-rose-400"
                          >
                            <Trash2 className="h-3 w-3" />
                            {L('清除', 'Purge', '削除')}
                          </button>
                        )}
                      </div>
                    </td>
                  </tr>
                ))
              )}
            </tbody>
          </table>
        </div>
      </section>

      {/* Section B: Archived Code Schemes */}
      <section className="overflow-hidden rounded-xl border border-slate-200 bg-white dark:border-slate-800 dark:bg-slate-900">
        <div className="border-b border-slate-100 px-5 py-3 dark:border-slate-800">
          <h3 className="text-xs font-semibold text-slate-900 dark:text-slate-100">
            {L(`归档码制 (${archivedSchemes.length})`, `Archived Code Schemes (${archivedSchemes.length})`, `アーカイブ済みコード形式 (${archivedSchemes.length})`)}
          </h3>
          <p className="mt-0.5 text-[11px] text-slate-500 dark:text-slate-400">
            {L('已发码的归档码制保持只读可验真；可划转给接管组织继续发码，零发码记录可直接清除。', 'Issued archived schemes stay verifiable forever; reassign to a new active org to resume issuing, or purge unused schemes.', '発行済みの形式は検証可能のまま保持されます。別組織へ移行して再利用できます。')}
          </p>
        </div>
        <div className="overflow-x-auto">
          <table className="w-full text-left text-xs">
            <thead>
              <tr className="border-b border-slate-100 bg-slate-50/70 text-slate-500 dark:border-slate-800 dark:bg-slate-900/60 dark:text-slate-400">
                <th className="px-5 py-2.5 font-medium">{L('前缀 / 长度', 'Prefix / Length', '形式')}</th>
                <th className="px-3 py-2.5 font-medium">{L('原所属组织', 'Former Organization', '旧所属組織')}</th>
                <th className="px-3 py-2.5 font-medium">{L('归档时间', 'Archived At', 'アーカイブ日時')}</th>
                <th className="px-3 py-2.5 text-right font-medium">{L('已发码数', 'Issued Codes', '発行数')}</th>
                <th className="px-5 py-2.5 text-right font-medium">{L('划转 / 清理', 'Reassign / Purge', '移行・削除')}</th>
              </tr>
            </thead>
            <tbody>
              {archivedSchemes.length === 0 ? (
                <tr>
                  <td colSpan={5} className="px-5 py-8 text-center text-slate-400 dark:text-slate-500">
                    {L('归档池中暂无码制', 'No archived code schemes in custody', 'アーカイブ済みのコード形式はありません')}
                  </td>
                </tr>
              ) : (
                archivedSchemes.map((s) => (
                  <tr key={s.id} className="border-b border-slate-50 last:border-0 dark:border-slate-800">
                    <td className="px-5 py-3">
                      <span className="font-mono font-semibold text-slate-900 dark:text-slate-100">{s.prefix}</span>
                      <span className="ml-1.5 font-mono text-slate-500">/ {s.totalLength}</span>
                      <div className="font-mono text-[10px] text-slate-400">{s.id}</div>
                    </td>
                    <td className="px-3 py-3 text-slate-600 dark:text-slate-300">
                      {s.archivedFromOrgName || s.archivedFromOrgId || '—'}
                    </td>
                    <td className="px-3 py-3 text-slate-500 dark:text-slate-400">
                      {s.archivedAt ? new Date(s.archivedAt).toLocaleString() : '—'}
                    </td>
                    <td className="px-3 py-3 text-right font-mono tabular-nums text-slate-600 dark:text-slate-300">
                      {s.issuedCount ?? 0}
                    </td>
                    <td className="px-5 py-3 text-right">
                      <div className="flex flex-wrap items-center justify-end gap-1.5">
                        <select
                          aria-label={L(`选择码制 ${s.prefix} 的目标组织`, `Target organization for scheme ${s.prefix}`, `${s.prefix} の移行先組織`)}
                          value={selectedOrgFor(s.id)}
                          onChange={(e) => setTargetOrgByAsset((prev) => ({ ...prev, [s.id]: e.target.value }))}
                          className="rounded-lg border border-slate-300 bg-white px-2 py-1 text-[11px] text-slate-800 dark:border-slate-700 dark:bg-slate-950 dark:text-slate-100"
                        >
                          {activeOrgs.length === 0 && (
                            <option value="">{L('无活跃组织', 'No active orgs', '有効な組織なし')}</option>
                          )}
                          {activeOrgs.map((o) => (
                            <option key={o.id} value={o.id}>
                              {o.name}
                            </option>
                          ))}
                        </select>
                        <button
                          type="button"
                          disabled={busyId === s.id || activeOrgs.length === 0}
                          onClick={() => void reassignScheme(s)}
                          className="inline-flex items-center gap-1 rounded-lg border border-emerald-300 bg-emerald-50 px-2.5 py-1 text-[11px] font-medium text-emerald-700 hover:bg-emerald-100 disabled:opacity-40 dark:border-emerald-800 dark:bg-emerald-950/40 dark:text-emerald-300"
                        >
                          <ArrowRightLeft className="h-3 w-3" />
                          {L('划转并启用', 'Reassign & Activate', '移行して有効化')}
                        </button>
                        {(s.issuedCount ?? 0) === 0 && (
                          <button
                            type="button"
                            disabled={busyId === s.id}
                            onClick={() => void deleteArchivedScheme(s)}
                            className="inline-flex items-center gap-1 rounded-lg border border-rose-200 px-2 py-1 text-[11px] font-medium text-rose-600 hover:bg-rose-50 disabled:opacity-40 dark:border-rose-900 dark:text-rose-400"
                          >
                            <Trash2 className="h-3 w-3" />
                            {L('清除', 'Purge', '削除')}
                          </button>
                        )}
                      </div>
                    </td>
                  </tr>
                ))
              )}
            </tbody>
          </table>
        </div>
      </section>

      {/* Section C: Safe Draft Code Cleanup */}
      <section className="space-y-4 rounded-xl border border-slate-200 bg-white p-5 dark:border-slate-800 dark:bg-slate-900">
        <div className="flex flex-wrap items-start justify-between gap-3">
          <div>
            <h3 className="flex items-center gap-1.5 text-xs font-semibold text-slate-900 dark:text-slate-100">
              <ShieldAlert className="h-4 w-4 text-amber-600 dark:text-amber-400" />
              {L('未流通草稿码安全清理（按行业合规规则）', 'Safe Draft Code Cleanup (Lifecycle Protected)', '未流通ドラフトコードの安全なクリーンアップ')}
            </h3>
            <p className="mt-1 text-[11px] leading-relaxed text-slate-500 dark:text-slate-400">
              {L(
                '严格保护已激活、已绑定经销商、已出库或已有扫码记录的防伪码（绝不物理删除）；仅允许清理超过留存阈值且从未流通的草稿码，清理操作写入不可变审计日志。',
                'Strictly protects every activated, outbound, dealer-bound, or scanned code. Only unactivated, unshipped, zero-scan draft codes older than the selected threshold are eligible, with every purge recorded in the audit log.',
                '有効化済み・出庫済み・スキャン済みのコードは厳格に保護されます。未流通のドラフトコードのみ安全に削除可能です。'
              )}
            </p>
          </div>
          <div className="flex items-center gap-2">
            <label htmlFor="cleanup-days" className="text-[11px] font-medium text-slate-500 dark:text-slate-400">
              {L('留存阈值', 'Age threshold', '保持期間')}
            </label>
            <select
              id="cleanup-days"
              value={olderThanDays}
              onChange={(e) => {
                setOlderThanDays(Number(e.target.value));
                setConfirmCleanupKey(null);
              }}
              className="rounded-lg border border-slate-300 bg-white px-2.5 py-1.5 text-xs text-slate-800 dark:border-slate-700 dark:bg-slate-950 dark:text-slate-100"
            >
              <option value={180}>{L('180 天以上未激活', 'Older than 180 days', '180日以上未有効化')}</option>
              <option value={90}>{L('90 天以上未激活（推荐）', 'Older than 90 days (recommended)', '90日以上（推奨）')}</option>
              <option value={30}>{L('30 天以上未激活', 'Older than 30 days', '30日以上未有効化')}</option>
              <option value={7}>{L('7 天以上未激活', 'Older than 7 days', '7日以上未有効化')}</option>
              <option value={0}>{L('全部未流通草稿码（测试清理）', 'All uncirculated drafts (0 days)', 'すべての未流通ドラフト（0日）')}</option>
            </select>
            <button
              type="button"
              disabled={loading}
              onClick={() => void loadVaultExtras(olderThanDays)}
              className="inline-flex items-center gap-1 rounded-lg border border-slate-300 px-2.5 py-1.5 text-xs font-medium text-slate-700 hover:bg-slate-50 disabled:opacity-50 dark:border-slate-700 dark:text-slate-300"
            >
              <RefreshCw className="h-3.5 w-3.5" />
              {L('刷新预览', 'Refresh', '更新')}
            </button>
          </div>
        </div>

        {preview && (
          <>
            <div className="grid gap-3 sm:grid-cols-4">
              <div className="rounded-lg border border-amber-200 bg-amber-50/60 px-3.5 py-2.5 dark:border-amber-900/50 dark:bg-amber-950/20">
                <div className="text-[11px] text-amber-800 dark:text-amber-300">{L('可安全清理草稿码', 'Eligible Draft Codes', '削除可能ドラフト')}</div>
                <div className="mt-1 font-mono text-lg font-semibold text-amber-900 dark:text-amber-200">
                  {preview.eligibleDraftCodes}
                </div>
              </div>
              <div className="rounded-lg border border-emerald-200 bg-emerald-50/60 px-3.5 py-2.5 dark:border-emerald-900/50 dark:bg-emerald-950/20">
                <div className="text-[11px] text-emerald-800 dark:text-emerald-300">{L('合规受保护码数', 'Protected Codes', '保護対象コード')}</div>
                <div className="mt-1 font-mono text-lg font-semibold text-emerald-900 dark:text-emerald-200">
                  {preview.protectedCodes}
                </div>
              </div>
              <div className="rounded-lg border border-slate-200 bg-slate-50/60 px-3.5 py-2.5 dark:border-slate-800 dark:bg-slate-800/30">
                <div className="text-[11px] text-slate-600 dark:text-slate-400">{L('归档中组织', 'Archived Orgs', 'アーカイブ組織')}</div>
                <div className="mt-1 font-mono text-lg font-semibold text-slate-900 dark:text-slate-100">
                  {preview.archivedOrgsCount}
                </div>
              </div>
              <div className="rounded-lg border border-slate-200 bg-slate-50/60 px-3.5 py-2.5 dark:border-slate-800 dark:bg-slate-800/30">
                <div className="text-[11px] text-slate-600 dark:text-slate-400">{L('超期可彻底清理组织', 'Retention-Expired Orgs', '期限満了組織')}</div>
                <div className="mt-1 font-mono text-lg font-semibold text-slate-900 dark:text-slate-100">
                  {preview.expiredArchivedOrgsCount}
                </div>
              </div>
            </div>

            <div className="flex flex-wrap items-center justify-between gap-2 pt-1">
              <span className="text-[11px] text-slate-500 dark:text-slate-400">
                {L('截止时间：', 'Cutoff: ', '基準日時：')}
                <span className="font-mono">{new Date(preview.cutoffIso).toLocaleString()}</span>
              </span>
              {preview.eligibleDraftCodes > 0 && (
                confirmCleanupKey === 'all' ? (
                  <div className="inline-flex items-center gap-1.5">
                    <button
                      type="button"
                      disabled={busyId === 'all'}
                      onClick={() => void executeDraftCleanup()}
                      className="rounded-lg bg-rose-600 px-3 py-1.5 text-xs font-medium text-white hover:bg-rose-700 disabled:opacity-50"
                    >
                      {L(`确认清理全部 ${preview.eligibleDraftCodes} 枚草稿码`, `Confirm purge (${preview.eligibleDraftCodes})`, `${preview.eligibleDraftCodes} 件を削除確定`)}
                    </button>
                    <button
                      type="button"
                      onClick={() => setConfirmCleanupKey(null)}
                      className="rounded-lg border border-slate-300 px-2.5 py-1.5 text-xs text-slate-600 dark:border-slate-700 dark:text-slate-300"
                    >
                      {L('取消', 'Cancel', 'キャンセル')}
                    </button>
                  </div>
                ) : (
                  <button
                    type="button"
                    onClick={() => setConfirmCleanupKey('all')}
                    className="inline-flex items-center gap-1.5 rounded-lg border border-rose-300 bg-rose-50 px-3 py-1.5 text-xs font-medium text-rose-700 hover:bg-rose-100 dark:border-rose-800 dark:bg-rose-950/40 dark:text-rose-300"
                  >
                    <Trash2 className="h-3.5 w-3.5" />
                    {L(`清理全部可清理草稿码 (${preview.eligibleDraftCodes})`, `Purge eligible drafts (${preview.eligibleDraftCodes})`, `未流通ドラフトを一括削除 (${preview.eligibleDraftCodes})`)}
                  </button>
                )
              )}
            </div>

            {preview.eligibleBatches.length > 0 && (
              <div className="overflow-x-auto rounded-lg border border-slate-200 dark:border-slate-800">
                <table className="w-full text-left text-xs">
                  <thead>
                    <tr className="border-b border-slate-100 bg-slate-50/70 text-slate-500 dark:border-slate-800 dark:bg-slate-900/60 dark:text-slate-400">
                      <th className="px-4 py-2 font-medium">{L('批次号', 'Batch No', 'ロット')}</th>
                      <th className="px-3 py-2 font-medium">{L('产品名称', 'Product', '製品名')}</th>
                      <th className="px-3 py-2 text-right font-medium">{L('可清理 / 总数', 'Eligible / Total', '対象 / 合計')}</th>
                      <th className="px-4 py-2 text-right font-medium">{L('按批清理', 'Action', '操作')}</th>
                    </tr>
                  </thead>
                  <tbody className="divide-y divide-slate-100 dark:divide-slate-800">
                    {preview.eligibleBatches.map((b) => {
                      const bKey = `batch:${b.batchId}`;
                      return (
                        <tr key={b.batchId}>
                          <td className="px-4 py-2.5 font-mono text-slate-800 dark:text-slate-200">{b.batchNo}</td>
                          <td className="px-3 py-2.5 text-slate-600 dark:text-slate-300">{b.productName}</td>
                          <td className="px-3 py-2.5 text-right font-mono tabular-nums text-slate-700 dark:text-slate-200">
                            {b.eligibleCount} / {b.totalCount}
                          </td>
                          <td className="px-4 py-2.5 text-right">
                            {confirmCleanupKey === bKey ? (
                              <div className="inline-flex items-center gap-1">
                                <button
                                  type="button"
                                  disabled={busyId === bKey}
                                  onClick={() => void executeDraftCleanup(b.batchId)}
                                  className="rounded bg-rose-600 px-2 py-1 text-[11px] font-medium text-white hover:bg-rose-700 disabled:opacity-50"
                                >
                                  {L('确认清理', 'Confirm', '確定')}
                                </button>
                                <button
                                  type="button"
                                  onClick={() => setConfirmCleanupKey(null)}
                                  className="rounded border border-slate-300 px-2 py-1 text-[11px] text-slate-600 dark:border-slate-700 dark:text-slate-300"
                                >
                                  {L('取消', 'Cancel', 'キャンセル')}
                                </button>
                              </div>
                            ) : (
                              <button
                                type="button"
                                onClick={() => setConfirmCleanupKey(bKey)}
                                className="rounded border border-rose-200 px-2 py-1 text-[11px] font-medium text-rose-600 hover:bg-rose-50 dark:border-rose-900 dark:text-rose-400"
                              >
                                {L('清理此批草稿', 'Purge batch drafts', 'このロットを整理')}
                              </button>
                            )}
                          </td>
                        </tr>
                      );
                    })}
                  </tbody>
                </table>
              </div>
            )}
          </>
        )}
      </section>
    </div>
  );
}
