import { lazy, Suspense, useEffect, useLayoutEffect, useMemo, useRef, useState, type FormEvent } from 'react'
import { NavLink, Navigate, Route, Routes, useLocation } from 'react-router-dom'
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import * as Dialog from '@radix-ui/react-dialog'
import { ArrowRight, ChevronRight, Clock3, Database, FolderOpen, GitCompareArrows, History, LayoutDashboard, ListTree, LogOut, Menu, Moon, Network, Settings2, ShieldCheck, Sun, Upload, UserRound, Vault, X } from 'lucide-react'
import { APIError, apiFor, requestJSON } from './api'
import { WorkbenchContext } from './context'
import { Failure, Loading, label } from './components/ui'
import type { Identity, Workspace } from './types'
const TimelinePage = lazy(() => import('./pages/Timeline').then(page => ({ default: page.TimelinePage })))
const InfrastructurePage = lazy(() => import('./pages/Infrastructure').then(page => ({ default: page.InfrastructurePage })))
const ComparePage = lazy(() => import('./pages/Compare').then(page => ({ default: page.ComparePage })))
const EvidencePage = lazy(() => import('./pages/Evidence').then(page => ({ default: page.EvidencePage })))
const ImportsPage = lazy(() => import('./pages/Evidence').then(page => ({ default: page.ImportsPage })))
const CaseDetail = lazy(() => import('./pages/Investigations').then(page => ({ default: page.CaseDetail })))
const InvestigationsPage = lazy(() => import('./pages/Investigations').then(page => ({ default: page.InvestigationsPage })))
const FindingsPage = lazy(() => import('./pages/Overview').then(page => ({ default: page.FindingsPage })))
const OverviewPage = lazy(() => import('./pages/Overview').then(page => ({ default: page.OverviewPage })))
const SettingsPage = lazy(() => import('./pages/Overview').then(page => ({ default: page.SettingsPage })))

const publicAPI = apiFor()
const navigation = [
  { title: 'Investigate', routes: [
    { to: '/', label: 'Overview', icon: LayoutDashboard },
    { to: '/timeline', label: 'Timeline', icon: History },
    { to: '/infrastructure', label: 'Infrastructure', icon: Network },
    { to: '/compare', label: 'Compare states', icon: GitCompareArrows },
    { to: '/events', label: 'Events', icon: ListTree },
    { to: '/findings', label: 'Findings', icon: ShieldCheck },
  ] },
  { title: 'Workspace', routes: [
    { to: '/investigations', label: 'Investigations', icon: FolderOpen },
    { to: '/evidence', label: 'Evidence vault', icon: Vault },
    { to: '/imports', label: 'Imports', icon: Upload },
    { to: '/settings', label: 'Settings', icon: Settings2 },
  ] },
]
const allRoutes = navigation.flatMap(group => group.routes)

function Brand() {
  return <div className="brand">
    <span className="brand__icon" aria-hidden="true">
      <svg viewBox="0 0 32 32" width="30" height="30" fill="none" stroke="currentColor" strokeWidth="1.7" strokeLinecap="round" strokeLinejoin="round">
        <path d="M26 21.5a11.5 11.5 0 1 1 0-11M16 9v7l4 2.5M27.5 13.5v5" />
      </svg>
    </span>
    <div><strong>Chronos</strong><small>Cloud forensics</small></div>
  </div>
}

