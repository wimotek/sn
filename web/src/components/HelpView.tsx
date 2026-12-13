import React, { useMemo, useState } from 'react';
import {
  ArrowRight,
  BookOpen,
  Boxes,
  Building2,
  CheckCircle2,
  KeyRound,
  Layers,
  Lock,
  QrCode,
  Search,
  Server,
  ShieldAlert,
  ShieldCheck,
  Users,
  Webhook,
} from 'lucide-react';
import type { Language, UserAccount } from '../core/types';

type SectionId = 'roles' | 'workflow' | 'schemes' | 'verify' | 'integrations' | 'ops';

interface HelpSectionMeta {
  id: SectionId;
  zh: string;
  en: string;
  ja: string;
  keywords: string;
  icon: React.ReactNode;
}

const SECTIONS: HelpSectionMeta[] = [
  {
    id: 'roles',
    zh: '权限隔离与组织流程',
    en: 'Roles & Org Isolation',
    ja: '権限分離と組織フロー',
    keywords: 'super admin 超级管理员 组织管理员 个人账号 配额 用户分组 邀请 经销商 隔离 rbac quota org',
    icon: <Users className="h-4 w-4 shrink-0" />,
  },
  {
    id: 'workflow',
    zh: '四层模型与业务流程',
    en: '4-Layer Trace Workflow',
    ja: '4層モデルと業務フロー',
    keywords: 'sku 批次 生码 激活 发货 epcis 履历 经销 质保 扫码 流程 master data batch serial',
    icon: <QrCode className="h-4 w-4 shrink-0" />,
  },
  {
    id: 'schemes',
    zh: '码制管理与编码规范',
    en: 'Code Schemes & Formats',
    ja: 'コード形式・仕様',
    keywords: '码制 归属 四桶 前缀 校验位 crockford gs1 digital link 停用 删除 scheme prefix',
    icon: <Layers className="h-4 w-4 shrink-0" />,
  },
  {
    id: 'verify',
    zh: '六态验真与风控机制',
    en: 'Verification & Risk Rules',
    ja: '6状態判定とリスク制御',
    keywords: '首次正品 重复扫码 未激活 伪造 作废 频控 风控 预警 地域 设备 rate limit forged alert',
    icon: <ShieldAlert className="h-4 w-4 shrink-0" />,
  },
  {
    id: 'integrations',
    zh: 'API / Webhook / MCP / SSO',
    en: 'API / Webhook / MCP / SSO',
    ja: 'API / Webhook / MCP / SSO',
    keywords: 'api key erp webhook hmac sha256 mcp agent oidc sso wimotek 集成',
    icon: <Webhook className="h-4 w-4 shrink-0" />,
  },
  {
    id: 'ops',
    zh: '部署、性能与安全运维',
    en: 'Deployment, Perf & Security',
    ja: 'デプロイ・性能・セキュリティ',
    keywords: 'sqlite wal mysql redis sql cache 备份 审计 日志 安全 docker 部署 索引 backup audit',
    icon: <Server className="h-4 w-4 shrink-0" />,
  },
];

