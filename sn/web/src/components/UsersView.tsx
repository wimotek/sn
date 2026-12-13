import React, { useCallback, useEffect, useState } from 'react';
import { Building2, Globe, KeyRound, Layers, Lock, Plus, Shield, Trash2, Unlink, Unlock, UserCheck, X } from 'lucide-react';
import { ROLE_PERMISSIONS, type Language, type Organization, type OrganizationInvitation, type Permission, type RoleName, type UserAccount, type UserGroup } from '../core/types';
import { useT } from '../i18n/translations';
import { apiFetch, setAuthToken } from '../lib/api';
import { useToast } from './ToastProvider';

const ALL_PERMS: Permission[] = [
  'dashboard:read',
  'codes:read',
  'codes:generate',
  'codes:manage',
  'codes:export',
  'codes:import',
  'risk:read',
  'risk:manage',
  'users:read',
  'users:manage',
  'audit:read',
  'tasks:manage',
  'integrations:manage',
  'settings:write',
  'schemes:write',
  'orgs:manage',
];

function extractInviteToken(raw: string): string {
  const trimmed = raw.trim();
  if (!trimmed) return '';
  try {
    if (trimmed.includes('://') || trimmed.includes('invite=')) {
      const url = new URL(trimmed.startsWith('http') ? trimmed : `https://placeholder.local/${trimmed.replace(/^\?/, '?')}`);
      const tok = url.searchParams.get('invite');
      if (tok) return tok.trim();
    }
  } catch {
    // Fall back to raw token string
  }
  return trimmed;
}