function AuthGate({ onIdentity }: { onIdentity: (identity: Identity) => void }) {
  const bootstrap = useQuery({
    queryKey: ['bootstrap'],
    queryFn: () => publicAPI.call<{ demo: boolean; enrollment: boolean }>('/bootstrap'),
  })
  const [mode, setMode] = useState<'login' | 'enroll'>('login')
  const mutation = useMutation({
    mutationFn: ({ path, body }: { path: string; body: object }) => publicAPI.call<Identity>(path, requestJSON(body)),
    onSuccess: onIdentity,
  })
  const submit = (event: FormEvent<HTMLFormElement>) => {
    event.preventDefault()
    const form = new FormData(event.currentTarget)
    mutation.mutate({
      path: mode === 'enroll' ? '/session/enroll' : '/session',
      body: { name: form.get('name'), password: form.get('password'), ...(mode === 'enroll' && { token: form.get('token') }) },
    })
  }
  const enrolling = mode === 'enroll'
  const openingDemo = mutation.isPending && mutation.variables?.path === '/session/demo'
  return <main className="auth-layout">
    <div className="auth-intro">
      <div className="auth-intro__content">
        <Brand />
        <p className="auth-intro__heading">Reconstruct historical cloud state</p>
        <dl className="auth-explainer">
          <div><dt>Observation time</dt><dd>Recorded cloud state</dd></div>
          <div><dt>Knowledge revision</dt><dd>Evidence available for that state</dd></div>
        </dl>
      </div>
    </div>
    <div className="auth">
      <h1>{mode === 'login' ? 'Sign in to Chronos' : 'Enroll an administrator'}</h1>
      <p>{enrolling ? 'Use the enrollment token from your Chronos server.' : 'Enter your workspace credentials.'}</p>
      <Failure error={bootstrap.error || mutation.error} retry={bootstrap.error ? () => void bootstrap.refetch() : undefined} />
      <form className="stack" onSubmit={submit} aria-busy={mutation.isPending && !openingDemo}>
        <label className="field"><span>Username</span><input name="name" autoComplete="username" required /></label>
        <label className="field"><span>Password</span><input name="password" type="password" autoComplete={enrolling ? 'new-password' : 'current-password'} required /></label>
        {enrolling && <label className="field"><span>Enrollment token</span><input name="token" type="password" required autoComplete="off" /></label>}
        <button className="button button--primary" disabled={mutation.isPending}>
          {mutation.isPending && !openingDemo ? (enrolling ? 'Enrolling…' : 'Signing in…') : (enrolling ? 'Enroll' : 'Sign in')}
        </button>
      </form>
      {bootstrap.data?.demo && <button className="button action-wide" disabled={mutation.isPending}
        onClick={() => mutation.mutate({ path: '/session/demo', body: {} })}>
        {openingDemo ? 'Opening demo…' : 'Open demo workbench'} <ArrowRight size={16} aria-hidden="true" />
      </button>}
      {bootstrap.data?.enrollment && <button className="button button--quiet" disabled={mutation.isPending} onClick={() => {
        mutation.reset()
        setMode(mode === 'login' ? 'enroll' : 'login')
      }}>{mode === 'login' ? 'Use an enrollment token' : 'Return to sign in'}</button>}
    </div>
  </main>
}

export function App() {
  const client = useQueryClient()
  const session = useQuery({
    queryKey: ['session'],
    queryFn: async () => {
      try { return await publicAPI.call<Identity>('/session') }
      catch (error) { if (error instanceof APIError && error.status === 401) return null; throw error }
    },
  })
  const [active, setActive] = useState(() => localStorage.getItem('chronos-workspace') || '')
  const [theme, setTheme] = useState(() => localStorage.getItem('chronos-theme') === 'dark' ? 'dark' : 'light')
  useLayoutEffect(() => {
    const root = document.documentElement
    root.dataset.theme = theme
    document.querySelector('meta[name="theme-color"]')?.setAttribute('content', getComputedStyle(root).getPropertyValue('--chrome').trim())
    localStorage.setItem('chronos-theme', theme)
  }, [theme])
  useEffect(() => {
    const expiry = () => {
      client.removeQueries({ queryKey: ['workspace'] })
      void client.invalidateQueries({ queryKey: ['session'] })
    }
    window.addEventListener('chronos-session-expired', expiry)
    return () => window.removeEventListener('chronos-session-expired', expiry)
  }, [client])

  if (session.isPending) return <main className="auth-area"><Loading text="Opening Chronos…" /></main>
  if (session.error) return <main className="auth-area"><Failure error={session.error} retry={() => void session.refetch()} /></main>
  if (!session.data) return <AuthGate onIdentity={identity => client.setQueryData(['session'], identity)} />
  const identity = session.data
  const workspace = identity.workspaces.find(item => item.id === active) ?? identity.workspaces[0]
  if (!workspace) return <main className="auth-area"><Failure error={new Error('Your account has no assigned workspace.')} />
    <button className="button" onClick={() => {
      void apiFor(undefined, identity).call('/session', { method: 'DELETE' }).then(() => client.setQueryData(['session'], null))
    }}>Sign out</button></main>
  return <Shell key={workspace.id} identity={identity} workspace={workspace} theme={theme}
    onTheme={() => setTheme(theme === 'dark' ? 'light' : 'dark')}
    onWorkspace={id => { setActive(id); localStorage.setItem('chronos-workspace', id) }} />
}

