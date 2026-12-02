import { Activity, ArrowRight, Database, FolderOpen, GitBranch, Network, ShieldCheck, Vault } from 'lucide-react'
import { useState } from 'react'
import { Link } from 'react-router-dom'
import { useMutation } from '@tanstack/react-query'
import { items, parameters, requestJSON, selectionParams, useEndpoint, usePaged } from '../api'
import { useWorkbench } from '../context'
import { Coverage, paramsObject } from '../components/inspectors'
import { KnowledgeField, ScopeFields } from '../components/selection'
import { Badge, Empty, EvidenceLinks, Failure, Heading, PanelTitle, QueryFeedback, UTCInput, label } from '../components/ui'
import { defaultTimes, formatTime } from '../time'
import type { Account, Artifact, Finding, Investigation, Page, Selection, Snapshot } from '../types'

export function OverviewPage() {
  const { api, workspace } = useWorkbench()
  const [selection] = useState<Selection>(() => ({ at: defaultTimes(workspace.demo).at }))
  const query = useEndpoint<Snapshot>(api, workspace.id, '/state' + selectionParams(selection))
  const snapshot = query.data
  const revision = snapshot?.revision
  const findings = useEndpoint<Page<Finding>>(api, workspace.id, '/findings' + selectionParams({ ...selection, revision }), { enabled: revision !== undefined })
  const accounts = useEndpoint<Page<Account>>(api, workspace.id, '/accounts')
  const artifacts = useEndpoint<Page<Artifact>>(api, workspace.id, '/evidence?limit=100')
  const cases = useEndpoint<Page<Investigation>>(api, workspace.id, '/investigations?limit=100')
  const accountCount = new Set((accounts.data?.items ?? []).map(item => item.account)).size
  const accountRegions = accounts.data?.items?.length ?? 0
  const ruleFailures = findings.data?.items?.filter(item => item.outcome === 'fail').length ?? 0
  const activeCases = cases.data?.items?.filter(item => item.status === 'open').length ?? 0
  const verified = artifacts.data?.items?.filter(item => item.integrity === 'verified').length ?? 0
  const cards = [
    { label: 'Recorded accounts', number: accounts.data ? accountCount : '—', caption: `${accountRegions} account / region entries`, icon: Database, to: '/settings' },
    { label: 'Reconstructed resources', number: snapshot ? `${snapshot.resources?.length ?? 0}${snapshot.nextCursor ? '+' : ''}` : '—', caption: revision !== undefined ? `Revision ${revision}` : 'Selected observation', icon: Network, to: '/infrastructure' },
    { label: 'Failing rule evaluations', number: findings.data ? `${ruleFailures}${findings.data.nextCursor ? '+' : ''}` : '—', caption: 'Historical configuration checks', icon: ShieldCheck, to: '/findings' },
    { label: 'Original artifacts', number: artifacts.data ? `${artifacts.data.items?.length ?? 0}${artifacts.data.nextCursor ? '+' : ''}` : '—', caption: `${verified} verified on first page`, icon: Vault, to: '/evidence' },
    { label: 'Open investigations', number: cases.data ? `${activeCases}${cases.data.nextCursor ? '+' : ''}` : '—', caption: 'Workspace cases', icon: FolderOpen, to: '/investigations' },
    { label: 'Knowledge revision', number: revision ?? '—', caption: formatTime(selection.at), icon: GitBranch, to: '/timeline' },
  ]
  return <>
    <Heading title="Overview" description="Recorded infrastructure, security findings, and evidence in this workspace."
      actions={<Link className="button button--primary" to="/timeline"><Activity size={16} /> Open timeline <ArrowRight size={16} /></Link>} />
    {workspace.demo && <div className="notice"><Activity size={17} /><div><strong>Synthetic investigation</strong>
      <p>Review the 15 January 2026 configuration regression and compare earlier knowledge revisions as delayed evidence arrives.</p></div></div>}
    <Failure error={query.error} retry={() => void query.refetch()} />
    <Failure error={findings.error} retry={() => void findings.refetch()} />
    <Failure error={accounts.error} retry={() => void accounts.refetch()} />
    <Failure error={artifacts.error} retry={() => void artifacts.refetch()} />
    <Failure error={cases.error} retry={() => void cases.refetch()} />
    <div className="stats-grid">
      {cards.map(({ label, number, caption, icon: Icon, to }) => <Link key={label} to={to} className="panel stat">
        <div className="stat__head"><span>{label}</span><Icon size={18} /></div>
        <strong>{number}</strong><span>{caption}</span>
      </Link>)}
    </div>
    <div className="even-layout">
      <section className="panel content-panel">
        <PanelTitle title="Recent imports" action={<Link className="button button--small" to="/imports">All imports <ArrowRight size={14} /></Link>} />
        {artifacts.data && !artifacts.data.items?.length && <Empty>No evidence has been imported.</Empty>}
        <ul className="link-list">{(artifacts.data?.items ?? []).slice(0, 6).map(item => <li key={item.id}><Link to={'/evidence/' + item.id}>
          <Vault size={16} /><div><strong>{item.locator}</strong><span>{formatTime(item.submittedAt)}</span></div><Badge value={item.status} /></Link></li>)}</ul>
      </section>
      {snapshot && <Coverage rows={snapshot.coverage ?? []} />}
    </div>
  </>
}

