import * as Dialog from '@radix-ui/react-dialog'
import { Archive, Download, FilePlus, FolderOpen, NotebookPen, X } from 'lucide-react'
import { useState } from 'react'
import { Link, useNavigate, useParams, useSearchParams } from 'react-router-dom'
import { useMutation, useQueryClient } from '@tanstack/react-query'
import { items, requestJSON, selectionParams, useEndpoint, usePaged } from '../api'
import { useWorkbench } from '../context'
import { Badge, Empty, Failure, Heading, PanelTitle, QueryFeedback, Success, UTCInput, humanBytes } from '../components/ui'
import { KnowledgeField, ScopeFields } from '../components/selection'
import { defaultTimes, formatTime } from '../time'
import type { Artifact, CaseExport, Draft, Finding, Investigation, Note, Page, Snapshot } from '../types'

function normalizedDraft(value: Draft): Draft {
  return {
    title: value.title, description: value.description, status: value.status, selection: value.selection, from: value.from,
    resourceIds: value.resourceIds ?? [], artifactIds: value.artifactIds ?? [], recordIds: value.recordIds ?? [],
    findingIds: value.findingIds ?? [], notes: value.notes ?? [], comparisons: value.comparisons ?? [],
  }
}

function selectedIdentifier(params: URLSearchParams, name: string) {
  const id = params.get(name)
  return id && /^[a-f\d]{32,64}$/.test(id) ? [id] : []
}

function requestedTime(value?: string | null) {
  return value && Number.isFinite(Date.parse(value)) ? value : undefined
}

function requestedRevision(value?: string | null) {
  return value && /^\d+$/.test(value) ? Number(value) : undefined
}

function createDraft(demo: boolean, query: URLSearchParams): Draft {
  const at = requestedTime(query.get('at')) ?? defaultTimes(demo).at
  const revision = requestedRevision(query.get('revision'))
  const before = requestedTime(query.get('before'))
  const selectedFinding = query.get('finding')
  const scope = { account: query.get('account') || undefined, region: query.get('region') || undefined, type: query.get('type') || undefined }
  const beforeScope = { account: query.get('beforeAccount') || undefined, region: query.get('beforeRegion') || undefined, type: query.get('beforeType') || undefined }
  return {
    title: '', description: '', status: 'open',
    selection: { at, revision, knownAt: revision === undefined ? requestedTime(query.get('knownAt')) : undefined,
      scope },
    resourceIds: selectedIdentifier(query, 'resource'), artifactIds: selectedIdentifier(query, 'artifact'),
    recordIds: selectedIdentifier(query, 'record'), findingIds: selectedFinding ? [selectedFinding] : [], notes: [],
    comparisons: before ? [{ before: { at: before, revision: requestedRevision(query.get('beforeRevision')), scope: beforeScope }, after: { at, revision, scope } }] : [],
  }
}

function NoteDialog({ at, onAdd }: { at: string; onAdd: (note: Note) => void }) {
  const [open, setOpen] = useState(false)
  const [when, setWhen] = useState<string>()
  const [text, setText] = useState('')
  return <Dialog.Root open={open} onOpenChange={value => {
    setOpen(value)
    if (value) { setWhen(at); setText('') }
  }}>
    <Dialog.Trigger asChild><button type="button" className="button button--small"><NotebookPen size={15} /> Add annotation</button></Dialog.Trigger>
    <Dialog.Portal><Dialog.Overlay className="dialog-backdrop" />
      <Dialog.Content className="dialog">
        <div className="dialog-title"><Dialog.Title>Add annotation</Dialog.Title>
          <Dialog.Close asChild><button className="icon-button" type="button" aria-label="Close annotation"><X size={17} /></button></Dialog.Close></div>
        <Dialog.Description>Record an observation with a UTC timestamp.</Dialog.Description>
        <form className="stack" onSubmit={event => {
          event.preventDefault()
          event.stopPropagation()
          if (when && text.trim()) { onAdd({ at: when, text: text.trim() }); setOpen(false) }
        }}>
          <UTCInput name="Annotation time (UTC)" value={when} onChange={setWhen} />
          <label className="field"><span>Note</span><textarea required value={text}
            onChange={event => setText(event.target.value)} maxLength={2000} /></label>
          <div className="dialog-actions">
            <Dialog.Close asChild><button className="button" type="button">Cancel</button></Dialog.Close>
            <button className="button button--primary" disabled={!when || !text.trim()}>Add to draft</button>
          </div>
        </form>
      </Dialog.Content>
    </Dialog.Portal>
  </Dialog.Root>
}

