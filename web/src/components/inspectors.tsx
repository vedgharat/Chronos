import { Link } from 'react-router-dom'
import { ArrowRight, CalendarClock, CircleAlert, FolderPlus } from 'lucide-react'
import { items, parameters, selectionParams, useEndpoint, usePaged } from '../api'
import { useWorkbench } from '../context'
import { formatTime } from '../time'
import type { Correlation, CoverageState, EvidenceRecord, Finding, Page, ResourceState, Selection, TimelineActivity } from '../types'
import { Badge, Empty, EvidenceLinks, JsonView, PanelTitle, QueryFeedback, label } from './ui'

export function ResourceInspector({ state, id, selection, full }: {
  state?: ResourceState; id?: string; selection: Selection; full?: boolean
}) {
  const { api, workspace } = useWorkbench()
  const params = selectionParams(selection)
  // The history and correlations must use the same revision as the selected state.
  const history = usePaged<EvidenceRecord>(api, workspace.id, '/resources/' + id + '/history' + params, { enabled: Boolean(id && full) })
  const correlations = useEndpoint<Page<Correlation>>(api, workspace.id, '/resources/' + id + '/correlations' + params, { enabled: Boolean(id && full) })
  const findings = useEndpoint<Page<Finding>>(api, workspace.id, '/findings' + params, { enabled: Boolean(id && full) })
  if (!state) return <Empty>Select a resource from the inventory or graph.</Empty>
  return <div className="inspector">
    <div className="inspector__heading">
      <span className="resource-type">{state.key.type}</span>
      <h3>{state.name || state.key.id}</h3>
      <div className="actions"><Badge value={state.status} /><Badge value={state.provenance} /></div>
    </div>
    <dl className="facts">
      <div><dt>Resource ID</dt><dd className="mono">{state.key.id}</dd></div>
      <div><dt>Account</dt><dd className="mono">{state.key.account || 'Unknown'}</dd></div>
      <div><dt>Region</dt><dd className="mono">{state.key.region || 'Unknown'}</dd></div>
      <div><dt>Captured</dt><dd>{formatTime(state.observedAt)}</dd></div>
      <div><dt>Recording frequency</dt><dd>{state.frequency ? label(state.frequency.toLowerCase()) : 'Unknown'}</dd></div>
      {state.previousAt && <div><dt>Previous capture</dt><dd>{formatTime(state.previousAt)}</dd></div>}
      {state.until && <div><dt>Next observation boundary</dt><dd>{formatTime(state.until)}</dd></div>}
      {state.lifecycle && <div><dt>Lifecycle</dt><dd className="mono">{state.lifecycle}</dd></div>}
    </dl>
    {state.unknown?.length ? <div className="notice"><CircleAlert size={16} /><div><strong>Uncertainty</strong><ul>
      {state.unknown.map((item, i) => <li key={i}>{item}</li>)}
    </ul></div></div> : null}
    {state.conflicts?.length ? <div className="notice notice--danger"><CircleAlert size={16} /><div><strong>Conflicting source records</strong>
      <JsonView value={state.conflicts} /></div></div> : null}
    <div className="inspector-group">
      <h4>Supporting evidence</h4><EvidenceLinks evidence={state.evidence} />
    </div>
    <details className="disclosure" open><summary>Recorded configuration</summary><JsonView value={state.configuration} /></details>
    {state.supplementary !== undefined && <details className="disclosure">
      <summary>Supplementary configuration</summary><JsonView value={state.supplementary} />
    </details>}
    <details className="disclosure"><summary>Recorded relationships</summary>
      {state.relationships?.length ? <ul className="inspector-list">{state.relationships.map((relation, i) => <li key={i}>
        <span>{relation.type}</span><code>{relation.target.id}</code>
      </li>)}</ul> : <p className="muted">No relationships were supplied by the selected observation.</p>}
    </details>
    {full && id ? <>
      <details className="disclosure" open><summary>Observation history</summary>
        <QueryFeedback pending={history.isPending} error={history.error} retry={() => void history.refetch()} />
        <ul className="block-list">{items(history.data).map(record => <li key={record.id}><strong>{record.operation}</strong>
          <span className="mono">{formatTime(record.observedAt)}</span><EvidenceLinks evidence={[record.evidence]} />
          {record.relationships?.length ? <span className="muted">{record.relationships.map(value => `${value.type} → ${value.target.id}`).join(' · ')}</span> : null}</li>)}</ul>
        {history.hasNextPage && <button className="button button--small" onClick={() => void history.fetchNextPage()}>More history</button>}
        {history.data && !items(history.data).length && <Empty>No eligible history.</Empty>}
      </details>
      <details className="disclosure"><summary>Related audit activity</summary>
        <QueryFeedback pending={correlations.isPending} error={correlations.error} retry={() => void correlations.refetch()} />
        {!correlations.data?.items?.length && correlations.data && <Empty>No associated events were identified.</Empty>}
        <ul className="block-list">{(correlations.data?.items ?? []).map((item, i) => <li key={i}>
          <strong>{item.event.operation}</strong><Badge value={item.category} />
          <span>{formatTime(item.event.observedAt)} · {item.event.actor ?? 'Unknown actor'}</span>
          <ul>{item.reasons.map(reason => <li key={reason.code}>{reason.description}</li>)}</ul>
          <EvidenceLinks evidence={item.evidence} />
        </li>)}</ul>
      </details>
      <details className="disclosure"><summary>Historical rule evaluations</summary>
        <QueryFeedback pending={findings.isPending} error={findings.error} retry={() => void findings.refetch()} />
        <ul className="block-list">{(findings.data?.items ?? []).filter(finding => finding.resourceId === id).map(finding => <li key={finding.id}>
          <strong>{finding.name}</strong><Badge value={finding.outcome} /><span>{finding.detail}</span>
        </li>)}</ul>
      </details>
      {(workspace.role === 'administrator' || workspace.role === 'investigator') && <Link className="button" to={'/investigations' +
        parameters({ ...paramsObject(selection), resource: id, artifact: state.evidence?.[0]?.artifactId })}><FolderPlus size={15} /> Use in investigation</Link>}
    </> : id ? <Link className="button" to={'/infrastructure' + parameters({ ...paramsObject(selection), resource: id })}>
      Open infrastructure <ArrowRight size={16} /></Link> : null}
  </div>
}