function SidebarContent({ workspace, username, close, signOut, signingOut }: {
  workspace: Workspace; username: string; close?: () => void; signOut: () => void; signingOut: boolean
}) {
  return <>
    <div className="sidebar__brand">
      <Brand />
      {close && <Dialog.Close asChild><button type="button" className="icon-button" aria-label="Close menu"><X size={20} aria-hidden="true" /></button></Dialog.Close>}
    </div>
    <div className="sidebar__workspace" role="group" aria-label="Current workspace">
      <span className="workspace-avatar"><Database size={16} aria-hidden="true" /></span>
      <div className="sidebar-identity">
        <strong title={workspace.name}>{workspace.name}</strong>
        <small>{workspace.demo ? 'Synthetic evidence' : 'Local workspace'}</small>
      </div>
    </div>
    <nav aria-label="Workbench navigation">
      {navigation.map(group => <div className="nav-group" key={group.title}>
        <div className="nav-group__title">{group.title}</div>
        {group.routes.map(({ to, label, icon: Icon }) => <NavLink key={to} to={to} end={to === '/'} onClick={close}>
          <Icon size={17} aria-hidden="true" />{label}
        </NavLink>)}
      </div>)}
    </nav>
    <div className="sidebar__foot">
      <span className="account-avatar"><UserRound size={16} aria-hidden="true" /></span>
      <div className="sidebar-identity">
        <strong title={username}>{username}</strong>
        <small>{label(workspace.role)}</small>
      </div>
      <button className="icon-button" title="Sign out" aria-label={signingOut ? 'Signing out' : 'Sign out'} disabled={signingOut}
        onClick={signOut}><LogOut size={17} aria-hidden="true" /></button>
    </div>
  </>
}