function CaseEditor({ initial, id, version }: { initial: Draft; id?: string; version?: number }) {
  const { api, workspace } = useWorkbench()
  const client = useQueryClient()
  const navigate = useNavigate()
  const [draft, setDraft] = useState(() => normalizedDraft(initial))
  const [selected, setSelected] = useState({ artifactIds: '', resourceIds: '', findingIds: '' })
  const artifacts = useEndpoint<Page<Artifact>>(api, workspace.id, '/evidence?limit=100')
  const state = useEndpoint<Snapshot>(api, workspace.id, '/state' + selectionParams(draft.selection))
  const findings = useEndpoint<Page<Finding>>(api, workspace.id, '/findings' + selectionParams(draft.selection))
  const change = (patch: Partial<Draft>) => setDraft(previous => ({ ...previous, ...patch }))
  const save = useMutation({
    mutationFn: () => api.call<Investigation>(id ? '/investigations/' + id : '/investigations',
      requestJSON({ ...draft, ...(id && { version }) }, id ? 'PATCH' : 'POST')),
    onSuccess: next => {
      client.setQueryData(['workspace', workspace.id, '/investigations/' + next.id], next)
      void client.invalidateQueries({ queryKey: ['workspace', workspace.id] })
      void navigate('/investigations/' + next.id, { replace: true })
    },
  })
  const targets = [
    { key: 'artifactIds', label: 'Artifacts', choices: (artifacts.data?.items ?? []).map(item => ({
      id: item.id, label: item.locator,
    })), error: artifacts.error, retry: () => void artifacts.refetch() },
    { key: 'resourceIds', label: 'Resources', choices: (state.data?.resources ?? []).filter(item => item.id).map(item => ({
      id: item.id!, label: item.name || item.key.id,
    })), error: state.error, retry: () => void state.refetch() },
    { key: 'findingIds', label: 'Findings', choices: (findings.data?.items ?? []).map(item => ({
      id: item.id, label: item.name + ' · ' + item.resource.id,
    })), error: findings.error, retry: () => void findings.refetch() },
  ] as const
  const rangeInvalid = draft.from !== undefined && Date.parse(draft.from) > Date.parse(draft.selection.at)
  return <section id={id ? undefined : 'new-investigation'} className="panel content-panel">
    <PanelTitle title={id ? 'Investigation details' : 'New investigation'} detail={id ? `Version ${version}` : undefined} />
    <form className="editor stack" aria-busy={save.isPending} onSubmit={event => { event.preventDefault(); save.mutate() }}>
      <div className="control-row">
        <label className="field field--wide"><span>Title</span><input value={draft.title} required maxLength={160}
          onChange={event => change({ title: event.target.value })} /></label>
        <label className="field"><span>Status</span><select value={draft.status} onChange={event => change({ status: event.target.value })}>
          <option value="open">Open</option><option value="closed">Closed</option></select></label>
      </div>
      <label className="field"><span>Description</span><textarea value={draft.description} maxLength={4000}
        onChange={event => change({ description: event.target.value })} /></label>
      <fieldset className="editor-section">
        <legend>Historical selection</legend>
        <div className="filter-fields">
          <UTCInput name="Range start (UTC)" value={draft.from} onChange={from => change({ from })} />
          <UTCInput name="Observation time (UTC)" value={draft.selection.at}
            onChange={at => { if (at) change({ selection: { ...draft.selection, at } }) }} />
          <KnowledgeField value={draft.selection} onChange={selection => change({ selection })} />
          <ScopeFields value={draft.selection.scope} onChange={scope => change({ selection: { ...draft.selection, scope } })} />
        </div>
      </fieldset>
      {rangeInvalid && <Failure error={new Error('The range start must precede the observation time.')} />}
      <fieldset className="editor-section">
        <legend>Supporting material</legend>
        <div className="case-selection">
          {targets.map(target => <div key={target.key}>
            <h3>{target.label}</h3>
            <Failure error={target.error} retry={target.retry} />
            <div className="attachment-controls">
              <select aria-label={target.label} value={selected[target.key]} onChange={event => setSelected({ ...selected, [target.key]: event.target.value })}>
                <option value="">Choose {target.label.toLowerCase()}</option>
                {target.choices.filter(item => !draft[target.key].includes(item.id)).map(item => <option key={item.id} value={item.id}>{item.label}</option>)}
              </select>
              <button className="button button--small" type="button" disabled={!selected[target.key] || draft[target.key].length >= 40}
                onClick={() => {
                  change({ [target.key]: [...draft[target.key], selected[target.key]] })
                  setSelected({ ...selected, [target.key]: '' })
                }}>Attach</button>
            </div>
            {draft[target.key].length > 0 && <ul className="tag-list">{draft[target.key].map(value => <li key={value}>
              <span>{target.choices.find(item => item.id === value)?.label ?? value}</span>
              <button className="icon-button" aria-label={`Remove ${target.label.toLowerCase()} ${value}`} type="button"
                onClick={() => change({ [target.key]: draft[target.key].filter(item => item !== value) })}><X size={13} /></button>
            </li>)}</ul>}
          </div>)}
          {draft.recordIds.length > 0 && <div><h3>Timeline records</h3>
            <ul className="tag-list">{draft.recordIds.map(value => <li key={value}><span className="mono">{value}</span>
              <button className="icon-button" aria-label="Remove timeline record" type="button"
                onClick={() => change({ recordIds: draft.recordIds.filter(item => item !== value) })}><X size={13} /></button></li>)}</ul></div>}
        </div>
      </fieldset>
      {draft.comparisons.length > 0 && <section>
        <h3>Saved comparisons</h3>
        <ul className="tag-list">{draft.comparisons.map((value, i) => <li key={i}><span>{formatTime(value.before.at)} → {formatTime(value.after.at)}</span>
          <button className="icon-button" aria-label="Remove saved comparison" type="button"
            onClick={() => change({ comparisons: draft.comparisons.filter((_, index) => index !== i) })}><X size={13} /></button>
        </li>)}</ul></section>}
      <section>
        <div className="inline-heading"><h3>Investigator annotations</h3><NoteDialog at={draft.selection.at}
          onAdd={note => change({ notes: [...draft.notes, note] })} /></div>
        {draft.notes.length === 0 && <Empty>No annotations have been added.</Empty>}
        <ul className="block-list">{draft.notes.map((note, i) => <li key={i}><strong className="mono">{formatTime(note.at)}</strong>
          <span className="preserve-lines">{note.text}</span><button className="button button--small" type="button"
            onClick={() => change({ notes: draft.notes.filter((_, index) => index !== i) })}>Remove annotation</button></li>)}</ul>
      </section>
      <Failure error={save.error} />
      <div className="actions"><button className="button button--primary" disabled={rangeInvalid || save.isPending || !draft.title.trim()}>
        <FilePlus size={16} aria-hidden="true" />{save.isPending ? 'Saving…' : id ? 'Save investigation' : 'Create investigation'}</button></div>
    </form>
  </section>
}

