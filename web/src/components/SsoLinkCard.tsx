import React, { useCallback, useEffect, useState } from 'react';
import { KeyRound, Link2, UserPlus } from 'lucide-react';
import type { Language, UserAccount } from '../core/types';
import { apiFetch, ApiError } from '../lib/api';

interface PendingResponse {
  ticket: string;
  allowNewUserRegistration: boolean;
  /** Invitation captured from the OIDC start request (token stays server-side). */
  invitation?: { orgName: string; role: string; email: string; expiresAt: string; invalid?: boolean } | null;
  profile: {
    provider: string;
    email: string;
    emailVerified: boolean;
    displayName: string;
    preferredUsername: string;
  };
}

interface SsoLinkCardProps {
  lang: Language;
  ticket: string;
  returnTo: string;
  onResolved: (token: string, user: UserAccount) => void;
  onCancel: () => void;
}

/**
 * First-time OIDC users land here with a single-use server-side pending ticket.
 * Admin toggle "Allow New User Registration" decides whether the register
 * branch is available; the backend enforces it with 403 registration_disabled.
 */
export function SsoLinkCard({ lang, ticket, returnTo, onResolved, onCancel }: SsoLinkCardProps) {
  const isZh = lang === 'zh-CN';
  const [pending, setPending] = useState<PendingResponse | null>(null);
  const [loadError, setLoadError] = useState<string | null>(null);
  const [mode, setMode] = useState<'bind' | 'register'>('bind');
  const [username, setUsername] = useState('');
  const [displayName, setDisplayName] = useState('');
  const [password, setPassword] = useState('');
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);

  useEffect(() => {
    let alive = true;
    void (async () => {
      try {
        const res = await apiFetch<PendingResponse>(
          `/api/auth/sso/pending?ticket=${encodeURIComponent(ticket)}`
        );
        if (!alive) return;
        setPending(res);
        setDisplayName(res.profile.displayName || '');
        setUsername(res.profile.preferredUsername || res.profile.email.split('@')[0] || '');
        // When registration is off, only binding is allowed. An accepted
        // invitation explicitly authorizes account creation in that org.
        setMode(res.invitation && !res.invitation.invalid ? 'register' : (res.allowNewUserRegistration ? 'register' : 'bind'));
      } catch (err: any) {
        if (alive) setLoadError(err?.message || 'SSO pending profile is invalid or expired');
      }
    })();
    return () => {
      alive = false;
    };
  }, [ticket]);

  const submit = useCallback(
    async (e: React.FormEvent) => {
      e.preventDefault();
      if (!pending) return;
      setBusy(true);
      setError(null);
      try {
        const url = mode === 'bind' ? '/api/auth/sso/bind' : '/api/auth/sso/register';
        const body =
          mode === 'bind'
            ? { ticket, username, password }
            : { ticket, username, displayName, password };
        const res = await apiFetch<{ token: string; user: UserAccount }>(url, {
          method: 'POST',
          body,
        });
        onResolved(res.token, res.user);
      } catch (err: any) {
        const status = err instanceof ApiError ? err.status : 0;
        if (status === 403 || err?.message?.includes('registration_disabled')) {
          setError(
            isZh
              ? '管理员已关闭新用户注册，请绑定已有本地账号或联系管理员。'
              : 'New user registration is disabled. Bind an existing local account or contact an administrator.'
          );
          setMode('bind');
        } else {
          setError(err?.message || (isZh ? '操作失败' : 'Request failed'));
        }
      } finally {
        setBusy(false);
      }
    },
    [pending, mode, ticket, username, password, displayName, onResolved, isZh]
  );

  return (
    <div className="rounded-xl border border-slate-200 bg-white p-6 dark:border-slate-800 dark:bg-slate-900 sm:p-8">
      <div className="mb-6 flex items-center justify-between gap-3">
        <h2 className="text-lg font-semibold text-slate-900 dark:text-slate-100">
          {isZh ? '完成统一身份认证' : 'Finish Unified SSO sign-in'}
        </h2>
        <KeyRound className="h-5 w-5 shrink-0 text-blue-600 dark:text-blue-400" aria-hidden="true" />
      </div>

      {loadError ? (
        <div className="rounded-lg border border-rose-200 bg-rose-50 px-3.5 py-3 text-xs text-rose-700 dark:border-rose-900 dark:bg-rose-950/40 dark:text-rose-300">
          {loadError}
          <button type="button" onClick={onCancel} className="mt-3 block font-medium underline">
            {isZh ? '返回登录' : 'Back to sign in'}
          </button>
        </div>
      ) : !pending ? (
        <div className="py-8 text-center text-sm text-slate-500">{isZh ? '正在加载…' : 'Loading…'}</div>
      ) : (
        <>
          <div className="mb-5 rounded-lg border border-blue-200 bg-blue-50/70 px-3.5 py-3 text-xs text-blue-900 dark:border-blue-900 dark:bg-blue-950/40 dark:text-blue-200">
            <div className="font-semibold">
              {isZh ? '已验证的 Wimotek 身份' : 'Verified Wimotek identity'}
            </div>
            <div className="mt-1 break-all">
              {pending.profile.displayName} · {pending.profile.email || (isZh ? '未提供邮箱' : 'no email')}
              {pending.profile.emailVerified ? ' · ✓ verified' : ''}
            </div>
          </div>

          {pending.invitation && (
            <div className={`mb-5 rounded-lg border px-3.5 py-3 text-xs ${
              pending.invitation.invalid
                ? 'border-rose-200 bg-rose-50 text-rose-700 dark:border-rose-900 dark:bg-rose-950/40 dark:text-rose-300'
                : 'border-emerald-200 bg-emerald-50 text-emerald-800 dark:border-emerald-900 dark:bg-emerald-950/40 dark:text-emerald-300'
            }`}>
              {pending.invitation.invalid ? (
                isZh ? '邀请链接已失效，注册将按默认组织处理或被拒绝。' : 'Invitation is no longer valid.'
              ) : (
                <>
                  <div className="font-semibold">
                    {isZh ? '受邀加入组织' : 'Invited organization'}: {pending.invitation.orgName}
                  </div>
                  <div className="mt-0.5">
                    {isZh ? '角色' : 'Role'}: {pending.invitation.role}
                    {pending.invitation.email ? ` · ${pending.invitation.email}` : ''}
                  </div>
                  {mode === 'bind' && (
                    <div className="mt-1 opacity-80">
                      {isZh ? '绑定已有账号不会改变其所属组织；请使用注册加入受邀组织。' : 'Binding an existing account will not change its organization; register to accept the invitation.'}
                    </div>
                  )}
                </>
              )}
            </div>
          )}

          {/* Mode tabs. Register tab is hidden when the admin toggle is OFF. */}
          <div className="mb-5 flex items-center gap-1 rounded-lg bg-slate-100 p-0.5 dark:bg-slate-800">
            <button
              type="button"
              onClick={() => {
                setMode('bind');
                setError(null);
              }}
              className={`inline-flex flex-1 items-center justify-center gap-1.5 rounded-md px-2 py-1.5 text-xs font-medium transition-colors ${
                mode === 'bind'
                  ? 'bg-white text-slate-900 shadow-xs dark:bg-slate-700 dark:text-white'
                  : 'text-slate-600 dark:text-slate-400'
              }`}
            >
              <Link2 className="h-3.5 w-3.5" />
              {isZh ? '绑定已有本地账号' : 'Bind existing account'}
            </button>
            {pending.allowNewUserRegistration && (
              <button
                type="button"
                onClick={() => {
                  setMode('register');
                  setError(null);
                }}
                className={`inline-flex flex-1 items-center justify-center gap-1.5 rounded-md px-2 py-1.5 text-xs font-medium transition-colors ${
                  mode === 'register'
                    ? 'bg-white text-slate-900 shadow-xs dark:bg-slate-700 dark:text-white'
                    : 'text-slate-600 dark:text-slate-400'
                }`}
              >
                <UserPlus className="h-3.5 w-3.5" />
                {isZh ? '注册新账号' : 'Register new account'}
              </button>
            )}
          </div>

          {!pending.allowNewUserRegistration && (
            <p className="mb-4 rounded-lg border border-amber-200 bg-amber-50 px-3 py-2 text-xs text-amber-800 dark:border-amber-900 dark:bg-amber-950/40 dark:text-amber-200">
              {isZh
                ? '管理员已关闭「允许新用户注册」。请使用已有本地账号完成绑定；没有本地账号请联系管理员。'
                : 'New user registration is disabled by the administrator. Bind an existing local account, or contact an administrator if you do not have one.'}
            </p>
          )}

          {error && (
            <div className="mb-4 rounded-lg border border-rose-200 bg-rose-50 px-3.5 py-2.5 text-xs text-rose-700 dark:border-rose-900 dark:bg-rose-950/40 dark:text-rose-300">
              {error}
            </div>
          )}

          <form onSubmit={submit} className="space-y-4">
            <div className="space-y-1.5">
              <label htmlFor="sso-username" className="block text-sm font-medium text-slate-700 dark:text-slate-300">
                {isZh ? '本地用户名' : 'Local username'}
              </label>
              <input
                id="sso-username"
                type="text"
                required
                minLength={3}
                autoComplete="username"
                value={username}
                onChange={(e) => setUsername(e.target.value)}
                className="ergo-input block rounded-lg border border-slate-300 bg-white px-3.5 py-2 text-sm dark:border-slate-700 dark:bg-slate-950 dark:text-slate-100"
              />
            </div>

            {mode === 'register' && (
              <div className="space-y-1.5">
                <label htmlFor="sso-display" className="block text-sm font-medium text-slate-700 dark:text-slate-300">
                  {isZh ? '显示名称' : 'Display name'}
                </label>
                <input
                  id="sso-display"
                  type="text"
                  value={displayName}
                  onChange={(e) => setDisplayName(e.target.value)}
                  className="ergo-input block rounded-lg border border-slate-300 bg-white px-3.5 py-2 text-sm dark:border-slate-700 dark:bg-slate-950 dark:text-slate-100"
                />
              </div>
            )}

            <div className="space-y-1.5">
              <label htmlFor="sso-password" className="block text-sm font-medium text-slate-700 dark:text-slate-300">
                {mode === 'bind'
                  ? isZh
                    ? '本地账号密码（校验身份）'
                    : 'Local password (verification)'
                  : isZh
                    ? '设置本地密码（可选，建议设置以便解绑保护）'
                    : 'Set a local password (optional, recommended for unlink protection)'}
              </label>
              <input
                id="sso-password"
                type="password"
                required={mode === 'bind'}
                minLength={mode === 'register' ? 0 : 8}
                autoComplete={mode === 'bind' ? 'current-password' : 'new-password'}
                value={password}
                onChange={(e) => setPassword(e.target.value)}
                className="ergo-input block rounded-lg border border-slate-300 bg-white px-3.5 py-2 text-sm dark:border-slate-700 dark:bg-slate-950 dark:text-slate-100"
              />
            </div>

            <div className="flex flex-wrap items-center gap-3 pt-1">
              <button
                type="submit"
                disabled={busy}
                className="inline-flex items-center justify-center gap-2 rounded-lg bg-blue-700 px-4 py-2.5 text-sm font-medium text-white hover:bg-blue-800 disabled:opacity-50 dark:bg-blue-600 dark:hover:bg-blue-500"
              >
                {busy
                  ? isZh
                    ? '处理中…'
                    : 'Working…'
                  : mode === 'bind'
                    ? isZh
                      ? '绑定并登录'
                      : 'Bind & sign in'
                    : isZh
                      ? '注册并登录'
                      : 'Register & sign in'}
              </button>
              <button
                type="button"
                onClick={onCancel}
                className="text-xs font-medium text-slate-500 hover:text-slate-800 dark:text-slate-400 dark:hover:text-slate-200"
              >
                {isZh ? '取消，返回登录' : 'Cancel'}
              </button>
            </div>
          </form>

          {returnTo && returnTo !== '/' && (
            <p className="mt-4 text-[11px] text-slate-400">
              {isZh ? '完成后将返回：' : 'After sign-in you will return to: '}
              <span className="font-mono">{returnTo}</span>
            </p>
          )}
        </>
      )}
    </div>
  );
}
