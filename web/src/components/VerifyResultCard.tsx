import React from 'react';
import {
  AlertOctagon,
  AlertTriangle,
  Ban,
  CheckCircle2,
  Clock,
  Cpu,
  Globe2,
  Link2,
  ShieldAlert,
  ShieldCheck,
  ShieldOff,
} from 'lucide-react';
import type { Language, VerifyOutcome, VerifyResponse } from '../core/types';
import { normalizeOptionalGtin } from '../core/masterDataRules';
import { useT } from '../i18n/translations';
import { TraceabilityTimeline } from './TraceabilityTimeline';

interface VerifyResultCardProps {
  result: VerifyResponse;
  lang: Language;
}

const OUTCOME_STYLE: Record<
  VerifyOutcome,
  { border: string; bg: string; titleColor: string; icon: React.ReactNode }
> = {
  FIRST_GENUINE: {
    border: 'border-emerald-200 dark:border-emerald-900',
    bg: 'bg-emerald-50/70 dark:bg-emerald-950/30',
    titleColor: 'text-emerald-800 dark:text-emerald-300',
    icon: <ShieldCheck className="h-6 w-6 shrink-0 text-emerald-600 dark:text-emerald-400" />,
  },
  REPEAT_SCAN: {
    border: 'border-amber-200 dark:border-amber-900',
    bg: 'bg-amber-50/70 dark:bg-amber-950/30',
    titleColor: 'text-amber-800 dark:text-amber-300',
    icon: <AlertTriangle className="h-6 w-6 shrink-0 text-amber-600 dark:text-amber-400" />,
  },
  UNACTIVATED: {
    border: 'border-slate-300 dark:border-slate-700',
    bg: 'bg-slate-100/80 dark:bg-slate-900/70',
    titleColor: 'text-slate-800 dark:text-slate-200',
    icon: <Clock className="h-6 w-6 shrink-0 text-slate-600 dark:text-slate-400" />,
  },
  FORGED: {
    border: 'border-rose-200 dark:border-rose-900',
    bg: 'bg-rose-50/70 dark:bg-rose-950/30',
    titleColor: 'text-rose-800 dark:text-rose-300',
    icon: <AlertOctagon className="h-6 w-6 shrink-0 text-rose-600 dark:text-rose-400" />,
  },
  REVOKED: {
    border: 'border-rose-200 dark:border-rose-900',
    bg: 'bg-rose-50/60 dark:bg-rose-950/25',
    titleColor: 'text-rose-800 dark:text-rose-300',
    icon: <Ban className="h-6 w-6 shrink-0 text-rose-600 dark:text-rose-400" />,
  },
  RATE_LIMITED: {
    border: 'border-rose-300 dark:border-rose-800',
    bg: 'bg-rose-50/80 dark:bg-rose-950/40',
    titleColor: 'text-rose-900 dark:text-rose-200',
    icon: <ShieldOff className="h-6 w-6 shrink-0 text-rose-600 dark:text-rose-400" />,
  },
};