export function paramsObject(selection: Selection) {
  return { ...selection.scope, at: selection.at, revision: selection.revision, knownAt: selection.knownAt }
}

export function RecordInspector({ record, selection }: { record?: EvidenceRecord; selection: Selection }) {
  const { workspace } = useWorkbench()
  if (!record) return <Empty>Select a record to inspect its source and context.</Empty>
  return <div className="inspector">
    <div className="inspector__heading"><span className="resource-type">{record.source}</span>
      <h3>{record.operation}</h3><div className="actions"><Badge value={record.kind} /><Badge value={record.outcome || 'unknown'} /></div></div>
    <dl className="facts">
      <div><dt>Source time</dt><dd>{formatTime(record.observedAt)}</dd></div>
      <div><dt>Ingestion time</dt><dd>{formatTime(record.ingestedAt)}</dd></div>
      <div><dt>Knowledge revision</dt><dd className="mono">{record.revision}</dd></div>
      <div><dt>Actor</dt><dd className="mono">{record.actor || 'Unknown'}</dd></div>
      <div><dt>Account</dt><dd className="mono">{record.account || 'Unknown'}</dd></div>
      <div><dt>Region</dt><dd className="mono">{record.region || 'Unknown'}</dd></div>
      {record.requestId && <div><dt>Request ID</dt><dd className="mono">{record.requestId}</dd></div>}
      {record.sharedEventId && <div><dt>Shared event ID</dt><dd className="mono">{record.sharedEventId}</dd></div>}
    </dl>
    {record.identityConflict && <div className="notice notice--danger"><CircleAlert size={16} /> Conflicting versions share this source identity.</div>}
    <div className="inspector-group"><h4>Original evidence</h4><EvidenceLinks evidence={[record.evidence]} /></div>
    <details className="disclosure"><summary>Referenced resources</summary>
      {record.resources?.length ? <JsonView value={record.resources} /> : <p className="muted">No validated resource reference.</p>}
    </details>
    <details className="disclosure"><summary>Recorded attributes</summary><JsonView value={record.attributes} /></details>
    {record.configuration !== undefined && <details className="disclosure"><summary>Configuration capture</summary>
      <JsonView value={record.configuration} />
    </details>}
    {(workspace.role === 'administrator' || workspace.role === 'investigator') && <Link className="button" to={'/investigations' +
      parameters({ ...paramsObject(selection), record: record.id, artifact: record.evidence.artifactId })}><FolderPlus size={15} /> Use in investigation</Link>}
  </div>
}