export function InvestigationsPage() {
  const { api, workspace } = useWorkbench()
  const [params] = useSearchParams()
  const [creating, setCreating] = useState(params.size > 0)
  const query = usePaged<Investigation>(api, workspace.id, '/investigations?limit=75')
  const cases = items(query.data)
  const writer = workspace.role !== 'analyst'
  const attach = writer && params.size ? '?' + params.toString() : ''
  return <>
    <Heading title="Investigations" description="Collect evidence, historical views and notes in versioned cases."
      actions={writer && <button className={creating ? 'button' : 'button button--primary'} type="button"
        aria-expanded={creating} aria-controls={creating ? 'new-investigation' : undefined} onClick={() => setCreating(value => !value)}>
        <FilePlus size={16} />{creating ? 'Close new investigation' : 'New investigation'}</button>} />
    {creating && writer && <CaseEditor initial={createDraft(workspace.demo, params)} />}
    <section className="panel content-panel">
      <PanelTitle title="Cases" detail={attach ? 'Open an existing case to attach the selected context.' : undefined} />
      <QueryFeedback pending={query.isPending} error={query.error} retry={() => void query.refetch()} />
      {query.data && !cases.length && <Empty>{writer ? 'Create an investigation to collect evidence and annotations in one case.' : 'No investigations have been created.'}</Empty>}
      <ul className="link-list">{cases.map(item => <li key={item.id}><Link to={'/investigations/' + item.id + attach}>
        <FolderOpen size={18} /><div><strong>{item.title}</strong><span>{formatTime(item.updatedAt)} · Version {item.version}</span></div>
        <Badge value={item.status} /></Link></li>)}</ul>
      {query.hasNextPage && <div className="panel-actions"><button className="button button--small"
        onClick={() => void query.fetchNextPage()} disabled={query.isFetchingNextPage}>Load more cases</button></div>}
    </section>
  </>
}