export function VerifyResultCard({ result, lang }: VerifyResultCardProps) {
  const t = useT(lang);
  const st = OUTCOME_STYLE[result.outcome];
  const product = result.product;

  return (
    <div
      data-testid="verify-result-card"
      data-outcome={result.outcome}
      className={`rounded-xl border ${st.border} bg-white dark:bg-slate-900 overflow-hidden`}
    >
      <div className={`flex items-start gap-3.5 border-b border-slate-200/80 dark:border-slate-800 px-5 py-4 ${st.bg}`}>
        {st.icon}
        <div className="min-w-0 flex-1">
          <div className="flex flex-wrap items-center justify-between gap-2">
            <h3 className={`text-base font-semibold ${st.titleColor}`}>
              {t(`outcome_${result.outcome}`)}
            </h3>
            <span className="font-mono text-xs text-slate-600 dark:text-slate-400 tabular-nums">
              {result.code}
            </span>
          </div>
          <p className="mt-1 text-sm text-slate-700 dark:text-slate-300">
            {t(`outcomeDesc_${result.outcome}`)}
          </p>
          {result.riskFlagged && (
            <div className="mt-2.5 flex items-center gap-2 text-xs font-medium text-rose-700 dark:text-rose-400">
              <ShieldAlert className="h-4 w-4 shrink-0" />
              <span>
                {lang === 'zh-CN'
                  ? `高危风控预警已触发：${result.riskReasons.join(' / ') || '异常扫码行为'}`
                  : `High-Risk Alert Active: ${result.riskReasons.join(' / ') || 'Anomalous scan pattern'}`}
              </span>
            </div>
          )}
        </div>
      </div>

      <div className="divide-y divide-slate-100 dark:divide-slate-800/80 px-5 py-4 text-sm">
        {/* Verification metrics row */}
        <div className="grid grid-cols-2 gap-4 pb-4 sm:grid-cols-4">
          <div>
            <div className="text-xs text-slate-500 dark:text-slate-400">
              {lang === 'zh-CN'
                ? '校验位验证'
                : lang === 'ja-JP'
                  ? 'チェックディジット'
                  : 'Check-Digit'}
            </div>
            <div className="mt-1 flex items-center gap-1.5 font-medium text-slate-900 dark:text-slate-100">
              {result.validChecksum ? (
                <>
                  <CheckCircle2 className="h-3.5 w-3.5 text-emerald-600 dark:text-emerald-400" />
                  <span>{lang === 'zh-CN' ? '数学通过' : 'Valid'}</span>
                </>
              ) : (
                <>
                  <AlertOctagon className="h-3.5 w-3.5 text-rose-600 dark:text-rose-400" />
                  <span>{lang === 'zh-CN' ? '已拦截' : 'Invalid'}</span>
                </>
              )}
            </div>
          </div>

          <div>
            <div className="text-xs text-slate-500 dark:text-slate-400">
              {lang === 'zh-CN' ? '累计扫码次数' : lang === 'ja-JP' ? '累計スキャン回数' : 'Total Scans'}
            </div>
            <div className="mt-1 font-mono font-semibold text-slate-900 dark:text-slate-100 tabular-nums">
              {result.scanCount}
            </div>
          </div>

          <div>
            <div className="text-xs text-slate-500 dark:text-slate-400">
              {lang === 'zh-CN' ? '首次扫码地域' : lang === 'ja-JP' ? '初回地域' : 'First Scan Region'}
            </div>
            <div className="mt-1 flex items-center gap-1.5 text-slate-900 dark:text-slate-100">
              <Globe2 className="h-3.5 w-3.5 shrink-0 text-slate-400" />
              <span className="truncate">{result.firstScanRegion || result.currentRegion || '-'}</span>
            </div>
          </div>

          <div>
            <div className="text-xs text-slate-500 dark:text-slate-400">
              {lang === 'zh-CN' ? '首次扫码时间' : lang === 'ja-JP' ? '初回スキャン日時' : 'First Scan Time'}
            </div>
            <div className="mt-1 font-mono text-xs text-slate-700 dark:text-slate-300 tabular-nums">
              {result.firstScanAt ? new Date(result.firstScanAt).toLocaleString() : '-'}
            </div>
          </div>
        </div>

        {/* Product & GS1 metadata */}
        {result.product && (
          <div className="py-4">
            <div className="flex flex-wrap items-baseline justify-between gap-2">
              <div>
                <div className="text-xs text-slate-500 dark:text-slate-400">{result.product.brand}</div>
                <div className="text-base font-semibold text-slate-900 dark:text-slate-100">
                  {result.product.name}
                </div>
              </div>
              <div className="flex flex-wrap items-center gap-2 text-xs text-slate-500 dark:text-slate-400 font-mono tabular-nums">
                {normalizeOptionalGtin(result.product.gtin) ? (
                  <span>GTIN {normalizeOptionalGtin(result.product.gtin)}</span>
                ) : (
                  <span className="rounded bg-amber-50 px-1.5 py-0.5 font-sans font-normal text-amber-700 dark:bg-amber-500/10 dark:text-amber-400">
                    {lang === 'zh-CN' ? '内部标识（无 GTIN）' : 'internal ID (no GTIN)'}
                  </span>
                )}
                <span aria-hidden="true">·</span>
                <span>Batch {result.product.batchNo}</span>
                {result.product.origin && (
                  <>
                    <span aria-hidden="true">·</span>
                    <span>{result.product.origin}</span>
                  </>
                )}
              </div>
            </div>
            {result.gs1DigitalLink && (
              <div className="mt-2.5 flex items-center gap-2 text-xs text-slate-600 dark:text-slate-400">
                <Link2 className="h-3.5 w-3.5 shrink-0 text-blue-600 dark:text-blue-400" />
                <span className="truncate font-mono">{result.gs1DigitalLink}</span>
              </div>
            )}
            {product?.productSn && (
              <div
                data-testid="verify-product-sn"
                className="mt-3 flex flex-wrap items-center justify-between gap-2 rounded-lg border border-blue-200/80 bg-blue-50/60 px-3.5 py-2.5 dark:border-blue-900/60 dark:bg-blue-950/30"
              >
                <div className="flex items-center gap-2">
                  <Cpu className="h-4 w-4 shrink-0 text-blue-600 dark:text-blue-400" />
                  <div>
                    <div className="text-[11px] font-medium text-blue-700 dark:text-blue-300">
                      {lang === 'zh-CN'
                        ? '绑定产品 SN 号（一对一核验）'
                        : lang === 'ja-JP'
                          ? '紐付け製品 SN（1対1照合）'
                          : 'Bound Product SN (1:1 Match)'}
                    </div>
                    <div className="font-mono text-sm font-semibold text-slate-900 dark:text-slate-100">
                      {product.productSn}
                    </div>
                  </div>
                </div>
                <span className="text-[11px] text-slate-600 dark:text-slate-400">
                  {lang === 'zh-CN'
                    ? '请核对与产品机身铭牌 / 镭雕 SN 一致'
                    : lang === 'ja-JP'
                      ? '本体銘板の SN と一致しているかご確認ください'
                      : 'Confirm this matches the SN printed on the product'}
                </span>
              </div>
            )}
            {product && (
              <div className="mt-3 grid grid-cols-2 gap-x-4 gap-y-2 border-t border-slate-100 pt-3 text-xs dark:border-slate-800/80 sm:grid-cols-3">
                <div>
                  <div className="text-slate-500 dark:text-slate-400">
                    {lang === 'zh-CN' ? '出库日期' : 'Outbound date'}
                  </div>
                  <div className="mt-0.5 font-medium text-slate-900 dark:text-slate-100">{product.outboundDate || '-'}</div>
                </div>
                <div>
                  <div className="text-slate-500 dark:text-slate-400">
                    {lang === 'zh-CN' ? '授权经销商' : 'Authorized dealer'}
                  </div>
                  <div className="mt-0.5 font-medium text-slate-900 dark:text-slate-100">{product.dealerName || '-'}</div>
                </div>
                <div>
                  <div className="text-slate-500 dark:text-slate-400">
                    {lang === 'zh-CN' ? '授权区域' : 'Authorized region'}
                  </div>
                  <div className="mt-0.5 font-medium text-slate-900 dark:text-slate-100">{product.authorizedRegion || '-'}</div>
                </div>
                <div>
                  <div className="text-slate-500 dark:text-slate-400">
                    {lang === 'zh-CN' ? '保修状态' : 'Warranty status'}
                  </div>
                  <div className="mt-0.5 font-medium text-slate-900 dark:text-slate-100">
                    {product.warrantyStatus === 'active'
                      ? lang === 'zh-CN' ? '保修有效' : 'Active'
                      : product.warrantyStatus === 'expired'
                        ? lang === 'zh-CN' ? '已过保' : 'Expired'
                        : product.warrantyStatus === 'void'
                          ? lang === 'zh-CN' ? '已失效' : 'Void'
                          : lang === 'zh-CN' ? '未起保' : 'Pending'}
                  </div>
                </div>
                <div>
                  <div className="text-slate-500 dark:text-slate-400">
                    {lang === 'zh-CN' ? '保修截止' : 'Warranty end'}
                  </div>
                  <div className="mt-0.5 font-medium text-slate-900 dark:text-slate-100">{product.warrantyEnd || '-'}</div>
                </div>
                <div>
                  <div className="text-slate-500 dark:text-slate-400">
                    {lang === 'zh-CN' ? '保修期' : 'Warranty term'}
                  </div>
                  <div className="mt-0.5 font-medium text-slate-900 dark:text-slate-100">
                    {product.warrantyMonths ? `${product.warrantyMonths} ${lang === 'zh-CN' ? '个月' : 'months'}` : '-'}
                  </div>
                </div>
                {product.policyId && (
                  <div className="col-span-2">
                    <div className="text-slate-500 dark:text-slate-400">
                      {lang === 'zh-CN' ? '保修政策' : 'Warranty policy'}
                    </div>
                    <div className="mt-0.5 font-medium text-slate-900 dark:text-slate-100">
                      {product.policyName || product.policyId}
                      {product.policyVersion ? ` · v${product.policyVersion}` : ''}
                    </div>
                  </div>
                )}
              </div>
            )}
          </div>
        )}

        {/* OpenEPCIS 2.0 Traceability Timeline */}
        <div className="pt-4">
          <TraceabilityTimeline events={result.epcisEvents} lang={lang} />
        </div>
      </div>
    </div>
  );
}