export function FindingsPage() {
  const { api, workspace } = useWorkbench()
  const [selection, setSelection] = useState<Selection>(() => ({ at: defaultTimes(workspace.demo).at }))
  const [filter, setFilter] = useState('fail')
  const [active, setActive] = useState('')
  const findings = usePaged<Finding>(api, workspace.id, '/findings' + selectionParams(selection))
  const list = items(findings.data).filter(item => !filter || item.outcome === filter)
  const finding = list.find(item => item.id === active)
  const resolvedRevision = findings.data?.pages[0]?.revision
  return <>
    <Heading title="Findings" description="Inspect versioned security rule evaluations against historical configurations." />
    <section className="panel selection-panel"><div className="control-row">
      <UTCInput name="Observation time (UTC)" value={selection.at} onChange={at => { if (at) setSelection({ ...selection, at }) }} />
      <KnowledgeField value={selection} onChange={setSelection} />
      <ScopeFields value={selection.scope} onChange={scope => setSelection({ ...selection, scope })} />
      <label className="field"><span>Rule outcome</span><select value={filter} onChange={event => setFilter(event.target.value)}>
        <option value="">All outcomes</option><option value="fail">Fail</option><option value="unknown">Unknown</option>
        <option value="pass">Pass</option><option value="not_applicable">Not applicable</option></select></label>
    </div></section>
    <div className="split-layout">
      <section className="panel content-panel">
        <PanelTitle title="Rule evaluations" detail={resolvedRevision === undefined ? 'Historical selection' : `Revision ${resolvedRevision}`} />
        <QueryFeedback pending={findings.isPending} error={findings.error} retry={() => void findings.refetch()} />
        {findings.data && !list.length && <Empty>No loaded evaluations match the outcome filter.</Empty>}
        <ul className="link-list">{list.map(item => <li key={item.id}><button onClick={() => setActive(item.id)}>
          <ShieldCheck size={17} /><div><strong>{item.name}</strong><span>{item.resource.id}</span></div>
          <Badge value={item.severity} /><Badge value={item.outcome} />
        </button></li>)}</ul>
        {findings.hasNextPage && <div className="panel-actions"><button className="button button--small"
          disabled={findings.isFetchingNextPage} onClick={() => void findings.fetchNextPage()}>Load more evaluations</button></div>}
      </section>
      <section className="panel content-panel">
        <PanelTitle title="Finding details" />
        {finding ? <div className="inspector"><h3>{finding.name}</h3><div className="actions">
          <Badge value={finding.outcome} /><Badge value={finding.severity} /><Badge value={finding.provenance} /></div>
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
    <div className="even-layout">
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
          <label className="field"><span>Initial password</span><input name="password" type="password" required minLength={16}
            maxLength={512} autoComplete="new-password" /></label>
          <label className="field"><span>Role</span><select name="role">{['analyst', 'investigator', 'administrator'].map(role =>
            <option key={role} value={role}>{label(role)}</option>)}</select></label>
          <div className="actions"><button className="button button--primary" disabled={membership.isPending}>Add member</button></div>
        </form>
        <Failure error={membership.error} />
        {membership.isSuccess && <p className="panel-text" role="status">Workspace member added.</p>}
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
