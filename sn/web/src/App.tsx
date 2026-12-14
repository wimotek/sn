import React, { useCallback, useEffect, useMemo, useState } from 'react';
import {
  BarChart3,
  BookOpen,
  Boxes,
  Building2,
  Clock,
  Globe,
  Layers,
  LogOut,
  Menu,
  Moon,
  QrCode,
  Settings,
  ShieldAlert,
  ShieldCheck,
  Sun,
  Users,
  Webhook,
  X,
} from 'lucide-react';
import type { DemoSamples } from './core/gatewayRouting';
import type {
  Language,
  Permission,
  PublicPortalContext,
  SystemSettings,
  ThemeMode,
  UserAccount,
} from './core/types';
import { useT } from './i18n/translations';
import { apiFetch, setAuthToken } from './lib/api';
import { AuditTasksView } from './components/AuditTasksView';
import { CodesView } from './components/CodesView';
import { CodeSchemesView } from './components/CodeSchemesView';
import { DashboardView } from './components/DashboardView';
import { HelpView } from './components/HelpView';
import { IntegrationsView } from './components/IntegrationsView';
import { LanguageSwitcher } from './components/LanguageSwitcher';
import { MasterDataView } from './components/MasterDataView';
import { OrgPortalView } from './components/OrgPortalView';
import { OrgSetupView } from './components/OrgSetupView';
import { PublicGateway } from './components/PublicGateway';
import { RiskCenterView } from './components/RiskCenterView';
import { SettingsView } from './components/SettingsView';
import { SetupWizard } from './components/SetupWizard';
import { SimulationBar } from './components/SimulationBar';
import { ToastProvider, useToast } from './components/ToastProvider';
import { UsersView } from './components/UsersView';

interface BootstrapData {
  initialized: boolean;
  simulationMode: boolean;
  siteName: string;
  issuerUrl: string;
  allowRegistration: boolean;
  wimotekEnabled: boolean;
  oauth?: {
    enabled: boolean;
    issuer: string;
    clientId: string;
    allowNewUserRegistration: boolean;
  };
  demoSamples?: DemoSamples;
  portalContext?: PublicPortalContext | null;
}

type NavKey =
  | 'dashboard'
  | 'org-setup'
  | 'codes'
  | 'masterdata'
  | 'schemes'
  | 'risk'
  | 'users'
  | 'portal'
  | 'integrations'
  | 'audit'
  | 'settings'
  | 'help';

