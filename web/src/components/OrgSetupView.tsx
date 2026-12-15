import React, { useState } from 'react';
import { ArrowRight, Building2, CheckCircle2, KeyRound, ShieldCheck, Users } from 'lucide-react';
import type { Language, Organization, UserAccount } from '../core/types';
import { apiFetch, setAuthToken } from '../lib/api';
import { useToast } from './ToastProvider';

function extractInviteToken(raw: string): string {
  const trimmed = raw.trim();
  if (!trimmed) return '';
  try {
    if (trimmed.includes('://') || trimmed.includes('invite=')) {
      const url = new URL(
        trimmed.startsWith('http') ? trimmed : `https://placeholder.local/${trimmed.replace(/^\?/, '?')}`
      );
      const tok = url.searchParams.get('invite');
      if (tok) return tok.trim();
    }
  } catch {
    // Fall back to raw token string
  }
  return trimmed;
}

export function OrgSetupView({
  lang,
  currentUser,
  onJoinedOrg,
}: {
  lang: Language;
  currentUser: UserAccount;
  onJoinedOrg: (updatedUser: UserAccount) => void;
}) {
  const toast = useToast();
  const L = (zh: string, en: string, ja: string) =>
    lang === 'zh-CN' ? zh : lang === 'ja-JP' ? ja : en;

  const [orgName, setOrgName] = useState('');
  const [orgDesc, setOrgDesc] = useState('');
  const [inviteInput, setInviteInput] = useState('');
  const [busyCreate, setBusyCreate] = useState(false);
  const [busyJoin, setBusyJoin] = useState(false);

  const handleCreateOrg = async (e: React.FormEvent) => {
    e.preventDefault();
    const name = orgName.trim();
    if (name.length < 2) {
      toast.error(L('组织名称至少需要 2 个字符', 'Organization name must be at least 2 characters', '組織名は2文字以上で入力してください'));
      return;
    }
    setBusyCreate(true);
    try {
      const res = await apiFetch<{
        organization: Organization;
        token?: string;
        user?: UserAccount;
      }>('/api/organizations', {
        method: 'POST',
        body: { name, description: orgDesc.trim() },
      });
      if (res.token) setAuthToken(res.token);
      toast.success(
        L(
          `已创建组织「${res.organization.name}」，您已成为该组织管理员`,
          `Created "${res.organization.name}" — you are now its organization admin`,
          `組織「${res.organization.name}」を作成し、組織管理者になりました`
        )
      );
      if (res.user) {
        onJoinedOrg(res.user);
      }
    } catch (err: any) {
      toast.error(err?.message || L('创建组织失败', 'Failed to create organization', '組織の作成に失敗しました'));
    } finally {
      setBusyCreate(false);
    }
  };

  const handleJoinByInvite = async (e: React.FormEvent) => {
    e.preventDefault();
    const token = extractInviteToken(inviteInput);
    if (!token) {
      toast.error(L('请粘贴组织邀请链接或邀请码', 'Paste an invitation link or token', '招待リンクまたは招待コードを入力してください'));
      return;
    }
    setBusyJoin(true);
    try {
      const res = await apiFetch<{
        ok: boolean;
        orgName?: string;
        token?: string;
        user?: UserAccount;
      }>(`/api/invitations/${encodeURIComponent(token)}/accept`, { method: 'POST' });
      if (res.token) setAuthToken(res.token);
      toast.success(
        L(
          `已加入组织「${res.orgName || ''}」`,
          `Joined organization "${res.orgName || ''}"`,
          `組織「${res.orgName || ''}」に参加しました`
        )
      );
      if (res.user) {
        onJoinedOrg(res.user);
      }
    } catch (err: any) {
      toast.error(err?.message || L('邀请链接无效或已过期', 'Invalid or expired invitation', '招待が無効または期限切れです'));
    } finally {
      setBusyJoin(false);
    }
  };

  return (
    <div className="space-y-6">
      <div className="rounded-xl border border-blue-200 bg-gradient-to-br from-blue-50/80 via-white to-slate-50 p-6 dark:border-blue-900/50 dark:from-blue-950/30 dark:via-slate-900 dark:to-slate-900">
        <div className="flex flex-wrap items-start justify-between gap-4">
          <div className="max-w-2xl space-y-2">
            <div className="inline-flex items-center gap-1.5 text-xs font-semibold uppercase tracking-wider text-blue-700 dark:text-blue-400">
              <Building2 className="h-3.5 w-3.5" />
              {L('个人账号 · 组织引导', 'Personal Account · Organization Onboarding', '個人アカウント・組織セットアップ')}
            </div>
            <h1 className="text-xl font-bold tracking-tight text-slate-900 dark:text-slate-100">
              {L(
                `欢迎，${currentUser.displayName} — 创建或加入组织以开启团队协作`,
                `Welcome, ${currentUser.displayName} — Create or Join an Organization`,
                `ようこそ、${currentUser.displayName} さん — 組織を作成または参加しましょう`
              )}
            </h1>
            <p className="text-sm leading-relaxed text-slate-600 dark:text-slate-400">
              {L(
                '当前为独立个人账号，尚未归属任何组织，因此不显示「组织与用户」管理菜单。创建一个新组织后，您将自动成为组织管理员，可管理本组织成员、用户角色、专属经销商渠道及组织私有码制。',
                'You are currently signed in as a standalone personal account. Create a new organization to become its Organization Admin—unlocking team member & role management, organization-scoped dealers, and private code schemes—or join an existing team via invite link.',
                '現在は個人アカウントのため「組織・ユーザー」メニューは非表示です。組織を作成すると組織管理者となり、メンバー・権限・販売代理店・専用コード形式を管理できます。'
              )}
            </p>
          </div>
        </div>

        <div className="mt-5 grid gap-3 sm:grid-cols-3">
          {[
            {
              icon: <Users className="h-4 w-4 text-blue-600 dark:text-blue-400" />,
              title: L('本组织用户与角色', 'Org Members & Roles', '組織メンバーとロール'),
              desc: L(
                '创建、邀请成员并分配操作员/审计员/只读角色，与其他组织完全隔离。',
                'Create or invite members and assign roles, strictly isolated from other organizations.',
                'メンバーの追加・招待・権限割当を自組織内で完結して管理。'
              ),
            },
            {
              icon: <Building2 className="h-4 w-4 text-emerald-600 dark:text-emerald-400" />,
              title: L('专属经销商管理', 'Org-Scoped Dealers', '自社専属の販売代理店'),
              desc: L(
                '维护本组织授权渠道与区域白名单，防止跨组织误操作或串货。',
                'Manage your own authorized distributor channels without cross-org exposure.',
                '自組織の認定チャネルと販売地域を独立して管理。'
              ),
            },
            {
              icon: <ShieldCheck className="h-4 w-4 text-indigo-600 dark:text-indigo-400" />,
              title: L('组织隔离码制', 'Isolated Code Schemes', '組織専用コード形式'),
              desc: L(
                '配置组织专属前缀与码长，与其他企业及个人码制严格隔离、互不干扰。',
                'Configure dedicated serial prefixes and lengths isolated per organization.',
                '組織固有のプレフィックスやコード長を他社と完全分離して運用。'
              ),
            },
          ].map((item) => (
            <div
              key={item.title}
              className="rounded-lg border border-slate-200/80 bg-white/90 p-3.5 dark:border-slate-800 dark:bg-slate-900/80"
            >
              <div className="flex items-center gap-2 text-xs font-semibold text-slate-900 dark:text-slate-100">
                {item.icon}
                {item.title}
              </div>
              <p className="mt-1 text-xs leading-relaxed text-slate-500 dark:text-slate-400">{item.desc}</p>
            </div>
          ))}
        </div>
      </div>

      <div className="grid gap-6 lg:grid-cols-2">
        {/* Card 1: Create Organization */}
        <form
          onSubmit={handleCreateOrg}
          className="flex flex-col justify-between rounded-xl border border-slate-200 bg-white p-6 dark:border-slate-800 dark:bg-slate-900"
        >
          <div className="space-y-4">
            <div className="flex items-center gap-2.5">
              <div className="flex h-9 w-9 items-center justify-center rounded-lg bg-blue-50 text-blue-700 dark:bg-blue-950/60 dark:text-blue-400">
                <Building2 className="h-5 w-5" />
              </div>
              <div>
                <h2 className="text-base font-semibold text-slate-900 dark:text-slate-100">
                  {L('创建新组织', 'Create a New Organization', '新しい組織を作成')}
                </h2>
                <p className="text-xs text-slate-500 dark:text-slate-400">
                  {L('创建后自动成为组织管理员', 'Automatically become Organization Admin', '作成と同時に組織管理者になります')}
                </p>
              </div>
            </div>

            <div className="space-y-3 pt-1">
              <div>
                <label htmlFor="setup-org-name" className="mb-1 block text-xs font-medium text-slate-700 dark:text-slate-300">
                  {L('组织 / 企业名称', 'Organization / Brand Name', '組織・企業名')} *
                </label>
                <input
                  id="setup-org-name"
                  type="text"
                  required
                  minLength={2}
                  maxLength={80}
                  value={orgName}
                  onChange={(e) => setOrgName(e.target.value)}
                  placeholder={L('例如：星辰生物科技', 'e.g. Acme Medical Devices', '例：株式会社サンプル')}
                  className="w-full rounded-lg border border-slate-300 bg-white px-3.5 py-2 text-sm text-slate-900 focus:border-blue-500 focus:outline-none dark:border-slate-700 dark:bg-slate-950 dark:text-slate-100"
                />
              </div>

              <div>
                <label htmlFor="setup-org-desc" className="mb-1 block text-xs font-medium text-slate-700 dark:text-slate-300">
                  {L('简介 / 业务范围（可选）', 'Description (optional)', '説明（任意）')}
                </label>
                <textarea
                  id="setup-org-desc"
                  rows={3}
                  value={orgDesc}
                  onChange={(e) => setOrgDesc(e.target.value)}
                  placeholder={L('简要描述品牌产线或防伪业务范围', 'Describe your brand, product lines, or region', '対象ブランドや製品ラインなど')}
                  className="w-full rounded-lg border border-slate-300 bg-white px-3.5 py-2 text-sm text-slate-900 focus:border-blue-500 focus:outline-none dark:border-slate-700 dark:bg-slate-950 dark:text-slate-100"
                />
              </div>
            </div>

            <div className="space-y-1.5 rounded-lg bg-slate-50 p-3 text-xs text-slate-600 dark:bg-slate-800/60 dark:text-slate-300">
              <div className="flex items-center gap-1.5 font-medium text-slate-800 dark:text-slate-200">
                <CheckCircle2 className="h-3.5 w-3.5 text-emerald-600 dark:text-emerald-400" />
                {L('创建组织后立即获得：', 'Immediately unlocked upon creation:', '作成後に利用可能になる機能：')}
              </div>
              <ul className="list-disc space-y-0.5 pl-5 text-[11px] text-slate-500 dark:text-slate-400">
                <li>{L('「组织与用户」管理菜单（仅管理本组织成员与角色）', '"Orgs & Users" menu scoped strictly to your organization', '自組織メンバー・ロール管理メニュー')}</li>
                <li>{L('本组织专属经销商渠道管理权限', 'Create and manage dealers for your organization', '自組織の販売代理店管理')}</li>
                <li>{L('邀请链接签发与组织码制管理权限', 'Issue member invitation links and manage org code schemes', 'メンバー招待リンク発行とコード形式管理')}</li>
              </ul>
            </div>
          </div>

          <button
            type="submit"
            disabled={busyCreate || orgName.trim().length < 2}
            className="mt-5 inline-flex w-full items-center justify-center gap-2 rounded-lg bg-blue-700 px-4 py-2.5 text-sm font-medium text-white transition-colors hover:bg-blue-800 disabled:cursor-not-allowed disabled:opacity-50 dark:bg-blue-600 dark:hover:bg-blue-500"
          >
            {busyCreate
              ? L('正在创建组织...', 'Creating organization...', '作成中...')
              : L('创建组织并进入管理', 'Create Organization', '組織を作成して開始')}
            <ArrowRight className="h-4 w-4" />
          </button>
        </form>

        {/* Card 2: Join Existing Organization */}
        <form
          onSubmit={handleJoinByInvite}
          className="flex flex-col justify-between rounded-xl border border-slate-200 bg-white p-6 dark:border-slate-800 dark:bg-slate-900"
        >
          <div className="space-y-4">
            <div className="flex items-center gap-2.5">
              <div className="flex h-9 w-9 items-center justify-center rounded-lg bg-emerald-50 text-emerald-700 dark:bg-emerald-950/60 dark:text-emerald-400">
                <KeyRound className="h-5 w-5" />
              </div>
              <div>
                <h2 className="text-base font-semibold text-slate-900 dark:text-slate-100">
                  {L('通过邀请加入现有组织', 'Join an Existing Organization', '招待リンクで既存組織に参加')}
                </h2>
                <p className="text-xs text-slate-500 dark:text-slate-400">
                  {L('粘贴组织管理员发送的邀请链接或令牌', 'Paste an invitation link or token from an org admin', '組織管理者から受け取った招待リンクまたはトークンを貼付')}
                </p>
              </div>
            </div>

            <div className="space-y-3 pt-1">
              <div>
                <label htmlFor="setup-invite-input" className="mb-1 block text-xs font-medium text-slate-700 dark:text-slate-300">
                  {L('邀请链接或邀请码', 'Invitation Link or Token', '招待リンク / トークン')} *
                </label>
                <input
                  id="setup-invite-input"
                  type="text"
                  required
                  value={inviteInput}
                  onChange={(e) => setInviteInput(e.target.value)}
                  placeholder="https://.../?invite=xxxxx"
                  className="w-full rounded-lg border border-slate-300 bg-white px-3.5 py-2 font-mono text-sm text-slate-900 focus:border-emerald-500 focus:outline-none dark:border-slate-700 dark:bg-slate-950 dark:text-slate-100"
                />
              </div>

              <div className="rounded-lg border border-slate-200 bg-slate-50 p-3.5 text-xs leading-relaxed text-slate-600 dark:border-slate-800 dark:bg-slate-800/50 dark:text-slate-400">
                {L(
                  '为保障企业数据边界，平台不支持公开搜索或自由申请加入他人组织。组织管理员可在「组织与用户 → 邀请成员」中签发带有效期、角色预设与使用次数限制的专属邀请链接。',
                  'Organizations are invite-only to protect tenant isolation. Ask your organization admin to generate a time-limited invitation link with your assigned role and permissions.',
                  'テナント保護のため組織への参加は招待制です。組織管理者から有効期限・ロール付きの招待リンクを取得してください。'
                )}
              </div>
            </div>
          </div>

          <button
            type="submit"
            disabled={busyJoin || !inviteInput.trim()}
            className="mt-5 inline-flex w-full items-center justify-center gap-2 rounded-lg border border-emerald-600 bg-emerald-600 px-4 py-2.5 text-sm font-medium text-white transition-colors hover:bg-emerald-700 disabled:cursor-not-allowed disabled:opacity-50 dark:bg-emerald-700 dark:hover:bg-emerald-600"
          >
            {busyJoin
              ? L('正在验证邀请...', 'Accepting invitation...', '確認中...')
              : L('验证并加入组织', 'Accept Invitation & Join', '招待を承認して参加')}
            <ArrowRight className="h-4 w-4" />
          </button>
        </form>
      </div>
    </div>
  );
}