export function UsersView({
  lang,
  currentUser,
  onRegistrationToggle,
  onUserUpdated,
  onOpenOrgPortal,
}: {
  lang: Language;
  currentUser: UserAccount;
  onRegistrationToggle: (val: boolean) => void;
  onUserUpdated?: (user: UserAccount) => void;
  onOpenOrgPortal?: (orgId: string) => void;
}) {
  const t = useT(lang);
  const toast = useToast();

  const [users, setUsers] = useState<UserAccount[]>([]);
  const [groups, setGroups] = useState<UserGroup[]>([]);
  const [orgs, setOrgs] = useState<Organization[]>([]);
  const [allowRegistration, setAllowRegistration] = useState(false);
  const [loading, setLoading] = useState(true);
  const [showCreate, setShowCreate] = useState(false);

  const isSuperAdmin = currentUser.role === 'super_admin' || (currentUser.permissions as string[]).includes('*');
  const canReadUsers = isSuperAdmin || currentUser.permissions.includes('users:read');
  const canManageUsers = isSuperAdmin || currentUser.permissions.includes('users:manage');
  const canWriteSettings = isSuperAdmin || currentUser.permissions.includes('settings:write');
  const canCreateOrg = isSuperAdmin || !currentUser.orgId;
  const canAcceptInvite = !isSuperAdmin && !currentUser.orgId;

  const manageableOrgs = orgs.filter((o) => o.canManage === true && o.status !== 'archived');
  const canAssignOrg = isSuperAdmin;
  const availableRoles: RoleName[] = isSuperAdmin
    ? ['super_admin', 'operator', 'auditor', 'viewer']
    : ['operator', 'auditor', 'viewer'];
  const grantablePerms: Permission[] = isSuperAdmin
    ? ALL_PERMS
    : ALL_PERMS.filter((p) => currentUser.permissions.includes(p));

  // Create form
  const [username, setUsername] = useState('');
  const [email, setEmail] = useState('');
  const [displayName, setDisplayName] = useState('');
  const [password, setPassword] = useState('');
  const [role, setRole] = useState<RoleName>('operator');
  const [createGroupId, setCreateGroupId] = useState('default');
  const [createOrgId, setCreateOrgId] = useState(isSuperAdmin ? '' : (currentUser.orgId || ''));
  const [createError, setCreateError] = useState<string | null>(null);

  // Permission modal
  const [editingUser, setEditingUser] = useState<UserAccount | null>(null);
  const [editRole, setEditRole] = useState<RoleName>('operator');
  const [editPerms, setEditPerms] = useState<Set<Permission>>(new Set());
  const [editGroupId, setEditGroupId] = useState('default');
  const [editOrgId, setEditOrgId] = useState('');
  const [editQuotaOverride, setEditQuotaOverride] = useState('-1');

  // Group management form & inline quota editor (Super Admin ONLY)
  const [groupName, setGroupName] = useState('');
  const [groupQuota, setGroupQuota] = useState('-1');
  const [editingGroupId, setEditingGroupId] = useState<string | null>(null);
  const [editingGroupQuotaDraft, setEditingGroupQuotaDraft] = useState('-1');

  // Sub-tab navigation matching MasterDataView (Users | Organizations | Quota Groups)
  const [activeTab, setActiveTab] = useState<'users' | 'orgs' | 'groups'>(
    canReadUsers ? 'users' : 'orgs'
  );
  const [confirmDeleteOrgId, setConfirmDeleteOrgId] = useState<string | null>(null);
  const [confirmPurgeOrgId, setConfirmPurgeOrgId] = useState<string | null>(null);

  // Organization management form
  const [orgName, setOrgName] = useState('');
  const [orgDesc, setOrgDesc] = useState('');
  const [orgBusy, setOrgBusy] = useState(false);
  const [joinInviteInput, setJoinInviteInput] = useState('');

  // Invite-only membership state
  const [inviteOrg, setInviteOrg] = useState<Organization | null>(null);
  const [invites, setInvites] = useState<OrganizationInvitation[]>([]);
  const [inviteEmail, setInviteEmail] = useState('');
  const [inviteRole, setInviteRole] = useState<RoleName>('viewer');
  const [inviteHours, setInviteHours] = useState('168');
  const [inviteMaxUses, setInviteMaxUses] = useState('1');
  const [inviteSendEmail, setInviteSendEmail] = useState(false);
  const [createdInviteUrl, setCreatedInviteUrl] = useState('');

  const load = useCallback(async () => {
    setLoading(true);
    try {
      try {
        const o = await apiFetch<{ organizations: Organization[] }>('/api/organizations');
        setOrgs(o.organizations);
      } catch {
        setOrgs([]);
      }
      if (canReadUsers) {
        const res = await apiFetch<{ users: UserAccount[]; allowRegistration: boolean }>('/api/users');
        setUsers(res.users);
        setAllowRegistration(res.allowRegistration);
      } else {
        setUsers([]);
      }
      if (isSuperAdmin) {
        try {
          const g = await apiFetch<{ groups: UserGroup[] }>('/api/user-groups');
          setGroups(g.groups);
        } catch {
          setGroups([]);
        }
      } else {
        setGroups([]);
      }
    } catch (err: any) {
      toast.error(err.message || 'Failed to load data');
    } finally {
      setLoading(false);
    }
  }, [canReadUsers, isSuperAdmin, toast]);

  useEffect(() => {
    void load();
  }, [load]);

  useEffect(() => {
    if (!isSuperAdmin) {
      setCreateOrgId(currentUser.orgId || '');
    }
  }, [currentUser.orgId, isSuperAdmin]);

  const handleToggleRegistration = async () => {
    const next = !allowRegistration;
    try {
      await apiFetch('/api/settings', { method: 'PUT', body: { allowRegistration: next } });
      setAllowRegistration(next);
      onRegistrationToggle(next);
      toast.success(
        next
          ? lang === 'zh-CN'
            ? '已允许公开注册新账号'
            : 'Public user registration enabled'
          : lang === 'zh-CN'
            ? '已禁止公开用户注册'
            : 'Public user registration disabled'
      );
    } catch (err: any) {
      toast.error(err.message);
    }
  };

  const handleCreate = async (e: React.FormEvent) => {
    e.preventDefault();
    setCreateError(null);
    try {
      await apiFetch('/api/users', {
        method: 'POST',
        body: {
          username,
          email,
          displayName,
          password,
          role,
          ...(isSuperAdmin ? { groupId: createGroupId, orgId: createOrgId } : {}),
        },
      });
      toast.success(lang === 'zh-CN' ? `已创建用户 ${username}` : `Created user ${username}`);
      setUsername('');
      setEmail('');
      setDisplayName('');
      setPassword('');
      setCreateOrgId(isSuperAdmin ? '' : (currentUser.orgId || ''));
      setShowCreate(false);
      await load();
    } catch (err: any) {
      setCreateError(err.message || 'Failed to create user');
    }
  };

  const handleToggleLock = async (user: UserAccount) => {
    const nextStatus = user.status === 'active' ? 'locked' : 'active';
    try {
      await apiFetch(`/api/users/${user.id}`, { method: 'PATCH', body: { status: nextStatus } });
      toast.success(
        nextStatus === 'locked'
          ? lang === 'zh-CN'
            ? `已锁定用户 ${user.username}`
            : `Locked ${user.username}`
          : lang === 'zh-CN'
            ? `已解锁用户 ${user.username}`
            : `Unlocked ${user.username}`
      );
      await load();
    } catch (err: any) {
      toast.error(err.message);
    }
  };

  const handleDelete = async (user: UserAccount) => {
    try {
      await apiFetch(`/api/users/${user.id}`, { method: 'DELETE' });
      toast.success(lang === 'zh-CN' ? `已删除用户 ${user.username}` : `Deleted ${user.username}`);
      await load();
    } catch (err: any) {
      toast.error(err.message);
    }
  };

  /** Admin unlink of a bound OIDC identity (backend refuses sole-login-method removal). */
  const handleUnlink = async (user: UserAccount, identityId: string) => {
    try {
      await apiFetch(
        `/api/users/${encodeURIComponent(user.id)}/oauth-identities/${encodeURIComponent(identityId)}`,
        { method: 'DELETE' }
      );
      toast.success(lang === 'zh-CN' ? '已解绑统一身份' : 'OIDC identity unlinked');
      await load();
    } catch (err: any) {
      toast.error(err.message);
    }
  };

  const handleCreateGroup = async () => {
    const name = groupName.trim();
    if (!name) {
      toast.error(lang === 'zh-CN' ? '请输入分组名称' : 'Enter a group name');
      return;
    }
    const quota = Number(groupQuota);
    if (!Number.isFinite(quota) || quota < -1) {
      toast.error(lang === 'zh-CN' ? '额度必须是 -1（不限）或 ≥ 0' : 'Quota must be -1 (unlimited) or >= 0');
      return;
    }
    try {
      await apiFetch('/api/user-groups', {
        method: 'POST',
        body: { name, quota, description: '' },
      });
      setGroupName('');
      setGroupQuota('-1');
      toast.success(lang === 'zh-CN' ? `已创建分组 ${name}` : `Created group ${name}`);
      await load();
    } catch (err: any) {
      toast.error(err.message);
    }
  };

  const startEditGroupQuota = (g: UserGroup) => {
    setEditingGroupId(g.id);
    setEditingGroupQuotaDraft(String(g.quota));
  };

  const handleSaveGroupQuota = async (g: UserGroup) => {
    const quota = Number(editingGroupQuotaDraft);
    if (!Number.isFinite(quota) || quota < -1) {
      toast.error(lang === 'zh-CN' ? '额度必须是 -1（不限）或 ≥ 0' : 'Quota must be -1 (unlimited) or >= 0');
      return;
    }
    try {
      await apiFetch(`/api/user-groups/${encodeURIComponent(g.id)}`, {
        method: 'PATCH',
        body: { quota },
      });
      setEditingGroupId(null);
      toast.success(lang === 'zh-CN' ? '分组额度已更新' : 'Group quota updated');
      await load();
    } catch (err: any) {
      toast.error(err.message);
    }
  };

  const handleDeleteGroup = async (g: UserGroup) => {
    if (!window.confirm(
      lang === 'zh-CN'
        ? `删除分组「${g.name}」？该组成员将移回默认组。`
        : `Delete group "${g.name}"? Members will move to the default group.`
    )) return;
    try {
      await apiFetch(`/api/user-groups/${encodeURIComponent(g.id)}`, { method: 'DELETE' });
      toast.success(lang === 'zh-CN' ? '分组已删除' : 'Group deleted');
      await load();
    } catch (err: any) {
      toast.error(err.message);
    }
  };

  // ---- Organization (company/team) management (GitHub-style) ----

  const handleCreateOrganization = async () => {
    const name = orgName.trim();
    if (!name) {
      toast.error(lang === 'zh-CN' ? '请输入组织名称' : 'Enter an organization name');
      return;
    }
    setOrgBusy(true);
    try {
      const res = await apiFetch<{
        organization: Organization;
        token?: string;
        user?: UserAccount;
      }>('/api/organizations', {
        method: 'POST',
        body: { name, description: orgDesc.trim() },
      });
      setOrgName('');
      setOrgDesc('');
      if (res.token) setAuthToken(res.token);
      if (res.user) onUserUpdated?.(res.user);
      toast.success(
        isSuperAdmin
          ? (lang === 'zh-CN' ? `已创建组织「${name}」` : `Created organization ${name}`)
          : (lang === 'zh-CN' ? `已创建组织「${name}」，你已自动成为组织管理员` : `Created ${name} — you are now its organization admin`)
      );
      await load();
    } catch (err: any) {
      toast.error(err.message);
    } finally {
      setOrgBusy(false);
    }
  };

  const handleAcceptInvite = async () => {
    const token = extractInviteToken(joinInviteInput);
    if (!token) {
      toast.error(lang === 'zh-CN' ? '请粘贴组织邀请链接或邀请码' : 'Paste an invitation link or token');
      return;
    }
    setOrgBusy(true);
    try {
      const res = await apiFetch<{
        ok: boolean;
        orgName?: string;
        token?: string;
        user?: UserAccount;
      }>(`/api/invitations/${encodeURIComponent(token)}/accept`, { method: 'POST' });
      setJoinInviteInput('');
      if (res.token) setAuthToken(res.token);
      if (res.user) onUserUpdated?.(res.user);
      toast.success(
        lang === 'zh-CN'
          ? `已加入组织「${res.orgName || ''}」`
          : `Joined organization ${res.orgName || ''}`
      );
      await load();
    } catch (err: any) {
      toast.error(err.message);
    } finally {
      setOrgBusy(false);
    }
  };

  const handleDeleteOrganization = async (o: Organization) => {
    setOrgBusy(true);
    try {
      const res = await apiFetch<{
        ok: boolean;
        archivedDealers?: number;
        archivedSchemes?: number;
        purgeAfter?: string;
        token?: string;
        user?: UserAccount;
      }>(`/api/organizations/${encodeURIComponent(o.id)}`, { method: 'DELETE' });
      setConfirmDeleteOrgId(null);
      if (res.token) setAuthToken(res.token);
      if (res.user) onUserUpdated?.(res.user);
      if (inviteOrg?.id === o.id) {
        setInviteOrg(null);
        setCreatedInviteUrl('');
        setInvites([]);
      }
      toast.success(
        lang === 'zh-CN'
          ? `组织「${o.name}」已归档（关联经销商与私有码制已移入超管归档托管池，对其他组织不可见，冷却保留 30 天）`
          : `Organization "${o.name}" archived (dealers & private schemes moved to super-admin custody for 30-day retention)`
      );
      await load();
    } catch (err: any) {
      toast.error(err.message);
    } finally {
      setOrgBusy(false);
    }
  };

  const handleRestoreOrganization = async (o: Organization) => {
    setOrgBusy(true);
    try {
      const res = await apiFetch<{
        ok: boolean;
        restoredDealers?: number;
        restoredSchemes?: number;
      }>(`/api/organizations/${encodeURIComponent(o.id)}/restore`, {
        method: 'POST',
        body: { restoreAssets: true },
      });
      toast.success(
        lang === 'zh-CN'
          ? `组织「${o.name}」已恢复（同步恢复 ${res.restoredDealers ?? 0} 个经销商、${res.restoredSchemes ?? 0} 条码制）`
          : `Restored "${o.name}" (${res.restoredDealers ?? 0} dealers, ${res.restoredSchemes ?? 0} schemes)`
      );
      await load();
    } catch (err: any) {
      toast.error(err.message);
    } finally {
      setOrgBusy(false);
    }
  };

  const handlePurgeOrganization = async (o: Organization) => {
    setOrgBusy(true);
    try {
      const res = await apiFetch<{
        ok: boolean;
        purgedDealers?: number;
        retainedDealers?: number;
        purgedSchemes?: number;
        retainedSchemes?: number;
      }>(`/api/organizations/${encodeURIComponent(o.id)}/purge`, {
        method: 'DELETE',
        body: { force: true },
      });
      setConfirmPurgeOrgId(null);
      toast.success(
        lang === 'zh-CN'
          ? `已彻底清理组织「${o.name}」（清除 ${res.purgedDealers ?? 0} 个空经销商、${res.purgedSchemes ?? 0} 条空码制；已绑定历史码的资产保留在托管池保障验真）`
          : `Purged "${o.name}" (removed ${res.purgedDealers ?? 0} empty dealers, ${res.purgedSchemes ?? 0} unused schemes; referenced history preserved)`
      );
      await load();
    } catch (err: any) {
      toast.error(err.message);
    } finally {
      setOrgBusy(false);
    }
  };

  const handleToggleOrgPortalAccess = async (o: Organization) => {
    if (!isSuperAdmin || o.status === 'archived') return;
    const nextEnabled = !o.customPortal?.enabled;
    setOrgBusy(true);
    try {
      await apiFetch(`/api/organizations/${encodeURIComponent(o.id)}/portal-access`, {
        method: 'PATCH',
        body: { enabled: nextEnabled },
      });
      toast.success(
        nextEnabled
          ? lang === 'zh-CN'
            ? `已为「${o.name}」开通专属域名与首页权限`
            : `Enabled custom portal for ${o.name}`
          : lang === 'zh-CN'
            ? `已关闭「${o.name}」的专属域名权限`
            : `Disabled custom portal for ${o.name}`
      );
      await load();
    } catch (err: any) {
      toast.error(err.message);
    } finally {
      setOrgBusy(false);
    }
  };

  const loadInvitations = async (o: Organization) => {
    try {
      const res = await apiFetch<{ invitations: OrganizationInvitation[] }>(
        `/api/organizations/${encodeURIComponent(o.id)}/invitations`
      );
      setInvites(res.invitations);
    } catch (err: any) {
      toast.error(err.message || (lang === 'zh-CN' ? '加载邀请失败' : 'Failed to load invitations'));
    }
  };

  const openInvitePanel = async (o: Organization) => {
    setInviteOrg(o);
    setCreatedInviteUrl('');
    setInviteEmail('');
    setInviteRole('viewer');
    setInviteSendEmail(false);
    await loadInvitations(o);
  };

  const handleCreateInvitation = async () => {
    if (!inviteOrg) return;
    if (inviteSendEmail && !inviteEmail.trim()) {
      toast.error(lang === 'zh-CN' ? '发送邮件需要先填写邀请邮箱' : 'Enter an email address to send the invitation by email');
      return;
    }
    setOrgBusy(true);
    try {
      const res = await apiFetch<{
        invitation: OrganizationInvitation;
        emailSent?: boolean;
        emailError?: string;
      }>(
        `/api/organizations/${encodeURIComponent(inviteOrg.id)}/invitations`,
        {
          method: 'POST',
          body: {
            email: inviteEmail.trim(),
            role: inviteRole,
            expiresInHours: Math.max(1, Number(inviteHours) || 168),
            maxUses: Math.max(1, Number(inviteMaxUses) || 1),
            sendEmail: inviteSendEmail,
          },
        }
      );
      const token = res.invitation.token || '';
      setCreatedInviteUrl(`${window.location.origin}/?invite=${encodeURIComponent(token)}`);
      if (inviteSendEmail) {
        if (res.emailSent) {
          toast.success(lang === 'zh-CN' ? '邀请链接已生成并发送邮件（链接仅显示一次）' : 'Invitation created and emailed (shown once)');
        } else {
          toast.error(
            (lang === 'zh-CN' ? '邀请已创建，但邮件发送失败：' : 'Invitation created, but email failed: ') +
              (res.emailError || 'unknown error')
          );
        }
      } else {
        toast.success(lang === 'zh-CN' ? '邀请链接已生成（仅显示一次）' : 'Invitation link created (shown once)');
      }
      await loadInvitations(inviteOrg);
    } catch (err: any) {
      toast.error(err.message);
    } finally {
      setOrgBusy(false);
    }
  };

  const handleRevokeInvitation = async (inv: OrganizationInvitation) => {
    if (!inviteOrg) return;
    if (!window.confirm(lang === 'zh-CN' ? '撤销该邀请链接？撤销后立即失效。' : 'Revoke this invitation link? It stops working immediately.')) return;
    setOrgBusy(true);
    try {
      await apiFetch(
        `/api/organizations/${encodeURIComponent(inviteOrg.id)}/invitations/${encodeURIComponent(inv.id)}`,
        { method: 'DELETE' }
      );
      toast.success(lang === 'zh-CN' ? '邀请已撤销' : 'Invitation revoked');
      await loadInvitations(inviteOrg);
    } catch (err: any) {
      toast.error(err.message);
    } finally {
      setOrgBusy(false);
    }
  };

  const openPermEditor = (u: UserAccount) => {
    setEditingUser(u);
    setEditRole(u.role);
    setEditPerms(new Set(u.permissions));
    setEditGroupId(u.groupId || 'default');
    setEditOrgId(u.orgId || '');
    setEditQuotaOverride(String(u.quotaOverride ?? -1));
  };

  const savePermissions = async () => {
    if (!editingUser) return;
    const patch: Record<string, unknown> = {
      role: editRole,
      permissions: Array.from(editPerms).filter((p) => grantablePerms.includes(p)),
    };
    // User group, per-user quota override, and org transfer are Super Admin ONLY.
    if (isSuperAdmin) {
      const parsedOverride = Number(editQuotaOverride);
      if (!Number.isFinite(parsedOverride) || parsedOverride < -1) {
        toast.error(lang === 'zh-CN' ? '额度必须是 -1（继承分组）或 ≥ 0 的整数' : 'Quota must be -1 (inherit) or >= 0');
        return;
      }
      patch.groupId = editGroupId;
      patch.quotaOverride = parsedOverride;
      patch.orgId = editOrgId;
    }
    try {
      await apiFetch(`/api/users/${editingUser.id}`, {
        method: 'PATCH',
        body: patch,
      });
      toast.success(
        isSuperAdmin
          ? lang === 'zh-CN'
            ? `已更新 ${editingUser.username} 的角色、组织、分组与额度`
            : `Updated role, organization, group and quota for ${editingUser.username}`
          : lang === 'zh-CN'
            ? `已更新本组织成员 ${editingUser.username} 的角色与权限`
            : `Updated role and permissions for ${editingUser.username}`
      );
      setEditingUser(null);
      await load();
    } catch (err: any) {
      toast.error(err.message);
    }
  };

  return (
    <div className="space-y-6">
      <div className="flex flex-wrap items-center justify-between gap-4">
        <div>
          <h1 className="text-xl font-bold tracking-tight text-slate-900 dark:text-slate-100">
            {isSuperAdmin
              ? t('navUsers')
              : lang === 'zh-CN'
                ? `组织成员与角色 · ${currentUser.orgName || '本组织'}`
                : `Team & Roles · ${currentUser.orgName || 'Organization'}`}
          </h1>
          <p className="mt-0.5 text-sm text-slate-500 dark:text-slate-400">
            {isSuperAdmin
              ? lang === 'zh-CN'
                ? '平台超管视图：管理全部组织、用户分组配额档位、公开注册开关及全量 RBAC 权限'
                : 'Super Admin: manage all organizations, quota tiers, public signup policy, and platform RBAC'
              : lang === 'zh-CN'
                ? '组织管理员视图：仅管理本组织内的用户账号、角色权限与成员邀请（用户分组配额仅由平台超管配置）'
                : 'Organization Admin: manage members, roles, and invitations strictly within your organization'}
          </p>
        </div>

        <div className="flex flex-wrap items-center gap-2">
          {canWriteSettings && (
            <button
              type="button"
              onClick={() => void handleToggleRegistration()}
              className={`inline-flex items-center gap-1.5 rounded-lg border px-3.5 py-2 text-xs font-medium transition-colors whitespace-nowrap ${
                allowRegistration
                  ? 'border-emerald-300 bg-emerald-50 text-emerald-800 dark:border-emerald-900 dark:bg-emerald-950/40 dark:text-emerald-300'
                  : 'border-slate-300 bg-white text-slate-700 hover:bg-slate-50 dark:border-slate-700 dark:bg-slate-900 dark:text-slate-200'
              }`}
            >
              <UserCheck className="h-3.5 w-3.5" />
              {lang === 'zh-CN'
                ? `公开注册：${allowRegistration ? '已开启' : '已禁止'}`
                : `Public Signup: ${allowRegistration ? 'On' : 'Disabled'}`}
            </button>
          )}

          {canManageUsers && (isSuperAdmin || !!currentUser.orgId) && (
            <button
              type="button"
              onClick={() => {
                setActiveTab('users');
                setShowCreate(!showCreate);
              }}
              className="inline-flex items-center gap-1.5 rounded-lg bg-blue-700 px-3.5 py-2 text-xs font-medium text-white hover:bg-blue-800 whitespace-nowrap dark:bg-blue-600"
            >
              <Plus className="h-3.5 w-3.5" />
              {lang === 'zh-CN' ? '新建用户' : 'New User'}
            </button>
          )}
        </div>
      </div>

      {/* Sub-tabs: Users | Organizations | Quota Groups (Super Admin) */}
      <div className="flex gap-1 border-b border-slate-200 dark:border-slate-800">
        {canReadUsers && (
          <button
            type="button"
            onClick={() => setActiveTab('users')}
            className={`-mb-px border-b-2 px-3 py-2 text-xs font-medium transition-colors ${
              activeTab === 'users'
                ? 'border-slate-900 text-slate-900 dark:border-slate-100 dark:text-slate-100'
                : 'border-transparent text-slate-500 hover:text-slate-700 dark:text-slate-400 dark:hover:text-slate-200'
            }`}
          >
            {lang === 'zh-CN' ? `用户列表 (${users.length})` : `Users (${users.length})`}
          </button>
        )}
        <button
          type="button"
          onClick={() => setActiveTab('orgs')}
          className={`-mb-px border-b-2 px-3 py-2 text-xs font-medium transition-colors ${
            activeTab === 'orgs'
              ? 'border-slate-900 text-slate-900 dark:border-slate-100 dark:text-slate-100'
              : 'border-transparent text-slate-500 hover:text-slate-700 dark:text-slate-400 dark:hover:text-slate-200'
          }`}
        >
          {lang === 'zh-CN' ? `组织管理 (${orgs.length})` : `Organizations (${orgs.length})`}
        </button>
        {isSuperAdmin && (
          <button
            type="button"
            onClick={() => setActiveTab('groups')}
            className={`-mb-px border-b-2 px-3 py-2 text-xs font-medium transition-colors ${
              activeTab === 'groups'
                ? 'border-slate-900 text-slate-900 dark:border-slate-100 dark:text-slate-100'
                : 'border-transparent text-slate-500 hover:text-slate-700 dark:text-slate-400 dark:hover:text-slate-200'
            }`}
          >
            {lang === 'zh-CN' ? `分组配额 (${groups.length})` : `Quota Tiers (${groups.length})`}
          </button>
        )}
      </div>

      {/* Create User Ergonomic Card Form */}
      {activeTab === 'users' && showCreate && (
        <form
          onSubmit={handleCreate}
          className="rounded-xl border border-slate-200 bg-white p-6 dark:border-slate-800 dark:bg-slate-900 space-y-4"
        >
          <div className="flex items-center justify-between border-b border-slate-100 pb-3 dark:border-slate-800">
            <h2 className="text-base font-semibold text-slate-900 dark:text-slate-100">
              {lang === 'zh-CN' ? '创建平台账号' : 'Create User Account'}
            </h2>
            <button
              type="button"
              aria-label={t('close')}
              onClick={() => setShowCreate(false)}
              className="rounded p-1 text-slate-400 hover:bg-slate-100 dark:hover:bg-slate-800"
            >
              <X className="h-4 w-4" />
            </button>
          </div>

          {createError && (
            <div className="rounded-lg border border-rose-200 bg-rose-50 px-3.5 py-2 text-xs text-rose-700 dark:border-rose-900 dark:bg-rose-950/40 dark:text-rose-300">
              {createError}
            </div>
          )}

          <div className="space-y-4">
            <div className="space-y-1">
              <label htmlFor="u-name" className="block text-sm font-medium text-slate-700 dark:text-slate-300">
                {t('username')}
              </label>
              <input
                id="u-name"
                type="text"
                required
                value={username}
                onChange={(e) => setUsername(e.target.value)}
                className="ergo-input block rounded-lg border border-slate-300 bg-white px-3.5 py-2 text-sm dark:border-slate-700 dark:bg-slate-950 dark:text-slate-100"
              />
            </div>

            <div className="space-y-1">
              <label htmlFor="u-email" className="block text-sm font-medium text-slate-700 dark:text-slate-300">
                {t('email')}
              </label>
              <input
                id="u-email"
                type="email"
                required
                value={email}
                onChange={(e) => setEmail(e.target.value)}
                className="ergo-input block rounded-lg border border-slate-300 bg-white px-3.5 py-2 text-sm dark:border-slate-700 dark:bg-slate-950 dark:text-slate-100"
              />
            </div>

            <div className="space-y-1">
              <label htmlFor="u-display" className="block text-sm font-medium text-slate-700 dark:text-slate-300">
                {t('displayName')}
              </label>
              <input
                id="u-display"
                type="text"
                value={displayName}
                onChange={(e) => setDisplayName(e.target.value)}
                className="ergo-input block rounded-lg border border-slate-300 bg-white px-3.5 py-2 text-sm dark:border-slate-700 dark:bg-slate-950 dark:text-slate-100"
              />
            </div>

            <div className="space-y-1">
              <label htmlFor="u-pass" className="block text-sm font-medium text-slate-700 dark:text-slate-300">
                {t('password')} (min 8)
              </label>
              <input
                id="u-pass"
                type="password"
                required
                minLength={8}
                value={password}
                onChange={(e) => setPassword(e.target.value)}
                className="ergo-input block rounded-lg border border-slate-300 bg-white px-3.5 py-2 text-sm dark:border-slate-700 dark:bg-slate-950 dark:text-slate-100"
              />
            </div>

            <div className="space-y-1">
              <label htmlFor="u-role" className="block text-sm font-medium text-slate-700 dark:text-slate-300">
                {lang === 'zh-CN' ? '默认角色' : 'Role'}
              </label>
              <select
                id="u-role"
                value={role}
                onChange={(e) => setRole(e.target.value as RoleName)}
                className="ergo-input block rounded-lg border border-slate-300 bg-white px-3.5 py-2 text-sm dark:border-slate-700 dark:bg-slate-950 dark:text-slate-100"
              >
                {availableRoles.map((r) => (
                  <option key={r} value={r}>{r}</option>
                ))}
              </select>
            </div>

            {isSuperAdmin && (
              <div className="space-y-1">
                <label htmlFor="u-group" className="block text-sm font-medium text-slate-700 dark:text-slate-300">
                  {lang === 'zh-CN' ? '用户分组（配额档位 · 仅超管）' : 'User Group (Quota Tier · Super Admin)'}
                </label>
                <select
                  id="u-group"
                  value={createGroupId}
                  onChange={(e) => setCreateGroupId(e.target.value)}
                  className="ergo-input block rounded-lg border border-slate-300 bg-white px-3.5 py-2 text-sm dark:border-slate-700 dark:bg-slate-950 dark:text-slate-100"
                >
                  {(groups.length > 0 ? groups : [{ id: 'default', name: 'Default', quota: -1 } as UserGroup]).map((g) => (
                    <option key={g.id} value={g.id}>
                      {g.name}（{g.quota < 0 ? (lang === 'zh-CN' ? '不限' : '∞') : g.quota.toLocaleString()}）
                    </option>
                  ))}
                </select>
              </div>
            )}

            {canAssignOrg && (
              <div className="space-y-1">
                <label htmlFor="u-org" className="block text-sm font-medium text-slate-700 dark:text-slate-300">
                  {lang === 'zh-CN' ? '所属组织（公司 / 团队）' : 'Organization (company / team)'}
                </label>
                <select
                  id="u-org"
                  value={createOrgId}
                  onChange={(e) => setCreateOrgId(e.target.value)}
                  className="ergo-input block rounded-lg border border-slate-300 bg-white px-3.5 py-2 text-sm dark:border-slate-700 dark:bg-slate-950 dark:text-slate-100"
                >
                  <option value="">{lang === 'zh-CN' ? '个人账号（不加入组织）' : 'Personal account (no organization)'}</option>
                  {manageableOrgs.map((o) => (
                    <option key={o.id} value={o.id}>{o.name}</option>
                  ))}
                </select>
                <p className="text-[11px] text-slate-400 dark:text-slate-500">
                  {lang === 'zh-CN'
                    ? '超管可创建独立个人账号或直接分配到指定组织。'
                    : 'Super admins can create standalone personal accounts or assign users to any organization.'}
                </p>
              </div>
            )}
          </div>

          <div className="flex items-center gap-2 pt-2">
            <button
              type="submit"
              className="rounded-lg bg-blue-700 px-4 py-2 text-xs font-medium text-white hover:bg-blue-800 dark:bg-blue-600"
            >
              {t('create')}
            </button>
            <button
              type="button"
              onClick={() => setShowCreate(false)}
              className="rounded-lg border border-slate-300 px-4 py-2 text-xs font-medium text-slate-700 dark:border-slate-700 dark:text-slate-300"
            >
              {t('cancel')}
            </button>
          </div>
        </form>
      )}

      {/* Organization Management (GitHub-style: visible to all authenticated users) */}
      {activeTab === 'orgs' && (
      <section className="rounded-xl border border-slate-200 bg-white p-6 dark:border-slate-800 dark:bg-slate-900 space-y-4">
        <div className="flex items-center gap-2">
          <Building2 className="h-4 w-4 text-emerald-600 dark:text-emerald-400" />
          <h2 className="text-sm font-semibold text-slate-900 dark:text-slate-100">
            {lang === 'zh-CN' ? '组织（公司 / 团队）' : 'Organizations (Company / Team)'}
          </h2>
        </div>
        <p className="text-[11px] leading-relaxed text-slate-400 dark:text-slate-500">
          {lang === 'zh-CN'
            ? '与 GitHub 组织类似：注册账号默认是个人账号，不强制归属组织。你可以在后台随时创建组织——创建者自动成为组织管理员，可邀请成员加入并维护本组织共享码制；也可以通过邀请链接加入现有组织。'
            : 'Like GitHub organizations, accounts start as personal accounts without a mandatory organization. Create an organization here to automatically become its admin, invite members, and manage org-shared code schemes—or join an existing organization via an invite link.'}
        </p>

        {canCreateOrg && (
          <div className="flex flex-wrap items-end gap-2">
            <div className="space-y-1">
              <label className="block text-xs font-medium text-slate-600 dark:text-slate-400">
                {lang === 'zh-CN' ? '组织名称' : 'Organization name'}
              </label>
              <input
                type="text"
                value={orgName}
                onChange={(e) => setOrgName(e.target.value)}
                placeholder={lang === 'zh-CN' ? '如：华东分公司' : 'e.g. East Branch'}
                className="ergo-input rounded-lg border border-slate-300 bg-white px-3 py-1.5 text-sm dark:border-slate-700 dark:bg-slate-950 dark:text-slate-100"
              />
            </div>
            <div className="space-y-1">
              <label className="block text-xs font-medium text-slate-600 dark:text-slate-400">
                {lang === 'zh-CN' ? '描述（可选）' : 'Description (optional)'}
              </label>
              <input
                type="text"
                value={orgDesc}
                onChange={(e) => setOrgDesc(e.target.value)}
                placeholder={lang === 'zh-CN' ? '如：负责华东区销售' : 'e.g. Handles East region sales'}
                className="ergo-input w-56 rounded-lg border border-slate-300 bg-white px-3 py-1.5 text-sm dark:border-slate-700 dark:bg-slate-950 dark:text-slate-100"
              />
            </div>
            <button
              type="button"
              disabled={orgBusy}
              onClick={() => void handleCreateOrganization()}
              className="inline-flex items-center gap-1 rounded-lg bg-emerald-700 px-3 py-1.5 text-xs font-medium text-white hover:bg-emerald-800 disabled:opacity-50 dark:bg-emerald-600"
            >
              <Plus className="h-3.5 w-3.5" />
              {lang === 'zh-CN' ? '新建组织' : 'Create Organization'}
            </button>
          </div>
        )}

        {canAcceptInvite && (
          <div className="rounded-lg border border-blue-100 bg-blue-50/50 p-3 dark:border-blue-950/60 dark:bg-blue-950/20">
            <div className="flex flex-wrap items-end gap-2">
              <div className="min-w-[240px] flex-1 space-y-1">
                <label className="flex items-center gap-1.5 text-xs font-medium text-slate-700 dark:text-slate-300">
                  <KeyRound className="h-3.5 w-3.5 text-blue-600 dark:text-blue-400" />
                  {lang === 'zh-CN' ? '已有邀请链接？直接加入组织' : 'Have an invite link? Join an organization'}
                </label>
                <input
                  type="text"
                  value={joinInviteInput}
                  onChange={(e) => setJoinInviteInput(e.target.value)}
                  placeholder={lang === 'zh-CN' ? '粘贴完整邀请链接或邀请 Token' : 'Paste full invite URL or token'}
                  className="ergo-input w-full rounded-lg border border-slate-300 bg-white px-3 py-1.5 text-xs dark:border-slate-700 dark:bg-slate-950 dark:text-slate-100"
                />
              </div>
              <button
                type="button"
                disabled={orgBusy}
                onClick={() => void handleAcceptInvite()}
                className="inline-flex items-center gap-1 rounded-lg bg-blue-700 px-3 py-1.5 text-xs font-medium text-white hover:bg-blue-800 disabled:opacity-50 dark:bg-blue-600"
              >
                {lang === 'zh-CN' ? '接受邀请' : 'Join Organization'}
              </button>
            </div>
          </div>
        )}

        <div className="overflow-x-auto">
          <table className="w-full text-left text-xs">
            <thead>
              <tr className="border-b border-slate-100 text-slate-500 dark:border-slate-800 dark:text-slate-400">
                <th className="py-2 font-medium">{lang === 'zh-CN' ? '组织' : 'Organization'}</th>
                <th className="py-2 font-medium">{lang === 'zh-CN' ? '状态 / 留存期' : 'Status / Retention'}</th>
                <th className="py-2 font-medium">{lang === 'zh-CN' ? '创建者' : 'Owner'}</th>
                <th className="py-2 font-medium">{lang === 'zh-CN' ? '成员 / 资产' : 'Members / Assets'}</th>
                <th className="py-2 font-medium">{lang === 'zh-CN' ? '专属官网 / 域名' : 'Custom Portal'}</th>
                <th className="py-2 font-medium">{lang === 'zh-CN' ? '成员邀请' : 'Member invites'}</th>
                <th className="py-2 text-right font-medium">{lang === 'zh-CN' ? '操作' : 'Actions'}</th>
              </tr>
            </thead>
            <tbody className="divide-y divide-slate-100 dark:divide-slate-800/80">
              {orgs.length === 0 ? (
                <tr>
                  <td colSpan={7} className="py-6 text-center text-slate-400 dark:text-slate-500">
                    {isSuperAdmin
                      ? lang === 'zh-CN'
                        ? '尚未创建任何组织，可在上方新建。'
                        : 'No organizations yet. Create one above.'
                      : lang === 'zh-CN'
                        ? '你当前为个人账号，尚未加入组织。可在上方创建新组织成为管理员，或粘贴邀请链接加入。'
                        : 'You are currently on a personal account. Create an organization above to become its admin, or accept an invite.'}
                  </td>
                </tr>
              ) : (
                orgs.map((o) => {
                  const isArchived = o.status === 'archived';
                  return (
                  <tr key={o.id} className={isArchived ? 'bg-violet-50/30 dark:bg-violet-950/10' : undefined}>
                    <td className="py-2 font-medium text-slate-800 dark:text-slate-200">
                      <div>
                        {o.name}
                        {o.isOwner && !isArchived && (
                          <span className="ml-2 rounded bg-emerald-50 px-1.5 py-0.5 text-[10px] font-medium text-emerald-700 dark:bg-emerald-950/60 dark:text-emerald-300">
                            {lang === 'zh-CN' ? '创建者' : 'Owner'}
                          </span>
                        )}
                      </div>
                      {o.description && (
                        <div className="mt-0.5 text-[10px] font-normal text-slate-400 dark:text-slate-500">{o.description}</div>
                      )}
                    </td>
                    <td className="py-2">
                      {isArchived ? (
                        <div className="space-y-0.5">
                          <span className="inline-block rounded bg-violet-100 px-1.5 py-0.5 text-[10px] font-medium text-violet-800 dark:bg-violet-950/60 dark:text-violet-300">
                            {lang === 'zh-CN' ? '已归档（超管托管）' : 'Archived (Custody)'}
                          </span>
                          {o.purgeAfter && (
                            <div className="text-[10px] text-slate-500 dark:text-slate-400">
                              {lang === 'zh-CN' ? '冷却至 ' : 'Retain until '}
                              {new Date(o.purgeAfter).toLocaleDateString()}
                            </div>
                          )}
                        </div>
                      ) : (
                        <span className="inline-block rounded bg-emerald-50 px-1.5 py-0.5 text-[10px] font-medium text-emerald-700 dark:bg-emerald-950/60 dark:text-emerald-300">
                          {lang === 'zh-CN' ? '活跃' : 'Active'}
                        </span>
                      )}
                    </td>
                    <td className="py-2 text-slate-500 dark:text-slate-400">{o.createdByName || '—'}</td>
                    <td className="py-2 tabular-nums text-slate-600 dark:text-slate-400">
                      <div>
                        {o.memberCount ?? 0} {lang === 'zh-CN' ? '人' : 'members'}
                      </div>
                      <div className="text-[10px] text-slate-400 dark:text-slate-500">
                        {lang === 'zh-CN'
                          ? `${o.dealerCount ?? 0} 经销商 · ${o.schemeCount ?? 0} 码制`
                          : `${o.dealerCount ?? 0} dealers · ${o.schemeCount ?? 0} schemes`}
                      </div>
                    </td>
                    <td className="py-2">
                      {isArchived ? (
                        <span className="text-[11px] text-slate-400 dark:text-slate-500">
                          {lang === 'zh-CN' ? '已冻结' : 'Frozen'}
                        </span>
                      ) : (
                        <div className="space-y-1">
                          <div className="flex flex-wrap items-center gap-1.5">
                            {isSuperAdmin ? (
                              <button
                                type="button"
                                disabled={orgBusy}
                                onClick={() => void handleToggleOrgPortalAccess(o)}
                                className={`rounded-md border px-2 py-0.5 text-[11px] font-medium transition-colors disabled:opacity-50 ${
                                  o.customPortal?.enabled
                                    ? 'border-emerald-300 bg-emerald-50 text-emerald-700 hover:bg-emerald-100 dark:border-emerald-800 dark:bg-emerald-950/40 dark:text-emerald-300'
                                    : 'border-slate-300 bg-white text-slate-600 hover:border-blue-400 hover:text-blue-700 dark:border-slate-700 dark:bg-slate-900 dark:text-slate-300'
                                }`}
                              >
                                {o.customPortal?.enabled
                                  ? lang === 'zh-CN'
                                    ? '已开通'
                                    : 'Enabled'
                                  : lang === 'zh-CN'
                                    ? '开通权限'
                                    : 'Enable'}
                              </button>
                            ) : (
                              <span
                                className={`text-[11px] font-medium ${
                                  o.customPortal?.enabled
                                    ? 'text-emerald-700 dark:text-emerald-400'
                                    : 'text-slate-400 dark:text-slate-500'
                                }`}
                              >
                                {o.customPortal?.enabled
                                  ? lang === 'zh-CN'
                                    ? '已开通'
                                    : 'Enabled'
                                  : lang === 'zh-CN'
                                    ? '未开通（需超管开启）'
                                    : 'Locked (Super Admin)'}
                              </span>
                            )}
                            {o.customPortal?.enabled && o.canManage && onOpenOrgPortal && (
                              <button
                                type="button"
                                onClick={() => onOpenOrgPortal(o.id)}
                                className="inline-flex items-center gap-1 rounded-md border border-slate-200 bg-white px-2 py-0.5 text-[11px] font-medium text-slate-700 hover:border-blue-400 hover:text-blue-700 dark:border-slate-700 dark:bg-slate-900 dark:text-slate-200"
                              >
                                <Globe className="h-3 w-3" />
                                {lang === 'zh-CN' ? '配置官网' : 'Configure'}
                              </button>
                            )}
                          </div>
                          {o.customPortal?.enabled && o.customPortal.customDomain && (
                            <div className="font-mono text-[10px] text-slate-500 dark:text-slate-400">
                              {o.customPortal.customDomain} ·{' '}
                              {o.customPortal.domainStatus === 'verified'
                                ? lang === 'zh-CN'
                                  ? '已生效'
                                  : 'active'
                                : lang === 'zh-CN'
                                  ? '待验证'
                                  : 'pending'}
                            </div>
                          )}
                        </div>
                      )}
                    </td>
                    <td className="py-2">
                      {isArchived ? (
                        <span className="text-[11px] text-slate-400 dark:text-slate-500">
                          {lang === 'zh-CN' ? '已冻结' : 'Frozen'}
                        </span>
                      ) : o.canManage ? (
                        <button
                          type="button"
                          disabled={orgBusy}
                          onClick={() => void openInvitePanel(o)}
                          className="rounded-md border border-blue-300 bg-blue-50 px-2 py-1 text-[11px] font-medium text-blue-800 hover:bg-blue-100 dark:border-blue-900 dark:bg-blue-950/40 dark:text-blue-200"
                        >
                          {lang === 'zh-CN' ? '邀请成员' : 'Invite member'}
                        </button>
                      ) : (
                        <span className="text-[11px] text-slate-400 dark:text-slate-500">
                          {lang === 'zh-CN' ? '仅管理员可邀请' : 'admin only'}
                        </span>
                      )}
                    </td>
                    <td className="py-2 text-right">
                      {isArchived && isSuperAdmin ? (
                        <div className="inline-flex flex-wrap items-center justify-end gap-1">
                          <button
                            type="button"
                            disabled={orgBusy}
                            onClick={() => void handleRestoreOrganization(o)}
                            className="rounded-md border border-emerald-300 bg-emerald-50 px-2 py-1 text-[11px] font-medium text-emerald-700 hover:bg-emerald-100 disabled:opacity-50 dark:border-emerald-800 dark:bg-emerald-950/40 dark:text-emerald-300"
                          >
                            {lang === 'zh-CN' ? '恢复组织' : 'Restore'}
                          </button>
                          {confirmPurgeOrgId === o.id ? (
                            <>
                              <button
                                type="button"
                                disabled={orgBusy}
                                onClick={() => void handlePurgeOrganization(o)}
                                className="rounded-md bg-rose-600 px-2 py-1 text-[11px] font-medium text-white hover:bg-rose-700 disabled:opacity-50"
                              >
                                {lang === 'zh-CN' ? '确认彻底清理' : 'Confirm Purge'}
                              </button>
                              <button
                                type="button"
                                onClick={() => setConfirmPurgeOrgId(null)}
                                className="rounded-md border border-slate-200 px-2 py-1 text-[11px] text-slate-600 dark:border-slate-700 dark:text-slate-300"
                              >
                                {t('cancel')}
                              </button>
                            </>
                          ) : (
                            <button
                              type="button"
                              disabled={orgBusy}
                              onClick={() => setConfirmPurgeOrgId(o.id)}
                              className="rounded-md border border-rose-200 px-2 py-1 text-[11px] font-medium text-rose-600 hover:bg-rose-50 disabled:opacity-50 dark:border-rose-900 dark:text-rose-400"
                            >
                              {lang === 'zh-CN' ? '彻底清理' : 'Purge'}
                            </button>
                          )}
                        </div>
                      ) : o.canDelete && !isArchived ? (
                        confirmDeleteOrgId === o.id ? (
                          <div className="inline-flex items-center gap-1">
                            <button
                              type="button"
                              disabled={orgBusy}
                              onClick={() => void handleDeleteOrganization(o)}
                              className="rounded-md bg-amber-600 px-2 py-1 text-[11px] font-medium text-white hover:bg-amber-700 disabled:opacity-50"
                            >
                              {lang === 'zh-CN' ? '确认归档' : 'Confirm Archive'}
                            </button>
                            <button
                              type="button"
                              onClick={() => setConfirmDeleteOrgId(null)}
                              className="rounded-md border border-slate-200 px-2 py-1 text-[11px] text-slate-600 dark:border-slate-700 dark:text-slate-300"
                            >
                              {t('cancel')}
                            </button>
                          </div>
                        ) : (
                          <button
                            type="button"
                            disabled={orgBusy}
                            onClick={() => setConfirmDeleteOrgId(o.id)}
                            className="rounded-md border border-slate-200 px-2 py-1 text-[11px] font-medium text-amber-700 hover:border-amber-400 disabled:opacity-50 dark:border-slate-700 dark:text-amber-400"
                          >
                            {lang === 'zh-CN' ? '归档关闭' : 'Archive'}
                          </button>
                        )
                      ) : null}
                    </td>
                  </tr>
                  );
                })
              )}
            </tbody>
          </table>
        </div>
      </section>
      )}

      {activeTab === 'orgs' && inviteOrg && (
        <section className="rounded-xl border border-blue-200 bg-white p-4 dark:border-blue-900 dark:bg-slate-900">
          <div className="flex items-start justify-between gap-3">
            <div>
              <div className="text-sm font-medium text-slate-800 dark:text-slate-100">
                {lang === 'zh-CN' ? `邀请成员加入「${inviteOrg.name}」` : `Invite members to ${inviteOrg.name}`}
              </div>
              <div className="mt-0.5 text-[11px] text-slate-500 dark:text-slate-400">
                {lang === 'zh-CN'
                  ? '邀请链接绑定组织与角色，可设邮箱、有效期与次数；新用户注册或已有个人账号接受邀请后即可加入。'
                  : 'Invites bind the organization and role; optionally restrict email, expiry and uses. New users or existing personal accounts can accept.'}
              </div>
            </div>
            <button
              type="button"
              onClick={() => { setInviteOrg(null); setCreatedInviteUrl(''); setInvites([]); }}
              className="rounded-md p-1 text-slate-400 hover:bg-slate-100 hover:text-slate-700 dark:hover:bg-slate-800 dark:hover:text-slate-200"
            >
              <X size={16} />
            </button>
          </div>

          {createdInviteUrl && (
            <div className="mt-3 rounded-lg border border-emerald-200 bg-emerald-50 p-3 dark:border-emerald-900 dark:bg-emerald-950/30">
              <div className="text-[11px] font-medium text-emerald-800 dark:text-emerald-300">
                {lang === 'zh-CN' ? '邀请链接（仅显示一次，请立即复制）' : 'Invitation link (shown once — copy it now)'}
              </div>
              <div className="mt-2 flex gap-2">
                <input
                  readOnly
                  value={createdInviteUrl}
                  className="min-w-0 flex-1 rounded-md border border-emerald-300 bg-white px-2 py-1.5 text-[11px] text-slate-700 dark:border-emerald-900 dark:bg-slate-950 dark:text-slate-200"
                />
                <button
                  type="button"
                  onClick={() => {
                    void navigator.clipboard?.writeText(createdInviteUrl);
                    toast.success(lang === 'zh-CN' ? '已复制邀请链接' : 'Invitation link copied');
                  }}
                  className="rounded-md bg-emerald-700 px-3 py-1.5 text-[11px] font-medium text-white hover:bg-emerald-800"
                >
                  {lang === 'zh-CN' ? '复制' : 'Copy'}
                </button>
              </div>
            </div>
          )}

          <div className="mt-3 grid grid-cols-1 gap-3 md:grid-cols-4">
            <label className="text-xs">
              <span className="mb-1 block text-slate-600 dark:text-slate-400">
                {lang === 'zh-CN' ? '限定邮箱（可选）' : 'Email (optional)'}
              </span>
              <input
                value={inviteEmail}
                onChange={(e) => setInviteEmail(e.target.value)}
                placeholder="name@company.com"
                className="w-full rounded-lg border border-slate-300 bg-white px-3 py-2 text-xs dark:border-slate-700 dark:bg-slate-950 dark:text-slate-100"
              />
            </label>
            <label className="text-xs">
              <span className="mb-1 block text-slate-600 dark:text-slate-400">{lang === 'zh-CN' ? '角色' : 'Role'}</span>
              <select
                value={inviteRole}
                onChange={(e) => setInviteRole(e.target.value as RoleName)}
                className="w-full rounded-lg border border-slate-300 bg-white px-3 py-2 text-xs dark:border-slate-700 dark:bg-slate-950 dark:text-slate-100"
              >
                {availableRoles.map((r) => (
                  <option key={r} value={r}>{r}</option>
                ))}
              </select>
            </label>
            <label className="text-xs">
              <span className="mb-1 block text-slate-600 dark:text-slate-400">
                {lang === 'zh-CN' ? '有效期（小时）' : 'Expires in (hours)'}
              </span>
              <input
                value={inviteHours}
                onChange={(e) => setInviteHours(e.target.value)}
                inputMode="numeric"
                className="w-full rounded-lg border border-slate-300 bg-white px-3 py-2 text-xs dark:border-slate-700 dark:bg-slate-950 dark:text-slate-100"
              />
            </label>
            <label className="text-xs">
              <span className="mb-1 block text-slate-600 dark:text-slate-400">
                {lang === 'zh-CN' ? '可用次数' : 'Max uses'}
              </span>
              <input
                value={inviteMaxUses}
                onChange={(e) => setInviteMaxUses(e.target.value)}
                inputMode="numeric"
                className="w-full rounded-lg border border-slate-300 bg-white px-3 py-2 text-xs dark:border-slate-700 dark:bg-slate-950 dark:text-slate-100"
              />
            </label>
          </div>
          <div className="mt-3 flex flex-wrap items-center gap-4">
            <label className="inline-flex items-center gap-2 text-xs text-slate-600 dark:text-slate-400">
              <input
                type="checkbox"
                checked={inviteSendEmail}
                onChange={(e) => setInviteSendEmail(e.target.checked)}
                className="h-3.5 w-3.5 rounded border-slate-300 text-blue-600"
              />
              {lang === 'zh-CN' ? '创建后发送邀请邮件（需配置 SMTP）' : 'Email the invitation after creation (requires SMTP)'}
            </label>
            <button
              type="button"
              disabled={orgBusy}
              onClick={() => void handleCreateInvitation()}
              className="inline-flex items-center gap-1 rounded-lg bg-blue-700 px-3 py-2 text-xs font-medium text-white hover:bg-blue-800 disabled:opacity-50"
            >
              <Plus size={14} />
              {lang === 'zh-CN' ? '生成邀请链接' : 'Create invitation'}
            </button>
          </div>

          <div className="mt-4 border-t border-slate-200 pt-3 dark:border-slate-800">
            <div className="mb-2 text-xs font-medium text-slate-700 dark:text-slate-200">
              {lang === 'zh-CN' ? '现有邀请' : 'Existing invitations'}
            </div>
            {invites.length === 0 ? (
              <div className="text-[11px] text-slate-400 dark:text-slate-500">
                {lang === 'zh-CN' ? '暂无邀请记录。' : 'No invitations yet.'}
              </div>
            ) : (
              <div className="overflow-x-auto">
                <table className="w-full text-left text-[11px]">
                  <thead className="text-slate-500 dark:text-slate-400">
                    <tr>
                      <th className="py-1.5 font-medium">{lang === 'zh-CN' ? '邮箱' : 'Email'}</th>
                      <th className="py-1.5 font-medium">{lang === 'zh-CN' ? '角色' : 'Role'}</th>
                      <th className="py-1.5 font-medium">{lang === 'zh-CN' ? '使用' : 'Uses'}</th>
                      <th className="py-1.5 font-medium">{lang === 'zh-CN' ? '到期' : 'Expires'}</th>
                      <th className="py-1.5 font-medium">{lang === 'zh-CN' ? '状态' : 'Status'}</th>
                      <th className="py-1.5 text-right font-medium">{lang === 'zh-CN' ? '操作' : 'Actions'}</th>
                    </tr>
                  </thead>
                  <tbody className="divide-y divide-slate-100 dark:divide-slate-800">
                    {invites.map((inv) => (
                      <tr key={inv.id}>
                        <td className="py-1.5 text-slate-600 dark:text-slate-300">{inv.email || '—'}</td>
                        <td className="py-1.5 text-slate-600 dark:text-slate-300">{inv.role}</td>
                        <td className="py-1.5 tabular-nums text-slate-500">{inv.usedCount}/{inv.maxUses}</td>
                        <td className="py-1.5 text-slate-500">{inv.expiresAt ? new Date(inv.expiresAt).toLocaleString() : '—'}</td>
                        <td className="py-1.5 text-slate-500">{inv.status}</td>
                        <td className="py-1.5 text-right">
                          {inv.status === 'active' && (
                            <button
                              type="button"
                              disabled={orgBusy}
                              onClick={() => void handleRevokeInvitation(inv)}
                              className="rounded border border-rose-200 px-1.5 py-0.5 font-medium text-rose-600 hover:border-rose-400 dark:border-rose-900 dark:text-rose-400"
                            >
                              {lang === 'zh-CN' ? '撤销' : 'Revoke'}
                            </button>
                          )}
                        </td>
                      </tr>
                    ))}
                  </tbody>
                </table>
              </div>
            )}
          </div>
        </section>
      )}

      {/* Quota Tier / User Group Management — STRICTLY Super Admin ONLY */}
      {activeTab === 'groups' && isSuperAdmin && (
        <section className="rounded-xl border border-slate-200 bg-white p-6 dark:border-slate-800 dark:bg-slate-900 space-y-4">
          <div className="flex items-center gap-2">
            <Layers className="h-4 w-4 text-blue-600 dark:text-blue-400" />
            <h2 className="text-sm font-semibold text-slate-900 dark:text-slate-100">
              {lang === 'zh-CN' ? '用户分组配额（仅超级管理员）' : 'User Groups & Quota Tiers (Super Admin Only)'}
            </h2>
          </div>
          <p className="text-[11px] leading-relaxed text-slate-400 dark:text-slate-500">
            {lang === 'zh-CN'
              ? '每个分组设定一个累计可生成码总量，-1 表示不限；仅平台超级管理员可查看、创建和修改分组配额或个人额度覆盖。'
              : 'Each tier sets a lifetime code cap (-1 = unlimited). Only platform super admins may view or modify quota tiers and per-user overrides.'}
          </p>

          <div className="flex flex-wrap items-end gap-2">
            <div className="space-y-1">
              <label className="block text-xs font-medium text-slate-600 dark:text-slate-400">
                {lang === 'zh-CN' ? '分组名称' : 'Group name'}
              </label>
              <input
                type="text"
                value={groupName}
                onChange={(e) => setGroupName(e.target.value)}
                placeholder={lang === 'zh-CN' ? '如：企业客户' : 'e.g. Enterprise'}
                className="ergo-input rounded-lg border border-slate-300 bg-white px-3 py-1.5 text-sm dark:border-slate-700 dark:bg-slate-950 dark:text-slate-100"
              />
            </div>
            <div className="space-y-1">
              <label className="block text-xs font-medium text-slate-600 dark:text-slate-400">
                {lang === 'zh-CN' ? '累计额度（-1 不限）' : 'Lifetime quota (-1 unlimited)'}
              </label>
              <input
                type="number"
                min={-1}
                value={groupQuota}
                onChange={(e) => setGroupQuota(e.target.value)}
                className="ergo-input w-32 rounded-lg border border-slate-300 bg-white px-3 py-1.5 text-sm dark:border-slate-700 dark:bg-slate-950 dark:text-slate-100"
              />
            </div>
            <button
              type="button"
              onClick={() => void handleCreateGroup()}
              className="inline-flex items-center gap-1 rounded-lg bg-blue-700 px-3 py-1.5 text-xs font-medium text-white hover:bg-blue-800 dark:bg-blue-600"
            >
              <Plus className="h-3.5 w-3.5" />
              {lang === 'zh-CN' ? '新增分组' : 'Add Group'}
            </button>
          </div>

          <div className="overflow-x-auto">
            <table className="w-full text-left text-xs">
              <thead>
                <tr className="border-b border-slate-100 text-slate-500 dark:border-slate-800 dark:text-slate-400">
                  <th className="py-2 font-medium">{lang === 'zh-CN' ? '分组' : 'Group'}</th>
                  <th className="py-2 font-medium">{lang === 'zh-CN' ? '累计额度' : 'Lifetime quota'}</th>
                  <th className="py-2 font-medium">{lang === 'zh-CN' ? '成员数' : 'Members'}</th>
                  <th className="py-2 text-right font-medium">{lang === 'zh-CN' ? '操作' : 'Actions'}</th>
                </tr>
              </thead>
              <tbody className="divide-y divide-slate-100 dark:divide-slate-800/80">
                {groups.map((g) => (
                  <tr key={g.id}>
                    <td className="py-2 font-medium text-slate-800 dark:text-slate-200">
                      {g.name}
                      {g.isDefault && (
                        <span className="ml-2 rounded bg-slate-100 px-1.5 py-0.5 text-[10px] text-slate-500 dark:bg-slate-800 dark:text-slate-400">
                          {lang === 'zh-CN' ? '默认' : 'default'}
                        </span>
                      )}
                    </td>
                    <td className="py-2 font-mono tabular-nums text-slate-700 dark:text-slate-300">
                      {editingGroupId === g.id ? (
                        <div className="inline-flex items-center gap-1.5">
                          <input
                            type="number"
                            min={-1}
                            value={editingGroupQuotaDraft}
                            onChange={(e) => setEditingGroupQuotaDraft(e.target.value)}
                            className="w-28 rounded border border-blue-400 bg-white px-2 py-1 text-xs font-mono dark:border-blue-600 dark:bg-slate-950"
                          />
                          <button
                            type="button"
                            onClick={() => void handleSaveGroupQuota(g)}
                            className="rounded bg-blue-700 px-2 py-1 text-[11px] font-medium text-white hover:bg-blue-800"
                          >
                            {t('save')}
                          </button>
                          <button
                            type="button"
                            onClick={() => setEditingGroupId(null)}
                            className="rounded border border-slate-300 px-2 py-1 text-[11px] text-slate-600 dark:border-slate-700 dark:text-slate-300"
                          >
                            {t('cancel')}
                          </button>
                        </div>
                      ) : (
                        g.quota < 0 ? (lang === 'zh-CN' ? '不限' : 'Unlimited') : g.quota.toLocaleString()
                      )}
                    </td>
                    <td className="py-2 tabular-nums text-slate-600 dark:text-slate-400">{g.memberCount}</td>
                    <td className="py-2 text-right">
                      {editingGroupId !== g.id && (
                        <button
                          type="button"
                          onClick={() => startEditGroupQuota(g)}
                          className="rounded-md border border-slate-200 px-2 py-1 text-[11px] font-medium text-slate-600 hover:border-blue-400 hover:text-blue-700 dark:border-slate-700 dark:text-slate-300"
                        >
                          {lang === 'zh-CN' ? '改额度' : 'Edit quota'}
                        </button>
                      )}
                      {!g.isDefault && (
                        <button
                          type="button"
                          onClick={() => void handleDeleteGroup(g)}
                          className="ml-1.5 rounded-md border border-slate-200 px-2 py-1 text-[11px] font-medium text-rose-600 hover:border-rose-400 dark:border-slate-700 dark:text-rose-400"
                        >
                          {lang === 'zh-CN' ? '删除' : 'Delete'}
                        </button>
                      )}
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        </section>
      )}

      {/* Users Table (visible to users with users:read) */}
      {activeTab === 'users' && canReadUsers && (
        <div className="rounded-xl border border-slate-200 bg-white dark:border-slate-800 dark:bg-slate-900 overflow-hidden">
          <div className="overflow-x-auto">
            <table className="w-full text-left text-xs">
              <thead>
                <tr className="border-b border-slate-100 bg-slate-50/70 text-slate-500 dark:border-slate-800 dark:bg-slate-900/60 dark:text-slate-400">
                  <th className="px-5 py-2.5 font-medium">{lang === 'zh-CN' ? '用户' : 'User'}</th>
                  <th className="px-3 py-2.5 font-medium">{lang === 'zh-CN' ? '认证来源' : 'Provider'}</th>
                  <th className="px-3 py-2.5 font-medium">{lang === 'zh-CN' ? '角色 / 权限数' : 'Role / Perms'}</th>
                  <th className="px-3 py-2.5 font-medium">{lang === 'zh-CN' ? '组织' : 'Organization'}</th>
                  {isSuperAdmin && (
                    <th className="px-3 py-2.5 font-medium">{lang === 'zh-CN' ? '分组 / 码额度' : 'Group / Quota'}</th>
                  )}
                  <th className="px-3 py-2.5 font-medium">{lang === 'zh-CN' ? '状态' : 'Status'}</th>
                  {canManageUsers && (
                    <th className="px-5 py-2.5 font-medium text-right">{lang === 'zh-CN' ? '操作' : 'Actions'}</th>
                  )}
                </tr>
              </thead>
              <tbody className="divide-y divide-slate-100 dark:divide-slate-800/80">
                {loading ? (
                  <tr>
                    <td colSpan={(isSuperAdmin ? 6 : 5) + (canManageUsers ? 1 : 0)} className="px-5 py-8 text-center text-slate-500">
                      {t('loading')}
                    </td>
                  </tr>
                ) : (
                  users.map((u) => (
                    <tr key={u.id} className="hover:bg-slate-50/60 dark:hover:bg-slate-800/40">
                      <td className="px-5 py-3">
                        <div className="font-medium text-slate-900 dark:text-slate-100">
                          {u.displayName} <span className="font-mono text-slate-400">(@{u.username})</span>
                        </div>
                        <div className="flex flex-wrap items-center gap-1.5 text-[11px] text-slate-500">
                          <span>{u.email}</span>
                          {u.emailVerified === false ? (
                            <span className="font-medium text-amber-600 dark:text-amber-400">
                              · {lang === 'zh-CN' ? '待邮箱认证' : 'Unverified'}
                            </span>
                          ) : (
                            <span className="text-emerald-600 dark:text-emerald-400">
                              · {lang === 'zh-CN' ? '邮箱已认证' : 'Verified'}
                            </span>
                          )}
                        </div>
                      </td>
                      <td className="px-3 py-3">
                        <div className="font-mono text-slate-600 dark:text-slate-300">
                          {u.provider === 'wimotek_oauth' ? 'Wimotek OAuth' : 'Local Scrypt'}
                        </div>
                        {(u.oauthIdentities ?? []).length > 0 && (
                          <div className="mt-1.5 space-y-1">
                            {(u.oauthIdentities ?? []).map((identity) => {
                              const sole =
                                !u.hasLocalPassword && (u.oauthIdentities ?? []).length === 1;
                              return (
                                <div key={identity.id} className="flex flex-wrap items-center gap-1.5">
                                  <span className="font-mono text-[10px] text-slate-500 dark:text-slate-400">
                                    {identity.provider}:{identity.providerSub.slice(0, 10)}…
                                  </span>
                                  {canManageUsers && (
                                    <button
                                      type="button"
                                      disabled={sole}
                                      title={
                                        sole
                                          ? lang === 'zh-CN'
                                            ? '该账号唯一的登录方式，禁止解绑；请先设置本地密码'
                                            : 'Sole remaining login method; set a local password first'
                                          : lang === 'zh-CN'
                                            ? '解绑后该身份再次登录将走当前注册开关'
                                            : 'After unlinking, next OIDC login follows the registration toggle'
                                      }
                                      onClick={() => void handleUnlink(u, identity.id)}
                                      className="inline-flex items-center gap-1 rounded border border-slate-200 px-1.5 py-0.5 text-[10px] font-medium text-slate-600 hover:border-rose-300 hover:text-rose-700 disabled:cursor-not-allowed disabled:opacity-40 dark:border-slate-700 dark:text-slate-300"
                                    >
                                      <Unlink className="h-3 w-3" />
                                      {lang === 'zh-CN' ? '解绑' : 'Unlink'}
                                    </button>
                                  )}
                                </div>
                              );
                            })}
                            {!u.hasLocalPassword && (u.oauthIdentities ?? []).length === 1 && (
                              <p className="text-[10px] text-amber-600 dark:text-amber-400">
                                {lang === 'zh-CN' ? '唯一登录方式，已锁定解绑' : 'Sole login method — unlink locked'}
                              </p>
                            )}
                          </div>
                        )}
                      </td>
                      <td className="px-3 py-3 font-mono text-slate-700 dark:text-slate-300 tabular-nums">
                        {u.role} · {u.permissions.length} perms
                      </td>
                      <td className="px-3 py-3 tabular-nums">
                        <div className="text-slate-700 dark:text-slate-300">
                          {u.orgName || u.orgId || (lang === 'zh-CN' ? '个人账号' : 'Personal')}
                        </div>
                      </td>
                      {isSuperAdmin && (
                        <td className="px-3 py-3 tabular-nums">
                          <div className="text-slate-700 dark:text-slate-300">{u.groupName || u.groupId || 'default'}</div>
                          <div className="text-[11px] text-slate-500 dark:text-slate-400">
                            {u.role === 'super_admin'
                              ? lang === 'zh-CN' ? '不限（超管）' : 'Unlimited (admin)'
                              : (u.quota ?? -1) < 0
                                ? lang === 'zh-CN' ? '不限' : 'Unlimited'
                                : `${(u.codesCreated ?? 0).toLocaleString()} / ${(u.quota ?? 0).toLocaleString()}`}
                            {u.quotaOverride != null && u.quotaOverride >= 0 && (
                              <span className="ml-1 text-amber-600 dark:text-amber-400" title={lang === 'zh-CN' ? '已单独设定额度' : 'Per-user override'}>
                                ★
                              </span>
                            )}
                          </div>
                        </td>
                      )}
                      <td className="px-3 py-3">
                        <span
                          className={
                            u.status === 'active'
                              ? 'font-medium text-emerald-700 dark:text-emerald-400'
                              : 'font-medium text-rose-700 dark:text-rose-400'
                          }
                        >
                          {t(u.status)}
                        </span>
                      </td>
                      {canManageUsers && (
                        <td className="px-5 py-3 text-right whitespace-nowrap">
                          <div className="inline-flex items-center gap-1.5">
                            <button
                              type="button"
                              onClick={() => openPermEditor(u)}
                              className="inline-flex items-center gap-1 rounded-md border border-slate-200 bg-white px-2.5 py-1 text-xs font-medium text-slate-700 hover:border-blue-400 hover:text-blue-700 dark:border-slate-700 dark:bg-slate-800 dark:text-slate-200"
                            >
                              <Shield className="h-3.5 w-3.5" />
                              {lang === 'zh-CN' ? '权限设置' : 'Permissions'}
                            </button>
                            {u.id !== currentUser.id && (
                              <>
                                <button
                                  type="button"
                                  aria-label={u.status === 'active' ? `Lock ${u.username}` : `Unlock ${u.username}`}
                                  onClick={() => void handleToggleLock(u)}
                                  className="rounded-md border border-slate-200 bg-white p-1.5 text-slate-600 hover:bg-slate-100 dark:border-slate-700 dark:bg-slate-800 dark:text-slate-300"
                                >
                                  {u.status === 'active' ? <Lock className="h-3.5 w-3.5" /> : <Unlock className="h-3.5 w-3.5" />}
                                </button>
                                <button
                                  type="button"
                                  aria-label={`Delete ${u.username}`}
                                  onClick={() => void handleDelete(u)}
                                  className="rounded-md border border-slate-200 bg-white p-1.5 text-rose-600 hover:bg-rose-50 dark:border-slate-700 dark:bg-slate-800 dark:text-rose-400"
                                >
                                  <Trash2 className="h-3.5 w-3.5" />
                                </button>
                              </>
                            )}
                          </div>
                        </td>
                      )}
                    </tr>
                  ))
                )}
              </tbody>
            </table>
          </div>
        </div>
      )}

      {/* Centered Permission Matrix Modal */}
      {editingUser && (
        <div
          role="dialog"
          aria-modal="true"
          aria-label={`Edit permissions for ${editingUser.username}`}
          className="fixed inset-0 z-50 flex items-center justify-center bg-slate-950/60 p-4 backdrop-blur-xs"
        >
          <div className="w-full max-w-lg rounded-xl border border-slate-200 bg-white p-6 shadow-2xl dark:border-slate-800 dark:bg-slate-900">
            <div className="flex items-center justify-between border-b border-slate-200 pb-3 dark:border-slate-800">
              <h2 className="text-base font-semibold text-slate-900 dark:text-slate-100">
                {lang === 'zh-CN' ? `权限配置：${editingUser.displayName}` : `Permissions: ${editingUser.displayName}`}
              </h2>
              <button
                type="button"
                aria-label={t('close')}
                onClick={() => setEditingUser(null)}
                className="rounded p-1 text-slate-400 hover:bg-slate-100 dark:hover:bg-slate-800"
              >
                <X className="h-4 w-4" />
              </button>
            </div>

            <div className="mt-4 space-y-4">
              <div>
                <label htmlFor="modal-role" className="mb-1 block text-xs font-medium text-slate-600 dark:text-slate-400">
                  {lang === 'zh-CN' ? '预设角色模板' : 'Role Preset'}
                </label>
                <select
                  id="modal-role"
                  value={editRole}
                  onChange={(e) => {
                    const next = e.target.value as RoleName;
                    setEditRole(next);
                    setEditPerms(new Set(ROLE_PERMISSIONS[next].filter((p) => grantablePerms.includes(p))));
                  }}
                  className="w-full rounded-lg border border-slate-300 bg-white px-3 py-2 text-sm dark:border-slate-700 dark:bg-slate-950 dark:text-slate-100"
                >
                  {availableRoles.map((r) => (
                    <option key={r} value={r}>{r}</option>
                  ))}
                </select>
              </div>

              {isSuperAdmin && (
                <>
                  <div className="grid grid-cols-2 gap-3">
                    <div>
                      <label htmlFor="modal-group" className="mb-1 block text-xs font-medium text-slate-600 dark:text-slate-400">
                        {lang === 'zh-CN' ? '用户分组（仅超管）' : 'User Group (Super Admin)'}
                      </label>
                      <select
                        id="modal-group"
                        value={editGroupId}
                        onChange={(e) => setEditGroupId(e.target.value)}
                        className="w-full rounded-lg border border-slate-300 bg-white px-3 py-2 text-sm dark:border-slate-700 dark:bg-slate-950 dark:text-slate-100"
                      >
                        {(groups.length > 0 ? groups : [{ id: 'default', name: 'Default' } as UserGroup]).map((g) => (
                          <option key={g.id} value={g.id}>{g.name}</option>
                        ))}
                      </select>
                    </div>
                    <div>
                      <label htmlFor="modal-quota" className="mb-1 block text-xs font-medium text-slate-600 dark:text-slate-400">
                        {lang === 'zh-CN' ? '个人额度覆盖（-1 继承分组）' : 'Quota override (-1 inherit)'}
                      </label>
                      <input
                        id="modal-quota"
                        type="number"
                        min={-1}
                        value={editQuotaOverride}
                        onChange={(e) => setEditQuotaOverride(e.target.value)}
                        className="w-full rounded-lg border border-slate-300 bg-white px-3 py-2 text-sm dark:border-slate-700 dark:bg-slate-950 dark:text-slate-100"
                      />
                    </div>
                  </div>

                  <div className="grid grid-cols-1 gap-3">
                    <div>
                      <label htmlFor="modal-org" className="mb-1 block text-xs font-medium text-slate-600 dark:text-slate-400">
                        {lang === 'zh-CN' ? '所属组织（仅超管可调配）' : 'Organization (Super Admin)'}
                      </label>
                      <select
                        id="modal-org"
                        value={editOrgId}
                        onChange={(e) => setEditOrgId(e.target.value)}
                        className="w-full rounded-lg border border-slate-300 bg-white px-3 py-2 text-sm dark:border-slate-700 dark:bg-slate-950 dark:text-slate-100"
                      >
                        <option value="">
                          {lang === 'zh-CN' ? '个人账号（无所属组织）' : 'Personal account (no organization)'}
                        </option>
                        {manageableOrgs.map((o) => (
                          <option key={o.id} value={o.id}>{o.name}</option>
                        ))}
                      </select>
                    </div>
                  </div>
                </>
              )}

              <div>
                <div className="mb-1.5 text-xs font-medium text-slate-600 dark:text-slate-400">
                  {isSuperAdmin
                    ? lang === 'zh-CN' ? '细粒度权限矩阵' : 'Granular Permissions'
                    : lang === 'zh-CN' ? '可授予权限（仅限您当前持有的组织内权限）' : 'Grantable Permissions (scoped to your holdings)'}
                </div>
                <div className="grid grid-cols-2 gap-2">
                  {grantablePerms.map((perm) => {
                    const checked = editPerms.has(perm);
                    return (
                      <label
                        key={perm}
                        className="flex items-center gap-2 rounded-lg border border-slate-200 px-3 py-2 text-xs font-mono text-slate-700 dark:border-slate-800 dark:text-slate-300"
                      >
                        <input
                          type="checkbox"
                          checked={checked}
                          onChange={() => {
                            setEditPerms((prev) => {
                              const next = new Set(prev);
                              if (next.has(perm)) next.delete(perm);
                              else next.add(perm);
                              return next;
                            });
                          }}
                          className="h-3.5 w-3.5 rounded border-slate-300 text-blue-600"
                        />
                        <span>{perm}</span>
                      </label>
                    );
                  })}
                </div>
              </div>
            </div>

            <div className="mt-6 flex justify-end gap-2 border-t border-slate-200 pt-4 dark:border-slate-800">
              <button
                type="button"
                onClick={() => setEditingUser(null)}
                className="rounded-lg border border-slate-300 px-4 py-2 text-xs font-medium text-slate-700 dark:border-slate-700 dark:text-slate-300"
              >
                {t('cancel')}
              </button>
              <button
                type="button"
                onClick={() => void savePermissions()}
                className="rounded-lg bg-blue-700 px-4 py-2 text-xs font-medium text-white hover:bg-blue-800 dark:bg-blue-600"
              >
                {t('save')}
              </button>
            </div>
          </div>
        </div>
      )}
    </div>
  );
}