export function HelpView({
  lang,
  currentUser,
  onNavigate,
}: {
  lang: Language;
  currentUser: UserAccount;
  onNavigate?: (key: string) => void;
}) {
  const [activeTab, setActiveTab] = useState<SectionId>('roles');
  const [query, setQuery] = useState('');

  const L = (zh: string, en: string, ja: string) =>
    lang === 'zh-CN' ? zh : lang === 'ja-JP' ? ja : en;

  const isSuperAdmin =
    currentUser.role === 'super_admin' || (currentUser.permissions as string[]).includes('*');
  const isPersonalNoOrg = !isSuperAdmin && !currentUser.orgId;

  const filteredSections = useMemo(() => {
    const q = query.trim().toLowerCase();
    if (!q) return SECTIONS;
    return SECTIONS.filter(
      (s) =>
        s.zh.toLowerCase().includes(q) ||
        s.en.toLowerCase().includes(q) ||
        s.ja.toLowerCase().includes(q) ||
        s.keywords.toLowerCase().includes(q)
    );
  }, [query]);

  const effectiveTab: SectionId = filteredSections.some((s) => s.id === activeTab)
    ? activeTab
    : filteredSections[0]?.id ?? 'roles';

  const roleRows = [
    {
      role: L('超级管理员 (super_admin)', 'Super Admin (super_admin)', '特権管理者 (super_admin)'),
      scope: L('全平台（跨所有组织）', 'Platform-wide (all organizations)', 'プラットフォーム全体'),
      users: L('全部用户、组织、角色与权限', 'All users, orgs, roles & permissions', '全ユーザー・組織・権限'),
      quota: L('独享：分组配额与个人额度覆盖', 'Exclusive: group quotas & overrides', '専有：グループ枠・個別上限'),
      dealers: L('全平台经销商（可指定所属组织）', 'All dealers (assignable to any org)', '全組織の代理店'),
      platform: L('系统设置、API/MCP、审计任务', 'System settings, API/MCP, audit/cron', 'システム設定・API/MCP・監査'),
    },
    {
      role: L('组织管理员 (Org Admin)', 'Org Admin', '組織管理者'),
      scope: L('严格限定本组织内', 'Strictly within own organization', '自組織内に厳格制限'),
      users: L('本组织成员、邀请链接、角色授权（不超过自身权限）', 'Own-org users, invites & roles (within own perms)', '自組織メンバー・招待・ロール'),
      quota: L('无权修改（仅查看自身额度）', 'Read-only (no group/quota changes)', '変更不可（閲覧のみ）'),
      dealers: L('仅管理本组织经销商', 'Own-organization dealers only', '自組織の代理店のみ管理'),
      platform: L('无权访问系统设置/集成/任务', 'No system settings/integrations/tasks', 'システム設定・連携は不可'),
    },
    {
      role: L('组织普通成员 / 审计员', 'Org Member / Auditor', '組織メンバー・監査者'),
      scope: L('本组织只读或业务授权范围', 'Own-org read or granted workflow scope', '自組織の付与権限範囲'),
      users: L('仅可见本组织基础列表（若有读权）', 'Own-org read only (if granted)', '閲覧のみ（権限付与時）'),
      quota: L('无权访问', 'No access', 'アクセス不可'),
      dealers: L('仅查看本组织经销商与出库记录', 'View own-org dealers only', '自組織代理店の閲覧のみ'),
      platform: L('按角色精确授予（如审计只读）', 'Per-permission grant only', '付与権限のみ'),
    },
    {
      role: L('个人账号（未加入组织）', 'Personal Account (No Org)', '個人アカウント（未所属）'),
      scope: L('仅限个人名下码与专属码制', 'Own personal codes & schemes only', '個人コード・専用形式のみ'),
      users: L('隐藏「组织与用户」，展示「创建/加入组织」', 'Hides Orgs & Users; shows Create/Join Org', '「組織・ユーザー」非表示、「組織作成・参加」表示'),
      quota: L('受默认个人配额约束，无权配置', 'Default personal quota; read-only', '既定枠のみ・設定不可'),
      dealers: L('无法查看或管理企业经销商', 'Cannot view or manage org dealers', '代理店管理不可'),
      platform: L('不可访问系统配置与集成控制台', 'No platform settings or integrations', 'システム設定不可'),
    },
  ];

  const flowSteps = [
    {
      step: '01',
      title: L('组织建制或个人起步', 'Organization Setup or Personal Start', '組織構築または個人開始'),
      desc: L(
        '新注册个人账号可直接使用个人防伪码；需要团队协作、分销体系或角色分工时，通过左侧「创建 / 加入组织」一键创建组织（自动成为组织管理员）或输入邀请链接加入。',
        'Newly registered personal accounts can start immediately; when ready for team roles and dealer tracking, use "Create / Join Org" to create an org (auto Org Admin) or accept an invite link.',
        '新規個人アカウントはそのまま利用開始でき、チーム運用が必要になったら「組織を作成・参加」から組織作成（自動で組織管理者）または招待参加を行います。'
      ),
      target: isPersonalNoOrg ? 'org-setup' : 'users',
      cta: isPersonalNoOrg
        ? L('去创建 / 加入组织', 'Go to Create / Join Org', '組織作成・参加へ')
        : L('管理组织与成员', 'Manage Org & Users', '組織・メンバー管理'),
    },
    {
      step: '02',
      title: L('维护主数据与码制', 'Configure Master Data & Code Schemes', 'マスタ・コード形式を設定'),
      desc: L(
        '在「主数据管理」录入 SKU（含 GTIN-14）、本组织经销商与质保政策；在顶层菜单「码制管理」选用系统公共码制或创建组织/个人专属码制。',
        'Register SKUs (with GTIN-14), own-organization dealers, and warranty policies in Master Data; pick or create code schemes in the top-level Code Schemes view.',
        '「マスタ管理」でSKU・自組織代理店・保証ポリシーを登録し、トップメニュー「コード形式管理」でコード形式を選択・作成します。'
      ),
      target: 'masterdata',
      cta: L('前往主数据管理', 'Open Master Data', 'マスタ管理を開く'),
    },
    {
      step: '03',
      title: L('加密生码与出库激活', 'Generate Codes & Activate Outbound', '暗号コード発行・出荷有効化'),
      desc: L(
        '在「生码与溯源」选择 SKU、码制与数量批量生成带 Crockford Base32 校验位的防伪码，支持 CSV 导出、批次激活与批量绑定经销商及 OpenEPCIS 物流事件。',
        'Generate Crockford Base32 check-digit codes per SKU and scheme in Codes & EPCIS, then export CSV, activate batches, assign own-org dealers, and append OpenEPCIS events.',
        '「コード・履歴」でチェックディジット付き暗号コードを一括発行し、CSV出力・出荷有効化・代理店割当・OpenEPCIS履歴追記を行います。'
      ),
      target: 'codes',
      cta: L('前往生码与溯源', 'Open Codes & EPCIS', 'コード・履歴を開く'),
    },
    {
      step: '04',
      title: L('公众验真与风控处置', 'Public Verification & Risk Response', '公開照合とリスク対処'),
      desc: L(
        '消费者扫描 GS1 Digital Link 二维码即可实时验真并查看供应链履历；同码出现 >= 2 地域或 >= 4 设备时自动触发高危预警，支持在「风控预警」一键处置或作废召回。',
        'Consumers scan GS1 Digital Link QR codes for instant verification and provenance. >= 2 regions or >= 4 devices automatically raise High-Risk Alerts for triage or revocation.',
        '消費者がGS1 QRをスキャンすると即時真贋判定され、2地域以上または4端末以上で高リスク警告を自動発報します。'
      ),
      target: 'risk',
      cta: L('查看风控预警', 'Open Risk Alerts', 'リスク警告を見る'),
    },
  ];

  const verifyStates = [
    {
      code: 'FIRST_GENUINE',
      tone: 'border-emerald-200 bg-emerald-50/70 text-emerald-800 dark:border-emerald-900/60 dark:bg-emerald-950/30 dark:text-emerald-300',
      label: L('首次正品验证通过', 'First Authentic Verification', '初回正規品'),
      detail: L('校验位与服务端台账完全一致，且为首次有效查验；可同步触发质保起算。', 'Check digits and ledger match on first consumer scan; starts first-scan warranty if configured.', 'チェックディジットと公式台帳が一致した初回照合。'),
    },
    {
      code: 'REPEAT_SCAN',
      tone: 'border-amber-200 bg-amber-50/70 text-amber-800 dark:border-amber-900/60 dark:bg-amber-950/30 dark:text-amber-300',
      label: L('重复扫码提醒', 'Repeat Scan Notice', '重複スキャン'),
      detail: L('该码已被查验过，页面向消费者透明展示首次扫码时间、地域与累计次数以防范复刻码。', 'Previously verified code; displays first-scan timestamp, region, and total count transparently.', '過去に照合済み。初回日時・地域・回数を明示します。'),
    },
    {
      code: 'UNACTIVATED',
      tone: 'border-slate-200 bg-slate-50 text-slate-700 dark:border-slate-700 dark:bg-slate-800/50 dark:text-slate-300',
      label: L('未激活防伪码', 'Unactivated Code', '未有効化'),
      detail: L('编码存在于码库但批次尚未出库激活，防止未出厂标签提前流通。', 'Valid ledger code not yet activated for outbound distribution.', '台帳に存在しますが出荷有効化前のコードです。'),
    },
    {
      code: 'FORGED',
      tone: 'border-rose-200 bg-rose-50/70 text-rose-800 dark:border-rose-900/60 dark:bg-rose-950/30 dark:text-rose-300',
      label: L('伪造码 O(1) 拦截', 'Forged Code O(1) Block', '偽造コード遮断'),
      detail: L('未通过 Crockford Base32 加密校验位校验或查无此码，优先在 O(1) 层拦截，保护数据库。', 'Rejected at O(1) check-digit layer before hitting database storage, or absent from ledger.', 'チェックディジット不一致または未登録コードを即時遮断。'),
    },
    {
      code: 'REVOKED',
      tone: 'border-rose-200 bg-rose-50/70 text-rose-800 dark:border-rose-900/60 dark:bg-rose-950/30 dark:text-rose-300',
      label: L('已作废 / 召回', 'Revoked / Recalled', '失効・回収済'),
      detail: L('品牌方已行政作废或召回该码，查验页明确警示消费者切勿使用。', 'Administratively voided or recalled by the brand.', 'ブランド側で失効・回収指定されたコード。'),
    },
    {
      code: 'RATE_LIMITED',
      tone: 'border-indigo-200 bg-indigo-50/70 text-indigo-800 dark:border-indigo-900/60 dark:bg-indigo-950/30 dark:text-indigo-300',
      label: L('IP 频控拦截', 'IP Rate Limit Blocked', 'IP頻度制限'),
      detail: L('单 IP 滑动窗口超过 30 次 / 60 秒自动拒绝，抵御暴力撞库与爬虫枚举。', 'Single IP exceeding 30 requests / 60s sliding window is automatically blocked.', '同一IPが60秒あたり30回を超過した場合に自動遮断。'),
    },
  ];

  return (
    <div className="space-y-6">
      {/* Header & Search */}
      <div className="rounded-xl border border-slate-200 bg-white p-5 shadow-xs dark:border-slate-800 dark:bg-slate-900">
        <div className="flex flex-col gap-4 md:flex-row md:items-center md:justify-between">
          <div>
            <div className="inline-flex items-center gap-1.5 text-xs font-semibold text-blue-700 dark:text-blue-400">
              <BookOpen className="h-3.5 w-3.5" />
              {L('平台帮助中心与运维手册', 'Platform Help Center & Operations Guide', 'プラットフォームヘルプ・運用ガイド')}
            </div>
            <h1 className="mt-1 text-xl font-bold tracking-tight text-slate-900 dark:text-slate-100">
              {L('SN 防伪溯源平台使用指南', 'SN Anti-Counterfeit & Traceability Handbook', 'SN 真贋判定・トレーサビリティ運用ハンドブック')}
            </h1>
            <p className="mt-1 text-xs leading-relaxed text-slate-500 dark:text-slate-400">
              {L(
                '系统梳理角色权限隔离边界、组织建制流程、四层防伪模型、码制规范、风控策略与生产部署最佳实践。完整离线文档同步保存在仓库 docs/HELP.md。',
                'Complete guide to role/organization isolation, onboarding, 4-layer traceability, code schemes, risk controls, integrations, and production deployment. Offline Markdown copy is bundled at docs/HELP.md.',
                '権限分離・組織参加・4層モデル・コード形式・リスク検知・外部連携・本番運用を体系的にまとめています（オフライン版は docs/HELP.md に同梱）。'
              )}
            </p>
          </div>
          <div className="relative w-full md:w-72 shrink-0">
            <Search className="pointer-events-none absolute left-3 top-1/2 h-4 w-4 -translate-y-1/2 text-slate-400" />
            <input
              type="search"
              value={query}
              onChange={(e) => setQuery(e.target.value)}
              placeholder={L('搜索主题（如 配额、经销商、码制、风控）', 'Search topics (quota, dealer, scheme...)', 'トピック検索（権限、代理店、形式...）')}
              className="w-full rounded-lg border border-slate-200 bg-slate-50 py-2 pl-9 pr-3 text-xs text-slate-900 placeholder:text-slate-400 focus:border-blue-500 focus:bg-white focus:outline-none dark:border-slate-700 dark:bg-slate-950 dark:text-slate-100"
            />
          </div>
        </div>

        {/* Section Tabs */}
        <div className="mt-4 flex flex-wrap gap-1.5 border-t border-slate-100 pt-4 dark:border-slate-800">
          {filteredSections.map((sec) => {
            const active = effectiveTab === sec.id;
            return (
              <button
                key={sec.id}
                type="button"
                onClick={() => setActiveTab(sec.id)}
                className={`inline-flex items-center gap-1.5 rounded-lg px-3 py-1.5 text-xs font-medium transition-colors ${
                  active
                    ? 'bg-blue-700 text-white dark:bg-blue-600'
                    : 'bg-slate-100 text-slate-700 hover:bg-slate-200 dark:bg-slate-800 dark:text-slate-300 dark:hover:bg-slate-700'
                }`}
              >
                {sec.icon}
                {L(sec.zh, sec.en, sec.ja)}
              </button>
            );
          })}
          {filteredSections.length === 0 && (
            <div className="text-xs text-slate-500 dark:text-slate-400">
              {L('未找到匹配的帮助章节，请尝试其他关键词。', 'No matching help topics. Try another keyword.', '一致するトピックが見つかりません。')}
            </div>
          )}
        </div>
      </div>

      {/* Section 1: Roles & Org Isolation */}
      {effectiveTab === 'roles' && (
        <div className="space-y-5">
          <div className="rounded-xl border border-slate-200 bg-white p-5 shadow-xs dark:border-slate-800 dark:bg-slate-900">
            <h2 className="flex items-center gap-2 text-base font-bold text-slate-900 dark:text-slate-100">
              <Lock className="h-4 w-4 text-blue-700 dark:text-blue-400" />
              {L('角色权限与组织隔离矩阵', 'Role Permission & Organization Isolation Matrix', 'ロール権限・組織分離マトリクス')}
            </h2>
            <p className="mt-1 text-xs text-slate-500 dark:text-slate-400">
              {L(
                '前后端双重校验：侧边栏菜单严格按角色与组织归属动态裁剪，同时所有 API 路由在服务端强制执行权限与组织边界检查。',
                'Enforced in both UI and backend APIs: sidebar navigation adapts to role and organization membership, while every API endpoint validates permissions and tenant boundaries server-side.',
                'UIとAPIの両方で厳格に制御され、ロール・組織境界を超える操作はサーバー側で即座に拒否されます。'
              )}
            </p>

            <div className="mt-4 overflow-x-auto rounded-lg border border-slate-200 dark:border-slate-800">
              <table className="w-full text-left text-xs">
                <thead>
                  <tr className="border-b border-slate-200 bg-slate-50 text-slate-600 dark:border-slate-800 dark:bg-slate-950/60 dark:text-slate-400">
                    <th className="px-4 py-2.5 font-semibold">{L('角色身份', 'Role', 'ロール')}</th>
                    <th className="px-3 py-2.5 font-semibold">{L('数据范围', 'Scope', 'データ範囲')}</th>
                    <th className="px-3 py-2.5 font-semibold">{L('用户与角色管理', 'Users & Roles', 'ユーザー・ロール')}</th>
                    <th className="px-3 py-2.5 font-semibold">{L('用户分组配额', 'Group Quotas', 'グループ配分枠')}</th>
                    <th className="px-3 py-2.5 font-semibold">{L('经销商管理', 'Dealers', '代理店管理')}</th>
                    <th className="px-4 py-2.5 font-semibold">{L('系统与集成', 'Platform & API', 'システム・連携')}</th>
                  </tr>
                </thead>
                <tbody className="divide-y divide-slate-100 dark:divide-slate-800">
                  {roleRows.map((row) => (
                    <tr key={row.role} className="align-top text-slate-700 dark:text-slate-300">
                      <td className="px-4 py-3 font-semibold text-slate-900 dark:text-slate-100 whitespace-nowrap">
                        {row.role}
                      </td>
                      <td className="px-3 py-3">{row.scope}</td>
                      <td className="px-3 py-3">{row.users}</td>
                      <td className="px-3 py-3">{row.quota}</td>
                      <td className="px-3 py-3">{row.dealers}</td>
                      <td className="px-4 py-3">{row.platform}</td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          </div>

          <div className="grid grid-cols-1 gap-4 md:grid-cols-3">
            <div className="rounded-xl border border-slate-200 bg-white p-4 dark:border-slate-800 dark:bg-slate-900">
              <div className="flex items-center gap-2 text-xs font-bold text-slate-900 dark:text-slate-100">
                <ShieldCheck className="h-4 w-4 text-blue-600 dark:text-blue-400" />
                {L('分组配额仅超管可配', 'Quotas: Super Admin Only', 'グループ配分枠：特権管理者専有')}
              </div>
              <p className="mt-2 text-xs leading-relaxed text-slate-600 dark:text-slate-400">
                {L(
                  '用户分组（user_groups）与个人码额度覆盖（quotaOverride）仅超级管理员可查看和修改，组织管理员及个人账号均无法越权调整配额。',
                  'Only Super Admins can view or modify user quota groups and per-user quota overrides. Non-super-admin requests are rejected with HTTP 403.',
                  'ユーザーグループ枠および個別上限設定は特権管理者のみが操作可能です。'
                )}
              </p>
            </div>

            <div className="rounded-xl border border-slate-200 bg-white p-4 dark:border-slate-800 dark:bg-slate-900">
              <div className="flex items-center gap-2 text-xs font-bold text-slate-900 dark:text-slate-100">
                <Building2 className="h-4 w-4 text-emerald-600 dark:text-emerald-400" />
                {L('个人账号先建组织再管团队', 'Personal -> Create Org First', '個人アカウントは先に組織を作成')}
              </div>
              <p className="mt-2 text-xs leading-relaxed text-slate-600 dark:text-slate-400">
                {L(
                  '未加入组织的个人账号不显示「组织与用户」菜单，而是通过「创建 / 加入组织」创建自己的组织（自动升级为组织管理员）或使用邀请链接加入现有组织。',
                  'Personal accounts without an org do not see "Orgs & Users". They use "Create / Join Org" to establish an organization (auto Org Admin) or join via an invite link.',
                  '組織未所属の個人アカウントには「組織・ユーザー」を表示せず、「組織を作成・参加」画面から開始します。'
                )}
              </p>
            </div>

            <div className="rounded-xl border border-slate-200 bg-white p-4 dark:border-slate-800 dark:bg-slate-900">
              <div className="flex items-center gap-2 text-xs font-bold text-slate-900 dark:text-slate-100">
                <KeyRound className="h-4 w-4 text-amber-600 dark:text-amber-400" />
                {L('防提权与跨组织经销商隔离', 'No Escalation & Dealer Scoping', '権限昇格防止と代理店分離')}
              </div>
              <p className="mt-2 text-xs leading-relaxed text-slate-600 dark:text-slate-400">
                {L(
                  '组织管理员只能授予自己已持有的权限，且只能查看、维护和出库绑定本组织的经销商，彻底杜绝跨组织串货与越权操作。',
                  'Org Admins can only grant permissions they already hold, and can only list, edit, or bind dealers belonging to their own organization.',
                  '組織管理者は自身が保持する権限のみ付与可能で、代理店も自組織所属分のみ閲覧・更新・出荷割当できます。'
                )}
              </p>
            </div>
          </div>
        </div>
      )}

      {/* Section 2: 4-Layer Workflow */}
      {effectiveTab === 'workflow' && (
        <div className="space-y-4">
          <div className="rounded-xl border border-slate-200 bg-white p-5 shadow-xs dark:border-slate-800 dark:bg-slate-900">
            <h2 className="text-base font-bold text-slate-900 dark:text-slate-100">
              {L('标准业务主流程（四层防伪模型）', 'Standard End-to-End Business Flow (4-Layer Model)', '標準業務フロー（4層防偽モデル）')}
            </h2>
            <p className="mt-1 text-xs text-slate-500 dark:text-slate-400">
              {L(
                '数据严格遵循 SKU（产品主档） → Batch（生产批次） → Serial Code（一物一码） → OpenEPCIS（供应链事件流）四层结构，避免冗余和串批。',
                'Data follows four clean layers: SKU (product master) -> Batch (production lot) -> Serial Code (item-level identity) -> OpenEPCIS (supply-chain event ledger).',
                'SKU → 生産ロット → 個体コード → OpenEPCISイベントの4層で一貫管理します。'
              )}
            </p>

            <div className="mt-5 grid grid-cols-1 gap-4 md:grid-cols-2">
              {flowSteps.map((s) => (
                <div
                  key={s.step}
                  className="flex flex-col justify-between rounded-xl border border-slate-200 bg-slate-50/70 p-4 dark:border-slate-800 dark:bg-slate-950/40"
                >
                  <div>
                    <div className="flex items-center gap-2">
                      <span className="inline-flex h-6 w-6 items-center justify-center rounded-md bg-blue-700 font-mono text-xs font-bold text-white">
                        {s.step}
                      </span>
                      <h3 className="text-sm font-bold text-slate-900 dark:text-slate-100">{s.title}</h3>
                    </div>
                    <p className="mt-2 text-xs leading-relaxed text-slate-600 dark:text-slate-400">{s.desc}</p>
                  </div>
                  {onNavigate && (
                    <button
                      type="button"
                      onClick={() => onNavigate(s.target)}
                      className="mt-3 inline-flex items-center gap-1 self-start text-xs font-semibold text-blue-700 hover:text-blue-800 dark:text-blue-400 dark:hover:text-blue-300"
                    >
                      {s.cta}
                      <ArrowRight className="h-3.5 w-3.5" />
                    </button>
                  )}
                </div>
              ))}
            </div>
          </div>

          <div className="rounded-xl border border-slate-200 bg-white p-5 shadow-xs dark:border-slate-800 dark:bg-slate-900">
            <h3 className="flex items-center gap-2 text-sm font-bold text-slate-900 dark:text-slate-100">
              <Boxes className="h-4 w-4 text-blue-700 dark:text-blue-400" />
              {L('主数据治理要点（防误删与变更审计）', 'Master Data Governance (Protection & Audit)', 'マスタデータガバナンス')}
            </h3>
            <ul className="mt-3 space-y-2 text-xs leading-relaxed text-slate-600 dark:text-slate-400">
              <li className="flex items-start gap-2">
                <CheckCircle2 className="mt-0.5 h-3.5 w-3.5 shrink-0 text-emerald-600" />
                <span>
                  {L(
                    '主数据支持「停用 / 恢复」而非破坏性硬删除，确保历史已印制的防伪码与 EPCIS 履历始终可追溯。',
                    'Master data uses non-destructive deactivate/retire rather than hard deletes so printed codes and historical EPCIS records remain intact.',
                    'マスタは物理削除ではなく無効化・廃止で管理し、発行済みコードの履歴整合性を保ちます。'
                  )}
                </span>
              </li>
              <li className="flex items-start gap-2">
                <CheckCircle2 className="mt-0.5 h-3.5 w-3.5 shrink-0 text-emerald-600" />
                <span>
                  {L(
                    '经销商按组织归属严格隔离：组织管理员在「主数据管理 → 经销商」创建的经销商自动归属本组织，且生码出库仅可绑定本组织有效经销商。',
                    'Dealers are scoped to organizations: dealers created by an Org Admin belong to their org, and outbound fulfillment only accepts active dealers within that org.',
                    '代理店は組織単位で分離され、出荷割当でも自組織の有効な代理店のみ選択可能です。'
                  )}
                </span>
              </li>
            </ul>
          </div>
        </div>
      )}

      {/* Section 3: Code Schemes */}
      {effectiveTab === 'schemes' && (
        <div className="rounded-xl border border-slate-200 bg-white p-5 shadow-xs dark:border-slate-800 dark:bg-slate-900">
          <h2 className="flex items-center gap-2 text-base font-bold text-slate-900 dark:text-slate-100">
            <Layers className="h-4 w-4 text-blue-700 dark:text-blue-400" />
            {L('码制管理（独立顶层菜单）与四桶归属模型', 'Code Schemes (Top-Level Module) & 4-Bucket Ownership', 'コード形式管理と4区分所有モデル')}
          </h2>
          <p className="mt-1 text-xs leading-relaxed text-slate-500 dark:text-slate-400">
            {L(
              '「码制管理」已升级为独立顶层菜单，不再冗余放置于系统设置中。支持自定义前缀、分段长度、Crockford Base32 防错字符集、校验位以及 GS1 Digital Link URI 组装规则。',
              'Code Schemes is a dedicated top-level module (removed from System Settings). Configure prefixes, segments, Crockford Base32 alphabet, check digits, and GS1 Digital Link rules.',
              '「コード形式管理」はシステム設定から独立したトップメニューとなり、プレフィックス・桁数・チェックディジット・GS1ルールを一元管理します。'
            )}
          </p>

          <div className="mt-4 grid grid-cols-1 gap-3 sm:grid-cols-2">
            {[
              {
                title: L('1. 系统公共码制 (System Public)', '1. System Public Schemes', '1. システム共通形式'),
                desc: L('由超级管理员维护，全平台所有组织与个人均可选择使用，不可被普通用户修改。', 'Maintained by Super Admin; selectable across the entire platform.', '特権管理者が保守し、全ユーザーが利用可能。'),
              },
              {
                title: L('2. 系统专属码制 (System Dedicated)', '2. System Dedicated Schemes', '2. システム専用形式'),
                desc: L('由超管定向授权给特定组织或大客户的专属码制方案。', 'Provisioned by Super Admin exclusively for a designated organization.', '特定組織向けに特権管理者が割り当てる専用形式。'),
              },
              {
                title: L('3. 组织自建码制 (Org Custom)', '3. Organization Custom Schemes', '3. 組織カスタム形式'),
                desc: L('由组织管理员在本组织内创建维护，仅本组织成员可见和用于生码。', 'Created by Org Admins for internal use strictly within their own organization.', '組織管理者が作成し、自組織メンバーのみ利用可能。'),
              },
              {
                title: L('4. 个人专属码制 (Personal)', '4. Personal Schemes', '4. 個人専用形式'),
                desc: L('个人账号创建的私有码制，仅本人可见与管理。', 'Private scheme owned and used solely by an individual account.', '個人アカウント本人のみが管理・使用可能。'),
              },
            ].map((b) => (
              <div key={b.title} className="rounded-lg border border-slate-200 p-3.5 dark:border-slate-800">
                <div className="text-xs font-bold text-slate-900 dark:text-slate-100">{b.title}</div>
                <p className="mt-1 text-xs leading-relaxed text-slate-600 dark:text-slate-400">{b.desc}</p>
              </div>
            ))}
          </div>

          <div className="mt-4 rounded-lg border border-amber-200 bg-amber-50/70 p-3.5 text-xs text-amber-900 dark:border-amber-900/50 dark:bg-amber-950/30 dark:text-amber-200">
            <strong>{L('停用与删除规则：', 'Disable vs Delete Rule: ', '無効化と削除ルール：')}</strong>
            {L(
              '凡已产生真实防伪码的码制只允许「停用」（阻止新批次选用，同时保证已出厂旧码永久可验真）；仅从未生码的空码制允许彻底删除。',
              'Schemes with existing serial codes can only be disabled (blocking new batches while preserving verification for printed labels). Only unused schemes can be permanently deleted.',
              '発行済みコードがある形式は「無効化」のみ可能（既存コードの照合を維持）。未使用形式のみ完全削除できます。'
            )}
          </div>
        </div>
      )}

      {/* Section 4: Verification & Risk */}
      {effectiveTab === 'verify' && (
        <div className="space-y-4">
          <div className="rounded-xl border border-slate-200 bg-white p-5 shadow-xs dark:border-slate-800 dark:bg-slate-900">
            <h2 className="flex items-center gap-2 text-base font-bold text-slate-900 dark:text-slate-100">
              <ShieldAlert className="h-4 w-4 text-blue-700 dark:text-blue-400" />
              {L('六态验真状态机与风控拦截策略', '6-State Verification Matrix & Risk Controls', '6状態真贋判定とリスク遮断ポリシー')}
            </h2>
            <div className="mt-4 grid grid-cols-1 gap-3 md:grid-cols-2 lg:grid-cols-3">
              {verifyStates.map((st) => (
                <div key={st.code} className={`rounded-lg border p-3.5 ${st.tone}`}>
                  <div className="font-mono text-[11px] font-bold">{st.code}</div>
                  <div className="mt-0.5 text-xs font-semibold">{st.label}</div>
                  <p className="mt-1.5 text-[11px] leading-relaxed opacity-90">{st.detail}</p>
                </div>
              ))}
            </div>
          </div>

          <div className="rounded-xl border border-slate-200 bg-white p-5 text-xs leading-relaxed text-slate-600 shadow-xs dark:border-slate-800 dark:bg-slate-900 dark:text-slate-400">
            <div className="font-bold text-slate-900 dark:text-slate-100">
              {L('自动高危风控阈值', 'Automated High-Risk Thresholds', '自動高リスク検知しきい値')}
            </div>
            <p className="mt-1.5">
              {L(
                '1) 跨地域异常：同一防伪码在 >= 2 个不同 GeoIP 地域被查验，自动触发高危预警（疑似跨区串货或假码批量复刻）。2) 多设备异常：同一防伪码被 >= 4 台独立设备查验，自动标红告警。3) 单 IP 频控：滑动窗口 30 次 / 60 秒，超限直接返回 HTTP 429 并记录风控流水。',
                '1) Multi-region anomaly: >= 2 distinct GeoIP regions scanning the same code triggers a High-Risk Alert. 2) Multi-device anomaly: >= 4 distinct devices triggers an alert. 3) IP rate limit: 30 requests per 60s sliding window returns HTTP 429.',
                '1) 複数地域異常：同一コードが2地域以上で照合されると警告発報。2) 複数端末異常：4端末以上で警告。3) IP頻度制限：60秒あたり30回超過でHTTP 429を返却。'
              )}
            </p>
          </div>
        </div>
      )}

      {/* Section 5: Integrations */}
      {effectiveTab === 'integrations' && (
        <div className="rounded-xl border border-slate-200 bg-white p-5 shadow-xs dark:border-slate-800 dark:bg-slate-900">
          <h2 className="flex items-center gap-2 text-base font-bold text-slate-900 dark:text-slate-100">
            <Webhook className="h-4 w-4 text-blue-700 dark:text-blue-400" />
            {L('企业级集成：API Key / Webhook / MCP / OIDC SSO', 'Enterprise Integrations: API Keys, Webhooks, MCP & OIDC SSO', '外部連携：APIキー・Webhook・MCP・OIDC SSO')}
          </h2>
          <div className="mt-4 space-y-3 text-xs leading-relaxed text-slate-600 dark:text-slate-400">
            <div className="rounded-lg border border-slate-200 p-3.5 dark:border-slate-800">
              <div className="font-bold text-slate-900 dark:text-slate-100">
                {L('1. 企业 ERP / MES API 密钥', '1. Enterprise ERP / MES API Keys', '1. ERP / MES APIキー')}
              </div>
              <p className="mt-1">
                {L(
                  '密钥采用 SHA-256 摘要落库、创建时仅展示一次明文。请求时通过 Authorization: Bearer <API_KEY> 或 X-API-Key 鉴权，支持细粒度权限范围控制。',
                  'Stored as SHA-256 hashes and shown only once on creation. Authenticate via Authorization: Bearer <API_KEY> or X-API-Key with scoped permissions.',
                  'SHA-256ハッシュで保存され、作成時に1度のみ表示されます。スコープ単位で権限を制御できます。'
                )}
              </p>
            </div>
            <div className="rounded-lg border border-slate-200 p-3.5 dark:border-slate-800">
              <div className="font-bold text-slate-900 dark:text-slate-100">
                {L('2. HMAC-SHA256 签名 Webhook', '2. HMAC-SHA256 Signed Webhooks', '2. HMAC-SHA256 署名付き Webhook')}
              </div>
              <p className="mt-1">
                {L(
                  '支持订阅首次验真、高危预警、批次生码与作废事件。推送请求附带 X-SN-Signature (HMAC-SHA256)，接收端须验签以防伪造回调。',
                  'Subscribe to first-scan, high-risk alert, batch generation, and revocation events. Verify the X-SN-Signature HMAC-SHA256 header on every webhook receiver.',
                  '初回照合・高リスク警告・バッチ発行・失効イベントを購読でき、X-SN-Signature ヘッダーで署名を検証できます。'
                )}
              </p>
            </div>
            <div className="rounded-lg border border-slate-200 p-3.5 dark:border-slate-800">
              <div className="font-bold text-slate-900 dark:text-slate-100">
                {L('3. MCP (Model Context Protocol) 工具接口', '3. MCP (Model Context Protocol) Endpoint', '3. MCP (Model Context Protocol) エンドポイント')}
              </div>
              <p className="mt-1">
                {L(
                  '通过 POST /api/mcp（需 integrations:manage 权限）支持标准 JSON-RPC 2.0 协议，供企业 AI 客服或供应链 Agent 安全调用 verify_code、query_epcis 等受控工具。',
                  'POST /api/mcp (requires integrations:manage permission) speaks JSON-RPC 2.0 so enterprise Agents can safely invoke verify_code and query_epcis.',
                  'POST /api/mcp（integrations:manage権限必須）でJSON-RPC 2.0準拠のツール呼び出しに対応しています。'
                )}
              </p>
            </div>
            <div className="rounded-lg border border-slate-200 p-3.5 dark:border-slate-800">
              <div className="font-bold text-slate-900 dark:text-slate-100">
                {L('4. OIDC / OAuth 2.0 统一身份认证', '4. OIDC / OAuth 2.0 Unified SSO', '4. OIDC / OAuth 2.0 統合SSO')}
              </div>
              <p className="mt-1">
                {L(
                  '支持 PKCE + State + Nonce 防重放校验与单点登出（RP-Initiated Logout）；首次 OIDC 登录可无缝绑定已有账号或按策略自动注册。',
                  'Supports PKCE + state + nonce validation and RP-Initiated Single Logout, with seamless first-time account binding or policy-gated registration.',
                  'PKCE・State・Nonce検証およびシングルログアウト（SLO）に対応しています。'
                )}
              </p>
            </div>
          </div>
        </div>
      )}

      {/* Section 6: Deployment, Performance & Security */}
      {effectiveTab === 'ops' && (
        <div className="rounded-xl border border-slate-200 bg-white p-5 shadow-xs dark:border-slate-800 dark:bg-slate-900">
          <h2 className="flex items-center gap-2 text-base font-bold text-slate-900 dark:text-slate-100">
            <Server className="h-4 w-4 text-blue-700 dark:text-blue-400" />
            {L('生产部署、性能优化与安全加固清单', 'Production Deployment, Performance & Security Checklist', '本番デプロイ・性能・セキュリティチェックリスト')}
          </h2>
          <div className="mt-4 grid grid-cols-1 gap-4 md:grid-cols-2 text-xs leading-relaxed text-slate-600 dark:text-slate-400">
            <div className="rounded-lg border border-slate-200 p-4 dark:border-slate-800">
              <div className="font-bold text-slate-900 dark:text-slate-100">
                {L('存储与缓存架构', 'Storage & Cache Architecture', 'ストレージ・キャッシュ構成')}
              </div>
              <ul className="mt-2 list-disc space-y-1.5 pl-4">
                <li>
                  {L(
                    '默认单机零依赖：SQLite3 (WAL 模式 + 热点联合索引) + 内置 SQL Cache，中小规模开箱即用。',
                    'Zero-dependency single-node default: SQLite3 (WAL mode + hot-path indexes) + built-in SQL Cache.',
                    '既定は外部依存なしの SQLite3 (WAL + インデックス) + 内蔵 SQL Cache 構成です。'
                  )}
                </li>
                <li>
                  {L(
                    '高并发横向扩展：安装向导一键切换 MySQL 8 + Redis；Redis 异常时自动平滑回退 SQL Cache。',
                    'High-traffic scale-out: switch to MySQL 8 + Redis in the Setup Wizard with automatic SQL Cache fallback.',
                    '大規模運用時は初期ウィザードから MySQL 8 + Redis へ切替可能（障害時は自動フォールバック）。'
                  )}
                </li>
                <li>
                  {L(
                    '定时运维：内置滚动审计日志清理、过期缓存回收与真实数据库快照备份任务。',
                    'Scheduled maintenance: rolling audit log pruning, cache expiry sweep, and automated DB backup archives.',
                    '定期タスクで監査ログ整理・期限切れキャッシュ削除・DBバックアップを自動実行します。'
                  )}
                </li>
              </ul>
            </div>

            <div className="rounded-lg border border-slate-200 p-4 dark:border-slate-800">
              <div className="font-bold text-slate-900 dark:text-slate-100">
                {L('安全防护基线', 'Security Hardening Baseline', 'セキュリティ強化ベースライン')}
              </div>
              <ul className="mt-2 list-disc space-y-1.5 pl-4">
                <li>
                  {L(
                    '认证会话：Argon2id/scrypt 加盐口令哈希、内存会话令牌与恒定时间比对，避免明文凭据落地。',
                    'Authentication: salted cryptographic password hashing, short-lived session tokens, and constant-time checks.',
                    'ソルト付き暗号ハッシュと安全なセッショントークン検証を採用。'
                  )}
                </li>
                <li>
                  {L(
                    '越权防护：全部写接口与敏感读接口强制服务端鉴权与组织归属校验，杜绝越权读写与跨组织访问。',
                    'Access control: strict server-side permission and organization boundary enforcement on all admin and tenant routes.',
                    'すべての管理・組織APIでサーバー側RBACと組織境界検証を実施。'
                  )}
                </li>
                <li>
                  {L(
                    '响应加固：自动启用 nosniff、Referrer-Policy、API no-store 与畸形 JSON 统一 400 拦截，首次安装完成后自动锁定安装向导。',
                    'HTTP hardening: nosniff, Referrer-Policy, API no-store caching headers, strict JSON error handling, and one-time Setup Wizard lock.',
                    'セキュリティヘッダー付与、APIキャッシュ無効化、初期セットアップ完了後の自動ロックを実施。'
                  )}
                </li>
              </ul>
            </div>
          </div>
        </div>
      )}
    </div>
  );
}
