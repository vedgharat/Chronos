import { Activity, ArrowRight, ChevronRight, Clock3, FileText, FlaskConical, ShieldCheck } from 'lucide-react'
import { useRef, useState } from 'react'
import { Link } from 'react-router-dom'
import { useMutation } from '@tanstack/react-query'
import { items, parameters, requestJSON, selectionParams, useEndpoint, usePaged } from '../api'
import { useWorkbench } from '../context'
import { Coverage, paramsObject } from '../components/inspectors'
import { FilterDisclosure, KnowledgeField, ScopeFields } from '../components/selection'
import { Badge, Empty, EvidenceLinks, Failure, Heading, PanelTitle, QueryFeedback, Success, UTCInput, label, revealInspector } from '../components/ui'
import { defaultTimes, formatTime } from '../time'
import type { Artifact, CoverageState, Finding, Selection } from '../types'

interface Overview {
  revision: number
  accounts: number
  resources: number
  artifacts: number
  verified: number
  findings: number
  unknownFindings: number
  activeInvestigations: number
  coverage: CoverageState[]
  recentImports: Artifact[]
}

export function OverviewPage() {
  const { api, workspace } = useWorkbench()
  const [selection] = useState<Selection>(() => ({ at: defaultTimes(workspace.demo).at }))
  const query = useEndpoint<Overview>(api, workspace.id, '/overview' + selectionParams(selection))
  const snapshot = query.data
  const metrics = [
    { title: 'Reconstructed resources', count: snapshot?.resources, to: '/infrastructure' },
    { title: 'Failing evaluations', count: snapshot?.findings, countTone: snapshot?.findings ? 'danger-text' : undefined,
      detail: snapshot && `${snapshot.unknownFindings} unknown`, detailTone: snapshot?.unknownFindings ? 'warning-text' : undefined, to: '/findings' },
    { title: 'Original artifacts', count: snapshot?.artifacts,
      detail: snapshot && `${snapshot.verified} verified`, detailTone: snapshot?.verified ? 'good-text' : undefined, to: '/evidence' },
    { title: 'Open investigations', count: snapshot?.activeInvestigations, to: '/investigations' },
  ]
  return <>
    <Heading title="Overview" description="Historical cloud state and supporting evidence."
      actions={<Link className="button button--primary" to="/timeline">Open timeline <ArrowRight size={16} aria-hidden="true" /></Link>} />
    <Failure error={query.error} retry={() => void query.refetch()} />
    <div className="panel overview-summary">
      <section className="observation-band" aria-label="Observation context" aria-busy={query.isPending}>
        <div className="observation-cell observation-cell--time">
          <Clock3 size={23} aria-hidden="true" />
          <div><span>Observation time</span><time className="mono" dateTime={selection.at}>{formatTime(selection.at)}</time></div>
        </div>
        <Link to="/timeline" className="observation-cell">
          <div><span>Knowledge revision</span><strong className="mono">{snapshot
            ? `Revision ${snapshot.revision}` : query.isPending ? <span className="skeleton" /> : 'Unavailable'}</strong></div>
          <ChevronRight size={15} aria-hidden="true" />
        </Link>
        <Link to="/settings" className="observation-cell">
          <div><span>Recorded accounts</span><strong className="mono">{snapshot?.accounts ??
            (query.isPending ? <span className="skeleton" /> : 'Unavailable')}</strong></div>
          <ChevronRight size={15} aria-hidden="true" />
        </Link>
      </section>
      <section className="metrics-band" aria-label="Workspace metrics" aria-busy={query.isPending}>
        {metrics.map(({ title, count, countTone, detail, detailTone, to }) => <Link to={to} key={title} className="metric">
          <span className="metric__label">{title}</span>
          <ChevronRight className="metric__indicator" size={15} aria-hidden="true" />
          <strong className={countTone}>{count ?? (query.isPending ? <span className="skeleton" /> : '—')}</strong>
          {detail && <span className={`metric__detail ${detailTone ?? ''}`}>{detail}</span>}
        </Link>)}
      </section>
    </div>
    <div className="split-layout overview-layout">
      <section className="panel content-panel">
        <PanelTitle title="Recent imports" action={<Link className="button button--small button--quiet" to="/imports">All imports <ArrowRight size={14} aria-hidden="true" /></Link>} />
        <QueryFeedback pending={query.isPending} error={null} text="Loading workspace overview…" />
        {snapshot && !snapshot.recentImports?.length && <Empty>No evidence has been imported yet.</Empty>}
        {!!snapshot?.recentImports?.length && <div className="import-ledger">
          <div className="import-ledger__header" aria-hidden="true"><span>File</span><span>Imported (UTC)</span><span>Status</span></div>
          <ul>{snapshot.recentImports.map(item => <li key={item.id}>
            <Link to={'/evidence/' + item.id}>
              <span className="import-ledger__file" title={item.locator}><FileText size={16} aria-hidden="true" /><strong>{item.locator}</strong></span>
              <time dateTime={item.submittedAt} className="mono">{formatTime(item.submittedAt)}</time>
              <Badge value={item.status} />
            </Link>
          </li>)}</ul>
        </div>}
      </section>
      <div className="stack">
        {snapshot && <Coverage rows={snapshot.coverage ?? []} />}
        {workspace.demo && <div className="notice notice--demo"><FlaskConical size={17} aria-hidden="true" /><div><strong>Synthetic investigation</strong>
          <p>Review the 15 January 2026 configuration regression and compare earlier knowledge revisions as delayed evidence arrives.</p></div></div>}
      </div>
    </div>
  </>
}