export function Coverage({ rows }: { rows: CoverageState[] }) {
  return <section className="panel">
    <PanelTitle title="Evidence coverage" detail="Recording status at the observation time." />
    {!rows.length ? <div className="notice"><CircleAlert size={16} />
      <div><strong>Coverage unknown</strong><p>No eligible recording observations. Gaps may exist in the available sources.</p></div></div> :
      <ul className="coverage-list">{rows.map((row, i) => <li key={i}>
        <CalendarClock size={16} className="muted" aria-hidden="true" /><div>
          <div className="coverage-item__top"><strong>{row.resource?.id || [row.account || 'Unknown account', row.region || 'Unknown region'].join(' / ')}</strong>
            <Badge value={row.status} /></div>
          <p>{formatTime(row.observedAt)}{row.frequency ? ' · ' + row.frequency : ''}</p>
          {row.gapAt && <p className="warning-text">Gap from {formatTime(row.gapAt)}{row.gapUntil ? ' until ' + formatTime(row.gapUntil) : ''}</p>}
          <EvidenceLinks evidence={[row.evidence, ...(row.gapEvidence ?? [])]} />
        </div>
      </li>)}</ul>}
  </section>
}

export function ActivityInspector({ activity, selection }: { activity?: TimelineActivity; selection: Selection }) {
  if (!activity) return <Empty>Select an eligible workspace activity to inspect its details.</Empty>
  return <div className="inspector">
    <div className="inspector__heading"><span className="resource-type">Workspace activity</span><h3>{activity.label}</h3>
      <Badge value={activity.category} tone="info" /></div>
    <dl className="facts">
      <div><dt>Activity time</dt><dd>{formatTime(activity.at)}</dd></div>
      <div><dt>Recorded time</dt><dd>{formatTime(activity.recordedAt)}</dd></div>
      {activity.revision !== undefined && <div><dt>Knowledge revision</dt><dd className="mono">{activity.revision}</dd></div>}
      {activity.actor && <div><dt>Actor</dt><dd className="mono">{activity.actor}</dd></div>}
    </dl>
    {activity.detail && <p className="preserve-lines">{activity.detail}</p>}
    {activity.finding && <div className="inspector-group"><h4>Historical rule evaluation</h4>
      <div className="actions"><Badge value={activity.finding.outcome} /><Badge value={activity.finding.provenance} />
        <Badge value={activity.finding.evaluation ?? 'recorded'} tone="info" /></div>
      <p>{activity.finding.detail}</p><EvidenceLinks evidence={activity.finding.evidence} />
    </div>}
    <div className="actions">
      {activity.artifactId && <Link className="button" to={'/evidence/' + activity.artifactId}>Open evidence</Link>}
      {activity.investigationId && <Link className="button" to={'/investigations/' + activity.investigationId}>Open investigation</Link>}
      {activity.resourceId && <Link className="button" to={'/infrastructure' +
        parameters({ ...paramsObject(selection), at: activity.at, revision: activity.revision ?? selection.revision,
          knownAt: activity.revision === undefined ? selection.knownAt : undefined, resource: activity.resourceId })}>Open infrastructure</Link>}
    </div>
  </div>
}