function AppInner() {
  const [lang, setLang] = useState<Language>('zh-CN');
  const [theme, setTheme] = useState<ThemeMode>('light');
  const [bootstrap, setBootstrap] = useState<BootstrapData | null>(null);
  const [authChecking, setAuthChecking] = useState(true);
  const [user, setUser] = useState<UserAccount | null>(null);
  const [activeNav, setActiveNav] = useState<NavKey>('dashboard');
  const [mobileMenuOpen, setMobileMenuOpen] = useState(false);
  const [initialVerifyCode, setInitialVerifyCode] = useState<string | undefined>(undefined);
  const [ssoPending, setSsoPending] = useState<{ ticket: string; returnTo: string } | null>(null);
  const [selectedPortalOrgId, setSelectedPortalOrgId] = useState<string | null>(null);
  const [previewPortalDomain, setPreviewPortalDomain] = useState<string | null>(() => {
    const p = new URLSearchParams(window.location.search).get('portalDomain');
    return p ? p.trim() : null;
  });
  // Drill-down focus from the Dashboard four-layer model panel:
  // 'skus' opens Master Data on the SKU tab, the rest focus a region of the
  // Codes view (batch panel / code table / EPCIS event stream).
  const [drillFocus, setDrillFocus] = useState<'skus' | 'batch' | 'code' | 'epcis' | null>(null);

  const t = useT(lang);
  const toast = useToast();

  // Sync Tailwind v4 dark class & HTML lang attribute
  useEffect(() => {
    const root = document.documentElement;
    if (theme === 'dark') root.classList.add('dark');
    else root.classList.remove('dark');
  }, [theme]);

  useEffect(() => {
    document.documentElement.lang = lang;
  }, [lang]);

  const fetchBootstrap = useCallback(
    async (portalDomainOverride?: string | null) => {
      try {
        const domainParam =
          portalDomainOverride !== undefined
            ? portalDomainOverride
            : new URLSearchParams(window.location.search).get('portalDomain');
        const endpoint = domainParam
          ? `/api/system/bootstrap?portalDomain=${encodeURIComponent(domainParam)}`
          : '/api/system/bootstrap';
        const data = await apiFetch<BootstrapData>(endpoint);
        setBootstrap(data);
        return data;
      } catch (err: any) {
        toast.error(err.message || 'Failed to reach server');
        return null;
      }
    },
    [toast]
  );

  useEffect(() => {
    const params = new URLSearchParams(window.location.search);
    const verifyParam = params.get('verify');
    if (verifyParam) setInitialVerifyCode(verifyParam);
    const stripSsoParams = () => {
      const url = new URL(window.location.href);
      for (const key of ['sso', 'ticket', 'returnTo', 'code', 'state', 'error', 'error_description']) {
        url.searchParams.delete(key);
      }
      window.history.replaceState({}, '', `${url.pathname}${url.search}${url.hash}`);
    };

    void (async () => {
      try {
        const data = await fetchBootstrap();
        if (!data) return;

        // OIDC callback finished: exchange the one-time httpOnly cookie for a
        // local session token. The token only ever lives in JS memory.
        if (params.get('sso') === 'ok') {
          try {
            const res = await fetch('/api/auth/sso/exchange', {
              method: 'POST',
              credentials: 'include',
              headers: { 'X-Requested-With': 'XMLHttpRequest' },
            });
            const payload = await res.json();
            if (res.ok && payload.token) {
              setAuthToken(payload.token);
              setUser(payload.user);
              toast.success('统一身份认证成功 / Signed in with Unified SSO');
            } else {
              toast.error(payload.error || 'SSO session exchange failed');
            }
          } catch {
            toast.error('SSO session exchange failed / 统一身份认证会话交换失败');
          }
          stripSsoParams();
          return;
        }

        // First-time OIDC identity: show bind / register UI on the local login page.
        if (params.get('sso') === 'pending' && params.get('ticket')) {
          setSsoPending({ ticket: params.get('ticket')!, returnTo: params.get('returnTo') || '/' });
          stripSsoParams();
          return;
        }

        // Restore an existing HttpOnly cookie session on page reload so refreshing
        // the browser stays signed in without storing tokens in localStorage.
        if (data.initialized) {
          try {
            const me = await apiFetch<{ user?: UserAccount; token?: string }>('/api/auth/me');
            if (me?.user) {
              if (me.token) setAuthToken(me.token);
              setUser(me.user);
            }
          } catch {
            // Unauthenticated visitor — continue to PublicGateway cleanly.
          }
        }
      } finally {
        setAuthChecking(false);
      }
    })();
  }, [fetchBootstrap, toast]);

  // Strict RBAC + organization-aware sidebar navigation.
  // Personal accounts without an org NEVER see "Orgs & Users"; instead they see
  // "Create / Join Org" to establish or join an organization first.
  const navItems = useMemo<Array<{ key: NavKey; label: string; icon: React.ReactNode }>>(() => {
    if (!user) return [];
    const isSuperAdmin =
      user.role === 'super_admin' || (user.permissions as string[]).includes('*');
    const hasPerm = (p: Permission) => isSuperAdmin || user.permissions.includes(p);
    const isPersonalNoOrg = !isSuperAdmin && !user.orgId;
    const canManageOrgUsers =
      isSuperAdmin || (Boolean(user.orgId) && (hasPerm('users:read') || hasPerm('orgs:manage')));

    const items: Array<{ key: NavKey; label: string; icon: React.ReactNode }> = [];
    if (hasPerm('dashboard:read')) {
      items.push({ key: 'dashboard', label: t('navDashboard'), icon: <BarChart3 className="h-4 w-4 shrink-0" /> });
    }
    if (isPersonalNoOrg) {
      items.push({ key: 'org-setup', label: t('navOrgSetup'), icon: <Building2 className="h-4 w-4 shrink-0" /> });
    }
    if (hasPerm('codes:read')) {
      items.push({ key: 'codes', label: t('navCodes'), icon: <QrCode className="h-4 w-4 shrink-0" /> });
      items.push({ key: 'masterdata', label: t('navMasterData'), icon: <Boxes className="h-4 w-4 shrink-0" /> });
    }
    if (hasPerm('codes:read') || hasPerm('schemes:write')) {
      items.push({ key: 'schemes', label: t('navSchemes'), icon: <Layers className="h-4 w-4 shrink-0" /> });
    }
    if (hasPerm('risk:read')) {
      items.push({ key: 'risk', label: t('navRisk'), icon: <ShieldAlert className="h-4 w-4 shrink-0" /> });
    }
    if (canManageOrgUsers) {
      items.push({ key: 'users', label: t('navUsers'), icon: <Users className="h-4 w-4 shrink-0" /> });
    }
    if (isSuperAdmin || (Boolean(user.orgId) && hasPerm('orgs:manage'))) {
      items.push({ key: 'portal', label: t('navPortal'), icon: <Globe className="h-4 w-4 shrink-0" /> });
    }
    if (hasPerm('integrations:manage')) {
      items.push({ key: 'integrations', label: t('navIntegrations'), icon: <Webhook className="h-4 w-4 shrink-0" /> });
    }
    if (hasPerm('audit:read') || hasPerm('tasks:manage')) {
      items.push({ key: 'audit', label: t('navAuditTasks'), icon: <Clock className="h-4 w-4 shrink-0" /> });
    }
    if (hasPerm('settings:write')) {
      items.push({ key: 'settings', label: t('navSettings'), icon: <Settings className="h-4 w-4 shrink-0" /> });
    }
    items.push({ key: 'help', label: t('navHelp'), icon: <BookOpen className="h-4 w-4 shrink-0" /> });
    return items;
  }, [user, lang]);

  // Keep activeNav strictly within the current user's allowed navigation items
  // whenever the user switches roles or creates/leaves an organization.
  useEffect(() => {
    if (!user || navItems.length === 0) return;
    if (!navItems.some((item) => item.key === activeNav)) {
      setActiveNav(navItems[0].key);
    }
  }, [user, navItems, activeNav]);

  const navigateSafe = useCallback(
    (target: string) => {
      if (target.startsWith('masterdata:')) {
        if (!navItems.some((i) => i.key === 'masterdata')) return;
        setDrillFocus(target === 'masterdata:skus' ? 'skus' : null);
        setActiveNav('masterdata');
        return;
      }
      if (target.startsWith('codes:')) {
        if (!navItems.some((i) => i.key === 'codes')) return;
        const f = target.slice('codes:'.length) as 'batch' | 'code' | 'epcis';
        setDrillFocus(f === 'batch' || f === 'code' || f === 'epcis' ? f : null);
        setActiveNav('codes');
        return;
      }
      if (navItems.some((i) => i.key === target)) {
        setDrillFocus(null);
        setActiveNav(target as NavKey);
      }
    },
    [navItems]
  );

  const handleLogout = async () => {
    let logoutUrl: string | null = null;
    try {
      const res = await apiFetch<{ ok: boolean; logoutUrl: string | null }>('/api/auth/logout', {
        method: 'POST',
      });
      logoutUrl = res.logoutUrl ?? null;
    } catch {
      // Local sign-out must still succeed when the IdP is unreachable.
    }
    setAuthToken(null);
    setUser(null);
    setSsoPending(null);
    setActiveNav('dashboard');
    if (window.location.pathname === '/signin' || window.location.pathname === '/auth') {
      window.history.replaceState({}, '', '/');
    }
    toast.info(lang === 'zh-CN' ? '已安全退出登录' : 'Signed out');
    // Single Logout: terminate the IdP browser session as well, preventing
    // silent auto-relogin on the next /login visit.
    if (logoutUrl) window.location.assign(logoutUrl);
  };

  const handlePreviewPortal = useCallback(
    async (domain: string) => {
      const clean = domain.trim();
      if (!clean) return;
      const url = new URL(window.location.href);
      url.pathname = '/';
      url.searchParams.set('portalDomain', clean);
      window.history.pushState({}, '', `${url.pathname}${url.search}`);
      setPreviewPortalDomain(clean);
      await fetchBootstrap(clean);
      window.scrollTo({ top: 0, behavior: 'smooth' });
    },
    [fetchBootstrap]
  );

  const handleExitPortalPreview = useCallback(async () => {
    const url = new URL(window.location.href);
    url.searchParams.delete('portalDomain');
    if (url.pathname === '/signin') url.pathname = '/';
    window.history.pushState({}, '', `${url.pathname}${url.search}`);
    setPreviewPortalDomain(null);
    await fetchBootstrap('');
    window.scrollTo({ top: 0, behavior: 'smooth' });
  }, [fetchBootstrap]);

  if (!bootstrap || authChecking) {
    return (
      <div className="flex min-h-screen items-center justify-center bg-slate-50 text-sm text-slate-500 dark:bg-slate-950 dark:text-slate-400">
        {t('loading')}
      </div>
    );
  }

  // Mode 1: Uninitialized -> First-Run Setup Wizard
  if (!bootstrap.initialized) {
    return (
      <div className="min-h-screen bg-slate-50 dark:bg-slate-950">
        <SimulationBar
          lang={lang}
          currentUser={user}
          inWizard={true}
          onAuthenticated={(u) => setUser(u)}
          onToggleWizard={() => void fetchBootstrap()}
        />
        <SetupWizard
          lang={lang}
          onComplete={(u) => {
            setUser(u);
            void fetchBootstrap();
          }}
        />
      </div>
    );
  }

  // Mode 2: Unauthenticated OR Active Custom Domain Preview -> Public Gateway
  if (!user || Boolean(previewPortalDomain && bootstrap.portalContext?.isCustomPortal)) {
    const hasPreviewParam = Boolean(
      previewPortalDomain || new URLSearchParams(window.location.search).get('portalDomain')
    );
    return (
      <div className="min-h-screen bg-slate-50 dark:bg-slate-950">
        <SimulationBar
          lang={lang}
          currentUser={user}
          inWizard={false}
          onAuthenticated={(u) => {
            setUser(u);
            setPreviewPortalDomain(null);
          }}
          onToggleWizard={() => void fetchBootstrap()}
        />
        <PublicGateway
          lang={lang}
          setLang={setLang}
          theme={theme}
          setTheme={setTheme}
          siteName={bootstrap.siteName}
          portalContext={bootstrap.portalContext}
          isPortalPreview={hasPreviewParam}
          isAuthenticated={Boolean(user)}
          onExitPortalPreview={hasPreviewParam ? () => void handleExitPortalPreview() : undefined}
          simulationMode={bootstrap.simulationMode}
          demoSamples={bootstrap.demoSamples}
          allowRegistration={bootstrap.allowRegistration}
          wimotekEnabled={bootstrap.wimotekEnabled}
          oauth={bootstrap.oauth}
          ssoPending={ssoPending}
          onSsoResolved={(token, u) => {
            setAuthToken(token);
            setUser(u);
            setSsoPending(null);
            setPreviewPortalDomain(null);
          }}
          onSsoCancel={() => setSsoPending(null)}
          initialVerifyCode={initialVerifyCode}
          onAuthenticated={(u) => {
            setUser(u);
            setPreviewPortalDomain(null);
          }}
        />
      </div>
    );
  }

  // Mode 3: Authenticated Enterprise Console
  const activeItem = navItems.find((i) => i.key === activeNav);

  return (
    <div className="flex min-h-screen flex-col bg-slate-50 dark:bg-slate-950">
      <SimulationBar
        lang={lang}
        currentUser={user}
        inWizard={false}
        onAuthenticated={(u) => setUser(u)}
        onToggleWizard={() => void fetchBootstrap()}
      />

      <div className="flex flex-1 min-h-0">
        {/* Desktop Sidebar */}
        <aside className="hidden w-60 shrink-0 flex-col border-r border-slate-200 bg-white dark:border-slate-800 dark:bg-slate-900 lg:flex">
          <div className="flex h-14 items-center gap-2.5 border-b border-slate-200 px-5 dark:border-slate-800">
            <ShieldCheck className="h-5 w-5 shrink-0 text-blue-700 dark:text-blue-400" />
            <span className="truncate font-display text-sm font-bold tracking-tight text-slate-900 dark:text-slate-100">
              {bootstrap.siteName === 'SN Anti-Counterfeit Platform' ? t('appTitle') : bootstrap.siteName}
            </span>
          </div>

          <nav aria-label="Main navigation" className="flex-1 space-y-1 p-3">
            {navItems.map((item) => {
              const active = activeNav === item.key;
              return (
                <button
                  key={item.key}
                  type="button"
                  onClick={() => setActiveNav(item.key)}
                  className={`flex w-full items-center gap-2.5 rounded-lg px-3 py-2 text-left text-sm font-medium transition-colors whitespace-nowrap ${
                    active
                      ? 'bg-blue-50 text-blue-800 dark:bg-blue-950/60 dark:text-blue-200'
                      : 'text-slate-600 hover:bg-slate-100 hover:text-slate-900 dark:text-slate-400 dark:hover:bg-slate-800/70 dark:hover:text-slate-100'
                  }`}
                >
                  {item.icon}
                  <span className="truncate">{item.label}</span>
                </button>
              );
            })}
          </nav>

          <div className="border-t border-slate-200 p-4 dark:border-slate-800">
            <div className="truncate text-xs font-semibold text-slate-900 dark:text-slate-100">
              {user.displayName}
            </div>
            <div className="mt-0.5 truncate font-mono text-[11px] text-slate-500 dark:text-slate-400">
              {user.role} · @{user.username}
            </div>
            <div className="mt-0.5 truncate text-[11px] text-slate-500 dark:text-slate-400">
              {user.orgName
                ? `${lang === 'zh-CN' ? '组织' : 'Org'}: ${user.orgName}`
                : user.role === 'super_admin'
                  ? (lang === 'zh-CN' ? '平台超管' : 'Platform Super Admin')
                  : (lang === 'zh-CN' ? '个人账号（未加入组织）' : 'Personal account')}
            </div>
            <button
              type="button"
              onClick={() => void handleLogout()}
              className="mt-3 inline-flex w-full items-center justify-center gap-1.5 rounded-lg border border-slate-200 bg-white px-3 py-1.5 text-xs font-medium text-slate-700 transition-colors hover:bg-slate-50 dark:border-slate-700 dark:bg-slate-800 dark:text-slate-200 dark:hover:bg-slate-700"
            >
              <LogOut className="h-3.5 w-3.5" />
              {t('logout')}
            </button>
          </div>
        </aside>

        {/* Mobile Drawer */}
        {mobileMenuOpen && (
          <div className="fixed inset-0 z-50 flex lg:hidden">
            <div
              className="fixed inset-0 bg-slate-950/50 backdrop-blur-xs"
              onClick={() => setMobileMenuOpen(false)}
            />
            <div className="relative z-10 flex w-64 flex-col bg-white shadow-xl dark:bg-slate-900">
              <div className="flex h-14 items-center justify-between border-b border-slate-200 px-4 dark:border-slate-800">
                <span className="font-display text-sm font-bold text-slate-900 dark:text-slate-100">
                  {t('appTitle')}
                </span>
                <button
                  type="button"
                  aria-label="Close navigation menu"
                  onClick={() => setMobileMenuOpen(false)}
                  className="rounded p-1.5 text-slate-500"
                >
                  <X className="h-5 w-5" />
                </button>
              </div>
              <nav className="flex-1 space-y-1 p-3">
                {navItems.map((item) => (
                  <button
                    key={item.key}
                    type="button"
                    onClick={() => {
                      setActiveNav(item.key);
                      setMobileMenuOpen(false);
                    }}
                    className={`flex w-full items-center gap-2.5 rounded-lg px-3 py-2.5 text-left text-sm font-medium ${
                      activeNav === item.key
                        ? 'bg-blue-50 text-blue-800 dark:bg-blue-950/60 dark:text-blue-200'
                        : 'text-slate-600 dark:text-slate-300'
                    }`}
                  >
                    {item.icon}
                    <span>{item.label}</span>
                  </button>
                ))}
              </nav>
              <div className="border-t border-slate-200 p-4 dark:border-slate-800">
                <button
                  type="button"
                  onClick={() => void handleLogout()}
                  className="inline-flex w-full items-center justify-center gap-1.5 rounded-lg border border-slate-200 py-2 text-xs font-medium text-slate-700 dark:border-slate-700 dark:text-slate-200"
                >
                  <LogOut className="h-3.5 w-3.5" />
                  {t('logout')}
                </button>
              </div>
            </div>
          </div>
        )}

        {/* Right Workspace Column */}
        <div className="flex min-w-0 flex-1 flex-col">
          {/* Top Header */}
          <header className="flex h-14 shrink-0 items-center justify-between gap-4 border-b border-slate-200 bg-white px-4 dark:border-slate-800 dark:bg-slate-900 sm:px-6">
            <div className="flex items-center gap-3 min-w-0">
              <button
                type="button"
                aria-label="Open navigation menu"
                onClick={() => setMobileMenuOpen(true)}
                className="rounded-lg border border-slate-200 p-1.5 text-slate-600 lg:hidden dark:border-slate-700 dark:text-slate-300"
              >
                <Menu className="h-4 w-4" />
              </button>
              <div className="flex items-center gap-2 text-sm text-slate-500 dark:text-slate-400 truncate">
                <span className="hidden sm:inline">SN</span>
                <span className="hidden sm:inline" aria-hidden="true">/</span>
                <span className="font-semibold text-slate-900 dark:text-slate-100 truncate">
                  {activeItem?.label}
                </span>
              </div>
            </div>

            <div className="flex items-center gap-2 shrink-0">
              <LanguageSwitcher lang={lang} setLang={setLang} />

              <button
                type="button"
                aria-label={theme === 'dark' ? t('themeLight') : t('themeDark')}
                onClick={() => setTheme(theme === 'dark' ? 'light' : 'dark')}
                className="inline-flex h-8 w-8 items-center justify-center rounded-lg border border-slate-200 bg-white text-slate-600 transition-colors hover:bg-slate-100 dark:border-slate-700 dark:bg-slate-800 dark:text-slate-300"
              >
                {theme === 'dark' ? <Sun className="h-4 w-4" /> : <Moon className="h-4 w-4" />}
              </button>
            </div>
          </header>

          {/* Main Content Viewport */}
          <main className="flex-1 overflow-y-auto px-4 py-6 sm:px-6 lg:px-8">
            <div className="mx-auto max-w-[1280px]">
              {activeNav === 'dashboard' && (
                <DashboardView lang={lang} onNavigate={navigateSafe} />
              )}
              {activeNav === 'org-setup' && (
                <OrgSetupView
                  lang={lang}
                  currentUser={user}
                  onJoinedOrg={(updated) => {
                    setUser(updated);
                    setActiveNav('users');
                  }}
                />
              )}
              {activeNav === 'codes' && (
                <CodesView
                  lang={lang}
                  initialFocus={drillFocus === 'skus' ? null : drillFocus}
                  onFocusConsumed={() => setDrillFocus(null)}
                />
              )}
              {activeNav === 'masterdata' && (
                <MasterDataView
                  lang={lang}
                  currentUser={user}
                  initialTab={drillFocus === 'skus' ? 'skus' : undefined}
                  onInitialTabConsumed={() => {
                    if (drillFocus === 'skus') setDrillFocus(null);
                  }}
                />
              )}
              {activeNav === 'schemes' && <CodeSchemesView lang={lang} />}
              {activeNav === 'risk' && <RiskCenterView lang={lang} />}
              {activeNav === 'users' && (
                <UsersView
                  lang={lang}
                  currentUser={user}
                  onUserUpdated={(updated) => setUser(updated)}
                  onOpenOrgPortal={(orgId) => {
                    setSelectedPortalOrgId(orgId);
                    setActiveNav('portal');
                  }}
                  onRegistrationToggle={(val) =>
                    setBootstrap((prev) => (prev ? { ...prev, allowRegistration: val } : prev))
                  }
                />
              )}
              {activeNav === 'portal' && (
                <OrgPortalView
                  lang={lang}
                  currentUser={user}
                  simulationMode={bootstrap.simulationMode}
                  initialOrgId={selectedPortalOrgId}
                  onPreviewPortal={(domain) => void handlePreviewPortal(domain)}
                />
              )}
              {activeNav === 'integrations' && <IntegrationsView lang={lang} />}
              {activeNav === 'audit' && <AuditTasksView lang={lang} />}
              {activeNav === 'settings' && (
                <SettingsView
                  lang={lang}
                  onSettingsUpdated={(s: SystemSettings) =>
                    setBootstrap((prev) =>
                      prev
                        ? {
                            ...prev,
                            siteName: s.siteName,
                            issuerUrl: s.issuerUrl,
                            allowRegistration: s.allowRegistration,
                            wimotekEnabled: s.oauth.wimotekEnabled,
                          }
                        : prev
                    )
                  }
                />
              )}
              {activeNav === 'help' && (
                <HelpView lang={lang} currentUser={user} onNavigate={navigateSafe} />
              )}
            </div>
          </main>
        </div>
      </div>
    </div>
  );
}

export default function App() {
  return (
    <ToastProvider>
      <AppInner />
    </ToastProvider>
  );
}
