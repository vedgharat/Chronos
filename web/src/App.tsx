import { lazy, Suspense, useEffect, useMemo, useRef, useState, type FormEvent } from 'react'
import { NavLink, Navigate, Route, Routes, useLocation } from 'react-router-dom'
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { Activity, ArrowRight, Clock3, Database, GitCompareArrows, History, LayoutDashboard, ListTree, LogOut, Menu, Moon, Network, Settings2, ShieldCheck, Sun, Upload, Vault, X, FolderOpen } from 'lucide-react'
import { APIError, apiFor, requestJSON } from './api'
import { WorkbenchContext } from './context'
import { Badge, Failure, Loading } from './components/ui'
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
  return <div className="brand"><span className="brand__icon"><History size={21} /></span>
    <div><strong>Chronos</strong><small>Cloud Forensics</small></div></div>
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
  return <main className="auth-area">
    <div className="auth">
      <Brand />
      <h1>{mode === 'login' ? 'Sign in to Chronos' : 'Enroll an administrator'}</h1>
      <p>Investigate historical cloud state and verify supporting evidence.</p>
      <Failure error={bootstrap.error || mutation.error} retry={bootstrap.error ? () => void bootstrap.refetch() : undefined} />
      <form className="stack" onSubmit={submit}>
        <label className="field"><span>Username</span><input name="name" autoComplete="username" required /></label>
        <label className="field"><span>Password</span><input name="password" type="password" autoComplete={mode === 'login' ? 'current-password' : 'new-password'} required /></label>
        {mode === 'enroll' && <label className="field"><span>Enrollment token</span><input name="token" type="password" required autoComplete="off" /></label>}
        <button className="button button--primary" disabled={mutation.isPending}>{mode === 'login' ? 'Sign in' : 'Enroll'}</button>
      </form>
      {bootstrap.data?.demo && <button className="button action-wide" disabled={mutation.isPending}
        onClick={() => mutation.mutate({ path: '/session/demo', body: {} })}>
        Open demo workbench <ArrowRight size={16} />
      </button>}
      {bootstrap.data?.enrollment && <button className="button button--quiet" onClick={() => {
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
  const [theme, setTheme] = useState(() => localStorage.getItem('chronos-theme') === 'light' ? 'light' : 'dark')
  useEffect(() => {
    document.documentElement.dataset.theme = theme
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

function Shell({ identity, workspace, theme, onTheme, onWorkspace }: {
  identity: Identity; workspace: Workspace; theme: string; onTheme: () => void; onWorkspace: (id: string) => void
}) {
  const location = useLocation()
  const [navOpened, setNavOpened] = useState(false)
  const menuButton = useRef<HTMLButtonElement>(null)
  useEffect(() => {
    if (!navOpened) return
    const escape = (event: KeyboardEvent) => {
      if (event.key !== 'Escape') return
      setNavOpened(false)
      menuButton.current?.focus()
    }
    window.addEventListener('keydown', escape)
    return () => window.removeEventListener('keydown', escape)
  }, [navOpened])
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
  return <WorkbenchContext.Provider value={{ identity, workspace, api, theme }}>
    <a className="skip-link" href="#workbench">Skip to workbench</a>
    <div className="shell">
      {navOpened && <button type="button" className="scrim" aria-label="Close menu" onClick={() => setNavOpened(false)} />}
      <aside id="workspace-sidebar" className={navOpened ? 'sidebar sidebar--open' : 'sidebar'}>
        <Brand />
        <nav aria-label="Workbench navigation">{navigation.map(group =>
          <div className="nav-group" key={group.title}>
            <div className="nav-group__title">{group.title}</div>
            {group.routes.map(({ to, label, icon: Icon }) => <NavLink key={to} to={to} end={to === '/'} onClick={() => setNavOpened(false)}>
              <Icon size={17} strokeWidth={1.75} />{label}
            </NavLink>)}
          </div>)}
        </nav>
        <div className="sidebar__foot">
          <div><span className="workspace-avatar"><Database size={15} /></span><span role="group" aria-label="Current workspace"><strong>{workspace.name}</strong><small>{workspace.demo ? 'Synthetic evidence' : 'Local workspace'}</small></span></div>
          <button className="icon-button" title="Sign out" aria-label="Sign out" onClick={() => signOut.mutate()} disabled={signOut.isPending}><LogOut size={15} /></button>
        </div>
      </aside>
      <div className="shell__content">
        <header className="topbar">
          <div className="breadcrumb"><button className="icon-button mobile-toggle" ref={menuButton} aria-controls="workspace-sidebar" aria-expanded={navOpened}
            aria-label={navOpened ? 'Close menu' : 'Open menu'} onClick={() => setNavOpened(!navOpened)}>{navOpened ? <X size={20} /> : <Menu size={20} />}</button>
            <span>Workbench</span><b>/</b><strong>{route?.label ?? 'Navigation'}</strong>
          </div>
          <div className="actions">
            {identity.workspaces.length > 1 && <select className="workspace-switch" aria-label="Workspace" value={workspace.id}
              onChange={event => onWorkspace(event.currentTarget.value)}>
              {identity.workspaces.map(item => <option value={item.id} key={item.id}>{item.name}</option>)}
            </select>}
            <span className="topbar__status"><Clock3 size={14} /> UTC</span>
            <button className="icon-button" aria-label={theme === 'dark' ? 'Use light theme' : 'Use dark theme'}
              title={theme === 'dark' ? 'Use light theme' : 'Use dark theme'} onClick={onTheme}>{theme === 'dark' ? <Sun size={17} /> : <Moon size={17} />}</button>
          </div>
        </header>
        <main className="workspace" id="workbench">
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
        <footer className="app-footer"><Activity size={14} /> Chronos <span aria-hidden> / </span> {workspace.demo
          ? <Badge value="Synthetic workspace" tone="warn" /> : <span>Self-hosted workbench</span>}</footer>
      </div>
    </div>
  </WorkbenchContext.Provider>
}
