import { Activity, ArrowRight, CalendarClock, Filter, History, Search } from 'lucide-react'
import { useMemo, useState } from 'react'
import { Link, useSearchParams } from 'react-router-dom'
import { items, parameters, selectionParams, useEndpoint, usePaged } from '../api'
import { useWorkbench } from '../context'
import { DataTable, type DataColumn } from '../components/DataTable'
import { ActivityInspector, Coverage, paramsObject, RecordInspector, ResourceInspector } from '../components/inspectors'
import { KnowledgeField, ScopeFields } from '../components/selection'
import { TimelineChart } from '../components/TimelineChart'
import { nodeReference, TopologyGraph } from '../components/TopologyGraph'
import { Badge, Empty, Heading, PanelTitle, QueryFeedback, UTCInput } from '../components/ui'
import { defaultTimes, formatClock, formatTime } from '../time'
import type { EvidenceRecord, Graph, Selection, Snapshot, TimelineActivity } from '../types'

const groups = ['configuration', 'audit', 'coverage', 'deletion', 'unsupported']
const workspaceCategories: TimelineActivity['category'][] = ['rule_evaluation', 'evidence_ingestion', 'investigator_annotation']
const noRecords: EvidenceRecord[] = []
const noActivity: TimelineActivity[] = []

export function TimelinePage({ auditOnly = false }: { auditOnly?: boolean }) {
  const { api, workspace } = useWorkbench()
  const times = useMemo(() => defaultTimes(workspace.demo), [workspace.demo])
  const [query] = useSearchParams()
  const [from, setFrom] = useState(times.from)
  const [to, setTo] = useState(times.to)
  const [selection, setSelection] = useState<Selection>({ at: times.at })
  const [selectionMode, setSelectionMode] = useState<'record' | 'resource' | 'activity'>('record')
  const [current, setCurrent] = useState('')
  const [currentResource, setCurrentResource] = useState('')
  const [currentActivity, setCurrentActivity] = useState('')
  const [kind, setKind] = useState('')
  const [actor, setActor] = useState('')
  const [searchBox, setSearchBox] = useState('')
  const [search, setSearch] = useState('')
  const [activeResource, setActiveResource] = useState(query.get('resource') || '')
  const isWorkspaceCategory = workspaceCategories.some(category => category === kind)
  const rangeInvalid = +new Date(from) >= +new Date(to) || +new Date(to) - +new Date(from) > 366 * 86400000

  const snapshotQuery = useEndpoint<Snapshot>(api, workspace.id, '/state' + selectionParams(selection))
  const revision = auditOnly ? selection.revision : snapshotQuery.data?.revision
  const pinned = revision === undefined ? selection : { ...selection, knownAt: undefined, revision }
  const graph = useEndpoint<Graph>(api, workspace.id, '/topology' + selectionParams(pinned), { enabled: !auditOnly && !!snapshotQuery.data })
  const timeline = usePaged<EvidenceRecord>(
    api, workspace.id, (auditOnly ? '/events' : '/timeline') + parameters({
      from, to, revision: selection.knownAt ? undefined : revision, knownAt: selection.knownAt,
      kind: auditOnly || isWorkspaceCategory ? undefined : kind,
      activity: auditOnly ? undefined : isWorkspaceCategory ? kind : kind ? undefined : 'all',
      actor, search, account: selection.scope?.account, region: selection.scope?.region, type: selection.scope?.type, resource: activeResource, limit: 100,
    }),
    { enabled: !rangeInvalid && (auditOnly || !!snapshotQuery.data) },
  )
  const records = useMemo(() => timeline.data ? items(timeline.data) : noRecords, [timeline.data])
  const activities = timeline.data?.pages[0]?.activities ?? noActivity
  const activity = activities.find(item => item.id === currentActivity)
  const resource = useEndpoint<Snapshot['resources'][number]>(api, workspace.id, '/resources/' + currentResource + selectionParams(pinned),
    { enabled: !auditOnly && Boolean(currentResource && snapshotQuery.data) })
  const record = records.find(item => item.id === current)
  const state = snapshotQuery.data
  const resourceState = resource.data ?? state?.resources?.find(item => item.id === currentResource) ?? nodeReference(graph.data, currentResource)

  function inspect(record: EvidenceRecord, changeTime = false) {
    setCurrent(record.id)
    setSelectionMode('record')
    if (changeTime) setSelection(previous => ({ ...previous, at: record.observedAt }))
  }

  function inspectResource(id: string) { setCurrentResource(id); setSelectionMode('resource') }
  function inspectActivity(item: TimelineActivity, changeTime = false) {
    setCurrentActivity(item.id)
    setSelectionMode('activity')
    if (changeTime) setSelection(previous => ({ ...previous, at: item.at }))
  }

  const columns: DataColumn<EvidenceRecord>[] = [
    { accessorKey: 'observedAt', header: 'Source time', cell: ({ row }) => <span className="mono">{formatClock(row.original.observedAt)}</span> },
    { accessorKey: 'operation', header: 'Operation', cell: ({ row }) => <button className="text-button"
      title={row.original.operation} onClick={() => inspect(row.original)}>{row.original.operation || row.original.kind}</button> },
    { accessorKey: 'actor', header: 'Actor / source', cell: ({ row }) => <span title={row.original.actor || row.original.source}>
      {row.original.actor?.split('/').at(-1) || row.original.source}</span> },
    { accessorKey: 'kind', header: 'Category', cell: ({ row }) => <Badge value={row.original.kind} /> },
    ...(auditOnly ? [
      { accessorKey: 'outcome', header: 'Outcome', cell: ({ row }) => <Badge value={row.original.outcome || 'unknown'} /> },
      { id: 'resource', header: 'Resource', cell: ({ row }) => <span className="mono">{row.original.resources?.[0]?.id ?? 'Unknown'}</span> },
      { accessorKey: 'account', header: 'Account', cell: ({ row }) => <span className="mono">{row.original.account || 'Unknown'}</span> },
      { accessorKey: 'region', header: 'Region', cell: ({ row }) => <span className="mono">{row.original.region || 'Unknown'}</span> },
      { id: 'evidence', header: 'Evidence', cell: ({ row }) => row.original.evidence?.artifactId
        ? <Link className="text-button" to={'/evidence/' + row.original.evidence.artifactId}>Referenced</Link> : <Badge value="Unavailable" /> },
    ] satisfies DataColumn<EvidenceRecord>[] : []),
  ]

  const activityColumns: DataColumn<TimelineActivity>[] = [
    { accessorKey: 'at', header: 'Activity time', cell: ({ row }) => <span className="mono">{formatClock(row.original.at)}</span> },
    { accessorKey: 'label', header: 'Activity', cell: ({ row }) => <button className="text-button" onClick={() => inspectActivity(row.original)}>{row.original.label}</button> },
    { accessorKey: 'category', header: 'Category', cell: ({ row }) => <Badge value={row.original.category} tone="info" /> },
  ]

  return <>
    <Heading title={auditOnly ? 'Events' : 'Timeline'} description={auditOnly
      ? 'Inspect recorded API activity, identities, and outcomes.'
      : 'Reconstruct what was observed and when evidence became available.'}
      actions={!auditOnly && <Link className="button" to={'/compare' + parameters({ after: selection.at, revision })}>
        Compare states <ArrowRight size={15} />
      </Link>} />
    <section className="panel selection-panel" aria-label="Time and scope">
      <div className="control-row">
        <UTCInput name="Range start (UTC)" value={from} onChange={value => { if (value) setFrom(value) }} />
        <UTCInput name="Range end (UTC)" value={to} onChange={value => { if (value) setTo(value) }} />
        {!auditOnly && <UTCInput name="Observation time (UTC)" value={selection.at}
          onChange={at => { if (at) setSelection({ ...selection, at }) }} />}
        <KnowledgeField value={selection} onChange={setSelection} />
      </div>
      <div className="control-row scope-row">
        <ScopeFields value={selection.scope} onChange={scope => { setSelection({ ...selection, scope }); setActiveResource('') }} includeType />
        {!auditOnly && <label className="field"><span><Filter size={13} /> Category</span><select value={kind} onChange={event => setKind(event.target.value)}>
          <option value="">All categories</option>
          <optgroup label="Source evidence">{groups.map(group => <option key={group} value={group}>{group}</option>)}</optgroup>
          <optgroup label="Workspace activity">{workspaceCategories.map(group =>
            <option key={group} value={group}>{group.replaceAll('_', ' ')}</option>)}</optgroup>
        </select></label>}
        <label className="field"><span>Resource</span><select value={activeResource} onChange={event => setActiveResource(event.target.value)}>
          <option value="">All resources</option>{(state?.resources ?? []).filter(item => item.id).map(item =>
            <option key={item.id} value={item.id}>{item.name || item.key.id}</option>)}
          {activeResource && !state?.resources?.some(item => item.id === activeResource) && <option value={activeResource}>Linked resource</option>}</select></label>
        <form className="control-row search-form" onSubmit={event => {
          event.preventDefault()
          setSearch(searchBox.trim())
          const form = new FormData(event.currentTarget)
          setActor(String(form.get('actor') ?? '').trim())
        }}>
          <label className="field"><span>Actor</span><input name="actor" maxLength={128} placeholder="Identity filter" /></label>
          <label className="field"><span>Search</span><input type="search" maxLength={128} value={searchBox}
            onChange={event => setSearchBox(event.target.value)} placeholder="Operation or resource" /></label>
          <button title="Apply search filters" className="button" aria-label="Apply search filters"><Search size={16} /></button>
        </form>
      </div>
    </section>
    {rangeInvalid && <div className="notice notice--danger" role="alert">Choose a valid time range of up to 366 days.</div>}
    {!auditOnly && <section className="panel event-chart-panel">
      <PanelTitle title="Historical activity" detail={<span className="selected-time"><CalendarClock size={14} /> {formatTime(selection.at)}
        {state && <><span>·</span><span aria-label="Resolved knowledge revision">Revision {state.revision}</span></>}</span>}
        action={<Badge value={selection.revision === undefined && !selection.knownAt ? 'Latest knowledge' : 'Pinned knowledge'} tone="purple" />} />
      <QueryFeedback pending={snapshotQuery.isPending} error={snapshotQuery.error} retry={() => void snapshotQuery.refetch()} />
      {!rangeInvalid && state && <TimelineChart records={records} activities={activities} from={from} to={to} at={selection.at}
        onSelect={event => inspect(event, true)} onActivity={activity => inspectActivity(activity, true)} onTime={at => setSelection({ ...selection, at })} />}
    </section>}
    <div className={auditOnly ? 'events-layout' : 'split-layout'}>
      <div className="stack">
      <section className="panel content-panel">
        <PanelTitle title={auditOnly ? 'Audit events' : 'Activity records'} detail={timeline.data
          ? <span>{records.length} loaded · Revision {timeline.data.pages[0].revision ?? revision ?? 'unknown'}</span>
          : 'Source-reported order'} action={<Activity size={17} className="muted" />} />
        <QueryFeedback pending={timeline.isPending && !rangeInvalid && (auditOnly || !!state)}
          error={timeline.error} retry={() => void timeline.refetch()} />
        {timeline.data && !rangeInvalid && <DataTable data={records} columns={columns}
          grid={auditOnly ? '92px minmax(155px,1.5fr) minmax(112px,1fr) 78px 86px minmax(120px,1fr) 118px 88px 94px' : '105px minmax(135px,1.5fr) minmax(112px,1fr) 112px'}
          label={auditOnly ? 'Audit events' : 'Historical activity records'} empty="No records match this selection." />}
        {timeline.hasNextPage && <div className="panel-actions"><button className="button button--small"
          disabled={timeline.isFetchingNextPage} onClick={() => void timeline.fetchNextPage()}>
          {timeline.isFetchingNextPage ? 'Loading…' : 'Load more records'}</button></div>}
      </section>
      {(activities.length > 0 || timeline.data?.pages[0]?.activitiesTruncated) && <section className="panel content-panel">
        <PanelTitle title="Workspace activity" detail={timeline.data?.pages[0]?.activitiesTruncated ? 'Display limit reached' : 'Recorded evaluations, imports, and annotations'} />
        <DataTable data={activities} columns={activityColumns} grid="105px minmax(135px,1.6fr) minmax(140px,1fr)"
          height={215} label="Workspace activity" empty="No recorded workspace activity matches this selection." />
      </section>}
      </div>
      <section className="panel content-panel">
        <PanelTitle title={selectionMode === 'record' ? 'Evidence inspector' : selectionMode === 'activity' ? 'Activity inspector' : 'Resource inspector'}
          action={<History size={17} className="muted" />} />
        {selectionMode === 'record' ? <RecordInspector record={record} selection={pinned} /> : selectionMode === 'activity' ?
          <ActivityInspector activity={activity} selection={pinned} /> : <>
          <QueryFeedback pending={resource.isPending} error={!resourceState ? resource.error : null} retry={() => void resource.refetch()} />
          <ResourceInspector state={resourceState} id={currentResource} selection={pinned} />
        </>}
      </section>
    </div>
    {!auditOnly && <div className="split-layout">
      <section className="panel content-panel"><PanelTitle title="Historical topology" detail="Relationships from eligible configuration captures" />
        <QueryFeedback pending={graph.isPending && !!state} error={graph.error} retry={() => void graph.refetch()} />
        {graph.data && <TopologyGraph graph={graph.data} onSelect={inspectResource} />}
        {state && <div className="panel-actions"><Link className="button button--small"
          to={'/infrastructure' + parameters(paramsObject(pinned))}>Browse infrastructure <ArrowRight size={14} /></Link></div>}
      </section>
      {state ? <Coverage rows={state.coverage ?? []} /> : <section className="panel"><PanelTitle title="Evidence coverage" />
        <Empty>Choose an observation time to inspect recording evidence.</Empty></section>}
    </div>}
  </>
}
