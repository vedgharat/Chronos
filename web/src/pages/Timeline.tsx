import { ArrowRight, Search } from 'lucide-react'
import { useMemo, useRef, useState } from 'react'
import { Link, useSearchParams } from 'react-router-dom'
import { items, parameters, selectionParams, useEndpoint, usePaged } from '../api'
import { useWorkbench } from '../context'
import { DataTable, type DataColumn } from '../components/DataTable'
import { ActivityInspector, Coverage, paramsObject, RecordInspector, ResourceInspector } from '../components/inspectors'
import { FilterDisclosure, KnowledgeField, ScopeFields } from '../components/selection'
import { TimelineChart } from '../components/TimelineChart'
import { nodeReference, TopologyGraph } from '../components/TopologyGraph'
import { Badge, Empty, Heading, PanelTitle, QueryFeedback, UTCInput, label, revealInspector } from '../components/ui'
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
  const inspector = useRef<HTMLElement>(null)
  const isWorkspaceCategory = workspaceCategories.some(category => category === kind)
  const rangeInvalid = +new Date(from) >= +new Date(to) || +new Date(to) - +new Date(from) > 366 * 86400000
  const filtersApplied = [selection.scope?.account, selection.scope?.region, selection.scope?.type, kind, activeResource, actor, search].filter(Boolean).length
  const rangeLabel = from.slice(0, 10) === selection.at.slice(0, 10) && to.slice(0, 10) === selection.at.slice(0, 10)
    ? `${formatClock(from)} – ${formatClock(to)} UTC`
    : `${formatTime(from)} – ${formatTime(to)}`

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
    revealInspector(inspector.current)
  }

  function inspectResource(id: string) {
    setCurrentResource(id)
    setSelectionMode('resource')
    revealInspector(inspector.current)
  }
  function inspectActivity(item: TimelineActivity, changeTime = false) {
    setCurrentActivity(item.id)
    setSelectionMode('activity')
    if (changeTime) setSelection(previous => ({ ...previous, at: item.at }))
    revealInspector(inspector.current)
  }

  const rangeFields = <>
    <UTCInput name="Range start (UTC)" value={from} onChange={value => { if (value) setFrom(value) }} />
    <UTCInput name="Range end (UTC)" value={to} onChange={value => { if (value) setTo(value) }} />
  </>

  const columns: DataColumn<EvidenceRecord>[] = [
    { accessorKey: 'observedAt', header: 'Source time', cell: ({ row }) => <time className="mono" title={formatTime(row.original.observedAt)}
      dateTime={row.original.observedAt}>{formatClock(row.original.observedAt)}</time> },
    { accessorKey: 'operation', header: 'Operation', cell: ({ row }) => <button className="text-button" type="button"
      aria-pressed={selectionMode === 'record' && current === row.original.id}
      title={row.original.operation || row.original.kind} onClick={() => inspect(row.original)}>{row.original.operation || row.original.kind}</button> },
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
    { accessorKey: 'label', header: 'Activity', cell: ({ row }) => <button className="text-button" type="button"
      aria-pressed={selectionMode === 'activity' && currentActivity === row.original.id}
      title={row.original.label} onClick={() => inspectActivity(row.original)}>{row.original.label}</button> },
    { accessorKey: 'category', header: 'Category', cell: ({ row }) => <Badge value={row.original.category} tone="info" /> },
  ]

  return <>
    <Heading title={auditOnly ? 'Events' : 'Timeline'} description={auditOnly
      ? 'Inspect recorded API activity, identities, and outcomes.'
      : 'Explore historical observations and the evidence available at each revision.'}
      actions={!auditOnly && <Link className="button" to={'/compare' + parameters({ after: selection.at, revision })}>
        Compare states <ArrowRight size={15} />
      </Link>} />
    <section className="panel selection-panel" aria-label="Time and scope">
      <div className="selection-fields">
        {auditOnly ? rangeFields : <UTCInput name="Observation time (UTC)" value={selection.at}
          onChange={at => { if (at) setSelection({ ...selection, at }) }} />}
        <KnowledgeField value={selection} onChange={setSelection} />
      </div>
      <FilterDisclosure title={auditOnly ? 'Filters' : 'Range and filters'} detail={rangeInvalid && !auditOnly ? 'Invalid time range'
        : [auditOnly ? '' : rangeLabel, filtersApplied ? `${filtersApplied} active` : ''].filter(Boolean).join(' · ')}>
        <div className="filter-fields">
          {!auditOnly && rangeFields}
          <ScopeFields value={selection.scope} onChange={scope => { setSelection({ ...selection, scope }); setActiveResource('') }} includeType />
          {!auditOnly && <label className="field"><span>Category</span><select value={kind} onChange={event => setKind(event.target.value)}>
            <option value="">All categories</option>
            <optgroup label="Source evidence">{groups.map(group => <option key={group} value={group}>{label(group)}</option>)}</optgroup>
            <optgroup label="Workspace activity">{workspaceCategories.map(group =>
              <option key={group} value={group}>{label(group)}</option>)}</optgroup>
          </select></label>}
          <label className="field"><span>Resource</span><select value={activeResource} onChange={event => setActiveResource(event.target.value)}>
            <option value="">All resources</option>{(state?.resources ?? []).filter(item => item.id).map(item =>
              <option key={item.id} value={item.id}>{item.name || item.key.id}</option>)}
            {activeResource && !state?.resources?.some(item => item.id === activeResource) && <option value={activeResource}>Linked resource</option>}</select></label>
        </div>
        <form className="search-form" onSubmit={event => {
          event.preventDefault()
          setSearch(searchBox.trim())
          const form = new FormData(event.currentTarget)
          setActor(String(form.get('actor') ?? '').trim())
        }}>
          <label className="field"><span>Actor</span><input name="actor" maxLength={128} placeholder="Identity filter" /></label>
          <label className="field"><span>Search</span><input type="search" maxLength={128} value={searchBox}
            onChange={event => setSearchBox(event.target.value)} placeholder="Operation or resource" /></label>
          <button type="submit" className="button" aria-label="Apply search filters"><Search size={16} aria-hidden="true" /> Search</button>
        </form>
      </FilterDisclosure>
    </section>
    {rangeInvalid && <div className="notice notice--danger" role="alert">Choose a valid time range of up to 366 days.</div>}
    {!auditOnly && <section className="panel event-chart-panel">
      <PanelTitle title="Historical activity" detail={<span className="selected-time"><time dateTime={selection.at}>{formatTime(selection.at)}</time>
        {state && <><span aria-hidden="true">·</span><span aria-label="Resolved knowledge revision">Revision {state.revision}</span></>}</span>} />
      <QueryFeedback pending={snapshotQuery.isPending} error={snapshotQuery.error} retry={() => void snapshotQuery.refetch()} text="Loading observation…" />
      {!rangeInvalid && <TimelineChart records={records} activities={activities} from={from} to={to} at={selection.at} pending={snapshotQuery.isPending || (!!state && timeline.isPending)}
        onSelect={event => inspect(event, true)} onActivity={activity => inspectActivity(activity, true)} onTime={at => setSelection({ ...selection, at })} />}
    </section>}
    <div className={auditOnly ? 'events-layout' : 'split-layout'}>
      <div className="stack">
      <section className="panel content-panel" id="activity-records" tabIndex={-1}>
        <PanelTitle title={auditOnly ? 'Audit events' : 'Activity records'} detail={timeline.data
          ? <span>{records.length} loaded · Revision {timeline.data.pages[0].revision ?? revision ?? 'unknown'}</span>
          : undefined} />
        <QueryFeedback pending={timeline.isPending && !rangeInvalid && (auditOnly || !!state)}
          error={timeline.error} retry={() => void timeline.refetch()} />
        {timeline.data && !rangeInvalid && <DataTable data={records} columns={columns}
          grid={auditOnly ? '84px minmax(160px,1.5fr) minmax(105px,1fr) 86px 84px minmax(120px,1fr) 112px 84px 88px' : '82px minmax(160px,1.5fr) minmax(92px,1fr) 106px'}
          isSelected={row => selectionMode === 'record' && current === row.id}
          label={auditOnly ? 'Audit events' : 'Historical activity records'} empty="No records match this selection. Adjust your time range or filters." />}
        {timeline.hasNextPage && <div className="panel-actions"><button className="button button--small"
          disabled={timeline.isFetchingNextPage} onClick={() => void timeline.fetchNextPage()}>
          {timeline.isFetchingNextPage ? 'Loading…' : 'Load more records'}</button></div>}
      </section>
      {(activities.length > 0 || timeline.data?.pages[0]?.activitiesTruncated) && <section className="panel content-panel" id="workspace-activity" tabIndex={-1}>
        <PanelTitle title="Workspace activity" detail={timeline.data?.pages[0]?.activitiesTruncated ? 'Display limit reached' : 'Recorded evaluations, imports, and annotations'} />
        <DataTable data={activities} columns={activityColumns} grid="82px minmax(135px,1.6fr) minmax(130px,1fr)"
          height={230} label="Workspace activity" empty="No recorded workspace activity matches this selection."
          isSelected={row => selectionMode === 'activity' && currentActivity === row.id} />
      </section>}
      </div>
      <section className="panel content-panel inspector-panel" ref={inspector} tabIndex={-1} aria-label="Selection inspector">
        <PanelTitle title={selectionMode === 'record' ? 'Evidence inspector' : selectionMode === 'activity' ? 'Activity inspector' : 'Resource inspector'}
          action={(record || activity) && selectionMode !== 'resource' && <a className="button button--small button--quiet inspector-back"
            href={selectionMode === 'activity' ? '#workspace-activity' : '#activity-records'}>Back to records</a>} />
        {selectionMode === 'record' ? <RecordInspector record={record} selection={pinned} /> : selectionMode === 'activity' ?
          <ActivityInspector activity={activity} selection={pinned} /> : <>
          <QueryFeedback pending={resource.isPending} error={!resourceState ? resource.error : null} retry={() => void resource.refetch()} />
          {(resourceState || (!resource.isPending && !resource.error)) &&
            <ResourceInspector state={resourceState} id={currentResource} selection={pinned} />}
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