function Shell({ identity, workspace, theme, onTheme, onWorkspace }: {
  identity: Identity; workspace: Workspace; theme: string; onTheme: () => void; onWorkspace: (id: string) => void
}) {
  const location = useLocation()
  const [navOpened, setNavOpened] = useState(false)
  const main = useRef<HTMLElement>(null)
  const previousPath = useRef(location.pathname)
  const navigating = useRef(false)
  useEffect(() => {
    const desktop = window.matchMedia('(min-width: 901px)')
    const closeOnDesktop = () => { if (desktop.matches) setNavOpened(false) }
    if (navOpened) closeOnDesktop()
    desktop.addEventListener('change', closeOnDesktop)
    return () => desktop.removeEventListener('change', closeOnDesktop)
  }, [navOpened])
  useEffect(() => {
    if (previousPath.current === location.pathname) return
    previousPath.current = location.pathname
    window.scrollTo(0, 0)
    main.current?.focus({ preventScroll: true })
  }, [location.pathname])
  const client = useQueryClient()
  const api = useMemo(() => apiFor(workspace, identity), [workspace, identity])
  const signOut = useMutation({
    mutationFn: () => api.call('/session', { method: 'DELETE' }),
    onSuccess: () => {
      client.removeQueries({ queryKey: ['workspace'] })
      client.setQueryData(['session'], null)
    },
  })
  const route = allRoutes.find(({ to }) => to === '/' ? location.pathname === '/' : location.pathname.startsWith(to))
  const requestSignOut = () => { if (!signOut.isPending) signOut.mutate() }
  return <WorkbenchContext.Provider value={{ identity, workspace, api, theme }}>
    <Dialog.Root open={navOpened} onOpenChange={setNavOpened}>
      <a className="skip-link" href="#workbench">Skip to workbench</a>
      <div className="shell">
        <aside className="sidebar sidebar--desktop">
          <SidebarContent workspace={workspace} username={identity.name} signOut={requestSignOut} signingOut={signOut.isPending} />
        </aside>
        <Dialog.Portal>
          <Dialog.Overlay className="dialog-backdrop" />
          <Dialog.Content className="sidebar sidebar--drawer" aria-describedby={undefined} onCloseAutoFocus={event => {
            if (!navigating.current) return
            navigating.current = false
            event.preventDefault()
            main.current?.focus({ preventScroll: true })
          }}>
            <Dialog.Title className="sr-only">Workbench menu</Dialog.Title>
            <SidebarContent workspace={workspace} username={identity.name} signingOut={signOut.isPending} signOut={() => { setNavOpened(false); requestSignOut() }}
              close={() => { navigating.current = true; setNavOpened(false) }} />
          </Dialog.Content>
        </Dialog.Portal>
        <div className="shell__content">
          <header className="topbar">
            <div className="breadcrumb">
              <Dialog.Trigger asChild><button type="button" className="icon-button mobile-toggle" aria-label="Open menu"><Menu size={20} aria-hidden="true" /></button></Dialog.Trigger>
              <span>Workbench</span><ChevronRight size={14} aria-hidden="true" /><strong>{route?.label ?? 'Workbench'}</strong>
            </div>
            <div className="actions">
              {identity.workspaces.length > 1 && <select className="workspace-switch" aria-label="Workspace" value={workspace.id}
                onChange={event => onWorkspace(event.currentTarget.value)}>
                {identity.workspaces.map(item => <option value={item.id} key={item.id}>{item.name}</option>)}
              </select>}
              <span className="topbar__status" title="Times in this workbench are shown in UTC"><Clock3 size={14} aria-hidden="true" /> UTC</span>
              <button className="icon-button" aria-label={theme === 'dark' ? 'Use light theme' : 'Use dark theme'}
                title={theme === 'dark' ? 'Use light theme' : 'Use dark theme'} onClick={onTheme}>
                {theme === 'dark' ? <Sun size={17} aria-hidden="true" /> : <Moon size={17} aria-hidden="true" />}
              </button>
            </div>
          </header>
          <main className="workspace" id="workbench" tabIndex={-1} ref={main}>
            <Failure error={signOut.error} />
            <Suspense fallback={<Loading text="Opening workspace view…" />}>
              <Routes>
                <Route index element={<OverviewPage />} />
                <Route path="timeline" element={<TimelinePage key="timeline" />} />
                <Route path="events" element={<TimelinePage key="events" auditOnly />} />
                <Route path="infrastructure" element={<InfrastructurePage />} />
                <Route path="compare" element={<ComparePage />} />
                <Route path="findings" element={<FindingsPage />} />
                <Route path="evidence" element={<EvidencePage />} />
                <Route path="evidence/:id" element={<EvidencePage />} />
                <Route path="imports" element={<ImportsPage />} />
                <Route path="investigations" element={<InvestigationsPage />} />
                <Route path="investigations/:id" element={<CaseDetail />} />
                <Route path="settings" element={<SettingsPage />} />
                <Route path="*" element={<Navigate to="/" replace />} />
              </Routes>
            </Suspense>
          </main>
        </div>
      </div>
    </Dialog.Root>
  </WorkbenchContext.Provider>
}
