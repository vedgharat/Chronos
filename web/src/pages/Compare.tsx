import { useState } from 'react'
import { useMutation } from '@tanstack/react-query'
import { ArrowRight, FolderPlus, GitCompareArrows } from 'lucide-react'
import { Link, useSearchParams } from 'react-router-dom'
import { parameters, requestJSON } from '../api'
import { useWorkbench } from '../context'
import { KnowledgeField, ScopeFields } from '../components/selection'
import { Badge, Empty, EvidenceLinks, Failure, Heading, JsonView, PanelTitle, UTCInput } from '../components/ui'
import { defaultTimes, formatTime } from '../time'
import type { ChangedField, Comparison, ComparisonRequest, ResourceChange, Selection } from '../types'

function DifferenceRows({ changes }: { changes?: ChangedField[] }) {
  if (!changes?.length) return <p className="muted">No differences reported.</p>
  return <dl className="differences">{changes.map((change, i) => <div key={i}>
    <dt className="mono">{change.path || '/'}</dt>
    <dd>
      <div><span>Before</span>{change.before.present ? <JsonView value={change.before.value} /> : <Badge value="Missing" />}</div>
      <div><span>After</span>{change.after.present ? <JsonView value={change.after.value} /> : <Badge value="Missing" />}</div>
    </dd>
  </div>)}</dl>
}

function ChangedResource({ change }: { change: ResourceChange }) {
  return <details className="change" open>
    <summary><div><strong>{change.after?.name || change.before?.name || change.key.id}</strong>
      <span className="mono">{change.key.type} · {change.key.region}</span></div>
      <Badge value={change.kind} tone={change.kind === 'removed' ? 'danger' : 'warn'} />
      <Badge value={change.basis} /></summary>
    <div className="change__body">
      <div className="compare-summary">
        <div><strong>Before</strong><div className="actions"><Badge value={change.before?.status ?? 'unknown'} />
          <Badge value={change.before?.provenance ?? 'unknown'} /></div><EvidenceLinks evidence={change.before?.evidence} /></div>
        <div><strong>After</strong><div className="actions"><Badge value={change.after?.status ?? 'unknown'} />
          <Badge value={change.after?.provenance ?? 'unknown'} /></div><EvidenceLinks evidence={change.after?.evidence} /></div>
      </div>
      <div className="actions">{change.lifecycleChanged && <Badge value="Lifecycle changed" tone="warn" />}
        {change.evidenceQualityChanged && <Badge value="Evidence quality changed" tone="warn" />}
        {change.truncated && <Badge value="Difference limit reached" tone="warn" />}</div>
      {!!change.configuration?.length && <details className="disclosure" open><summary>Configuration changes</summary>
        <DifferenceRows changes={change.configuration} /></details>}
      {!!change.supplementary?.length && <details className="disclosure" open><summary>Supplementary configuration changes</summary>
        <DifferenceRows changes={change.supplementary} /></details>}
      {!!change.relationships?.length && <details className="disclosure"><summary>Relationship differences</summary>
        <ul className="block-list">{change.relationships.map((item, i) => <li key={i}><Badge value={item.kind} />
          <span>{item.relationship.type} → {item.relationship.target.id}</span></li>)}</ul></details>}
      {!!change.findings?.length && <details className="disclosure" open><summary>Finding changes</summary>
        <ul className="block-list">{change.findings.map((item, i) => <li key={i}><strong>{item.ruleId} · v{item.version}</strong>
          <div className="actions"><Badge value={item.before ?? 'unknown'} /><ArrowRight size={14} /><Badge value={item.after ?? 'unknown'} /></div>
          <EvidenceLinks evidence={item.evidence} /></li>)}</ul></details>}
    </div>
  </details>
}

export function ComparePage() {
  const { api, workspace } = useWorkbench()
  const [params] = useSearchParams()
  const defaults = defaultTimes(workspace.demo)
  const afterParam = params.get('after')
  const revisionParam = params.get('revision')
  const [before, setBefore] = useState<Selection>({ at: defaults.before })
  const [after, setAfter] = useState<Selection>({
    at: afterParam && Number.isFinite(Date.parse(afterParam)) ? afterParam : defaults.at,
    revision: revisionParam && /^\d+$/.test(revisionParam) ? Number(revisionParam) : undefined,
  })
  const comparison = useMutation({
    mutationFn: (request: ComparisonRequest) => api.call<Comparison>('/comparisons', requestJSON(request)),
  })
  const result = comparison.data
  const submitted = comparison.variables
  return <>
    <Heading title="Compare states" description="Trace configuration, topology, and evidence changes across two historical views." />
    <form className="panel compare-form" onSubmit={event => { event.preventDefault(); comparison.mutate({ before, after }) }}>
      <div className="comparison-inputs">
        <fieldset><legend>Before</legend><UTCInput name="Before observation time (UTC)" value={before.at}
          onChange={at => { if (at) setBefore({ ...before, at }) }} />
        <KnowledgeField value={before} onChange={setBefore} />
        <div className="control-row"><ScopeFields value={before.scope} onChange={scope => setBefore({ ...before, scope })} /></div>
        </fieldset>
        <fieldset><legend>After</legend><UTCInput name="After observation time (UTC)" value={after.at}
          onChange={at => { if (at) setAfter({ ...after, at }) }} />
        <KnowledgeField value={after} onChange={setAfter} />
        <div className="control-row"><ScopeFields value={after.scope} onChange={scope => setAfter({ ...after, scope })} /></div>
        </fieldset>
      </div>
      <div className="panel-actions"><button className="button button--primary" disabled={comparison.isPending}>
        <GitCompareArrows size={16} />{comparison.isPending ? 'Comparing…' : 'Run comparison'}</button></div>
      <Failure error={comparison.error} />
    </form>
    {result && <section className="panel content-panel">
      <PanelTitle title="Comparison results" detail={`${result.changes.length} resource differences · ${formatTime(result.before.at)} → ${formatTime(result.after.at)}`}
        action={workspace.role !== 'analyst' && <Link className="button button--small" to={'/investigations' + parameters({
          at: result.after.at, revision: result.after.revision, ...submitted?.after.scope,
          before: result.before.at, beforeRevision: result.before.revision,
          beforeAccount: submitted?.before.scope?.account, beforeRegion: submitted?.before.scope?.region, beforeType: submitted?.before.scope?.type,
        })}><FolderPlus size={15} /> Save to investigation</Link>} />
      <div className="actions comparison-status"><Badge value={`Revision ${result.before.revision} → ${result.after.revision}`} tone="purple" />
        {result.knowledgeChanged && <Badge value="Knowledge changed" tone="warn" />}
        {result.coverageChanged && <Badge value="Coverage changed" tone="warn" />}</div>
      {!result.changes.length && <Empty>No eligible differences between these views.</Empty>}
      {result.changes.map(change => <ChangedResource key={change.resourceId} change={change} />)}
    </section>}
  </>
}
