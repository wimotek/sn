import React, { useMemo, useRef, useState } from 'react';
import {
  AlertCircle,
  CheckCircle2,
  Download,
  Link2,
  ListOrdered,
  ScanBarcode,
  Upload,
  X,
} from 'lucide-react';
import type { Language, ProductBatch, SerialCodeRecord } from '../core/types';
import { apiFetch, downloadBlob } from '../lib/api';
import { useToast } from './ToastProvider';

type BindingTab = 'scanner' | 'pairs' | 'auto_batch';

interface ScanHistoryItem {
  id: string;
  time: string;
  code: string;
  productSn: string;
  batchNo?: string;
  ok: boolean;
  message: string;
}

interface SnBindingPanelProps {
  lang: Language;
  batches: ProductBatch[];
  codes: SerialCodeRecord[];
  onClose: () => void;
  onBoundSuccess: () => void;
}

export function SnBindingPanel({
  lang,
  batches,
  codes,
  onClose,
  onBoundSuccess,
}: SnBindingPanelProps) {
  const toast = useToast();
  const L = (zh: string, en: string, ja?: string) =>
    lang === 'zh-CN' ? zh : lang === 'ja-JP' ? (ja ?? en) : en;

  const [tab, setTab] = useState<BindingTab>('scanner');

  // --- Mode 1: Production-line barcode scanner workbench ---
  const [scanCode, setScanCode] = useState('');
  const [scanSn, setScanSn] = useState('');
  const [scanStation, setScanStation] = useState('Line A · Packing Station 1');
  const [scanOverwrite, setScanOverwrite] = useState(false);
  const [scanBusy, setScanBusy] = useState(false);
  const [scanFeedback, setScanFeedback] = useState<{ ok: boolean; text: string } | null>(null);
  const [scanHistory, setScanHistory] = useState<ScanHistoryItem[]>([]);
  const codeInputRef = useRef<HTMLInputElement | null>(null);
  const snInputRef = useRef<HTMLInputElement | null>(null);

  // --- Mode 2: Batch CSV / TSV 2-column pair import ---
  const [pairCsv, setPairCsv] = useState('');
  const [pairOverwrite, setPairOverwrite] = useState(false);
  const [pairBusy, setPairBusy] = useState(false);
  const [pairResult, setPairResult] = useState<{
    bound: number;
    skipped: string[];
    pairings: Array<{ code: string; productSn: string }>;
  } | null>(null);

  // --- Mode 3: Auto-pair SN list to unbound codes in a batch ---
  const [autoBatchNo, setAutoBatchNo] = useState(batches[0]?.batchNo ?? '');
  const [autoSnList, setAutoSnList] = useState('');
  const [autoBusy, setAutoBusy] = useState(false);
  const [autoResult, setAutoResult] = useState<{
    bound: number;
    skipped: string[];
    pairings: Array<{ code: string; productSn: string }>;
    remainingUnbound?: number;
  } | null>(null);

  const unboundByBatch = useMemo(() => {
    const map = new Map<string, number>();
    for (const c of codes) {
      if (c.status !== 'revoked' && !c.productSn) {
        map.set(c.batchNo, (map.get(c.batchNo) ?? 0) + 1);
      }
    }
    return map;
  }, [codes]);

  const sessionSuccessCount = useMemo(
    () => scanHistory.filter((item) => item.ok).length,
    [scanHistory]
  );

  const playBeep = (ok: boolean) => {
    try {
      const AudioCtx = window.AudioContext || (window as unknown as { webkitAudioContext?: typeof AudioContext }).webkitAudioContext;
      if (!AudioCtx) return;
      const ctx = new AudioCtx();
      const osc = ctx.createOscillator();
      const gain = ctx.createGain();
      osc.type = ok ? 'sine' : 'sawtooth';
      osc.frequency.value = ok ? 920 : 240;
      gain.gain.value = 0.06;
      osc.connect(gain);
      gain.connect(ctx.destination);
      osc.start();
      osc.stop(ctx.currentTime + (ok ? 0.09 : 0.22));
    } catch {
      // Ignore audio errors on headless or muted devices
    }
  };

  const submitScannerBind = async (e?: React.FormEvent) => {
    if (e) e.preventDefault();
    const rawCode = scanCode.trim();
    const rawSn = scanSn.trim();
    if (!rawCode) {
      codeInputRef.current?.focus();
      return;
    }
    if (!rawSn) {
      snInputRef.current?.focus();
      return;
    }

    setScanBusy(true);
    setScanFeedback(null);
    const nowTime = new Date().toLocaleTimeString();

    try {
      const res = await apiFetch<{ record: SerialCodeRecord; previousSn: string | null }>(
        '/api/codes/sn-bind/scan',
        {
          method: 'POST',
          body: {
            codeInput: rawCode,
            productSn: rawSn,
            overwrite: scanOverwrite,
            station: scanStation,
          },
        }
      );
      const msg = res.previousSn
        ? L(
            `已更新绑定：${res.record.code} ↔ ${res.record.productSn}（原 SN：${res.previousSn}）`,
            `Updated: ${res.record.code} ↔ ${res.record.productSn} (was ${res.previousSn})`
          )
        : L(
            `绑定成功：${res.record.code} ↔ ${res.record.productSn}`,
            `Bound: ${res.record.code} ↔ ${res.record.productSn}`
          );
      setScanFeedback({ ok: true, text: msg });
      setScanHistory((prev) => [
        {
          id: `${Date.now()}-${Math.random()}`,
          time: nowTime,
          code: res.record.code,
          productSn: res.record.productSn ?? rawSn,
          batchNo: res.record.batchNo,
          ok: true,
          message: L('成功', 'OK'),
        },
        ...prev.slice(0, 19),
      ]);
      setScanCode('');
      setScanSn('');
      playBeep(true);
      onBoundSuccess();
      requestAnimationFrame(() => codeInputRef.current?.focus());
    } catch (err: any) {
      const errMsg = err?.message || L('绑定失败', 'Binding failed');
      setScanFeedback({ ok: false, text: errMsg });
      setScanHistory((prev) => [
        {
          id: `${Date.now()}-${Math.random()}`,
          time: nowTime,
          code: rawCode,
          productSn: rawSn,
          ok: false,
          message: errMsg,
        },
        ...prev.slice(0, 19),
      ]);
      playBeep(false);
      // Keep inputs visible for quick correction; select SN field for fast rescan
      requestAnimationFrame(() => snInputRef.current?.select());
    } finally {
      setScanBusy(false);
    }
  };

  const handleBatchPairsSubmit = async (e: React.FormEvent) => {
    e.preventDefault();
    if (!pairCsv.trim()) return;
    setPairBusy(true);
    setPairResult(null);
    try {
      const res = await apiFetch<{
        bound: number;
        skipped: string[];
        pairings: Array<{ code: string; productSn: string }>;
      }>('/api/codes/sn-bind/batch', {
        method: 'POST',
        body: { mode: 'pairs', csvText: pairCsv, overwrite: pairOverwrite },
      });
      setPairResult(res);
      if (res.bound > 0) {
        toast.success(
          L(
            `已成功绑定 ${res.bound} 条防伪码与产品 SN${res.skipped.length ? `（跳过 ${res.skipped.length} 条）` : ''}`,
            `Bound ${res.bound} code-SN pair(s)${res.skipped.length ? ` (${res.skipped.length} skipped)` : ''}`
          )
        );
        onBoundSuccess();
      } else {
        toast.warning(L('未写入新的 SN 绑定，请查看跳过原因', 'No new SN bindings applied; check skipped details'));
      }
    } catch (err: any) {
      toast.error(err?.message || L('批量绑定失败', 'Batch binding failed'));
    } finally {
      setPairBusy(false);
    }
  };

  const handleAutoBatchSubmit = async (e: React.FormEvent) => {
    e.preventDefault();
    if (!autoBatchNo || !autoSnList.trim()) return;
    setAutoBusy(true);
    setAutoResult(null);
    try {
      const res = await apiFetch<{
        bound: number;
        skipped: string[];
        pairings: Array<{ code: string; productSn: string }>;
        remainingUnbound?: number;
      }>('/api/codes/sn-bind/batch', {
        method: 'POST',
        body: { mode: 'auto_batch', batchNo: autoBatchNo, snListText: autoSnList },
      });
      setAutoResult(res);
      if (res.bound > 0) {
        toast.success(
          L(
            `已按顺序自动配对 ${res.bound} 台产品 SN`,
            `Auto-paired ${res.bound} product SN(s) in batch ${autoBatchNo}`
          )
        );
        setAutoSnList('');
        onBoundSuccess();
      } else {
        toast.warning(L('未能完成自动配对，请查看跳过原因', 'No SNs were paired; check skipped details'));
      }
    } catch (err: any) {
      toast.error(err?.message || L('自动配对失败', 'Auto-pairing failed'));
    } finally {
      setAutoBusy(false);
    }
  };

  const downloadPairingsCsv = (pairings: Array<{ code: string; productSn: string }>, filename: string) => {
    const lines = ['code,product_sn', ...pairings.map((p) => `${p.code},${p.productSn}`)];
    const blob = new Blob([`\uFEFF${lines.join('\n')}`], { type: 'text/csv;charset=utf-8' });
    const url = URL.createObjectURL(blob);
    const a = document.createElement('a');
    a.href = url;
    a.download = filename;
    document.body.appendChild(a);
    a.click();
    a.remove();
    URL.revokeObjectURL(url);
  };

  return (
    <section
      data-testid="sn-binding-panel"
      className="space-y-4 rounded-xl border border-slate-200 bg-white p-6 dark:border-slate-800 dark:bg-slate-900"
    >
      <div className="flex flex-wrap items-start justify-between gap-3 border-b border-slate-100 pb-3 dark:border-slate-800">
        <div>
          <h2 className="flex items-center gap-2 text-base font-semibold text-slate-900 dark:text-slate-100">
            <Link2 className="h-4 w-4 text-blue-600 dark:text-blue-400" />
            {L('产品 SN 一对一绑定台（防伪码 ↔ 机身 SN）', '1:1 Product SN Binding Workbench')}
          </h2>
          <p className="mt-1 text-xs text-slate-500 dark:text-slate-400">
            {L(
              '为防伪验证码关联唯一物理产品 SN 号，自动写入溯源事件。未录入 SN 的防伪码在公开查验页不显示 SN；公开页仅支持防伪码查验，防止明码 SN 被遍历。',
              'Bind one physical product SN to each verification code and log an EPCIS packing event. Unbound codes hide the SN field on the public verification page.'
            )}
          </p>
        </div>
        <button
          type="button"
          aria-label={L('关闭绑定台', 'Close SN binding panel')}
          onClick={onClose}
          className="rounded p-1 text-slate-400 hover:bg-slate-100 dark:hover:bg-slate-800"
        >
          <X className="h-4 w-4" />
        </button>
      </div>

      {/* Mode Switcher */}
      <div role="tablist" aria-label={L('SN 绑定方式', 'SN binding modes')} className="inline-flex flex-wrap rounded-lg bg-slate-100 p-1 dark:bg-slate-800">
        <button
          type="button"
          role="tab"
          aria-selected={tab === 'scanner'}
          onClick={() => setTab('scanner')}
          className={`inline-flex items-center gap-1.5 rounded-md px-3 py-1.5 text-xs font-medium transition-colors ${
            tab === 'scanner'
              ? 'bg-white text-slate-900 shadow-xs dark:bg-slate-700 dark:text-white'
              : 'text-slate-600 hover:text-slate-900 dark:text-slate-400 dark:hover:text-slate-200'
          }`}
        >
          <ScanBarcode className="h-3.5 w-3.5" />
          {L('产线扫码连扫（推荐）', 'Scanner Workbench')}
        </button>
        <button
          type="button"
          role="tab"
          aria-selected={tab === 'pairs'}
          onClick={() => setTab('pairs')}
          className={`inline-flex items-center gap-1.5 rounded-md px-3 py-1.5 text-xs font-medium transition-colors ${
            tab === 'pairs'
              ? 'bg-white text-slate-900 shadow-xs dark:bg-slate-700 dark:text-white'
              : 'text-slate-600 hover:text-slate-900 dark:text-slate-400 dark:hover:text-slate-200'
          }`}
        >
          <Upload className="h-3.5 w-3.5" />
          {L('批量对照表导入', 'Batch Pair CSV')}
        </button>
        <button
          type="button"
          role="tab"
          aria-selected={tab === 'auto_batch'}
          onClick={() => setTab('auto_batch')}
          className={`inline-flex items-center gap-1.5 rounded-md px-3 py-1.5 text-xs font-medium transition-colors ${
            tab === 'auto_batch'
              ? 'bg-white text-slate-900 shadow-xs dark:bg-slate-700 dark:text-white'
              : 'text-slate-600 hover:text-slate-900 dark:text-slate-400 dark:hover:text-slate-200'
          }`}
        >
          <ListOrdered className="h-3.5 w-3.5" />
          {L('按批次自动配对', 'Batch Auto-Pair')}
        </button>
      </div>

      {/* TAB 1: Production-Line Scanner Mode */}
      {tab === 'scanner' && (
        <div className="space-y-4">
          <div className="rounded-lg border border-blue-200/70 bg-blue-50/50 px-3.5 py-2 text-xs text-blue-800 dark:border-blue-900/60 dark:bg-blue-950/30 dark:text-blue-300">
            {L(
              '作业流程：连接 USB/蓝牙扫码枪 → ① 滴一下防伪码（或 GS1 二维码）自动跳格 → ② 滴一下机身 SN 条码自动完成 1:1 绑定并清空待命。',
              'Workflow: Connect a USB/Bluetooth barcode scanner → (1) Scan the verification code or GS1 QR to auto-advance → (2) Scan the physical product SN to bind 1:1 and reset for the next unit.'
            )}
          </div>

          <form onSubmit={submitScannerBind} className="space-y-3">
            <div className="grid grid-cols-1 gap-3 md:grid-cols-2">
              <div className="space-y-1">
                <label
                  htmlFor="scan-verify-code"
                  className="block text-xs font-medium text-slate-700 dark:text-slate-300"
                >
                  {L('① 防伪验证码 / 二维码链接', '1. Verification Code / GS1 QR')}
                </label>
                <input
                  ref={codeInputRef}
                  id="scan-verify-code"
                  type="text"
                  autoFocus
                  spellCheck={false}
                  value={scanCode}
                  onChange={(e) => setScanCode(e.target.value)}
                  onKeyDown={(e) => {
                    if (e.key === 'Enter' && scanCode.trim()) {
                      e.preventDefault();
                      snInputRef.current?.focus();
                    }
                  }}
                  placeholder="SN-XXXX-XXXX-XXXX-CC"
                  className="ergo-input block w-full rounded-lg border border-slate-300 bg-white px-3 py-2 font-mono text-xs text-slate-900 focus:border-blue-600 focus:outline-none dark:border-slate-700 dark:bg-slate-950 dark:text-slate-100"
                />
              </div>

              <div className="space-y-1">
                <label
                  htmlFor="scan-product-sn"
                  className="block text-xs font-medium text-slate-700 dark:text-slate-300"
                >
                  {L('② 产品机身 SN 号（回车即提交）', '2. Product Serial Number (Enter to bind)')}
                </label>
                <input
                  ref={snInputRef}
                  id="scan-product-sn"
                  type="text"
                  spellCheck={false}
                  value={scanSn}
                  onChange={(e) => setScanSn(e.target.value)}
                  placeholder="DEV-202612-0001"
                  className="ergo-input block w-full rounded-lg border border-slate-300 bg-white px-3 py-2 font-mono text-xs text-slate-900 focus:border-blue-600 focus:outline-none dark:border-slate-700 dark:bg-slate-950 dark:text-slate-100"
                />
              </div>
            </div>

            <div className="flex flex-wrap items-center gap-4">
              <div className="flex items-center gap-2">
                <label
                  htmlFor="scan-station"
                  className="text-xs text-slate-500 dark:text-slate-400 whitespace-nowrap"
                >
                  {L('工位名称', 'Station')}
                </label>
                <input
                  id="scan-station"
                  type="text"
                  value={scanStation}
                  onChange={(e) => setScanStation(e.target.value)}
                  className="w-52 rounded-lg border border-slate-300 bg-white px-2.5 py-1.5 text-xs text-slate-900 focus:border-blue-600 focus:outline-none dark:border-slate-700 dark:bg-slate-950 dark:text-slate-100"
                />
              </div>

              <label className="inline-flex items-center gap-1.5 text-xs text-slate-600 dark:text-slate-300">
                <input
                  type="checkbox"
                  checked={scanOverwrite}
                  onChange={(e) => setScanOverwrite(e.target.checked)}
                  className="h-3.5 w-3.5 rounded border-slate-300 text-blue-600"
                />
                <span>{L('允许覆盖该防伪码已有 SN（默认防呆拦截）', 'Allow overwriting existing SN on this code')}</span>
              </label>

              <button
                type="submit"
                disabled={scanBusy || !scanCode.trim() || !scanSn.trim()}
                className="inline-flex items-center gap-1.5 rounded-lg bg-blue-700 px-4 py-1.5 text-xs font-medium text-white hover:bg-blue-800 disabled:opacity-50 dark:bg-blue-600 dark:hover:bg-blue-500"
              >
                <Link2 className="h-3.5 w-3.5" />
                {scanBusy ? L('绑定中...', 'Binding...') : L('确认绑定', 'Bind 1:1')}
              </button>
            </div>
          </form>

          {scanFeedback && (
            <div
              role="status"
              data-testid="sn-scan-feedback"
              data-ok={scanFeedback.ok ? 'true' : 'false'}
              className={`flex items-center gap-2 rounded-lg border px-3.5 py-2.5 text-xs font-medium ${
                scanFeedback.ok
                  ? 'border-emerald-200 bg-emerald-50 text-emerald-800 dark:border-emerald-900 dark:bg-emerald-950/40 dark:text-emerald-300'
                  : 'border-rose-200 bg-rose-50 text-rose-800 dark:border-rose-900 dark:bg-rose-950/40 dark:text-rose-300'
              }`}
            >
              {scanFeedback.ok ? (
                <CheckCircle2 className="h-4 w-4 shrink-0" />
              ) : (
                <AlertCircle className="h-4 w-4 shrink-0" />
              )}
              <span>{scanFeedback.text}</span>
            </div>
          )}

          {scanHistory.length > 0 && (
            <div className="space-y-1.5">
              <div className="flex items-center justify-between text-xs text-slate-500 dark:text-slate-400">
                <span>
                  {L(
                    `本次作业记录（成功绑定 ${sessionSuccessCount} 台）`,
                    `Session log (${sessionSuccessCount} bound)`
                  )}
                </span>
                <button
                  type="button"
                  onClick={() => setScanHistory([])}
                  className="text-[11px] text-slate-400 hover:text-slate-600 dark:hover:text-slate-200"
                >
                  {L('清空记录', 'Clear log')}
                </button>
              </div>
              <div className="overflow-x-auto rounded-lg border border-slate-200 dark:border-slate-800">
                <table className="w-full text-left text-xs">
                  <thead className="bg-slate-50 text-slate-500 dark:bg-slate-800/60 dark:text-slate-400">
                    <tr>
                      <th className="px-3 py-1.5 font-medium">{L('时间', 'Time')}</th>
                      <th className="px-3 py-1.5 font-medium">{L('防伪码', 'Verification Code')}</th>
                      <th className="px-3 py-1.5 font-medium">{L('产品 SN', 'Product SN')}</th>
                      <th className="px-3 py-1.5 font-medium">{L('结果', 'Result')}</th>
                    </tr>
                  </thead>
                  <tbody className="divide-y divide-slate-100 dark:divide-slate-800">
                    {scanHistory.map((item) => (
                      <tr key={item.id}>
                        <td className="px-3 py-1.5 font-mono text-[11px] text-slate-500">{item.time}</td>
                        <td className="px-3 py-1.5 font-mono text-slate-800 dark:text-slate-200">{item.code}</td>
                        <td className="px-3 py-1.5 font-mono font-medium text-blue-700 dark:text-blue-300">
                          {item.productSn}
                        </td>
                        <td
                          className={`px-3 py-1.5 ${
                            item.ok
                              ? 'text-emerald-700 dark:text-emerald-400'
                              : 'text-rose-700 dark:text-rose-400'
                          }`}
                        >
                          {item.message}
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

      {/* TAB 2: Batch 2-Column CSV / TSV Mapping Import */}
      {tab === 'pairs' && (
        <form onSubmit={handleBatchPairsSubmit} className="space-y-3">
          <div className="flex flex-wrap items-center justify-between gap-2">
            <p className="text-xs text-slate-500 dark:text-slate-400">
              {L(
                '上传或粘贴两列对照表（防伪码, 产品SN），支持逗号 CSV 或直接从 Excel 复制粘贴（制表符分隔）。',
                'Upload or paste a 2-column sheet (code, product_sn). Supports CSV or direct Excel copy-paste (tab-separated).'
              )}
            </p>
            <button
              type="button"
              onClick={() => void downloadBlob('/api/import/template/sn_binding', 'sn_product_binding_template.csv')}
              className="inline-flex items-center gap-1.5 rounded-lg border border-slate-300 bg-white px-2.5 py-1 text-xs font-medium text-slate-700 hover:bg-slate-50 dark:border-slate-700 dark:bg-slate-800 dark:text-slate-200"
            >
              <Download className="h-3.5 w-3.5" />
              {L('下载对照表模板', 'Download CSV template')}
            </button>
          </div>

          <input
            type="file"
            accept=".csv,.txt,.tsv,text/csv"
            aria-label={L('上传 SN 对照表文件', 'Upload SN mapping CSV')}
            onChange={(e) => {
              const file = e.target.files?.[0];
              if (!file) return;
              const reader = new FileReader();
              reader.onload = () => setPairCsv(String(reader.result || ''));
              reader.readAsText(file);
            }}
            className="ergo-input block text-xs text-slate-600 file:mr-3 file:rounded-md file:border-0 file:bg-slate-100 file:px-3 file:py-1.5 file:text-xs file:font-medium file:text-slate-800 dark:text-slate-300 dark:file:bg-slate-800 dark:file:text-slate-200"
          />

          <textarea
            rows={5}
            spellCheck={false}
            aria-label={L('防伪码与产品 SN 对照表', 'Code and Product SN pairs')}
            value={pairCsv}
            onChange={(e) => setPairCsv(e.target.value)}
            placeholder={'code,product_sn\nSN-XXXX-XXXX-XXXX-CC,DEV-202612-0001\nSN-YYYY-YYYY-YYYY-DD,DEV-202612-0002'}
            className="ergo-input block w-full rounded-lg border border-slate-300 bg-white px-3.5 py-2 font-mono text-xs text-slate-900 focus:border-blue-600 focus:outline-none dark:border-slate-700 dark:bg-slate-950 dark:text-slate-100"
          />

          <div className="flex flex-wrap items-center gap-4">
            <label className="inline-flex items-center gap-1.5 text-xs text-slate-600 dark:text-slate-300">
              <input
                type="checkbox"
                checked={pairOverwrite}
                onChange={(e) => setPairOverwrite(e.target.checked)}
                className="h-3.5 w-3.5 rounded border-slate-300 text-blue-600"
              />
              <span>{L('允许覆盖已绑定的旧 SN', 'Overwrite existing SNs on matched codes')}</span>
            </label>

            <button
              type="submit"
              disabled={pairBusy || !pairCsv.trim()}
              className="inline-flex items-center gap-1.5 rounded-lg bg-blue-700 px-4 py-1.5 text-xs font-medium text-white hover:bg-blue-800 disabled:opacity-50 dark:bg-blue-600 dark:hover:bg-blue-500"
            >
              <Upload className="h-3.5 w-3.5" />
              {pairBusy ? L('导入中...', 'Importing...') : L('执行批量绑定', 'Bind Pairs')}
            </button>
          </div>

          {pairResult && (
            <div className="space-y-1.5 rounded-lg border border-slate-200 bg-slate-50/70 p-3 text-xs dark:border-slate-800 dark:bg-slate-950/50">
              <div className="font-medium text-slate-900 dark:text-slate-100">
                {L(
                  `绑定完成：成功 ${pairResult.bound} 条，跳过 ${pairResult.skipped.length} 条`,
                  `Completed: ${pairResult.bound} bound, ${pairResult.skipped.length} skipped`
                )}
              </div>
              {pairResult.skipped.length > 0 && (
                <ul className="max-h-28 space-y-0.5 overflow-y-auto font-mono text-[11px] text-rose-700 dark:text-rose-400">
                  {pairResult.skipped.slice(0, 20).map((s, i) => (
                    <li key={i}>• {s}</li>
                  ))}
                </ul>
              )}
            </div>
          )}
        </form>
      )}

      {/* TAB 3: Auto-Pair SN List with Unbound Codes in a Batch */}
      {tab === 'auto_batch' && (
        <form onSubmit={handleAutoBatchSubmit} className="space-y-3">
          <p className="text-xs text-slate-500 dark:text-slate-400">
            {L(
              '适合预打标 / 印刷厂联打场景：选择生产批次并粘贴机身 SN 清单（每行一个），系统按顺序自动配对本批次未绑定的防伪码，完成后可直接导出配对 CSV 给打标机。',
              'Ideal for pre-printing / laser marking: select a batch and paste a list of product SNs (one per line). Unbound codes in that batch are paired in order and exportable as a print-ready CSV.'
            )}
          </p>

          <div className="space-y-1">
            <label
              htmlFor="auto-pair-batch"
              className="block text-xs font-medium text-slate-700 dark:text-slate-300"
            >
              {L('目标生产批次', 'Target Production Batch')}
            </label>
            <select
              id="auto-pair-batch"
              value={autoBatchNo}
              onChange={(e) => setAutoBatchNo(e.target.value)}
              className="ergo-input block rounded-lg border border-slate-300 bg-white px-3 py-2 text-xs text-slate-900 dark:border-slate-700 dark:bg-slate-950 dark:text-slate-100"
            >
              <option value="">{L('请选择批次', 'Select a batch')}</option>
              {batches.map((b) => (
                <option key={b.id} value={b.batchNo}>
                  {b.batchNo} · {b.productName} ({L('未绑', 'unbound')} {unboundByBatch.get(b.batchNo) ?? 0}/{b.totalCodes})
                </option>
              ))}
            </select>
          </div>

          <div className="space-y-1">
            <label
              htmlFor="auto-pair-sn-list"
              className="block text-xs font-medium text-slate-700 dark:text-slate-300"
            >
              {L('产品 SN 清单（每行一个）', 'Product SN List (one per line)')}
            </label>
            <textarea
              id="auto-pair-sn-list"
              rows={5}
              spellCheck={false}
              value={autoSnList}
              onChange={(e) => setAutoSnList(e.target.value)}
              placeholder={'DEV-202612-0101\nDEV-202612-0102\nDEV-202612-0103'}
              className="ergo-input block w-full rounded-lg border border-slate-300 bg-white px-3.5 py-2 font-mono text-xs text-slate-900 focus:border-blue-600 focus:outline-none dark:border-slate-700 dark:bg-slate-950 dark:text-slate-100"
            />
          </div>

          <div className="flex flex-wrap items-center gap-3">
            <button
              type="submit"
              disabled={autoBusy || !autoBatchNo || !autoSnList.trim()}
              className="inline-flex items-center gap-1.5 rounded-lg bg-blue-700 px-4 py-1.5 text-xs font-medium text-white hover:bg-blue-800 disabled:opacity-50 dark:bg-blue-600 dark:hover:bg-blue-500"
            >
              <ListOrdered className="h-3.5 w-3.5" />
              {autoBusy ? L('配对中...', 'Pairing...') : L('按顺序自动配对', 'Auto-Pair in Order')}
            </button>

            {autoResult && autoResult.pairings.length > 0 && (
              <button
                type="button"
                onClick={() =>
                  downloadPairingsCsv(
                    autoResult.pairings,
                    `sn-pairings-${autoBatchNo || 'batch'}.csv`
                  )
                }
                className="inline-flex items-center gap-1.5 rounded-lg border border-emerald-300 bg-emerald-50 px-3 py-1.5 text-xs font-medium text-emerald-800 hover:bg-emerald-100 dark:border-emerald-900 dark:bg-emerald-950/40 dark:text-emerald-300"
              >
                <Download className="h-3.5 w-3.5" />
                {L(
                  `导出配对对照表 CSV (${autoResult.pairings.length} 条)`,
                  `Export Pairing CSV (${autoResult.pairings.length})`
                )}
              </button>
            )}
          </div>

          {autoResult && (
            <div className="space-y-1.5 rounded-lg border border-slate-200 bg-slate-50/70 p-3 text-xs dark:border-slate-800 dark:bg-slate-950/50">
              <div className="font-medium text-slate-900 dark:text-slate-100">
                {L(
                  `自动配对完成：成功 ${autoResult.bound} 条，该批次剩余未绑码 ${autoResult.remainingUnbound ?? 0} 个${autoResult.skipped.length ? `，跳过 ${autoResult.skipped.length} 条` : ''}`,
                  `Paired ${autoResult.bound} item(s). ${autoResult.remainingUnbound ?? 0} unbound code(s) remaining in batch.${autoResult.skipped.length ? ` ${autoResult.skipped.length} skipped.` : ''}`
                )}
              </div>
              {autoResult.skipped.length > 0 && (
                <ul className="max-h-28 space-y-0.5 overflow-y-auto font-mono text-[11px] text-rose-700 dark:text-rose-400">
                  {autoResult.skipped.slice(0, 20).map((s, i) => (
                    <li key={i}>• {s}</li>
                  ))}
                </ul>
              )}
            </div>
          )}
        </form>
      )}
    </section>
  );
}
