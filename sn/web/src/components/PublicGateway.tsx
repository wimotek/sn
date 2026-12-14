import React, { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import {
  AlertOctagon,
  AlertTriangle,
  ArrowLeft,
  ArrowRight,
  ChevronDown,
  Clock,
  ExternalLink,
  Globe,
  History,
  LogIn,
  Mail,
  Menu,
  Moon,
  Phone,
  QrCode,
  RotateCcw,
  Search,
  ShieldCheck,
  Sun,
  X,
} from 'lucide-react';
import verifyLabelGuideImg from '../assets/images/verify_label_guide_1797161282885.jpg';
import {
  type DemoSamples,
  normalizeVerifyInput,
  parseDemoSampleEntries,
  type PublicRoute,
  pushRecentQuery,
  type RecentQueryEntry,
  resolveInitialPublicRoute,
} from '../core/gatewayRouting';
import type {
  Language,
  PortalThemePreset,
  PublicPortalContext,
  ThemeMode,
  UserAccount,
  VerifyResponse,
} from '../core/types';
import { useT } from '../i18n/translations';
import { apiFetch } from '../lib/api';
import { AuthPage } from './AuthPage';
import { LanguageSwitcher } from './LanguageSwitcher';
import { VerifyResultCard } from './VerifyResultCard';

const PORTAL_ACCENT_STYLES: Record<
  PortalThemePreset,
  {
    icon: string;
    kicker: string;
    primaryBtn: string;
    link: string;
    focusRing: string;
    banner: string;
    topCta: string;
  }
> = {
  'cobalt-trust': {
    icon: 'text-blue-700 dark:text-blue-400',
    kicker: 'text-blue-700 dark:text-blue-400',
    primaryBtn: 'bg-blue-700 hover:bg-blue-800 dark:bg-blue-600 dark:hover:bg-blue-500',
    link: 'text-blue-700 hover:text-blue-900 dark:text-blue-400 dark:hover:text-blue-300',
    focusRing: 'focus-within:border-blue-600 focus-within:ring-blue-600/10 dark:focus-within:border-blue-500',
    banner: 'border-blue-200 bg-blue-50/80 text-blue-900 dark:border-blue-900/70 dark:bg-blue-950/40 dark:text-blue-200',
    topCta: 'bg-slate-900 hover:bg-slate-800 dark:bg-blue-600 dark:hover:bg-blue-500',
  },
  'emerald-medical': {
    icon: 'text-emerald-700 dark:text-emerald-400',
    kicker: 'text-emerald-700 dark:text-emerald-400',
    primaryBtn: 'bg-emerald-700 hover:bg-emerald-800 dark:bg-emerald-600 dark:hover:bg-emerald-500',
    link: 'text-emerald-700 hover:text-emerald-900 dark:text-emerald-400 dark:hover:text-emerald-300',
    focusRing: 'focus-within:border-emerald-600 focus-within:ring-emerald-600/10 dark:focus-within:border-emerald-500',
    banner: 'border-emerald-200 bg-emerald-50/80 text-emerald-900 dark:border-emerald-900/70 dark:bg-emerald-950/40 dark:text-emerald-200',
    topCta: 'bg-emerald-800 hover:bg-emerald-900 dark:bg-emerald-600 dark:hover:bg-emerald-500',
  },
  'obsidian-luxury': {
    icon: 'text-slate-900 dark:text-amber-300',
    kicker: 'text-slate-700 dark:text-amber-300',
    primaryBtn: 'bg-slate-900 hover:bg-slate-800 dark:bg-amber-500 dark:text-slate-950 dark:hover:bg-amber-400',
    link: 'text-slate-900 hover:text-slate-700 dark:text-amber-300 dark:hover:text-amber-200',
    focusRing: 'focus-within:border-slate-900 focus-within:ring-slate-900/10 dark:focus-within:border-amber-400',
    banner: 'border-stone-300 bg-stone-100/90 text-slate-900 dark:border-slate-700 dark:bg-slate-900 dark:text-amber-200',
    topCta: 'bg-slate-900 hover:bg-slate-800 dark:bg-amber-500 dark:text-slate-950 dark:hover:bg-amber-400',
  },
  'slate-industrial': {
    icon: 'text-slate-700 dark:text-slate-300',
    kicker: 'text-slate-700 dark:text-slate-300',
    primaryBtn: 'bg-slate-800 hover:bg-slate-900 dark:bg-slate-600 dark:hover:bg-slate-500',
    link: 'text-slate-700 hover:text-slate-950 dark:text-slate-300 dark:hover:text-white',
    focusRing: 'focus-within:border-slate-700 focus-within:ring-slate-700/10 dark:focus-within:border-slate-400',
    banner: 'border-slate-300 bg-slate-100 text-slate-800 dark:border-slate-700 dark:bg-slate-900 dark:text-slate-200',
    topCta: 'bg-slate-800 hover:bg-slate-900 dark:bg-slate-600 dark:hover:bg-slate-500',
  },
};

interface PublicGatewayProps {
  lang: Language;
  setLang: (l: Language) => void;
  theme: ThemeMode;
  setTheme: (t: ThemeMode) => void;
  siteName?: string;
  portalContext?: PublicPortalContext | null;
  isPortalPreview?: boolean;
  isAuthenticated?: boolean;
  onExitPortalPreview?: () => void;
  simulationMode?: boolean;
  demoSamples?: DemoSamples;
  allowRegistration: boolean;
  wimotekEnabled: boolean;
  /** Organization membership is invite-only. The raw token arrives via the
   *  ?invite= query string; it is never enumerated or listed publicly. */
  initialInviteToken?: string;
  oauth?: {
    enabled: boolean;
    issuer: string;
    clientId: string;
    allowNewUserRegistration: boolean;
  };
  ssoPending?: { ticket: string; returnTo: string } | null;
  onSsoResolved?: (token: string, user: UserAccount) => void;
  onSsoCancel?: () => void;
  initialVerifyCode?: string;
  onAuthenticated: (user: UserAccount) => void;
}

export function PublicGateway({
  lang,
  setLang,
  theme,
  setTheme,
  siteName,
  portalContext,
  isPortalPreview,
  isAuthenticated,
  onExitPortalPreview,
  simulationMode,
  demoSamples,
  allowRegistration,
  wimotekEnabled,
  initialInviteToken,
  oauth,
  ssoPending,
  onSsoResolved,
  onSsoCancel,
  initialVerifyCode,
  onAuthenticated,
}: PublicGatewayProps) {
  const t = useT(lang);
  const inputRef = useRef<HTMLInputElement>(null);
  const resultAnchorRef = useRef<HTMLDivElement>(null);

  // Separate homepage ('home') from dedicated sign-in view ('signin').
  const [route, setRoute] = useState<PublicRoute>(() =>
    resolveInitialPublicRoute(window.location.pathname, window.location.search, Boolean(ssoPending))
  );
  const [mobileNavOpen, setMobileNavOpen] = useState(false);

  // Public verification query state
  const [codeInput, setCodeInput] = useState(initialVerifyCode || '');
  const [verifying, setVerifying] = useState(false);
  const [verifyResult, setVerifyResult] = useState<VerifyResponse | null>(null);
  const [verifyError, setVerifyError] = useState<string | null>(null);
  const [recentQueries, setRecentQueries] = useState<RecentQueryEntry[]>([]);
  const [openFaqIndex, setOpenFaqIndex] = useState<number | null>(0);
  const [guideImgFailed, setGuideImgFailed] = useState(false);
  const [logoFailed, setLogoFailed] = useState(false);

  const isCustomPortal = Boolean(portalContext?.isCustomPortal && portalContext.template);
  const customTpl = isCustomPortal ? portalContext!.template : null;
  const accent =
    PORTAL_ACCENT_STYLES[customTpl?.accentPreset || 'cobalt-trust'] ||
    PORTAL_ACCENT_STYLES['cobalt-trust'];

  const brandTitle =
    customTpl?.brandTitle ||
    (siteName && siteName !== 'SN Anti-Counterfeit Platform' ? siteName : t('appTitle'));

  const showGuideSection = customTpl ? customTpl.showGuideSection !== false : true;
  const showStandardsSection = customTpl ? customTpl.showStandardsSection !== false : true;
  const showFaqSection = customTpl ? customTpl.showFaqSection !== false : true;

  useEffect(() => {
    setLogoFailed(false);
  }, [customTpl?.logoUrl]);

  useEffect(() => {
    const prevTitle = document.title;
    if (isCustomPortal && customTpl?.brandTitle) {
      document.title = customTpl.brandTitle;
    }
    return () => {
      document.title = prevTitle;
    };
  }, [isCustomPortal, customTpl?.brandTitle]);

  // Keep route synced if SSO pending ticket arrives or browser back/forward fires.
  useEffect(() => {
    if (ssoPending) setRoute('signin');
  }, [ssoPending]);

  useEffect(() => {
    const handlePopState = () => {
      setRoute(
        resolveInitialPublicRoute(
          window.location.pathname,
          window.location.search,
          Boolean(ssoPending)
        )
      );
    };
    window.addEventListener('popstate', handlePopState);
    return () => window.removeEventListener('popstate', handlePopState);
  }, [ssoPending]);

  const navigateRoute = useCallback((next: PublicRoute) => {
    setRoute(next);
    setMobileNavOpen(false);
    const targetPath = next === 'signin' ? '/signin' : '/';
    const currentParams = new URLSearchParams(window.location.search);
    const portalDomain = currentParams.get('portalDomain');
    const nextSearch = portalDomain ? `?portalDomain=${encodeURIComponent(portalDomain)}` : '';
    const targetUrl = `${targetPath}${nextSearch}`;
    if (`${window.location.pathname}${window.location.search}` !== targetUrl) {
      window.history.pushState({}, '', targetUrl);
    }
    window.scrollTo({ top: 0, behavior: 'smooth' });
  }, []);

  const runVerify = useCallback(
    async (raw: string, shouldScroll = false) => {
      const parsed = normalizeVerifyInput(raw);
      if (!parsed.valid) {
        setVerifyError(
          lang === 'zh-CN'
            ? '请输入防伪码、历史编码或 GS1 Digital Link 链接'
            : lang === 'ja-JP'
              ? 'シリアルコードまたは GS1 Digital Link を入力してください'
              : 'Please enter a serial code, legacy alias, or GS1 Digital Link URI'
        );
        inputRef.current?.focus();
        return;
      }
      setVerifyError(null);
      setVerifying(true);
      try {
        const res = await apiFetch<VerifyResponse>('/api/verify', {
          method: 'POST',
          body: { code: parsed.normalized },
        });
        setVerifyResult(res);
        setRecentQueries((prev) =>
          pushRecentQuery(prev, {
            code: parsed.normalized,
            outcome: res.outcome,
            checkedAt: new Date().toISOString(),
          })
        );
        if (shouldScroll && resultAnchorRef.current) {
          requestAnimationFrame(() => {
            const rect = resultAnchorRef.current?.getBoundingClientRect();
            if (rect && rect.top > window.innerHeight * 0.65) {
              resultAnchorRef.current?.scrollIntoView({ behavior: 'smooth', block: 'nearest' });
            }
          });
        }
      } catch (err: any) {
        setVerifyError(
          err.message ||
            (lang === 'zh-CN'
              ? '查验请求失败，请稍后重试'
              : lang === 'ja-JP'
                ? '照合リクエストに失敗しました'
                : 'Verification request failed')
        );
      } finally {
        setVerifying(false);
      }
    },
    [lang]
  );

  useEffect(() => {
    if (initialVerifyCode) {
      setCodeInput(initialVerifyCode);
      setRoute('home');
      void runVerify(initialVerifyCode, false);
    }
  }, [initialVerifyCode, runVerify]);

  const sampleEntries = useMemo(
    () => (simulationMode ? parseDemoSampleEntries(demoSamples) : []),
    [simulationMode, demoSamples]
  );

  const sampleLabel = (key: string) => {
    switch (key) {
      case 'fresh':
        return t('sampleFresh');
      case 'risk':
        return t('sampleRisk');
      case 'unactivated':
        return t('sampleUnactivated');
      case 'revoked':
        return t('sampleRevoked');
      case 'forged':
        return t('sampleForged');
      case 'alias':
        return lang === 'zh-CN' ? '历史别名码' : lang === 'ja-JP' ? '旧コード別名' : 'Legacy Alias';
      default:
        return key;
    }
  };

  // Dedicated Sign-In / Register / SSO Link view — completely separated from homepage.
  if (route === 'signin') {
    return (
      <AuthPage
        lang={lang}
        setLang={setLang}
        theme={theme}
        setTheme={setTheme}
        siteName={siteName}
        portalContext={portalContext}
        allowRegistration={allowRegistration}
        wimotekEnabled={wimotekEnabled}
        initialInviteToken={initialInviteToken}
        oauth={oauth}
        ssoPending={ssoPending}
        onSsoResolved={onSsoResolved}
        onSsoCancel={() => {
          onSsoCancel?.();
          navigateRoute('signin');
        }}
        onAuthenticated={onAuthenticated}
        onBackToVerify={() => navigateRoute('home')}
      />
    );
  }

  const allNavLinks =
    lang === 'zh-CN'
      ? [
          { href: '#verify', label: '真伪查验', visible: true },
          { href: '#how-it-works', label: '查验指南', visible: showGuideSection },
          { href: '#standards', label: '技术标准', visible: showStandardsSection },
          { href: '#faq', label: '常见问题', visible: showFaqSection },
        ]
      : lang === 'ja-JP'
        ? [
            { href: '#verify', label: '真贋照合', visible: true },
            { href: '#how-it-works', label: '照合ガイド', visible: showGuideSection },
            { href: '#standards', label: '技術基準', visible: showStandardsSection },
            { href: '#faq', label: 'よくある質問', visible: showFaqSection },
          ]
        : [
            { href: '#verify', label: 'Verify', visible: true },
            { href: '#how-it-works', label: 'How It Works', visible: showGuideSection },
            { href: '#standards', label: 'Standards', visible: showStandardsSection },
            { href: '#faq', label: 'FAQ', visible: showFaqSection },
          ];
  const navLinks = allNavLinks.filter((item) => item.visible);

  const trustSpecs =
    lang === 'zh-CN'
      ? [
          { metric: 'O(1)', label: '校验位前置拦截', sub: 'CSPRNG + HMAC-SHA256 防伪造' },
          { metric: 'GS1 2.0', label: '国际标准解析', sub: 'Digital Link 与 OpenEPCIS 兼容' },
          { metric: '30 次 / 60s', label: '单 IP 滑动频控', sub: '自动阻断恶意撞库与批量扫描' },
          { metric: '≥2 地域 / ≥4 设备', label: '异地串货预警', sub: '实时识别跨区域异常复刻风险' },
        ]
      : lang === 'ja-JP'
        ? [
            { metric: 'O(1)', label: 'チェックディジット即時遮断', sub: 'CSPRNG + HMAC-SHA256 暗号検証' },
            { metric: 'GS1 2.0', label: '国際標準リゾルバ', sub: 'Digital Link / OpenEPCIS 準拠' },
            { metric: '30 回 / 60s', label: 'IP スライディング制限', sub: '不正総当たり・大量照会を遮断' },
            { metric: '≥2 地域 / ≥4 端末', label: '複数地域リスク検知', sub: '異常スキャン・横流しを自動警告' },
          ]
        : [
            { metric: 'O(1)', label: 'Pre-DB Check-Digit Gate', sub: 'CSPRNG + HMAC-SHA256 anti-forgery' },
            { metric: 'GS1 2.0', label: 'Global Standards Native', sub: 'Digital Link & OpenEPCIS resolver' },
            { metric: '30 req / 60s', label: 'Sliding-Window Rate Limit', sub: 'Blocks brute-force probing per IP' },
            { metric: '≥2 Regions / ≥4 Devices', label: 'Cross-Region Risk Engine', sub: 'Flags cloned & diverted codes live' },
          ];

  const guideSteps =
    lang === 'zh-CN'
      ? [
          {
            num: '01.',
            title: '定位产品防伪标签或二维码',
            desc: '在产品外包装盒侧面、激光封口贴或铭牌处找到唯一 SN 序列防伪码或 GS1 溯源二维码。',
          },
          {
            num: '02.',
            title: '输入编码或粘贴 GS1 链接',
            desc: '在上方查验框完整输入防伪码（不区分大小写，自动容错易混字符）或粘贴扫码获得的 Digital Link URL。',
          },
          {
            num: '03.',
            title: '核对验真结论与供应链履历',
            desc: '即时查看数学校验结果、累计扫码次数、首次查验时间与地域、授权经销商、保修状态及 OpenEPCIS 流转节点。',
          },
        ]
      : lang === 'ja-JP'
        ? [
            {
              num: '01.',
              title: '製品パッケージのラベルを確認',
              desc: '外箱の側面、封印シール、または製品銘板に記載された SN シリアルコードや QR コードを確認します。',
            },
            {
              num: '02.',
              title: 'コードまたは GS1 リンクを入力',
              desc: '上部の照合フォームにシリアルコードを入力するか、QR 読み取りで取得した GS1 Digital Link URL を貼り付けます。',
            },
            {
              num: '03.',
              title: '判定結果と流通履歴を確認',
              desc: '暗号検証結果、累計スキャン回数、初回照合地域・日時、正規代理店、保証状況および OpenEPCIS 履歴を即時表示します。',
            },
          ]
        : [
            {
              num: '01.',
              title: 'Locate the security label on the package',
              desc: 'Find the laser-etched serial number or GS1 Digital Link QR seal on the outer box, tamper seal, or device plate.',
            },
            {
              num: '02.',
              title: 'Enter the code or paste a GS1 link',
              desc: 'Type the SN serial code (Crockford Base32 eliminates ambiguous I/L/O/U characters) or paste the full Digital Link URL.',
            },
            {
              num: '03.',
              title: 'Review authenticity & supply-chain provenance',
              desc: 'Inspect check-digit validity, scan count, first-scan region and timestamp, dealer authorization, warranty, and OpenEPCIS events.',
            },
          ];

  const verdictLegend =
    lang === 'zh-CN'
      ? [
          {
            icon: <ShieldCheck className="h-4 w-4 text-emerald-600 dark:text-emerald-400" />,
            title: '首次正品通过',
            desc: '官方码库匹配且首次查验，安全可靠。',
          },
          {
            icon: <AlertTriangle className="h-4 w-4 text-amber-600 dark:text-amber-400" />,
            title: '重复扫码提醒',
            desc: '历史已被查验过，请核对首次时间与地域。',
          },
          {
            icon: <Clock className="h-4 w-4 text-slate-500 dark:text-slate-400" />,
            title: '防伪码未激活',
            desc: '编码合法但批次尚未出库激活流通。',
          },
          {
            icon: <AlertOctagon className="h-4 w-4 text-rose-600 dark:text-rose-400" />,
            title: '伪造 / 已作废拦截',
            desc: '校验失败或已由品牌方召回作废，请勿使用。',
          },
        ]
      : lang === 'ja-JP'
        ? [
            {
              icon: <ShieldCheck className="h-4 w-4 text-emerald-600 dark:text-emerald-400" />,
              title: '初回正規品',
              desc: '公式台帳と一致し、初回の正規照合です。',
            },
            {
              icon: <AlertTriangle className="h-4 w-4 text-amber-600 dark:text-amber-400" />,
              title: '重複スキャン',
              desc: '過去に照合歴があります。初回地域・日時をご確認ください。',
            },
            {
              icon: <Clock className="h-4 w-4 text-slate-500 dark:text-slate-400" />,
              title: '未有効化コード',
              desc: '形式は正当ですが、出荷有効化が完了していません。',
            },
            {
              icon: <AlertOctagon className="h-4 w-4 text-rose-600 dark:text-rose-400" />,
              title: '偽造・失効遮断',
              desc: 'チェック不一致または回収済コードです。',
            },
          ]
        : [
            {
              icon: <ShieldCheck className="h-4 w-4 text-emerald-600 dark:text-emerald-400" />,
              title: 'First Genuine',
              desc: 'Matches official ledger on its first consumer scan.',
            },
            {
              icon: <AlertTriangle className="h-4 w-4 text-amber-600 dark:text-amber-400" />,
              title: 'Repeat Scan',
              desc: 'Previously verified; compare first-scan time & region.',
            },
            {
              icon: <Clock className="h-4 w-4 text-slate-500 dark:text-slate-400" />,
              title: 'Unactivated',
              desc: 'Valid code format, but batch not yet released.',
            },
            {
              icon: <AlertOctagon className="h-4 w-4 text-rose-600 dark:text-rose-400" />,
              title: 'Forged / Revoked',
              desc: 'Failed checksum or voided/recalled by the brand.',
            },
          ];

  const faqItems =
    lang === 'zh-CN'
      ? [
          {
            q: '为什么系统提示“重复扫码提醒”？一定是假货吗？',
            a: '不一定。如果您本人此前已扫描过该防伪码，系统也会记录为重复扫码。请重点核对查验结果中的「首次扫码时间」「首次扫码地域」与「累计扫码次数」；如非本人操作或出现跨省/跨国多设备高频扫码预警，请谨慎核实购买渠道并联系品牌售后。',
          },
          {
            q: '查询结果显示“防伪码未激活”是什么意思？',
            a: '说明该编码已通过加密校验位数学验证，属于品牌方生成的合法编码，但对应生产批次尚未完成出库激活流程。若该产品已流入终端零售市场，请联系授权经销商或品牌客服核实出库状态。',
          },
          {
            q: '查验输入框支持哪些格式的编码？',
            a: '支持三种输入方式：1) 标准加密防伪码（如 SN-XXXX-XXXX-XXXX-CC）；2) 完整 GS1 Digital Link URL 链接（系统自动提取 GTIN 与序列号）；3) 品牌方已登记映射的历史旧码别名（兼容历史库存平滑迁移）。',
          },
          {
            q: '公众扫码或输入防伪码查验需要注册登录吗？',
            a: '完全不需要。本首页专为消费者、质检人员与渠道核验人员提供免登录实时查验服务。系统仅记录必要的脱敏地域与频控风控信息以防范伪造复刻，不会索取您的个人身份信息。',
          },
          {
            q: '我是品牌方或企业管理员，如何登录后台进行生码和风控管理？',
            a: '请点击页面右上角或下方的「企业登录」按钮进入独立管理登录页，使用本地账号密码或企业统一 SSO 登录控制台。',
          },
        ]
      : lang === 'ja-JP'
        ? [
            {
              q: '「重複スキャン検出」と表示された場合、必ず偽造品ですか？',
              a: '必ずしも偽造品とは限りません。ご自身で過去に照合された場合も重複として記録されます。初回スキャン日時・地域・累計回数を確認し、身に覚えのない複数地域からの照合がある場合は購入元へお問い合わせください。',
            },
            {
              q: '「未有効化コード」とはどういう意味ですか？',
              a: '暗号チェックディジットは正当ですが、対象ロットの出荷有効化処理が完了していない状態です。正規販売チャネルでの購入かどうかをブランド窓口へご確認ください。',
            },
            {
              q: 'どのようなコード形式に対応していますか？',
              a: '標準 SN 暗号コード（SN-XXXX-XXXX-XXXX-CC）、GS1 Digital Link URL、およびブランドが登録した旧コードエイリアスの 3 形式に対応しています。',
            },
            {
              q: '一般消費者の真贋照合にログインは必要ですか？',
              a: '不要です。トップページの照合フォームからアカウント登録なしで即座にご利用いただけます。',
            },
            {
              q: '企業・ブランド管理者はどこから管理画面にログインしますか？',
              a: 'ページ右上の「企業ログイン」ボタンから専用のサインイン画面へお進みください。',
            },
          ]
        : [
            {
              q: 'Does a "Repeat Scan Notice" always mean the product is counterfeit?',
              a: 'Not necessarily. Scanning your own item a second time also increments the scan counter. Check the First Scan Time, First Scan Region, and Total Scans in the result panel—if unfamiliar regions or high-risk multi-device alerts appear, contact the brand directly.',
            },
            {
              q: 'What does "Unactivated Serial Code" mean?',
              a: 'The code passed cryptographic check-digit verification, meaning it belongs to a real scheme, but the manufacturing lot has not yet been released and activated for distribution. Verify the seller with the brand before use.',
            },
            {
              q: 'Which code formats can I enter in the query bar?',
              a: 'You can enter standard SN cryptographic serials (SN-XXXX-XXXX-XXXX-CC), full GS1 Digital Link URLs (GTIN and serial are parsed automatically), or brand-registered legacy code aliases.',
            },
            {
              q: 'Do consumers need an account to verify products?',
              a: 'No. Public authenticity lookup is completely open and requires no login. Only anonymized region and rate-limit telemetry is recorded to protect against counterfeiting and brute-force probing.',
            },
            {
              q: 'How do brand teams and administrators access the management console?',
              a: 'Click "Console Sign In" in the top navigation bar to open the dedicated enterprise sign-in page for batch generation, master data, risk monitoring, and integrations.',
            },
          ];

  const activeFaqItems =
    customTpl?.customFaq && customTpl.customFaq.length > 0 ? customTpl.customFaq : faqItems;

  const signInCtaLabel =
    lang === 'zh-CN' ? '企业登录' : lang === 'ja-JP' ? '企業ログイン' : 'Console Sign In';

  const heroTagline =
    customTpl?.tagline || 'GS1 Digital Link · OpenEPCIS 2.0 · Crockford Base32';
  const heroHeading =
    customTpl?.heroTitle ||
    (lang === 'zh-CN'
      ? '官方产品真伪与溯源查验中心'
      : lang === 'ja-JP'
        ? '公式製品真贋・トレーサビリティ照合センター'
        : 'Official Product Authenticity & Provenance Registry');
  const heroDescription = customTpl?.heroSubtitle || t('publicVerifyDesc');
  const heroPlaceholder = customTpl?.searchPlaceholder || t('codeInputPlaceholder');

  return (
    <div className="min-h-screen bg-slate-50 text-slate-900 dark:bg-slate-950 dark:text-slate-100">
      {/* Slim Custom Domain Preview Bar when previewing via ?portalDomain= or console */}
      {isPortalPreview && isCustomPortal && onExitPortalPreview && (
        <div className="border-b border-slate-200 bg-slate-900 text-slate-100 dark:border-slate-800">
          <div className="mx-auto flex max-w-[1280px] flex-wrap items-center justify-between gap-3 px-4 py-2 text-xs sm:px-6 lg:px-8">
            <div className="flex items-center gap-2">
              <Globe className="h-3.5 w-3.5 text-emerald-400" aria-hidden="true" />
              <span className="font-medium">
                {lang === 'zh-CN' ? '组织专属域名预览：' : 'Custom Domain Preview:'}
              </span>
              <span className="font-mono text-emerald-300">https://{portalContext?.domain}</span>
              <span className="hidden sm:inline text-slate-400">
                ({portalContext?.orgName})
              </span>
            </div>
            <button
              type="button"
              onClick={onExitPortalPreview}
              className="inline-flex items-center gap-1 rounded-md border border-slate-700 bg-slate-800 px-2.5 py-1 text-xs font-medium text-white transition-colors hover:bg-slate-700"
            >
              <ArrowLeft className="h-3.5 w-3.5" aria-hidden="true" />
              <span>
                {isAuthenticated
                  ? lang === 'zh-CN'
                    ? '返回管理控制台'
                    : 'Back to Console'
                  : lang === 'zh-CN'
                    ? '返回平台默认首页'
                    : 'Return to Main Site'}
              </span>
            </button>
          </div>
        </div>
      )}

      {/* Strict 3-Zone Top Bar Contract */}
      <header className="sticky top-0 z-30 border-b border-slate-200/80 bg-white/95 backdrop-blur-sm dark:border-slate-800/80 dark:bg-slate-950/95">
        <div className="mx-auto flex h-16 max-w-[1280px] items-center justify-between gap-3 px-4 sm:gap-6 sm:px-6 lg:gap-8 lg:px-8">
          {/* Zone 1: Clean single-line Brand Wordmark */}
          <a
            href="#verify"
            className="inline-flex min-w-0 items-center gap-2 whitespace-nowrap focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-blue-600 rounded-md sm:gap-2.5 sm:shrink-0"
          >
            {customTpl?.logoUrl && !logoFailed ? (
              <img
                src={customTpl.logoUrl}
                alt={brandTitle}
                referrerPolicy="no-referrer"
                onError={() => setLogoFailed(true)}
                className="h-6 w-6 shrink-0 rounded object-contain"
              />
            ) : (
              <ShieldCheck className={`h-5 w-5 shrink-0 ${accent.icon}`} aria-hidden="true" />
            )}
            <span className="truncate max-w-[165px] font-display text-sm font-bold tracking-tight text-slate-950 sm:max-w-none sm:text-base dark:text-white">
              {brandTitle}
            </span>
          </a>

          {/* Zone 2: Concise single-line text navigation links */}
          <nav
            aria-label={lang === 'zh-CN' ? '主导航' : 'Primary navigation'}
            className="hidden md:flex items-center gap-7 text-sm font-medium text-slate-600 dark:text-slate-300"
          >
            {navLinks.map((item) => (
              <a
                key={item.href}
                href={item.href}
                className="transition-colors hover:text-slate-950 dark:hover:text-white whitespace-nowrap shrink-0"
              >
                {item.label}
              </a>
            ))}
          </nav>

          {/* Zone 3: Language/Theme utility + Single Primary CTA */}
          <div className="flex items-center gap-2 shrink-0">
            <div className="hidden sm:flex items-center gap-2">
              <LanguageSwitcher lang={lang} setLang={setLang} />
              <button
                type="button"
                aria-label={theme === 'dark' ? t('themeLight') : t('themeDark')}
                onClick={() => setTheme(theme === 'dark' ? 'light' : 'dark')}
                className="inline-flex h-8 w-8 items-center justify-center rounded-lg border border-slate-200 bg-white text-slate-600 transition-colors hover:bg-slate-100 dark:border-slate-700 dark:bg-slate-900 dark:text-slate-300 dark:hover:bg-slate-800"
              >
                {theme === 'dark' ? <Sun className="h-4 w-4" /> : <Moon className="h-4 w-4" />}
              </button>
            </div>

            {isAuthenticated && onExitPortalPreview ? (
              <button
                type="button"
                onClick={onExitPortalPreview}
                className={`inline-flex h-9 items-center gap-1.5 rounded-lg px-3.5 text-xs font-medium text-white transition-colors whitespace-nowrap shrink-0 ${accent.topCta}`}
              >
                <ArrowLeft className="h-3.5 w-3.5" aria-hidden="true" />
                <span>{lang === 'zh-CN' ? '返回控制台' : 'Back to Console'}</span>
              </button>
            ) : (
              <button
                type="button"
                onClick={() => navigateRoute('signin')}
                className={`inline-flex h-9 items-center gap-1.5 rounded-lg px-3.5 text-xs font-medium text-white transition-colors whitespace-nowrap shrink-0 ${accent.topCta}`}
              >
                <LogIn className="h-3.5 w-3.5" aria-hidden="true" />
                <span>{signInCtaLabel}</span>
              </button>
            )}

            <button
              type="button"
              aria-label={mobileNavOpen ? t('close') : 'Open navigation menu'}
              aria-expanded={mobileNavOpen}
              onClick={() => setMobileNavOpen((prev) => !prev)}
              className="inline-flex h-9 w-9 items-center justify-center rounded-lg border border-slate-200 bg-white text-slate-700 md:hidden dark:border-slate-700 dark:bg-slate-900 dark:text-slate-200"
            >
              {mobileNavOpen ? <X className="h-4 w-4" /> : <Menu className="h-4 w-4" />}
            </button>
          </div>
        </div>

        {/* Mobile Dropdown Navigation */}
        {mobileNavOpen && (
          <div className="border-t border-slate-200 bg-white px-4 py-4 md:hidden dark:border-slate-800 dark:bg-slate-950">
            <nav className="flex flex-col space-y-1">
              {navLinks.map((item) => (
                <a
                  key={item.href}
                  href={item.href}
                  onClick={() => setMobileNavOpen(false)}
                  className="rounded-lg px-3 py-2.5 text-sm font-medium text-slate-700 hover:bg-slate-100 dark:text-slate-200 dark:hover:bg-slate-900"
                >
                  {item.label}
                </a>
              ))}
            </nav>
            <div className="mt-3 flex items-center justify-between border-t border-slate-100 pt-3 sm:hidden dark:border-slate-800">
              <LanguageSwitcher lang={lang} setLang={setLang} />
              <button
                type="button"
                aria-label={theme === 'dark' ? t('themeLight') : t('themeDark')}
                onClick={() => setTheme(theme === 'dark' ? 'light' : 'dark')}
                className="inline-flex h-8 items-center gap-1.5 rounded-lg border border-slate-200 bg-white px-2.5 text-xs font-medium text-slate-700 dark:border-slate-700 dark:bg-slate-900 dark:text-slate-200"
              >
                {theme === 'dark' ? <Sun className="h-3.5 w-3.5" /> : <Moon className="h-3.5 w-3.5" />}
                <span>{theme === 'dark' ? t('themeLight') : t('themeDark')}</span>
              </button>
            </div>
          </div>
        )}
      </header>

      <main>
        {/* SECTION 1: Query-Focused Hero Stage */}
        <section
          id="verify"
          className="relative scroll-mt-16 overflow-hidden border-b border-slate-200/80 bg-white dark:border-slate-800/80 dark:bg-slate-950"
        >
          {/* Subtle architectural grid backdrop */}
          <div
            aria-hidden="true"
            className="pointer-events-none absolute inset-0 bg-[linear-gradient(to_right,rgba(15,23,42,0.035)_1px,transparent_1px),linear-gradient(to_bottom,rgba(15,23,42,0.035)_1px,transparent_1px)] bg-[size:48px_48px] [mask-image:radial-gradient(ellipse_70%_60%_at_50%_0%,#000_60%,transparent_100%)] dark:bg-[linear-gradient(to_right,rgba(148,163,184,0.06)_1px,transparent_1px),linear-gradient(to_bottom,rgba(148,163,184,0.06)_1px,transparent_1px)]"
          />

          <div className="relative mx-auto max-w-[1040px] px-4 pt-11 pb-12 sm:px-6 sm:pt-14 sm:pb-16 lg:px-8">
            {customTpl?.bannerNotice && (
              <div className={`mx-auto mb-6 max-w-3xl rounded-xl border px-4 py-2.5 text-center text-xs font-medium ${accent.banner}`}>
                {customTpl.bannerNotice}
              </div>
            )}

            <div className="mx-auto max-w-3xl text-center">
              <p className={`text-xs font-medium tracking-wide ${accent.kicker}`}>
                {heroTagline}
              </p>

              <h1 className="mt-3 font-display text-[clamp(2rem,3.8vw,3.15rem)] font-bold leading-[1.14] tracking-tight text-slate-950 dark:text-white">
                {heroHeading}
              </h1>

              <p className="mx-auto mt-3.5 max-w-2xl text-balance text-sm leading-relaxed text-slate-600 sm:text-base dark:text-slate-400">
                {heroDescription}
              </p>
            </div>

            {/* Focal Anchor: Prominent Unified Query Console */}
            <div className="mx-auto mt-8 max-w-3xl">
              <form
                onSubmit={(e) => {
                  e.preventDefault();
                  void runVerify(codeInput, true);
                }}
                aria-label={t('publicVerifyTitle')}
              >
                <label htmlFor="public-sn-input" className="sr-only">
                  {lang === 'zh-CN'
                    ? '防伪码或 GS1 Digital Link 链接'
                    : 'Serial Code or GS1 Digital Link URI'}
                </label>

                <div className={`flex flex-col gap-2 rounded-2xl border border-slate-200 bg-white p-2 shadow-[0_10px_36px_rgba(15,23,42,0.06)] transition-all focus-within:ring-4 sm:flex-row sm:items-center dark:border-slate-700/90 dark:bg-slate-900 dark:shadow-none ${accent.focusRing}`}>
                  <div className="relative flex flex-1 items-center">
                    <QrCode
                      className="pointer-events-none ml-3 h-5 w-5 shrink-0 text-slate-400"
                      aria-hidden="true"
                    />
                    <input
                      ref={inputRef}
                      id="public-sn-input"
                      type="text"
                      autoComplete="off"
                      spellCheck={false}
                      value={codeInput}
                      onChange={(e) => {
                        setCodeInput(e.target.value);
                        if (verifyError) setVerifyError(null);
                      }}
                      placeholder={heroPlaceholder}
                      className="h-12 w-full bg-transparent px-3 pr-9 font-mono text-sm text-slate-950 placeholder:font-sans placeholder:text-slate-400 focus:outline-none sm:text-base dark:text-white dark:placeholder:text-slate-500"
                    />
                    {codeInput && (
                      <button
                        type="button"
                        aria-label={lang === 'zh-CN' ? '清空输入' : 'Clear input'}
                        onClick={() => {
                          setCodeInput('');
                          setVerifyError(null);
                          inputRef.current?.focus();
                        }}
                        className="absolute right-2 inline-flex h-7 w-7 items-center justify-center rounded-md text-slate-400 transition-colors hover:bg-slate-100 hover:text-slate-700 dark:hover:bg-slate-800 dark:hover:text-slate-200"
                      >
                        <X className="h-4 w-4" />
                      </button>
                    )}
                  </div>

                  <button
                    type="submit"
                    disabled={verifying}
                    className={`inline-flex h-12 items-center justify-center gap-2 rounded-xl px-6 text-sm font-semibold text-white transition-colors disabled:opacity-50 whitespace-nowrap shrink-0 ${accent.primaryBtn}`}
                  >
                    <Search className="h-4 w-4" aria-hidden="true" />
                    <span>{verifying ? t('loading') : t('verifyNow')}</span>
                  </button>
                </div>

                {verifyError && (
                  <p
                    role="alert"
                    className="mt-2.5 text-center text-xs font-medium text-rose-600 dark:text-rose-400"
                  >
                    {verifyError}
                  </p>
                )}
              </form>

              {/* Quiet Supported Format & Interactive Quick-Sample Rows */}
              <div className="mt-4 space-y-2 text-center text-xs text-slate-500 dark:text-slate-400">
                <div className="flex flex-wrap items-center justify-center gap-x-2 gap-y-1">
                  <span>
                    {lang === 'zh-CN'
                      ? '支持输入：'
                      : lang === 'ja-JP'
                        ? '対応形式：'
                        : 'Accepts:'}
                  </span>
                  <span className="font-mono text-slate-700 dark:text-slate-300">
                    SN-XXXX-XXXX-XXXX-CC
                  </span>
                  <span aria-hidden="true">·</span>
                  <span>GS1 Digital Link</span>
                  <span aria-hidden="true">·</span>
                  <span>
                    {lang === 'zh-CN'
                      ? '历史别名码'
                      : lang === 'ja-JP'
                        ? '旧コード別名'
                        : 'Legacy Alias'}
                  </span>
                </div>

                {sampleEntries.length > 0 && (
                  <div className="flex flex-wrap items-center justify-center gap-x-2.5 gap-y-1">
                    <span className="text-slate-400 dark:text-slate-500">
                      {lang === 'zh-CN' ? '示例查验：' : lang === 'ja-JP' ? '試す：' : 'Try sample:'}
                    </span>
                    {sampleEntries.slice(0, 5).map((sample, idx) => (
                      <React.Fragment key={sample.key}>
                        {idx > 0 && (
                          <span aria-hidden="true" className="text-slate-300 dark:text-slate-700">
                            ·
                          </span>
                        )}
                        <button
                          type="button"
                          disabled={verifying}
                          onClick={() => {
                            setCodeInput(sample.code);
                            void runVerify(sample.code, true);
                          }}
                          className={`font-medium transition-colors hover:underline disabled:opacity-50 whitespace-nowrap ${accent.link}`}
                        >
                          {sampleLabel(sample.key)}
                        </button>
                      </React.Fragment>
                    ))}
                  </div>
                )}
              </div>

              {/* Session Recent Queries Strip */}
              {recentQueries.length > 0 && (
                <div className="mt-3.5 flex flex-wrap items-center justify-center gap-x-3 gap-y-1.5 border-t border-slate-100 pt-3 text-xs text-slate-500 dark:border-slate-800/80 dark:text-slate-400">
                  <span className="inline-flex items-center gap-1 text-slate-400 dark:text-slate-500">
                    <History className="h-3.5 w-3.5" aria-hidden="true" />
                    {lang === 'zh-CN' ? '最近查验：' : lang === 'ja-JP' ? '最近の照合：' : 'Recent:'}
                  </span>
                  {recentQueries.map((entry) => (
                    <button
                      key={entry.code}
                      type="button"
                      onClick={() => {
                        setCodeInput(entry.code);
                        void runVerify(entry.code, true);
                      }}
                      className="font-mono text-slate-700 underline-offset-2 transition-colors hover:text-blue-700 hover:underline dark:text-slate-300 dark:hover:text-blue-400"
                    >
                      {entry.code}
                    </button>
                  ))}
                </div>
              )}
            </div>

            {/* Live Verification Result Panel */}
            <div ref={resultAnchorRef} className="mx-auto mt-8 max-w-4xl">
              {verifying && !verifyResult && (
                <div
                  role="status"
                  className="rounded-xl border border-slate-200 bg-slate-50/80 px-6 py-8 text-center text-sm text-slate-600 dark:border-slate-800 dark:bg-slate-900/60 dark:text-slate-300"
                >
                  {lang === 'zh-CN'
                    ? '正在执行校验位验证与 OpenEPCIS 溯源查验…'
                    : lang === 'ja-JP'
                      ? '暗号検証および OpenEPCIS 履歴を照会しています…'
                      : 'Validating cryptographic check digits and OpenEPCIS ledger…'}
                </div>
              )}

              {verifyResult && (
                <div className="space-y-3">
                  <div className="flex items-center justify-between gap-4">
                    <span className="text-xs font-medium text-slate-500 dark:text-slate-400">
                      {lang === 'zh-CN'
                        ? '实时查验报告'
                        : lang === 'ja-JP'
                          ? 'リアルタイム照合レポート'
                          : 'Live Verification Report'}
                    </span>
                    <button
                      type="button"
                      onClick={() => {
                        setVerifyResult(null);
                        setCodeInput('');
                        setVerifyError(null);
                        inputRef.current?.focus();
                      }}
                      className="inline-flex items-center gap-1.5 text-xs font-medium text-slate-600 transition-colors hover:text-slate-950 dark:text-slate-400 dark:hover:text-white"
                    >
                      <RotateCcw className="h-3.5 w-3.5" aria-hidden="true" />
                      <span>
                        {lang === 'zh-CN'
                          ? '清空并查验下一件'
                          : lang === 'ja-JP'
                            ? 'クリアして次を照合'
                            : 'Clear & Check Another'}
                      </span>
                    </button>
                  </div>
                  <VerifyResultCard result={verifyResult} lang={lang} />
                </div>
              )}
            </div>
          </div>

          {/* Full-Width 4-Column Technical Specification Strip */}
          <div className="border-t border-slate-200/80 bg-slate-50/70 dark:border-slate-800/80 dark:bg-slate-900/40">
            <div className="mx-auto grid max-w-[1280px] grid-cols-2 divide-y divide-slate-200/80 sm:grid-cols-4 sm:divide-x sm:divide-y-0 dark:divide-slate-800/80">
              {trustSpecs.map((spec) => (
                <div key={spec.metric} className="px-5 py-5 sm:px-6 lg:px-8">
                  <div className="font-mono text-lg font-semibold tracking-tight text-slate-950 tabular-nums dark:text-white">
                    {spec.metric}
                  </div>
                  <div className="mt-1 text-xs font-semibold text-slate-800 dark:text-slate-200">
                    {spec.label}
                  </div>
                  <div className="mt-0.5 text-xs text-slate-500 dark:text-slate-400">
                    {spec.sub}
                  </div>
                </div>
              ))}
            </div>
          </div>
        </section>

        {/* SECTION 2: How Verification Works (2-Column Balanced Editorial Section) */}
        {showGuideSection && (
        <section
          id="how-it-works"
          className="scroll-mt-16 mx-auto max-w-[1280px] px-4 py-16 sm:px-6 lg:px-8 lg:py-24"
        >
          <div className="grid grid-cols-1 items-stretch gap-10 lg:grid-cols-12 lg:gap-12">
            {/* Editorial Visual */}
            <div className="lg:col-span-6">
              <div className="relative h-full min-h-[300px] overflow-hidden rounded-2xl border border-slate-200/90 bg-slate-200 dark:border-slate-800 dark:bg-slate-900">
                {!guideImgFailed ? (
                  <img
                    src={verifyLabelGuideImg}
                    alt={
                      lang === 'zh-CN'
                        ? '精密工业产品与外包装防伪二维码标签示例'
                        : 'Precision hardware module and minimalist packaging displaying an anti-counterfeit QR and serial authenticity label'
                    }
                    referrerPolicy="no-referrer"
                    onError={() => setGuideImgFailed(true)}
                    className="h-full w-full object-cover"
                  />
                ) : (
                  <div className="flex h-full min-h-[300px] flex-col items-center justify-center bg-gradient-to-br from-slate-100 to-slate-200 p-8 text-center dark:from-slate-900 dark:to-slate-800">
                    <QrCode className="h-12 w-12 text-slate-400" aria-hidden="true" />
                    <p className="mt-3 text-sm font-medium text-slate-600 dark:text-slate-300">
                      {lang === 'zh-CN' ? '防伪标签与二维码查验示例' : 'Product Security Label Guide'}
                    </p>
                  </div>
                )}
                <div className="absolute inset-x-0 bottom-0 bg-gradient-to-t from-slate-950/85 via-slate-950/45 to-transparent px-6 pt-12 pb-5 text-white">
                  <div className="text-xs font-medium text-slate-200">
                    {lang === 'zh-CN'
                      ? '物理防伪标识 · 一物一码'
                      : lang === 'ja-JP'
                        ? '物理セキュリティラベル・1製品1コード'
                        : 'Physical Label · Unique Serialized Seal'}
                  </div>
                  <p className="mt-1 text-sm text-white/90">
                    {lang === 'zh-CN'
                      ? '每件出厂产品均赋予唯一不可推算防伪码与 GS1 二维码，支持人工输入与扫码双通道核验。'
                      : lang === 'ja-JP'
                        ? '出荷製品ごとに推測不能な固有コードと GS1 QR を付与し、手入力・スキャンの両方で照合できます。'
                        : 'Each unit carries an unpredictable serial and GS1 QR seal verifiable via manual lookup or camera scan.'}
                  </p>
                </div>
              </div>
            </div>

            {/* Right Guide Steps + Verdict Legend */}
            <div className="flex flex-col justify-between lg:col-span-6">
              <div>
                <p className={`text-xs font-medium ${accent.kicker}`}>
                  {lang === 'zh-CN'
                    ? '查验指南 · 三步核验正品'
                    : lang === 'ja-JP'
                      ? '照合ガイド · 3ステップ確認'
                      : 'Verification Guide · Three-Step Lookup'}
                </p>
                <h2 className="mt-2 font-display text-2xl font-bold tracking-tight text-slate-950 sm:text-3xl dark:text-white">
                  {lang === 'zh-CN'
                    ? '清晰透明的真伪核验流程'
                    : lang === 'ja-JP'
                      ? '分かりやすく透明性の高い真贋照合フロー'
                      : 'Fast, Transparent Product Verification'}
                </h2>

                <ol className="mt-7 space-y-6">
                  {guideSteps.map((step) => (
                    <li
                      key={step.num}
                      className="flex gap-4 border-t border-slate-200/80 pt-5 first:border-t-0 first:pt-0 dark:border-slate-800"
                    >
                      <span className={`font-mono text-sm font-semibold tabular-nums ${accent.kicker}`}>
                        {step.num}
                      </span>
                      <div>
                        <h3 className="text-base font-semibold text-slate-950 dark:text-white">
                          {step.title}
                        </h3>
                        <p className="mt-1 text-sm leading-relaxed text-slate-600 dark:text-slate-400">
                          {step.desc}
                        </p>
                      </div>
                    </li>
                  ))}
                </ol>
              </div>

              {/* Clear Verdict Legend */}
              <div className="mt-8 grid grid-cols-1 gap-3 border-t border-slate-200 pt-6 sm:grid-cols-2 dark:border-slate-800">
                {verdictLegend.map((item) => (
                  <div key={item.title} className="flex items-start gap-2.5">
                    <div className="mt-0.5 shrink-0">{item.icon}</div>
                    <div>
                      <div className="text-xs font-semibold text-slate-900 dark:text-slate-100">
                        {item.title}
                      </div>
                      <div className="mt-0.5 text-xs leading-relaxed text-slate-500 dark:text-slate-400">
                        {item.desc}
                      </div>
                    </div>
                  </div>
                ))}
              </div>
            </div>
          </div>
        </section>
        )}

        {/* SECTION 3: Technical Standards & Security Architecture (Asymmetric Bento) */}
        {showStandardsSection && (
        <section
          id="standards"
          className="scroll-mt-16 border-y border-slate-200/80 bg-white py-16 lg:py-24 dark:border-slate-800/80 dark:bg-slate-900/30"
        >
          <div className="mx-auto max-w-[1280px] px-4 sm:px-6 lg:px-8">
            <div className="max-w-2xl">
              <p className={`text-xs font-medium ${accent.kicker}`}>
                {lang === 'zh-CN'
                  ? '技术标准与安全架构'
                  : lang === 'ja-JP'
                    ? '技術基準・セキュリティ設計'
                    : 'Technical Standards & Architecture'}
              </p>
              <h2 className="mt-2 font-display text-2xl font-bold tracking-tight text-slate-950 sm:text-3xl dark:text-white">
                {lang === 'zh-CN'
                  ? '从数学防伪到全链路溯源的企业级保障'
                  : lang === 'ja-JP'
                    ? '暗号防偽から全流通履歴までの一貫した信頼基盤'
                    : 'Built on Open Standards and Cryptographic Integrity'}
              </h2>
            </div>

            <div className="mt-10 grid grid-cols-1 gap-6 lg:grid-cols-12">
              {/* Bento 1 (7 cols): Code Anatomy */}
              <div className="flex flex-col justify-between rounded-2xl border border-slate-200/90 bg-slate-50/70 p-6 sm:p-8 lg:col-span-7 dark:border-slate-800 dark:bg-slate-900">
                <div>
                  <h3 className="font-display text-lg font-semibold text-slate-950 dark:text-white">
                    {lang === 'zh-CN'
                      ? '01. 不可推算加密编码体系与 O(1) 校验拦截'
                      : lang === 'ja-JP'
                        ? '01. 推測不能な暗号コード体系と O(1) 遮断'
                        : '01. Unpredictable Cryptographic Coding & O(1) Gate'}
                  </h3>
                  <p className="mt-2.5 text-sm leading-relaxed text-slate-600 dark:text-slate-400">
                    {lang === 'zh-CN'
                      ? '采用 CSPRNG 密码学随机载荷与 HMAC-SHA256 签名校验位，使用 Crockford Base32 字符集主动剔除 I、L、O、U 易混淆字母。任何伪造枚举码均在查询数据库之前即被数学层直接拦截。'
                      : lang === 'ja-JP'
                        ? 'CSPRNG 乱数ペイロードと HMAC-SHA256 チェックディジットを採用し、誤読しやすい I/L/O/U を除外した Crockford Base32 で符号化。偽造コードは DB 照会前に即時遮断されます。'
                        : 'Every serial combines CSPRNG entropy with HMAC-SHA256 check digits encoded in Crockford Base32 (excluding I, L, O, U). Forged probes are rejected mathematically before touching the database.'}
                  </p>
                </div>

                {/* Clean Monospace Anatomy Diagram */}
                <div className="mt-6 rounded-xl border border-slate-200 bg-white p-4 sm:p-5 dark:border-slate-800 dark:bg-slate-950">
                  <div className="font-mono text-base font-semibold tracking-wider text-slate-950 sm:text-lg tabular-nums dark:text-white">
                    <span className={accent.kicker}>SN</span>
                    <span className="text-slate-400">-</span>
                    <span>9K4M-7Q2X-8R5N</span>
                    <span className="text-slate-400">-</span>
                    <span className="text-emerald-700 dark:text-emerald-400">C7</span>
                  </div>
                  <div className="mt-3 grid grid-cols-3 gap-3 border-t border-slate-100 pt-3 text-xs dark:border-slate-800">
                    <div>
                      <div className={`font-medium ${accent.kicker}`}>
                        {lang === 'zh-CN' ? '码制前缀' : lang === 'ja-JP' ? 'プレフィックス' : 'Scheme Prefix'}
                      </div>
                      <div className="mt-0.5 text-slate-500 dark:text-slate-400">
                        {lang === 'zh-CN' ? '支持多品牌自定义' : lang === 'ja-JP' ? '複数形式に対応' : 'Multi-scheme aware'}
                      </div>
                    </div>
                    <div>
                      <div className="font-medium text-slate-800 dark:text-slate-200">
                        {lang === 'zh-CN' ? '加密随机载荷' : lang === 'ja-JP' ? '暗号乱数部' : 'CSPRNG Payload'}
                      </div>
                      <div className="mt-0.5 text-slate-500 dark:text-slate-400">
                        Crockford Base32
                      </div>
                    </div>
                    <div>
                      <div className="font-medium text-emerald-700 dark:text-emerald-400">
                        {lang === 'zh-CN' ? 'HMAC 双校验位' : lang === 'ja-JP' ? 'HMAC 検証桁' : 'HMAC Checksum'}
                      </div>
                      <div className="mt-0.5 text-slate-500 dark:text-slate-400">
                        {lang === 'zh-CN' ? 'O(1) 防伪造拦截' : lang === 'ja-JP' ? 'O(1) 偽造遮断' : 'O(1) forgery gate'}
                      </div>
                    </div>
                  </div>
                </div>
              </div>

              {/* Bento 2 (5 cols): GeoIP & Risk */}
              <div className="rounded-2xl border border-slate-200/90 bg-slate-50/70 p-6 sm:p-8 lg:col-span-5 dark:border-slate-800 dark:bg-slate-900">
                <h3 className="font-display text-lg font-semibold text-slate-950 dark:text-white">
                  {lang === 'zh-CN'
                    ? '02. 智能地域与设备风控引擎'
                    : lang === 'ja-JP'
                      ? '02. GeoIP 地域・端末リスク検知'
                      : '02. GeoIP & Device Anomaly Engine'}
                </h3>
                <p className="mt-2.5 text-sm leading-relaxed text-slate-600 dark:text-slate-400">
                  {lang === 'zh-CN'
                    ? '实时分析同一防伪码的扫码地理分布与设备指纹。当出现跨地域多点扫描或超过 4 台独立设备查验时自动触发高危预警，并配合单 IP 滑动窗口频控阻断恶意爬取与批量碰撞攻击。'
                    : lang === 'ja-JP'
                      ? '同一コードの地域分布と端末フィンガープリントをリアルタイム解析。複数地域・4端末以上の異常スキャンを検知して警告を発報し、IP レート制限で総当たりを防ぎます。'
                      : 'Continuously correlates GeoIP regions and device hashes per serial. Multi-region scans or 4+ distinct devices trigger immediate high-risk alerts alongside sliding-window IP throttling.'}
                </p>
                <dl className="mt-6 space-y-2.5 border-t border-slate-200/80 pt-5 text-xs dark:border-slate-800">
                  <div className="flex items-center justify-between gap-4">
                    <dt className="text-slate-500 dark:text-slate-400">
                      {lang === 'zh-CN' ? '异地预警阈值' : lang === 'ja-JP' ? '地域異常しきい値' : 'Region Threshold'}
                    </dt>
                    <dd className="font-mono font-semibold text-slate-900 tabular-nums dark:text-slate-100">
                      ≥ 2 Regions
                    </dd>
                  </div>
                  <div className="flex items-center justify-between gap-4">
                    <dt className="text-slate-500 dark:text-slate-400">
                      {lang === 'zh-CN' ? '多设备预警阈值' : lang === 'ja-JP' ? '端末異常しきい値' : 'Device Threshold'}
                    </dt>
                    <dd className="font-mono font-semibold text-slate-900 tabular-nums dark:text-slate-100">
                      ≥ 4 Devices
                    </dd>
                  </div>
                  <div className="flex items-center justify-between gap-4">
                    <dt className="text-slate-500 dark:text-slate-400">
                      {lang === 'zh-CN' ? '单 IP 滑动频控' : lang === 'ja-JP' ? 'IP 頻度制限' : 'IP Rate Quota'}
                    </dt>
                    <dd className="font-mono font-semibold text-slate-900 tabular-nums dark:text-slate-100">
                      30 req / 60s
                    </dd>
                  </div>
                </dl>
              </div>

              {/* Bento 3 (5 cols): OpenEPCIS Traceability */}
              <div className="rounded-2xl border border-slate-200/90 bg-slate-50/70 p-6 sm:p-8 lg:col-span-5 dark:border-slate-800 dark:bg-slate-900">
                <h3 className="font-display text-lg font-semibold text-slate-950 dark:text-white">
                  {lang === 'zh-CN'
                    ? '03. OpenEPCIS 2.0 全链路溯源'
                    : lang === 'ja-JP'
                      ? '03. OpenEPCIS 2.0 流通トレーサビリティ'
                      : '03. OpenEPCIS 2.0 Supply-Chain Provenance'}
                </h3>
                <p className="mt-2.5 text-sm leading-relaxed text-slate-600 dark:text-slate-400">
                  {lang === 'zh-CN'
                    ? '将每一件商品的赋码、包装、出库日期、授权经销商、授权销售区域以及保修政策统一沉淀至可核验的时间轴，助力消费者透明验真、品牌方精准治理渠道串货。'
                    : lang === 'ja-JP'
                      ? '発行・梱包・出荷日・正規代理店・許可地域・保証ポリシーを OpenEPCIS タイムラインとして統合管理し、透明性の高い品質保証を実現します。'
                      : 'Links commissioning, packing, outbound dates, authorized dealers, approved regions, and warranty policies to an auditable event timeline for every serialized product.'}
                </p>
              </div>

              {/* Bento 4 (7 cols): Enterprise Portal & Integrations */}
              <div className="flex flex-col justify-between rounded-2xl border border-slate-200/90 bg-slate-50/70 p-6 sm:p-8 lg:col-span-7 dark:border-slate-800 dark:bg-slate-900">
                <div>
                  <h3 className="font-display text-lg font-semibold text-slate-950 dark:text-white">
                    {lang === 'zh-CN'
                      ? '04. 开放企业生态与独立品牌控制台'
                      : lang === 'ja-JP'
                        ? '04. エンタープライズ連携と専用管理コンソール'
                        : '04. Open Enterprise Integrations & Brand Console'}
                  </h3>
                  <p className="mt-2.5 text-sm leading-relaxed text-slate-600 dark:text-slate-400">
                    {lang === 'zh-CN'
                      ? '内置 GS1 Digital Link 解析器、HMAC-SHA256 签名 Webhook、企业 ERP REST API 与 AI Agent MCP 协议支持。品牌运营与审计团队可通过独立入口登录控制台管理批次、经销商与风控事件。'
                      : lang === 'ja-JP'
                        ? 'GS1 Digital Link リゾルバ、HMAC-SHA256 署名付き Webhook、ERP REST API、MCP プロトコルを標準搭載。ブランド管理者は専用ログインページからコンソールへアクセスできます。'
                        : 'Includes a native GS1 Digital Link resolver, HMAC-SHA256 webhooks, ERP REST APIs, and MCP JSON-RPC 2.0. Brand teams sign in through the dedicated enterprise portal to manage batches and risk.'}
                  </p>
                </div>

                <div className="mt-6 flex flex-wrap items-center justify-between gap-4 border-t border-slate-200/80 pt-5 dark:border-slate-800">
                  <div className="text-xs text-slate-500 dark:text-slate-400">
                    REST API · HMAC Webhooks · GS1 Resolver · MCP 2.0
                  </div>
                  <button
                    type="button"
                    onClick={() => navigateRoute('signin')}
                    className={`inline-flex items-center gap-1.5 text-sm font-semibold transition-colors hover:underline whitespace-nowrap shrink-0 ${accent.link}`}
                  >
                    <span>
                      {lang === 'zh-CN'
                        ? '进入企业管理登录页'
                        : lang === 'ja-JP'
                          ? '企業管理ログインへ'
                          : 'Go to Enterprise Sign In'}
                    </span>
                    <ArrowRight className="h-4 w-4" aria-hidden="true" />
                  </button>
                </div>
              </div>
            </div>
          </div>
        </section>
        )}

        {/* SECTION 4: Frequently Asked Questions */}
        {showFaqSection && (
        <section
          id="faq"
          className="scroll-mt-16 mx-auto max-w-[1280px] px-4 py-16 sm:px-6 lg:px-8 lg:py-24"
        >
          <div className="grid grid-cols-1 gap-10 lg:grid-cols-12 lg:gap-12">
            <div className="lg:col-span-4">
              <p className={`text-xs font-medium ${accent.kicker}`}>
                {lang === 'zh-CN' ? '常见问题' : lang === 'ja-JP' ? 'よくある質問' : 'FAQ'}
              </p>
              <h2 className="mt-2 font-display text-2xl font-bold tracking-tight text-slate-950 sm:text-3xl dark:text-white">
                {lang === 'zh-CN'
                  ? '查验说明与帮助'
                  : lang === 'ja-JP'
                    ? '照合に関するご案内'
                    : 'Verification Help & Answers'}
              </h2>
              <p className="mt-3 text-sm leading-relaxed text-slate-600 dark:text-slate-400">
                {isCustomPortal
                  ? lang === 'zh-CN'
                    ? `关于 ${portalContext?.orgName || brandTitle} 产品正品查验与售后支持的常见疑问解答。`
                    : `Common questions about ${portalContext?.orgName || brandTitle} product authenticity and support.`
                  : lang === 'zh-CN'
                    ? '关于防伪码状态解读、扫码记录及企业管理入口的常见疑问解答。'
                    : lang === 'ja-JP'
                      ? '判定結果の見方、スキャン履歴、企業管理ログインに関する主なご質問です。'
                      : 'Common questions about verification verdicts, scan records, and enterprise access.'}
              </p>
            </div>

            <div className="divide-y divide-slate-200 border-y border-slate-200 lg:col-span-8 dark:divide-slate-800 dark:border-slate-800">
              {activeFaqItems.map((item, idx) => {
                const isOpen = openFaqIndex === idx;
                return (
                  <div key={item.q}>
                    <button
                      type="button"
                      aria-expanded={isOpen}
                      onClick={() => setOpenFaqIndex(isOpen ? null : idx)}
                      className="flex w-full items-center justify-between gap-4 py-5 text-left transition-colors hover:opacity-80"
                    >
                      <span className="text-sm font-semibold text-slate-900 sm:text-base dark:text-slate-100">
                        {item.q}
                      </span>
                      <ChevronDown
                        className={`h-4 w-4 shrink-0 text-slate-400 transition-transform duration-200 ${
                          isOpen ? `rotate-180 ${accent.icon}` : ''
                        }`}
                        aria-hidden="true"
                      />
                    </button>
                    {isOpen && (
                      <div className="pb-5 text-sm leading-relaxed text-slate-600 dark:text-slate-400">
                        {item.a}
                      </div>
                    )}
                  </div>
                );
              })}
            </div>
          </div>
        </section>
        )}
      </main>

      {/* SECTION 5: Quiet Professional Footer */}
      <footer className="border-t border-slate-200/80 bg-white dark:border-slate-800/80 dark:bg-slate-950">
        <div className="mx-auto max-w-[1280px] px-4 py-12 sm:px-6 lg:px-8">
          <div className="grid grid-cols-1 gap-8 md:grid-cols-12">
            <div className="md:col-span-5">
              <div className="flex items-center gap-2.5">
                {customTpl?.logoUrl && !logoFailed ? (
                  <img
                    src={customTpl.logoUrl}
                    alt={brandTitle}
                    referrerPolicy="no-referrer"
                    onError={() => setLogoFailed(true)}
                    className="h-5 w-5 rounded object-contain"
                  />
                ) : (
                  <ShieldCheck className={`h-5 w-5 ${accent.icon}`} aria-hidden="true" />
                )}
                <span className="font-display text-base font-bold tracking-tight text-slate-950 dark:text-white">
                  {brandTitle}
                </span>
              </div>
              <p className="mt-3 max-w-sm text-xs leading-relaxed text-slate-500 dark:text-slate-400">
                {customTpl?.tagline || t('appSubtitle')}
              </p>

              {isCustomPortal && (customTpl?.supportEmail || customTpl?.supportPhone || customTpl?.officialWebsite) && (
                <div className="mt-4 space-y-1.5 text-xs text-slate-600 dark:text-slate-400">
                  {customTpl.supportPhone && (
                    <div className="flex items-center gap-2">
                      <Phone className="h-3.5 w-3.5 text-slate-400" aria-hidden="true" />
                      <span>{customTpl.supportPhone}</span>
                    </div>
                  )}
                  {customTpl.supportEmail && (
                    <div className="flex items-center gap-2">
                      <Mail className="h-3.5 w-3.5 text-slate-400" aria-hidden="true" />
                      <span>{customTpl.supportEmail}</span>
                    </div>
                  )}
                  {customTpl.officialWebsite && (
                    <div className="flex items-center gap-2">
                      <ExternalLink className="h-3.5 w-3.5 text-slate-400" aria-hidden="true" />
                      <a
                        href={customTpl.officialWebsite}
                        target="_blank"
                        rel="noopener noreferrer"
                        className={`font-medium hover:underline ${accent.link}`}
                      >
                        {customTpl.officialWebsite.replace(/^https?:\/\//, '')}
                      </a>
                    </div>
                  )}
                </div>
              )}
            </div>

            <div className="md:col-span-4">
              <div className="text-xs font-semibold text-slate-900 dark:text-slate-100">
                {lang === 'zh-CN' ? '公共服务导航' : lang === 'ja-JP' ? 'サービス案内' : 'Public Services'}
              </div>
              <ul className="mt-3 space-y-2 text-xs text-slate-600 dark:text-slate-400">
                {navLinks.map((item) => (
                  <li key={item.href}>
                    <a
                      href={item.href}
                      className="transition-colors hover:text-slate-950 dark:hover:text-white"
                    >
                      {item.label}
                    </a>
                  </li>
                ))}
              </ul>
            </div>

            <div className="md:col-span-3">
              <div className="text-xs font-semibold text-slate-900 dark:text-slate-100">
                {isCustomPortal
                  ? lang === 'zh-CN'
                    ? '品牌管理入口'
                    : 'Brand Portal'
                  : lang === 'zh-CN'
                    ? '企业管理入口'
                    : lang === 'ja-JP'
                      ? '企業ポータル'
                      : 'Enterprise Portal'}
              </div>
              <p className="mt-3 text-xs leading-relaxed text-slate-500 dark:text-slate-400">
                {isCustomPortal
                  ? lang === 'zh-CN'
                    ? `${portalContext?.orgName || brandTitle} 授权管理人员可进入独立登录页管理防伪批次、授权渠道与风控预警。`
                    : `Authorized ${portalContext?.orgName || brandTitle} administrators can sign in to manage batches and risk alerts.`
                  : lang === 'zh-CN'
                    ? '品牌方与授权管理员可进入独立登录页管理码库、渠道与风控预警。'
                    : lang === 'ja-JP'
                      ? 'ブランド担当者は専用ログイン画面からコード発行・リスク管理を行えます。'
                      : 'Brand teams and auditors can sign in separately to manage codes, channels, and risk alerts.'}
              </p>
              <button
                type="button"
                onClick={() => navigateRoute('signin')}
                className={`mt-3 inline-flex items-center gap-1.5 text-xs font-semibold transition-colors hover:underline ${accent.link}`}
              >
                <LogIn className="h-3.5 w-3.5" aria-hidden="true" />
                <span>{signInCtaLabel}</span>
              </button>
            </div>
          </div>

          <div className="mt-10 flex flex-wrap items-center justify-between gap-4 border-t border-slate-100 pt-6 text-xs text-slate-500 dark:border-slate-800/80 dark:text-slate-400">
            <span>
              {customTpl?.footerCopyright ||
                `© ${new Date().getFullYear()} ${brandTitle} · GS1 Digital Link · OpenEPCIS 2.0`}
            </span>
            <LanguageSwitcher lang={lang} setLang={setLang} />
          </div>
        </div>
      </footer>
    </div>
  );
}