function ExportPanel({ id }: { id: string }) {
  const { api, workspace } = useWorkbench()
  const path = '/investigations/' + id + '/exports'
  const query = usePaged<CaseExport>(api, workspace.id, path, { poll: 2200 })
  const exportBundle = useMutation({ mutationFn: () => api.call<CaseExport>(path, requestJSON({})), onSuccess: () => void query.refetch() })
  const download = useMutation({ mutationFn: (exportId: string) => api.download('/exports/' + exportId + '/bundle', 'chronos-' + exportId + '.tar') })
  const rows = items(query.data)
  const writer = workspace.role !== 'analyst'
  return <section className="panel content-panel">
    <PanelTitle title="Evidence exports" detail="Portable reports and original artifacts authenticated by an Ed25519 manifest."
      action={writer && <button className="button button--primary" onClick={() => exportBundle.mutate()} disabled={exportBundle.isPending}>
        <Archive size={16} aria-hidden="true" /> {exportBundle.isPending ? 'Queuing export…' : 'Export signed bundle'}</button>} />
    <QueryFeedback pending={query.isPending} error={query.error} retry={() => void query.refetch()} />
    <Failure error={exportBundle.error || download.error} />
    {exportBundle.isSuccess && <Success>Export queued. Status updates automatically.</Success>}
    {query.data && !rows.length && <Empty>No bundles have been exported.</Empty>}
    <ul className="link-list">{rows.map(item => <li className="export-row" key={item.id}>
      <Archive size={18} /><div><strong>{formatTime(item.requestedAt)}</strong>
        <span>Case version {item.caseVersion}{item.size != null ? ' · ' + humanBytes(item.size) : ''}</span>
        {item.error && <span className="warning-text">{item.error}</span>}
      </div><Badge value={item.status} />
      {item.status === 'completed' && writer && <button className="button button--small" onClick={() => download.mutate(item.id)}
        disabled={download.isPending}><Download size={15} aria-hidden="true" />
        {download.isPending && download.variables === item.id ? 'Preparing download…' : 'Download signed bundle'}</button>}
    </li>)}</ul>
    {query.hasNextPage && <div className="panel-actions"><button className="button button--small"
      disabled={query.isFetchingNextPage} onClick={() => void query.fetchNextPage()}>Load more exports</button></div>}
    <details className="disclosure"><summary>Verify a bundle offline</summary>
      <p>Use the public key distributed by your Chronos operator.</p>
      <pre className="json">chronos verify ./investigation.tar --public-key ./trusted-public-key.pem</pre>
    </details>
  </section>
}

export function CaseDetail() {
  const { id = '' } = useParams()
  const [params] = useSearchParams()
  const { api, workspace } = useWorkbench()
  const query = useEndpoint<Investigation>(api, workspace.id, '/investigations/' + id)
  const detail = query.data
  let draft: Draft | undefined = detail
  if (detail && params.size) {
    draft = normalizedDraft(detail)
    const selected = createDraft(workspace.demo, params)
    for (const key of ['resourceIds', 'artifactIds', 'recordIds', 'findingIds'] as const)
      draft[key] = [...new Set([...draft[key], ...selected[key]])]
    const saved = new Set(draft.comparisons.map(item => JSON.stringify(item)))
    draft.comparisons = [...draft.comparisons, ...selected.comparisons.filter(item => !saved.has(JSON.stringify(item)))]
  }
  return <>
    <Heading title={detail?.title ?? 'Investigation'} description={detail ? `Opened ${formatTime(detail.createdAt)}` : undefined}
      actions={<Link to="/investigations" className="button">All investigations</Link>} />
    <QueryFeedback pending={query.isPending} error={query.error} retry={() => void query.refetch()} />
    {detail && draft && workspace.role !== 'analyst' && <CaseEditor key={detail.version + '?' + params.toString()} initial={draft} id={id} version={detail.version} />}
    {detail && workspace.role === 'analyst' && <section className="panel content-panel panel-pad">
      <PanelTitle title="Case details" action={<Badge value={detail.status} />} />
      <p>{detail.description || 'No description'}</p><p>Observation {formatTime(detail.selection.at)} · Revision {detail.selection.revision}</p>
      <ul className="block-list">{detail.notes?.map((note, i) => <li key={i}><strong>{formatTime(note.at)}</strong><span>{note.text}</span></li>)}</ul>
    </section>}
    {detail && <ExportPanel id={id} />}
  </>
}