export function FindingsPage() {
  const { api, workspace } = useWorkbench()
  const [selection, setSelection] = useState<Selection>(() => ({ at: defaultTimes(workspace.demo).at }))
  const [filter, setFilter] = useState('fail')
  const [active, setActive] = useState('')
  const inspector = useRef<HTMLElement>(null)
  const findings = usePaged<Finding>(api, workspace.id, '/findings' + selectionParams(selection))
  const list = items(findings.data).filter(item => !filter || item.outcome === filter)
  const finding = list.find(item => item.id === active)
  const resolvedRevision = findings.data?.pages[0]?.revision
  return <>
    <Heading title="Findings" description="Inspect versioned security rule evaluations against historical configurations." />
    <section className="panel selection-panel" aria-label="Observation and filters">
      <div className="selection-fields">
        <UTCInput name="Observation time (UTC)" value={selection.at} onChange={at => { if (at) setSelection({ ...selection, at }) }} />
        <KnowledgeField value={selection} onChange={setSelection} />
        <label className="field"><span>Rule outcome</span><select value={filter} onChange={event => setFilter(event.target.value)}>
          <option value="">All outcomes</option><option value="fail">Fail</option><option value="unknown">Unknown</option>
          <option value="pass">Pass</option><option value="not_applicable">Not applicable</option></select></label>
      </div>
      <FilterDisclosure title="Scope" detail={[selection.scope?.account, selection.scope?.region].filter(Boolean).join(' · ') || 'All accounts and regions'}>
        <div className="filter-fields"><ScopeFields value={selection.scope} onChange={scope => setSelection({ ...selection, scope })} /></div>
      </FilterDisclosure>
    </section>
    <div className="split-layout">
      <section className="panel content-panel">
        <PanelTitle title="Rule evaluations" detail={resolvedRevision === undefined ? 'Historical selection' : `Revision ${resolvedRevision}`} />
        <QueryFeedback pending={findings.isPending} error={findings.error} retry={() => void findings.refetch()} />
        {findings.data && !list.length && <Empty>No loaded evaluations match the outcome filter.</Empty>}
        <ul className="link-list">{list.map(item => <li key={item.id}><button type="button" aria-pressed={item.id === active}
          onClick={() => { setActive(item.id); revealInspector(inspector.current) }}>
          <ShieldCheck size={17} aria-hidden="true" /><div><strong>{item.name}</strong><span>{item.resource.id}</span></div>
          <span className="row-status"><Badge value={item.severity} /><Badge value={item.outcome} /></span>
        </button></li>)}</ul>
        {findings.hasNextPage && <div className="panel-actions"><button className="button button--small"
          disabled={findings.isFetchingNextPage} onClick={() => void findings.fetchNextPage()}>Load more evaluations</button></div>}
      </section>
      <section className="panel content-panel inspector-panel" ref={inspector} tabIndex={-1} aria-label="Finding details">
        <PanelTitle title="Finding details" />
        {finding ? <div className="inspector"><h3>{finding.name}</h3><div className="actions">
          <Badge value={finding.outcome} /><Badge value={finding.severity} /><Badge value={finding.provenance} />
          {finding.evaluation && <Badge value={finding.evaluation} tone="info" />}</div>
          <p>{finding.detail}</p>
          <div className="inspector-group"><h4>Description</h4><p>{finding.description}</p>
            <span className="mono">{finding.ruleId} · v{finding.version}</span></div>
          <div className="inspector-group"><h4>Supporting evidence</h4><EvidenceLinks evidence={finding.evidence} /></div>
          <div className="inspector-group"><h4>Required attributes</h4><ul>{finding.requiredAttributes.map(attribute => <li key={attribute} className="mono long">{attribute}</li>)}</ul></div>
          <div className="inspector-group"><h4>Remediation guidance</h4><p>{finding.remediation}</p>
            <a href={finding.documentation} target="_blank" rel="noreferrer">AWS documentation <ArrowRight size={14} /></a></div>
          <Link className="button" to={'/infrastructure' + parameters({ ...paramsObject(selection), resource: finding.resourceId })}>Open resource</Link>
          {workspace.role !== 'analyst' && <Link className="button" to={'/investigations' + parameters({
            ...paramsObject(selection), resource: finding.resourceId, artifact: finding.evidence?.[0]?.artifactId, finding: finding.id,
          })}>Use in investigation</Link>}
        </div> : <Empty>Select an evaluation to inspect its evidence and rule version.</Empty>}
      </section>
    </div>
  </>
}

