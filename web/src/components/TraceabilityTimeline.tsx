import React from 'react';
import type { EpcisEvent, Language } from '../core/types';

interface TraceabilityTimelineProps {
  events: EpcisEvent[];
  lang: Language;
  compact?: boolean;
}

const STEP_LABELS: Record<string, { zh: string; en: string; ja: string }> = {
  commissioning: { zh: '生产赋码', en: 'Commissioned', ja: '製造付与' },
  packing: { zh: '装箱', en: 'Packed', ja: '梱包' },
  shipping: { zh: '出库发运', en: 'Shipped', ja: '出荷' },
  receiving: { zh: '收货入库', en: 'Received', ja: '受入' },
  retail_selling: { zh: '零售售出', en: 'Sold', ja: '販売' },
  inspecting: { zh: '质检', en: 'Inspected', ja: '検査' },
  decommissioning: { zh: '注销 / 召回', en: 'Decommissioned', ja: '廃棄 / 回収' },
};

const DISPOSITION_LABELS: Record<string, { zh: string; en: string; ja: string }> = {
  active: { zh: '有效', en: 'Active', ja: '有効' },
  in_transit: { zh: '运输中', en: 'In transit', ja: '輸送中' },
  in_progress: { zh: '处理中', en: 'In progress', ja: '処理中' },
  sellable_accessible: { zh: '可售', en: 'Sellable', ja: '販売可' },
  recalled: { zh: '已召回', en: 'Recalled', ja: '回収済み' },
  destroyed: { zh: '已销毁', en: 'Destroyed', ja: '廃棄済み' },
};

function localized(
  labels: Record<string, { zh: string; en: string; ja: string }>,
  key: string,
  lang: Language
): string {
  const entry = labels[key];
  if (!entry) return key;
  if (lang === 'zh-CN') return entry.zh;
  if (lang === 'ja-JP') return entry.ja;
  return entry.en;
}

function formatTime(value: string, lang: Language): string {
  const parsed = new Date(value);
  if (Number.isNaN(parsed.getTime())) return value;
  return parsed.toLocaleString(lang === 'zh-CN' ? 'zh-CN' : lang === 'ja-JP' ? 'ja-JP' : 'en-US', {
    year: 'numeric',
    month: '2-digit',
    day: '2-digit',
    hour: '2-digit',
    minute: '2-digit',
    hour12: false,
  });
}

export function TraceabilityTimeline({ events, lang, compact = false }: TraceabilityTimelineProps) {
  const sorted = [...events].sort((a, b) => Date.parse(a.eventTime) - Date.parse(b.eventTime));

  return (
    <div>
      <div className="mb-2.5 text-xs font-semibold text-slate-600 dark:text-slate-300">
        {lang === 'zh-CN'
          ? '供应链追溯时间线'
          : lang === 'ja-JP'
            ? 'サプライチェーン履歴'
            : 'Supply chain timeline'}
        <span className="ml-1.5 font-normal text-slate-400">({sorted.length})</span>
      </div>
      {sorted.length === 0 ? (
        <p className="text-xs text-slate-400 dark:text-slate-500">
          {lang === 'zh-CN' ? '暂无流转事件' : lang === 'ja-JP' ? '履歴はありません' : 'No provenance events yet'}
        </p>
      ) : (
        <ol className={`relative border-l border-slate-200 pl-4 dark:border-slate-700 ${compact ? 'space-y-2.5' : 'space-y-3.5'}`}>
          {sorted.map((ev) => (
            <li key={ev.id} className="relative">
              <span className="absolute -left-[21px] top-1 h-2.5 w-2.5 rounded-full border-2 border-white bg-blue-600 dark:border-slate-900 dark:bg-blue-500" />
              <div className="flex items-start justify-between gap-3">
                <div className="min-w-0">
                  <div className="text-xs font-medium text-slate-900 dark:text-slate-100">
                    {localized(STEP_LABELS, ev.bizStep, lang)}
                    <span className="mx-1 text-slate-300 dark:text-slate-600">/</span>
                    <span className="font-normal text-slate-500 dark:text-slate-400">
                      {localized(DISPOSITION_LABELS, ev.disposition, lang)}
                    </span>
                  </div>
                  <div className="mt-0.5 break-words text-[11px] text-slate-500 dark:text-slate-400">
                    {ev.bizLocation} · {ev.actor}
                    {ev.note ? ` — ${ev.note}` : ''}
                  </div>
                </div>
                <time className="shrink-0 font-mono text-[11px] text-slate-400 dark:text-slate-500 tabular-nums">
                  {formatTime(ev.eventTime, lang)}
                </time>
              </div>
            </li>
          ))}
        </ol>
      )}
    </div>
  );
}
