import { Search } from 'lucide-react'
import { useMemo, useRef, useState } from 'react'
import { useSearchParams } from 'react-router-dom'
import { selectionParams, useEndpoint } from '../api'
import { useWorkbench } from '../context'
import { DataTable, type DataColumn } from '../components/DataTable'
import { ResourceInspector } from '../components/inspectors'
import { FilterDisclosure, KnowledgeField, ScopeFields } from '../components/selection'
import { nodeReference, TopologyGraph } from '../components/TopologyGraph'
import { Badge, Heading, PanelTitle, QueryFeedback, UTCInput, revealInspector } from '../components/ui'
import { defaultTimes, formatTime } from '../time'
import type { Graph, ResourceState, Selection, Snapshot } from '../types'

export function InfrastructurePage() {
  const [params] = useSearchParams()
  const { api, workspace } = useWorkbench()
  const [selection, setSelection] = useState<Selection>(() => {
    const at = params.get('at')
    const revision = params.get('revision')
    const knownAt = params.get('knownAt')
    return {
      at: at && Number.isFinite(Date.parse(at)) ? at : defaultTimes(workspace.demo).at,
      revision: revision && /^\d+$/.test(revision) ? Number(revision) : undefined,
      knownAt: knownAt && Number.isFinite(Date.parse(knownAt)) ? knownAt : undefined,
      scope: { account: params.get('account') || undefined, region: params.get('region') || undefined, type: params.get('type') || undefined },
    }
  })
  const [search, setSearch] = useState('')
  const [selected, setSelected] = useState(params.get('resource') ?? '')
  const inspector = useRef<HTMLElement>(null)
  const base = selectionParams(selection)
  const query = useEndpoint<Snapshot>(api, workspace.id, '/state' + base)
  const pinned = query.data ? { ...selection, revision: query.data.revision, knownAt: undefined } : selection
  const [pagination, setPagination] = useState<{ key: string; cursors: string[] }>({ key: '', cursors: [] })
  const key = selectionParams(pinned)
  const cursors = pagination.key === key ? pagination.cursors : []
  const page = useEndpoint<Snapshot>(api, workspace.id, '/state' + key + '&cursor=' + encodeURIComponent(cursors.at(-1) ?? ''),
    { enabled: !!cursors.length })
  const graph = useEndpoint<Graph>(api, workspace.id, '/topology' + key, { enabled: !!query.data })
  const active = cursors.length ? page.data : query.data
  const detail = useEndpoint<ResourceState>(api, workspace.id, '/resources/' + selected + key, { enabled: Boolean(selected && query.data) })
  const visible = useMemo(() => (active?.resources ?? []).filter(item => {
    const term = search.trim().toLowerCase()
    return !term || [item.key.id, item.key.type, item.name ?? ''].some(value => value.toLowerCase().includes(term))
  }), [active, search])
  const inspected = detail.data ?? active?.resources?.find(item => item.id === selected) ?? nodeReference(graph.data, selected)
  function inspect(id: string) { setSelected(id); revealInspector(inspector.current) }
  const columns: DataColumn<ResourceState>[] = [
    { id: 'resource', header: 'Resource', cell: ({ row }) => row.original.id
      ? <button className="text-button" type="button" aria-pressed={selected === row.original.id}
        title={row.original.name || row.original.key.id} onClick={() => inspect(row.original.id!)}>{row.original.name || row.original.key.id}</button>
      : <span>{row.original.name || row.original.key.id}</span> },
    { id: 'type', header: 'Type', cell: ({ row }) => <span className="mono">{row.original.key.type.replace('AWS::', '')}</span> },
    { accessorKey: 'provenance', header: 'Provenance', cell: ({ row }) => <Badge value={row.original.provenance} /> },
  ]

  return <>
    <Heading title="Infrastructure" description="Explore historical resources and their recorded relationships." />
    <section className="panel selection-panel" aria-label="Observation and scope">
      <div className="selection-fields">
        <UTCInput name="Observation time (UTC)" value={selection.at} onChange={at => { if (at) setSelection({ ...selection, at }) }} />
        <KnowledgeField value={selection} onChange={setSelection} />
      </div>
      <FilterDisclosure title="Scope" detail={[selection.scope?.account, selection.scope?.region, selection.scope?.type].filter(Boolean).join(' · ') || 'All resources'}>
        <div className="filter-fields"><ScopeFields value={selection.scope} onChange={scope => setSelection({ ...selection, scope })} includeType /></div>
      </FilterDisclosure>
    </section>
    <section className="panel content-panel">
      <PanelTitle title="Infrastructure graph" detail={`${formatTime(selection.at)}${query.data ? ' · Revision ' + query.data.revision : ''}`} />
      <QueryFeedback pending={query.isPending || (!!query.data && graph.isPending)} error={query.error || graph.error}
        retry={() => void (query.error ? query.refetch() : graph.refetch())} />
      {graph.data && <TopologyGraph graph={graph.data} onSelect={inspect} />}
    </section>
    <div className="split-layout">
      <section className="panel content-panel" id="resource-inventory" tabIndex={-1}>
        <PanelTitle title="Resource inventory" detail={active ? `${visible.length} resources on this page` : 'Eligible resources'}
          action={<label className="searchbox"><Search size={15} aria-hidden="true" /><input type="search" aria-label="Search this inventory page" placeholder="Search this page"
            value={search} onChange={event => setSearch(event.target.value)} /></label>} />
        <QueryFeedback pending={query.isPending || (!!cursors.length && page.isPending)} error={query.error || page.error}
          retry={() => void (cursors.length ? page.refetch() : query.refetch())} />
        {active && <DataTable data={visible} columns={columns} label="Resources" empty="No resources match this selection."
          grid="minmax(145px,1.25fr) minmax(112px,1fr) 102px" height={414} isSelected={row => row.id === selected} />}
        <div className="panel-actions">
          {!!cursors.length && <button className="button button--small" onClick={() => setPagination({ key, cursors: cursors.slice(0, -1) })}>Previous page</button>}
          {active?.nextCursor && <button className="button button--small" onClick={() => setPagination({ key, cursors: [...cursors, active.nextCursor!] })}>Next page</button>}
        </div>
      </section>
      <section className="panel content-panel inspector-panel" ref={inspector} tabIndex={-1} aria-label="Resource inspector">
        <PanelTitle title="Resource inspector" action={selected && <a className="button button--small button--quiet inspector-back"
          href="#resource-inventory">Back to inventory</a>} />
        <QueryFeedback pending={!!selected && detail.isPending && !inspected} error={!inspected ? detail.error : null} retry={() => void detail.refetch()} />
        {(!selected || inspected || (!detail.isPending && !detail.error)) && <ResourceInspector state={inspected} id={selected} selection={pinned} full />}
      </section>
    </div>
  </>
}
