import React, { useEffect, useState } from 'react';
import {
  ArrowLeft,
  CheckCircle2,
  KeyRound,
  Lock,
  MailCheck,
  Moon,
  RefreshCw,
  ShieldCheck,
  Sun,
} from 'lucide-react';
import type {
  InvitationPreview,
  Language,
  PublicPortalContext,
  ThemeMode,
  UserAccount,
} from '../core/types';
import { useT } from '../i18n/translations';
import { ApiError, apiFetch, setAuthToken } from '../lib/api';
import { LanguageSwitcher } from './LanguageSwitcher';
import { SsoLinkCard } from './SsoLinkCard';
import { useToast } from './ToastProvider';

export interface AuthPageProps {
  lang: Language;
  setLang: (l: Language) => void;
  theme: ThemeMode;
  setTheme: (t: ThemeMode) => void;
  siteName?: string;
  portalContext?: PublicPortalContext | null;
  allowRegistration: boolean;
  wimotekEnabled: boolean;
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
  onAuthenticated: (user: UserAccount) => void;
  onBackToVerify: () => void;
}

type AuthMode = 'login' | 'register' | 'verify-email' | 'forgot';

export function AuthPage({
  lang,
  setLang,
  theme,
  setTheme,
  siteName,
  portalContext,
  allowRegistration,
  wimotekEnabled,
  initialInviteToken,
  ssoPending,
  onSsoResolved,
  onSsoCancel,
  onAuthenticated,
  onBackToVerify,
}: AuthPageProps) {
  const t = useT(lang);
  const toast = useToast();

  const [authMode, setAuthMode] = useState<AuthMode>('login');
  const [username, setUsername] = useState('');
  const [email, setEmail] = useState('');
  const [displayName, setDisplayName] = useState('');
  const [password, setPassword] = useState('');
  const [inviteToken, setInviteToken] = useState('');
  const [invitePreview, setInvitePreview] = useState<InvitationPreview | null>(null);
  const [authError, setAuthError] = useState<string | null>(null);
  const [authNotice, setAuthNotice] = useState<string | null>(null);
  const [authLoading, setAuthLoading] = useState(false);

  // Email verification state
  const [pendingVerifyEmail, setPendingVerifyEmail] = useState('');
  const [verifyCode, setVerifyCode] = useState('');
  const [devVerifyPreview, setDevVerifyPreview] = useState<string | null>(null);
  const [resendingVerify, setResendingVerify] = useState(false);

  // Forgot / Reset password state
  const [forgotStep, setForgotStep] = useState<'request' | 'reset'>('request');
  const [forgotIdentifier, setForgotIdentifier] = useState('');
  const [forgotEmailMasked, setForgotEmailMasked] = useState<string | null>(null);
  const [resetCode, setResetCode] = useState('');
  const [newPassword, setNewPassword] = useState('');
  const [confirmNewPassword, setConfirmNewPassword] = useState('');
  const [devResetPreview, setDevResetPreview] = useState<string | null>(null);

  const brandTitle = portalContext?.isCustomPortal
    ? portalContext.template.brandTitle
    : siteName && siteName !== 'SN Anti-Counterfeit Platform'
      ? siteName
      : t('appTitle');

  useEffect(() => {
    const fromUrl =
      new URLSearchParams(window.location.search).get('invite') || initialInviteToken || '';
    const token = fromUrl.trim();
    if (!token) return;
    setInviteToken(token);
    setAuthMode('register');
    setAuthError(null);
    apiFetch<{ invitation: InvitationPreview }>(`/api/invitations/${encodeURIComponent(token)}`)
      .then((res) => setInvitePreview(res.invitation))
      .catch((err: any) =>
        setAuthError(
          err.message ||
            (lang === 'zh-CN'
              ? '邀请链接无效或已过期'
              : lang === 'ja-JP'
                ? '招待リンクが無効または期限切れです'
                : 'Invitation is invalid or expired')
        )
      );
  }, [initialInviteToken, lang]);

  const switchMode = (next: AuthMode) => {
    setAuthError(null);
    setAuthNotice(null);
    setAuthMode(next);
    if (next === 'forgot') {
      setForgotStep('request');
      setResetCode('');
      setNewPassword('');
      setConfirmNewPassword('');
      setDevResetPreview(null);
      setForgotEmailMasked(null);
    }
  };

  const handleAuthSubmit = async (e: React.FormEvent) => {
    e.preventDefault();
    setAuthError(null);
    setAuthNotice(null);
    setAuthLoading(true);
    try {
      if (authMode === 'login') {
        const res = await apiFetch<{ token: string; user: UserAccount }>('/api/auth/login', {
          method: 'POST',
          body: { username, password },
        });
        setAuthToken(res.token);
        onAuthenticated(res.user);
        toast.success(`${t('signInBtn')} · ${res.user.displayName}`);
      } else if (authMode === 'register') {
        const res = await apiFetch<{
          requiresEmailVerification?: boolean;
          email?: string;
          devVerificationCode?: string;
          token?: string;
          user?: UserAccount;
        }>('/api/auth/register', {
          method: 'POST',
          body: {
            username,
            email,
            displayName,
            password,
            ...(inviteToken ? { inviteToken } : {}),
          },
        });
        if (res.requiresEmailVerification) {
          setPendingVerifyEmail(res.email || email.trim().toLowerCase());
          setVerifyCode('');
          setDevVerifyPreview(res.devVerificationCode || null);
          setAuthMode('verify-email');
          setAuthNotice(
            lang === 'zh-CN'
              ? '账号已创建，请先完成邮箱验证码认证后登录。'
              : lang === 'ja-JP'
                ? 'アカウントを作成しました。メール認証コードを入力して認証を完了してください。'
                : 'Account created. Verify your email address with the 6-digit code to sign in.'
          );
          toast.info(
            lang === 'zh-CN'
              ? '验证码已发送至注册邮箱'
              : lang === 'ja-JP'
                ? '認証コードを送信しました'
                : 'Verification code sent to your email'
          );
        } else if (res.token && res.user) {
          setAuthToken(res.token);
          onAuthenticated(res.user);
          toast.success(lang === 'zh-CN' ? '账号注册并登录成功' : 'Account registered');
        }
      }
    } catch (err: any) {
      if (err instanceof ApiError && err.data?.code === 'EMAIL_NOT_VERIFIED') {
        const targetEmail = err.data?.email || email || username;
        setPendingVerifyEmail(targetEmail);
        setVerifyCode('');
        setDevVerifyPreview(err.data?.devVerificationCode || null);
        setAuthMode('verify-email');
        setAuthError(
          lang === 'zh-CN'
            ? '该账号邮箱尚未认证，请输入邮箱验证码完成认证后即可登录。'
            : lang === 'ja-JP'
              ? 'メールアドレスが未認証です。認証コードを入力してください。'
              : 'Your email address is not verified yet. Enter the verification code to activate your account.'
        );
      } else {
        setAuthError(err.message || 'Authentication failed');
      }
    } finally {
      setAuthLoading(false);
    }
  };

  const handleVerifyEmailSubmit = async (e: React.FormEvent) => {
    e.preventDefault();
    setAuthError(null);
    setAuthNotice(null);
    if (!pendingVerifyEmail.trim() || !verifyCode.trim()) {
      setAuthError(
        lang === 'zh-CN'
          ? '请输入邮箱地址和 6 位验证码'
          : 'Please enter your email and 6-digit verification code'
      );
      return;
    }
    setAuthLoading(true);
    try {
      const res = await apiFetch<{ ok: boolean; token: string; user: UserAccount }>(
        '/api/auth/verify-email',
        {
          method: 'POST',
          body: { email: pendingVerifyEmail.trim(), code: verifyCode.trim() },
        }
      );
      setAuthToken(res.token);
      onAuthenticated(res.user);
      toast.success(
        lang === 'zh-CN'
          ? '邮箱认证成功，欢迎进入控制台'
          : lang === 'ja-JP'
            ? 'メール認証が完了しました'
            : 'Email verified and signed in'
      );
    } catch (err: any) {
      setAuthError(err.message || 'Email verification failed');
    } finally {
      setAuthLoading(false);
    }
  };

  const handleResendVerification = async () => {
    if (!pendingVerifyEmail.trim()) return;
    setResendingVerify(true);
    setAuthError(null);
    try {
      const res = await apiFetch<{ ok: boolean; devVerificationCode?: string }>(
        '/api/auth/resend-verification',
        {
          method: 'POST',
          body: { email: pendingVerifyEmail.trim() },
        }
      );
      if (res.devVerificationCode) {
        setDevVerifyPreview(res.devVerificationCode);
      }
      setAuthNotice(
        lang === 'zh-CN'
          ? '新的邮箱验证码已发送，请查收。'
          : lang === 'ja-JP'
            ? '新しい認証コードを再送信しました。'
            : 'A new verification code has been sent.'
      );
      toast.success(lang === 'zh-CN' ? '验证码已重新发送' : 'Verification code re-sent');
    } catch (err: any) {
      setAuthError(err.message || 'Failed to resend verification code');
    } finally {
      setResendingVerify(false);
    }
  };

  const handleForgotRequest = async (e: React.FormEvent) => {
    e.preventDefault();
    setAuthError(null);
    setAuthNotice(null);
    if (!forgotIdentifier.trim()) {
      setAuthError(
        lang === 'zh-CN'
          ? '请输入绑定的用户名或邮箱地址'
          : 'Please enter your username or email address'
      );
      return;
    }
    setAuthLoading(true);
    try {
      const res = await apiFetch<{
        ok: boolean;
        emailMasked?: string;
        devResetCode?: string;
      }>('/api/auth/forgot-password', {
        method: 'POST',
        body: { identifier: forgotIdentifier.trim() },
      });
      setForgotEmailMasked(res.emailMasked || null);
      setDevResetPreview(res.devResetCode || null);
      setForgotStep('reset');
      setAuthNotice(
        lang === 'zh-CN'
          ? `若账号存在，6 位重置验证码已发送至${res.emailMasked ? ` ${res.emailMasked}` : '注册邮箱'}（15 分钟内有效）。`
          : lang === 'ja-JP'
            ? '該当するアカウントが存在する場合、6桁の再設定コードを登録メールへ送信しました（15分間有効）。'
            : `If an active account matches, a 6-digit reset code was sent${res.emailMasked ? ` to ${res.emailMasked}` : ''} (valid for 15 minutes).`
      );
    } catch (err: any) {
      setAuthError(err.message || 'Failed to request password reset');
    } finally {
      setAuthLoading(false);
    }
  };

  const handleResetPasswordSubmit = async (e: React.FormEvent) => {
    e.preventDefault();
    setAuthError(null);
    setAuthNotice(null);
    if (newPassword.length < 8) {
      setAuthError(
        lang === 'zh-CN'
          ? '新密码长度不能少于 8 位'
          : 'New password must be at least 8 characters'
      );
      return;
    }
    if (newPassword !== confirmNewPassword) {
      setAuthError(
        lang === 'zh-CN' ? '两次输入的新密码不一致' : 'New passwords do not match'
      );
      return;
    }
    setAuthLoading(true);
    try {
      await apiFetch<{ ok: boolean }>('/api/auth/reset-password', {
        method: 'POST',
        body: {
          identifier: forgotIdentifier.trim(),
          code: resetCode.trim(),
          newPassword,
        },
      });
      setUsername(forgotIdentifier.trim());
      setPassword('');
      setAuthMode('login');
      setAuthNotice(
        lang === 'zh-CN'
          ? '密码已重置成功，请使用新密码登录。'
          : lang === 'ja-JP'
            ? 'パスワードを再設定しました。新しいパスワードでログインしてください。'
            : 'Password has been reset. Please sign in with your new password.'
      );
      toast.success(lang === 'zh-CN' ? '密码重置成功' : 'Password reset complete');
    } catch (err: any) {
      setAuthError(err.message || 'Failed to reset password');
    } finally {
      setAuthLoading(false);
    }
  };

  /**
   * Unified SSO starts at the server-side /login endpoint, which performs OIDC
   * discovery + PKCE S256.
   */
  const startSso = () => {
    const raw = `${window.location.pathname}${window.location.search}`;
    const returnTo = raw.startsWith('/') && !raw.startsWith('//') ? raw : '/';
    const params = new URLSearchParams({ returnTo });
    if (inviteToken.trim()) params.set('invite', inviteToken.trim());
    window.location.assign(`/login?${params.toString()}`);
  };

  const capabilities =
    lang === 'zh-CN'
      ? [
          '加密生码与多码制批次管理（CSPRNG + HMAC-SHA256）',
          'OpenEPCIS 2.0 供应链事件追踪与经销商串货治理',
          '组织专属域名绑定、DNS 解析认证与品牌官网模板',
          'GeoIP 异地高危预警、企业 ERP API 与 MCP 协议集成',
        ]
      : lang === 'ja-JP'
        ? [
            '暗号シリアル発行・マルチスキームバッチ管理（CSPRNG + HMAC-SHA256）',
            'OpenEPCIS 2.0 流通履歴追跡および正規代理店・保証管理',
            '組織専用ドメイン検証およびブランド公式ページテンプレート',
            'GeoIP 複数地域リスク検知・ERP API・MCP 連携',
          ]
        : [
            'Cryptographic batch generation & multi-scheme management (CSPRNG + HMAC-SHA256)',
            'OpenEPCIS 2.0 provenance ledger, dealer authorization & warranty lifecycle',
            'Organization custom domain DNS verification & white-label homepage templates',
            'GeoIP anomaly alerting, enterprise ERP REST API & MCP integration',
          ];

  const cardHeading =
    authMode === 'login'
      ? t('signInTitle')
      : authMode === 'register'
        ? t('registerTitle')
        : authMode === 'verify-email'
          ? lang === 'zh-CN'
            ? '认证用户邮箱'
            : lang === 'ja-JP'
              ? 'メールアドレス認証'
              : 'Verify Your Email'
          : lang === 'zh-CN'
            ? '重置登录密码'
            : lang === 'ja-JP'
              ? 'パスワードの再設定'
              : 'Reset Password';

  const cardSubheading =
    authMode === 'login'
      ? lang === 'zh-CN'
        ? '使用已认证的账号密码或企业统一身份登录'
        : lang === 'ja-JP'
          ? '認証済みアカウントまたは統合 SSO でログイン'
          : 'Sign in with your verified account or enterprise SSO'
      : authMode === 'register'
        ? lang === 'zh-CN'
          ? '注册后需完成邮箱验证码认证方可登录控制台'
          : lang === 'ja-JP'
            ? '登録後、メール認証を完了するとログインできます'
            : 'Email verification is required after registration before signing in'
        : authMode === 'verify-email'
          ? lang === 'zh-CN'
            ? '输入发送至您邮箱的 6 位验证码以激活账号'
            : lang === 'ja-JP'
              ? 'メールに送信された 6 桁の認証コードを入力してください'
              : 'Enter the 6-digit verification code sent to your mailbox'
          : lang === 'zh-CN'
            ? '通过已注册邮箱获取一次性验证码重置密码'
            : lang === 'ja-JP'
              ? '登録メールアドレス宛の再設定コードでパスワードを更新します'
              : 'Request a one-time code to securely reset your password';

  return (
    <div
      data-testid="auth-page"
      className="flex min-h-screen flex-col bg-slate-50 text-slate-900 dark:bg-slate-950 dark:text-slate-100"
    >
      {/* Clean Single-Row Top Bar */}
      <header className="sticky top-0 z-30 border-b border-slate-200/80 bg-white/95 backdrop-blur-sm dark:border-slate-800/80 dark:bg-slate-950/95">
        <div className="mx-auto flex h-16 max-w-[1280px] items-center justify-between gap-6 px-4 sm:px-6 lg:px-8">
          <button
            type="button"
            onClick={onBackToVerify}
            className="inline-flex items-center gap-2.5 text-left whitespace-nowrap shrink-0 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-blue-600 rounded-md"
          >
            <ShieldCheck className="h-5 w-5 text-blue-700 dark:text-blue-400" aria-hidden="true" />
            <span className="font-display text-base font-bold tracking-tight text-slate-950 dark:text-white">
              {brandTitle}
            </span>
          </button>

          <div className="flex items-center gap-2.5 shrink-0">
            <button
              type="button"
              onClick={onBackToVerify}
              className="inline-flex h-8 items-center gap-1.5 rounded-lg border border-slate-200 bg-white px-3 text-xs font-medium text-slate-700 transition-colors hover:bg-slate-50 hover:text-slate-950 whitespace-nowrap shrink-0 dark:border-slate-700 dark:bg-slate-900 dark:text-slate-200 dark:hover:bg-slate-800"
            >
              <ArrowLeft className="h-3.5 w-3.5" aria-hidden="true" />
              <span>
                {lang === 'zh-CN'
                  ? '返回真伪查验首页'
                  : lang === 'ja-JP'
                    ? '真贋照合トップへ戻る'
                    : 'Back to Verification'}
              </span>
            </button>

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
        </div>
      </header>

      {/* Main Dedicated Sign-In Layout */}
      <main className="mx-auto flex w-full max-w-[1160px] flex-1 items-center px-4 py-10 sm:px-6 lg:px-8 lg:py-16">
        <div className="grid w-full grid-cols-1 items-center gap-10 lg:grid-cols-12 lg:gap-14">
          {/* Left Context Column */}
          <div className="lg:col-span-6 space-y-6">
            <div>
              <p className="text-xs font-medium text-blue-700 dark:text-blue-400">
                {lang === 'zh-CN'
                  ? '品牌与企业管理入口 · RBAC 权限隔离'
                  : lang === 'ja-JP'
                    ? '企業・ブランド管理ポータル · RBAC 権限分離'
                    : 'Enterprise Brand Portal · Organization RBAC'}
              </p>
              <h1 className="mt-2.5 font-display text-3xl font-bold tracking-tight text-slate-950 dark:text-white sm:text-4xl">
                {lang === 'zh-CN'
                  ? '登录企业防伪溯源控制台'
                  : lang === 'ja-JP'
                    ? '企業管理コンソールにログイン'
                    : 'Sign in to the Enterprise Console'}
              </h1>
              <p className="mt-3 max-w-lg text-sm leading-relaxed text-slate-600 dark:text-slate-400">
                {lang === 'zh-CN'
                  ? '面向品牌方、生产运营与审计团队的专属管理后台。消费者进行产品真伪查验无需登录，可随时返回首页直接查询。'
                  : lang === 'ja-JP'
                    ? 'ブランド担当者・生産運用・監査チーム向けの管理画面です。消費者向けの製品真贋照合はログイン不要でトップページからご利用いただけます。'
                    : 'Dedicated workspace for brand owners, supply-chain operators, and auditors. Consumers checking product authenticity never need an account.'}
              </p>
            </div>

            <ul className="space-y-3 border-t border-slate-200 pt-6 text-sm text-slate-700 dark:border-slate-800 dark:text-slate-300">
              {capabilities.map((item) => (
                <li key={item} className="flex items-start gap-2.5">
                  <CheckCircle2
                    className="mt-0.5 h-4 w-4 shrink-0 text-blue-700 dark:text-blue-400"
                    aria-hidden="true"
                  />
                  <span>{item}</span>
                </li>
              ))}
            </ul>

            <div className="pt-2">
              <button
                type="button"
                onClick={onBackToVerify}
                className="inline-flex items-center gap-1.5 text-sm font-medium text-blue-700 transition-colors hover:text-blue-800 hover:underline dark:text-blue-400 dark:hover:text-blue-300"
              >
                <ArrowLeft className="h-4 w-4" aria-hidden="true" />
                <span>
                  {lang === 'zh-CN'
                    ? '仅需查询产品真伪？返回公共查验中心'
                    : lang === 'ja-JP'
                      ? '製品の真贋確認のみですか？公開照合センターへ戻る'
                      : 'Only checking a product code? Return to public verification'}
                </span>
              </button>
            </div>
          </div>

          {/* Right Auth Form Column */}
          <div className="lg:col-span-6">
            {ssoPending && onSsoResolved && onSsoCancel ? (
              <SsoLinkCard
                lang={lang}
                ticket={ssoPending.ticket}
                returnTo={ssoPending.returnTo}
                onResolved={onSsoResolved}
                onCancel={onSsoCancel}
              />
            ) : (
              <div className="rounded-2xl border border-slate-200/90 bg-white p-6 shadow-xs dark:border-slate-800 dark:bg-slate-900 sm:p-8">
                <div className="mb-6 flex items-center justify-between gap-4 border-b border-slate-100 pb-4 dark:border-slate-800">
                  <div>
                    <h2 className="font-display text-lg font-semibold text-slate-950 dark:text-white">
                      {cardHeading}
                    </h2>
                    <p className="mt-0.5 text-xs text-slate-500 dark:text-slate-400">
                      {cardSubheading}
                    </p>
                  </div>
                  {authMode === 'verify-email' ? (
                    <MailCheck className="h-5 w-5 shrink-0 text-blue-600 dark:text-blue-400" aria-hidden="true" />
                  ) : (
                    <Lock className="h-5 w-5 shrink-0 text-slate-400" aria-hidden="true" />
                  )}
                </div>

                {authError && (
                  <div
                    role="alert"
                    className="mb-5 rounded-lg border border-rose-200 bg-rose-50 px-3.5 py-2.5 text-xs text-rose-700 dark:border-rose-900 dark:bg-rose-950/40 dark:text-rose-300"
                  >
                    {authError}
                  </div>
                )}

                {authNotice && (
                  <div
                    role="status"
                    className="mb-5 rounded-lg border border-emerald-200 bg-emerald-50 px-3.5 py-2.5 text-xs text-emerald-800 dark:border-emerald-900 dark:bg-emerald-950/40 dark:text-emerald-200"
                  >
                    {authNotice}
                  </div>
                )}

                {/* MODE 1 & 2: Login / Register */}
                {(authMode === 'login' || authMode === 'register') && (
                  <>
                    <form onSubmit={handleAuthSubmit} className="space-y-4">
                      <div className="space-y-1.5">
                        <label
                          htmlFor="auth-username"
                          className="block text-sm font-medium text-slate-700 dark:text-slate-300"
                        >
                          {authMode === 'login'
                            ? lang === 'zh-CN'
                              ? '用户名或邮箱'
                              : lang === 'ja-JP'
                                ? 'ユーザー名またはメール'
                                : 'Username or Email'
                            : t('username')}
                        </label>
                        <input
                          id="auth-username"
                          type="text"
                          required
                          autoComplete="username"
                          value={username}
                          onChange={(e) => setUsername(e.target.value)}
                          className="block w-full rounded-lg border border-slate-300 bg-white px-3.5 py-2.5 text-sm text-slate-900 focus:border-blue-600 focus:outline-none focus:ring-2 focus:ring-blue-600/20 dark:border-slate-700 dark:bg-slate-950 dark:text-slate-100"
                        />
                      </div>

                      {authMode === 'register' && (
                        <>
                          <div className="space-y-1.5">
                            <label
                              htmlFor="auth-email"
                              className="block text-sm font-medium text-slate-700 dark:text-slate-300"
                            >
                              {t('email')}
                            </label>
                            <input
                              id="auth-email"
                              type="email"
                              required
                              autoComplete="email"
                              value={email}
                              onChange={(e) => setEmail(e.target.value)}
                              className="block w-full rounded-lg border border-slate-300 bg-white px-3.5 py-2.5 text-sm text-slate-900 focus:border-blue-600 focus:outline-none focus:ring-2 focus:ring-blue-600/20 dark:border-slate-700 dark:bg-slate-950 dark:text-slate-100"
                            />
                            <p className="text-[11px] text-slate-500 dark:text-slate-400">
                              {lang === 'zh-CN'
                                ? '将向此邮箱发送 6 位认证码，认证通过后才可登录。'
                                : lang === 'ja-JP'
                                  ? 'このメールアドレスに 6 桁の認証コードを送信します。'
                                  : 'A 6-digit verification code will be sent to verify this email.'}
                            </p>
                          </div>
                          <div className="space-y-1.5">
                            <label
                              htmlFor="auth-display"
                              className="block text-sm font-medium text-slate-700 dark:text-slate-300"
                            >
                              {t('displayName')}
                            </label>
                            <input
                              id="auth-display"
                              type="text"
                              value={displayName}
                              onChange={(e) => setDisplayName(e.target.value)}
                              className="block w-full rounded-lg border border-slate-300 bg-white px-3.5 py-2.5 text-sm text-slate-900 focus:border-blue-600 focus:outline-none focus:ring-2 focus:ring-blue-600/20 dark:border-slate-700 dark:bg-slate-950 dark:text-slate-100"
                            />
                          </div>
                          {inviteToken && (
                            <div className="rounded-lg border border-blue-200 bg-blue-50 px-3.5 py-2.5 text-xs text-blue-800 dark:border-blue-900 dark:bg-blue-950/40 dark:text-blue-200">
                              {invitePreview ? (
                                <>
                                  <div className="font-medium">
                                    {lang === 'zh-CN' ? '受邀加入组织' : 'Invited organization'}:{' '}
                                    {invitePreview.orgName}
                                  </div>
                                  <div className="mt-0.5 opacity-80">
                                    {lang === 'zh-CN' ? '角色' : 'Role'}: {invitePreview.role}
                                    {invitePreview.email ? ` · ${invitePreview.email}` : ''}
                                  </div>
                                </>
                              ) : (
                                <div>
                                  {lang === 'zh-CN' ? '正在校验邀请链接…' : 'Validating invitation…'}
                                </div>
                              )}
                            </div>
                          )}
                        </>
                      )}

                      <div className="space-y-1.5">
                        <div className="flex items-center justify-between gap-2">
                          <label
                            htmlFor="auth-password"
                            className="block text-sm font-medium text-slate-700 dark:text-slate-300"
                          >
                            {t('password')}
                          </label>
                          {authMode === 'login' && (
                            <button
                              type="button"
                              onClick={() => {
                                setForgotIdentifier(username.trim());
                                switchMode('forgot');
                              }}
                              className="text-xs font-medium text-blue-700 hover:underline dark:text-blue-400"
                            >
                              {lang === 'zh-CN'
                                ? '忘记密码？'
                                : lang === 'ja-JP'
                                  ? 'パスワードをお忘れですか？'
                                  : 'Forgot password?'}
                            </button>
                          )}
                        </div>
                        <input
                          id="auth-password"
                          type="password"
                          required
                          minLength={authMode === 'register' ? 8 : undefined}
                          autoComplete={authMode === 'login' ? 'current-password' : 'new-password'}
                          value={password}
                          onChange={(e) => setPassword(e.target.value)}
                          className="block w-full rounded-lg border border-slate-300 bg-white px-3.5 py-2.5 text-sm text-slate-900 focus:border-blue-600 focus:outline-none focus:ring-2 focus:ring-blue-600/20 dark:border-slate-700 dark:bg-slate-950 dark:text-slate-100"
                        />
                      </div>

                      <div className="pt-1">
                        <button
                          type="submit"
                          disabled={authLoading}
                          className="inline-flex w-full items-center justify-center rounded-lg bg-blue-700 px-4 py-2.5 text-sm font-semibold text-white transition-colors hover:bg-blue-800 disabled:opacity-50 dark:bg-blue-600 dark:hover:bg-blue-500"
                        >
                          {authLoading
                            ? t('loading')
                            : authMode === 'login'
                              ? t('signInBtn')
                              : t('registerBtn')}
                        </button>
                      </div>
                    </form>

                    {wimotekEnabled && (
                      <div className="mt-5 border-t border-slate-200 pt-5 dark:border-slate-800">
                        <button
                          type="button"
                          disabled={authLoading}
                          onClick={startSso}
                          className="inline-flex w-full items-center justify-center gap-2 rounded-lg border border-slate-300 bg-white px-4 py-2.5 text-sm font-medium text-slate-800 transition-colors hover:bg-slate-50 dark:border-slate-700 dark:bg-slate-800 dark:text-slate-100 dark:hover:bg-slate-700"
                        >
                          <KeyRound className="h-4 w-4 text-blue-600 dark:text-blue-400" />
                          <span>
                            {lang === 'zh-CN'
                              ? '使用统一 SSO 登录'
                              : lang === 'ja-JP'
                                ? '統合 SSO でサインイン'
                                : 'Sign in with Unified SSO'}
                          </span>
                        </button>
                      </div>
                    )}

                    <div className="mt-5 flex flex-wrap items-center justify-between gap-2 border-t border-slate-100 pt-4 text-xs text-slate-500 dark:border-slate-800 dark:text-slate-400">
                      {allowRegistration ? (
                        <button
                          type="button"
                          onClick={() => switchMode(authMode === 'login' ? 'register' : 'login')}
                          className="font-medium text-blue-700 hover:underline dark:text-blue-400"
                        >
                          {authMode === 'login' ? t('switchToRegister') : t('switchToLogin')}
                        </button>
                      ) : (
                        <p>{t('registrationDisabledHint')}</p>
                      )}
                    </div>
                  </>
                )}

                {/* MODE 3: Email Verification */}
                {authMode === 'verify-email' && (
                  <form onSubmit={handleVerifyEmailSubmit} className="space-y-4">
                    <div className="space-y-1.5">
                      <label
                        htmlFor="verify-email-address"
                        className="block text-sm font-medium text-slate-700 dark:text-slate-300"
                      >
                        {t('email')}
                      </label>
                      <input
                        id="verify-email-address"
                        type="email"
                        required
                        value={pendingVerifyEmail}
                        onChange={(e) => setPendingVerifyEmail(e.target.value)}
                        className="block w-full rounded-lg border border-slate-300 bg-white px-3.5 py-2.5 text-sm text-slate-900 focus:border-blue-600 focus:outline-none focus:ring-2 focus:ring-blue-600/20 dark:border-slate-700 dark:bg-slate-950 dark:text-slate-100"
                      />
                    </div>

                    {devVerifyPreview && (
                      <div className="rounded-lg border border-blue-200 bg-blue-50/80 px-3.5 py-2.5 text-xs text-blue-900 dark:border-blue-900 dark:bg-blue-950/40 dark:text-blue-200">
                        <div className="font-medium">
                          {lang === 'zh-CN'
                            ? '模拟环境邮箱验证码预览（未配置 SMTP 时用于调试）：'
                            : 'Sandbox Email Verification Code Preview:'}
                        </div>
                        <div className="mt-1 flex items-center justify-between gap-2">
                          <span
                            data-testid="dev-verify-code"
                            className="font-mono text-base font-bold tracking-widest tabular-nums"
                          >
                            {devVerifyPreview}
                          </span>
                          <button
                            type="button"
                            onClick={() => setVerifyCode(devVerifyPreview)}
                            className="font-medium text-blue-700 underline hover:text-blue-900 dark:text-blue-300"
                          >
                            {lang === 'zh-CN' ? '填入验证码' : 'Auto-fill'}
                          </button>
                        </div>
                      </div>
                    )}

                    <div className="space-y-1.5">
                      <label
                        htmlFor="verify-email-code"
                        className="block text-sm font-medium text-slate-700 dark:text-slate-300"
                      >
                        {lang === 'zh-CN'
                          ? '6 位邮箱验证码'
                          : lang === 'ja-JP'
                            ? '6 桁メール認証コード'
                            : '6-Digit Verification Code'}
                      </label>
                      <input
                        id="verify-email-code"
                        type="text"
                        inputMode="numeric"
                        required
                        maxLength={8}
                        placeholder="000000"
                        value={verifyCode}
                        onChange={(e) => setVerifyCode(e.target.value)}
                        className="block w-full rounded-lg border border-slate-300 bg-white px-3.5 py-2.5 font-mono text-base tracking-widest text-slate-900 focus:border-blue-600 focus:outline-none focus:ring-2 focus:ring-blue-600/20 dark:border-slate-700 dark:bg-slate-950 dark:text-slate-100"
                      />
                    </div>

                    <button
                      type="submit"
                      disabled={authLoading}
                      className="inline-flex w-full items-center justify-center rounded-lg bg-blue-700 px-4 py-2.5 text-sm font-semibold text-white transition-colors hover:bg-blue-800 disabled:opacity-50 dark:bg-blue-600 dark:hover:bg-blue-500"
                    >
                      {authLoading
                        ? t('loading')
                        : lang === 'zh-CN'
                          ? '认证邮箱并登录'
                          : lang === 'ja-JP'
                            ? 'メールを認証してログイン'
                            : 'Verify Email & Sign In'}
                    </button>

                    <div className="flex flex-wrap items-center justify-between gap-2 border-t border-slate-100 pt-4 text-xs dark:border-slate-800">
                      <button
                        type="button"
                        disabled={resendingVerify}
                        onClick={() => void handleResendVerification()}
                        className="inline-flex items-center gap-1 font-medium text-blue-700 hover:underline disabled:opacity-50 dark:text-blue-400"
                      >
                        <RefreshCw className="h-3.5 w-3.5" aria-hidden="true" />
                        <span>
                          {lang === 'zh-CN'
                            ? '重新发送验证码'
                            : lang === 'ja-JP'
                              ? 'コードを再送信'
                              : 'Resend code'}
                        </span>
                      </button>

                      <button
                        type="button"
                        onClick={() => switchMode('login')}
                        className="font-medium text-slate-500 hover:text-slate-800 hover:underline dark:text-slate-400 dark:hover:text-slate-200"
                      >
                        {t('switchToLogin')}
                      </button>
                    </div>
                  </form>
                )}

                {/* MODE 4: Forgot / Reset Password */}
                {authMode === 'forgot' && (
                  <>
                    {forgotStep === 'request' ? (
                      <form onSubmit={handleForgotRequest} className="space-y-4">
                        <div className="space-y-1.5">
                          <label
                            htmlFor="forgot-identifier"
                            className="block text-sm font-medium text-slate-700 dark:text-slate-300"
                          >
                            {lang === 'zh-CN'
                              ? '用户名或已认证邮箱'
                              : lang === 'ja-JP'
                                ? 'ユーザー名または登録メール'
                                : 'Username or Registered Email'}
                          </label>
                          <input
                            id="forgot-identifier"
                            type="text"
                            required
                            autoComplete="username"
                            placeholder={
                              lang === 'zh-CN' ? '输入用户名或邮箱地址' : 'Enter username or email'
                            }
                            value={forgotIdentifier}
                            onChange={(e) => setForgotIdentifier(e.target.value)}
                            className="block w-full rounded-lg border border-slate-300 bg-white px-3.5 py-2.5 text-sm text-slate-900 focus:border-blue-600 focus:outline-none focus:ring-2 focus:ring-blue-600/20 dark:border-slate-700 dark:bg-slate-950 dark:text-slate-100"
                          />
                        </div>

                        <button
                          type="submit"
                          disabled={authLoading}
                          className="inline-flex w-full items-center justify-center rounded-lg bg-blue-700 px-4 py-2.5 text-sm font-semibold text-white transition-colors hover:bg-blue-800 disabled:opacity-50 dark:bg-blue-600 dark:hover:bg-blue-500"
                        >
                          {authLoading
                            ? t('loading')
                            : lang === 'zh-CN'
                              ? '发送密码重置验证码'
                              : lang === 'ja-JP'
                                ? '再設定コードを送信'
                                : 'Send Password Reset Code'}
                        </button>
                      </form>
                    ) : (
                      <form onSubmit={handleResetPasswordSubmit} className="space-y-4">
                        {forgotEmailMasked && (
                          <div className="text-xs text-slate-500 dark:text-slate-400">
                            {lang === 'zh-CN' ? '接收邮箱：' : 'Sent to: '}
                            <span className="font-mono font-medium text-slate-700 dark:text-slate-200">
                              {forgotEmailMasked}
                            </span>
                          </div>
                        )}

                        {devResetPreview && (
                          <div className="rounded-lg border border-blue-200 bg-blue-50/80 px-3.5 py-2.5 text-xs text-blue-900 dark:border-blue-900 dark:bg-blue-950/40 dark:text-blue-200">
                            <div className="font-medium">
                              {lang === 'zh-CN'
                                ? '模拟环境重置验证码预览（15 分钟有效）：'
                                : 'Sandbox Reset Code Preview (valid 15 min):'}
                            </div>
                            <div className="mt-1 flex items-center justify-between gap-2">
                              <span
                                data-testid="dev-reset-code"
                                className="font-mono text-base font-bold tracking-widest tabular-nums"
                              >
                                {devResetPreview}
                              </span>
                              <button
                                type="button"
                                onClick={() => setResetCode(devResetPreview)}
                                className="font-medium text-blue-700 underline hover:text-blue-900 dark:text-blue-300"
                              >
                                {lang === 'zh-CN' ? '填入验证码' : 'Auto-fill'}
                              </button>
                            </div>
                          </div>
                        )}

                        <div className="space-y-1.5">
                          <label
                            htmlFor="reset-code"
                            className="block text-sm font-medium text-slate-700 dark:text-slate-300"
                          >
                            {lang === 'zh-CN' ? '6 位重置验证码' : '6-Digit Reset Code'}
                          </label>
                          <input
                            id="reset-code"
                            type="text"
                            inputMode="numeric"
                            required
                            maxLength={8}
                            value={resetCode}
                            onChange={(e) => setResetCode(e.target.value)}
                            className="block w-full rounded-lg border border-slate-300 bg-white px-3.5 py-2.5 font-mono text-base tracking-widest text-slate-900 focus:border-blue-600 focus:outline-none focus:ring-2 focus:ring-blue-600/20 dark:border-slate-700 dark:bg-slate-950 dark:text-slate-100"
                          />
                        </div>

                        <div className="space-y-1.5">
                          <label
                            htmlFor="reset-new-password"
                            className="block text-sm font-medium text-slate-700 dark:text-slate-300"
                          >
                            {lang === 'zh-CN' ? '设置新密码（至少 8 位）' : 'New Password (min 8 chars)'}
                          </label>
                          <input
                            id="reset-new-password"
                            type="password"
                            required
                            minLength={8}
                            autoComplete="new-password"
                            value={newPassword}
                            onChange={(e) => setNewPassword(e.target.value)}
                            className="block w-full rounded-lg border border-slate-300 bg-white px-3.5 py-2.5 text-sm text-slate-900 focus:border-blue-600 focus:outline-none focus:ring-2 focus:ring-blue-600/20 dark:border-slate-700 dark:bg-slate-950 dark:text-slate-100"
                          />
                        </div>

                        <div className="space-y-1.5">
                          <label
                            htmlFor="reset-confirm-password"
                            className="block text-sm font-medium text-slate-700 dark:text-slate-300"
                          >
                            {lang === 'zh-CN' ? '确认新密码' : 'Confirm New Password'}
                          </label>
                          <input
                            id="reset-confirm-password"
                            type="password"
                            required
                            minLength={8}
                            autoComplete="new-password"
                            value={confirmNewPassword}
                            onChange={(e) => setConfirmNewPassword(e.target.value)}
                            className="block w-full rounded-lg border border-slate-300 bg-white px-3.5 py-2.5 text-sm text-slate-900 focus:border-blue-600 focus:outline-none focus:ring-2 focus:ring-blue-600/20 dark:border-slate-700 dark:bg-slate-950 dark:text-slate-100"
                          />
                        </div>

                        <button
                          type="submit"
                          disabled={authLoading}
                          className="inline-flex w-full items-center justify-center rounded-lg bg-blue-700 px-4 py-2.5 text-sm font-semibold text-white transition-colors hover:bg-blue-800 disabled:opacity-50 dark:bg-blue-600 dark:hover:bg-blue-500"
                        >
                          {authLoading
                            ? t('loading')
                            : lang === 'zh-CN'
                              ? '确认重置密码'
                              : 'Confirm Password Reset'}
                        </button>
                      </form>
                    )}

                    <div className="mt-5 flex items-center justify-between border-t border-slate-100 pt-4 text-xs dark:border-slate-800">
                      <button
                        type="button"
                        onClick={() => switchMode('login')}
                        className="font-medium text-blue-700 hover:underline dark:text-blue-400"
                      >
                        {t('switchToLogin')}
                      </button>
                      {forgotStep === 'reset' && (
                        <button
                          type="button"
                          onClick={() => {
                            setForgotStep('request');
                            setAuthError(null);
                            setAuthNotice(null);
                          }}
                          className="text-slate-500 hover:text-slate-800 hover:underline dark:text-slate-400"
                        >
                          {lang === 'zh-CN' ? '更换账号' : 'Use another account'}
                        </button>
                      )}
                    </div>
                  </>
                )}
              </div>
            )}
          </div>
        </div>
      </main>

      {/* Quiet Footer */}
      <footer className="border-t border-slate-200/80 bg-white py-5 dark:border-slate-800/80 dark:bg-slate-950">
        <div className="mx-auto flex max-w-[1280px] flex-wrap items-center justify-between gap-4 px-4 text-xs text-slate-500 sm:px-6 lg:px-8 dark:text-slate-400">
          <span>
            {portalContext?.isCustomPortal && portalContext.template.footerCopyright
              ? portalContext.template.footerCopyright
              : `© ${new Date().getFullYear()} ${brandTitle}`}
          </span>
          <span>GS1 Digital Link · OpenEPCIS 2.0 · Crockford Base32</span>
        </div>
      </footer>
    </div>
  );
}