interface AuditEntry { id: number; at: string; actor: string; action: string; target: string }
export function SettingsPage() {
  const { identity, workspace, api } = useWorkbench()
  const admin = workspace.role === 'administrator'
  const audit = usePaged<AuditEntry>(api, workspace.id, '/audit?limit=75', { enabled: admin })
  const membership = useMutation({
    mutationFn: (value: object) => api.call('/members', requestJSON(value)),
    onSuccess: () => { void audit.refetch() },
  })
  return <>
    <Heading title="Settings" description="View workspace access and administrative activity." />
    <div className="even-layout settings-layout">
      <section className="panel content-panel">
        <PanelTitle title="Workspace access" />
        <dl className="facts">
          <div><dt>User</dt><dd>{identity.name}</dd></div>
          <div><dt>Workspace</dt><dd>{workspace.name}</dd></div>
          <div><dt>Workspace ID</dt><dd className="mono">{workspace.id}</dd></div>
          <div><dt>Role</dt><dd><Badge value={workspace.role} /></dd></div>
          <div><dt>Data mode</dt><dd>{workspace.demo ? 'Synthetic evidence' : 'Local evidence'}</dd></div>
        </dl>
        <div className="panel-actions"><a className="button button--small" href="/openapi.yaml" target="_blank" rel="noreferrer">OpenAPI contract <ArrowRight size={14} /></a></div>
      </section>
      {admin && !workspace.demo && <section className="panel content-panel">
        <PanelTitle title="Add workspace member" />
        <form className="stack editor" onSubmit={event => {
          event.preventDefault()
          const fields = new FormData(event.currentTarget)
          const form = event.currentTarget
          membership.mutate(Object.fromEntries(fields), { onSuccess: () => form.reset() })
        }}>
          <label className="field"><span>Username</span><input name="name" required maxLength={80} autoComplete="off" /></label>
          <div className="field">
            <label htmlFor="member-password">Initial password</label>
            <input id="member-password" name="password" type="password" required minLength={16} maxLength={512}
              autoComplete="new-password" aria-describedby="member-password-hint" />
            <small id="member-password-hint">At least 16 characters.</small>
          </div>
          <label className="field"><span>Role</span><select name="role">{['analyst', 'investigator', 'administrator'].map(role =>
            <option key={role} value={role}>{label(role)}</option>)}</select></label>
          <div className="actions"><button className="button button--primary" disabled={membership.isPending}>
            {membership.isPending ? 'Adding member…' : 'Add member'}</button></div>
        </form>
        <Failure error={membership.error} />
        {membership.isSuccess && <Success>Workspace member added.</Success>}
      </section>}
    </div>
    {admin && <section className="panel content-panel">
      <PanelTitle title="Workspace audit" detail="Recorded workspace actions, including original evidence access." />
      <QueryFeedback pending={audit.isPending} error={audit.error} retry={() => void audit.refetch()} />
      {audit.data && !items(audit.data).length && <Empty>No audit entries.</Empty>}
      <ul className="link-list">{items(audit.data).map(row => <li className="audit-row" key={row.id}>
        <Activity size={16} /><div><strong>{row.action}</strong><span>{formatTime(row.at)} · {row.actor}</span>
          <span className="mono long">{row.target}</span></div></li>)}</ul>
      {audit.hasNextPage && <div className="panel-actions"><button className="button button--small" disabled={audit.isFetchingNextPage}
        onClick={() => void audit.fetchNextPage()}>Load more audit entries</button></div>}
    </section>}
  </>
}
