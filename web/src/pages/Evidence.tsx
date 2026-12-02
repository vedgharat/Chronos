import { Download, FileCheck, FileUp, FolderPlus, ShieldCheck, Upload } from 'lucide-react'
import { useState } from 'react'
import { Link, useParams } from 'react-router-dom'
import { useMutation, useQueryClient } from '@tanstack/react-query'
import type { ColumnDef } from '@tanstack/react-table'
import { items, parameters, requestJSON, useEndpoint, usePaged } from '../api'
import { useWorkbench } from '../context'
import { DataTable } from '../components/DataTable'
import { Badge, Empty, Failure, Heading, PanelTitle, QueryFeedback, humanBytes } from '../components/ui'
import { defaultTimes, formatTime } from '../time'
import type { Artifact, Occurrence } from '../types'

function artifactColumns(imports: boolean, select: (artifact: Artifact) => void): ColumnDef<Artifact>[] {
  return [
    { accessorKey: 'locator', header: 'Original locator', cell: ({ row }) => imports
      ? <button className="text-button" onClick={() => select(row.original)}>{row.original.locator}</button>
      : <Link className="text-button" to={'/evidence/' + row.original.id}>{row.original.locator}</Link> },
    { accessorKey: 'source', header: 'Source', cell: ({ row }) => <span className="mono">{row.original.source || 'Unknown'}</span> },
    { accessorKey: 'submittedAt', header: 'Imported on', cell: ({ row }) => <span className="mono">{formatTime(row.original.submittedAt)}</span> },
    { id: 'status', header: imports ? 'Processing' : 'Integrity', cell: ({ row }) => <Badge value={imports ? row.original.status : row.original.integrity} /> },
  ]
}

const grid = 'minmax(175px,1.3fr) minmax(105px,.7fr) minmax(185px,1fr) minmax(95px,.5fr)'

function ArtifactStats({ artifact }: { artifact: Artifact }) {
  return <>
    <dl className="facts">
      <div><dt>SHA-256</dt><dd className="mono long">{artifact.sha256}</dd></div>
      <div><dt>Artifact ID</dt><dd className="mono long">{artifact.id}</dd></div>
      <div><dt>Original locator</dt><dd className="long">{artifact.locator}</dd></div>
      <div><dt>Imported on</dt><dd>{formatTime(artifact.submittedAt)}</dd></div>
      <div><dt>Source</dt><dd>{artifact.source || 'Unknown'}</dd></div>
      <div><dt>Encoding and size</dt><dd>{artifact.encoding} · {humanBytes(artifact.size)}</dd></div>
      {artifact.revision !== undefined && <div><dt>Published revision</dt><dd>{artifact.revision}</dd></div>}
      {artifact.jobId !== undefined && <div><dt>Import job</dt><dd className="mono">{artifact.jobId}</dd></div>}
      {artifact.summary && <div><dt>Projection</dt><dd><Badge value={artifact.summary.projection || 'unknown'} /></dd></div>}
    </dl>
    {artifact.error && <Failure error={new Error(artifact.error)} />}
    {artifact.summary && <dl className="summary-counters">
      {(['encountered', 'accepted', 'duplicate', 'conflicting', 'unsupported', 'rejected'] as const).map(name =>
        <div key={name}><dt>{name}</dt><dd>{artifact.summary?.[name]}</dd></div>)}
    </dl>}
  </>
}

function ArtifactView({ id, imports }: { id: string; imports?: boolean }) {
  const { api, workspace } = useWorkbench()
  const client = useQueryClient()
  const refresh = () => { void client.invalidateQueries({ queryKey: ['workspace', workspace.id] }) }
  const query = useEndpoint<Artifact>(api, workspace.id, (imports ? '/imports/' : '/evidence/') + id, { poll: 2500 })
  const records = usePaged<Occurrence>(api, workspace.id, '/evidence/' + id + '/records', { enabled: !!query.data && query.data.status !== 'queued' })
  const verify = useMutation({ mutationFn: () => api.call('/evidence/' + id + '/verify', requestJSON({})), onSuccess: refresh })
  const cancel = useMutation({ mutationFn: () => api.call('/imports/' + id, { method: 'DELETE' }), onSuccess: refresh })
  const download = useMutation({
    mutationFn: (artifact: Artifact) => api.download('/evidence/' + id + '/original', id + '.json' + (artifact.encoding === 'gzip' ? '.gz' : '')),
  })
  const artifact = query.data
  const mayWrite = workspace.role !== 'analyst'
  const occurrences = items(records.data)
  return <section className="panel content-panel">
    <PanelTitle title={imports ? 'Import details' : 'Artifact details'} detail={artifact?.locator}
      action={artifact && <Badge value={imports ? artifact.status : artifact.integrity} />} />
    <QueryFeedback pending={query.isPending} error={query.error} retry={() => void query.refetch()} />
    {artifact && <>
      <ArtifactStats artifact={artifact} />
      {mayWrite && <div className="panel-actions">
        {imports && artifact.status === 'queued' && <button className="button" disabled={cancel.isPending}
          onClick={() => { if (window.confirm('Cancel this queued import?')) cancel.mutate() }}>Cancel import</button>}
        {imports && <Link className="button" to={'/evidence/' + id}><FileCheck size={15} /> Open in evidence vault</Link>}
        {!imports && <><button className="button" disabled={verify.isPending} onClick={() => verify.mutate()}>
          <ShieldCheck size={15} /> Check stored integrity</button>
          <button className="button" disabled={download.isPending} onClick={() => download.mutate(artifact)}>
            <Download size={15} /> Download original</button>
          <Link className="button" to={'/investigations' + parameters({ at: defaultTimes(workspace.demo).at, artifact: id })}>
            <FolderPlus size={15} /> Use in investigation</Link></>}
      </div>}
      <Failure error={verify.error || cancel.error || download.error} />
      {verify.isSuccess && <p className="panel-text muted" role="status">Integrity check queued. Results update here.</p>}
      {artifact.status !== 'queued' && <details className="disclosure" open>
        <summary>Evidence records</summary>
        <QueryFeedback pending={records.isPending} error={records.error} retry={() => void records.refetch()} />
        {records.data && !occurrences.length && <Empty>No normalized records were published.</Empty>}
        {occurrences.length > 0 && <ul className="block-list">{occurrences.map(item => <li key={item.locator}>
          <strong className="mono">{item.locator}</strong><Badge value={item.disposition} />
          {item.reason && <span>{item.reason}</span>}{item.recordId && <span className="mono long">{item.recordId}</span>}
        </li>)}</ul>}
        {records.hasNextPage && <button className="button button--small"
          disabled={records.isFetchingNextPage} onClick={() => void records.fetchNextPage()}>Load more evidence records</button>}
      </details>}
    </>}
  </section>
}

export function EvidencePage() {
  const { id } = useParams()
  const { api, workspace } = useWorkbench()
  const query = usePaged<Artifact>(api, workspace.id, '/evidence?limit=75')
  return <>
    <Heading title="Evidence vault" description="Inspect original evidence, record locations, and integrity status."
      actions={workspace.role !== 'analyst' && <Link className="button" to="/imports"><Upload size={15} /> Import evidence</Link>} />
    <section className="panel content-panel">
      <PanelTitle title="Original artifacts" detail="Content-addressed evidence" />
      <QueryFeedback pending={query.isPending} error={query.error} retry={() => void query.refetch()} />
      {query.data && <DataTable data={items(query.data)} columns={artifactColumns(false, () => undefined)}
        label="Original artifacts" grid={grid} empty="This workspace has no imported evidence." />}
      {query.hasNextPage && <div className="panel-actions"><button className="button button--small"
        disabled={query.isFetchingNextPage} onClick={() => void query.fetchNextPage()}>Load more artifacts</button></div>}
    </section>
    {id && <ArtifactView id={id} key={id} />}
  </>
}

export function ImportsPage() {
  const { api, workspace } = useWorkbench()
  const client = useQueryClient()
  const [selected, setSelected] = useState('')
  const [file, setFile] = useState<File>()
  const [formError, setFormError] = useState<string>()
  const [fileKey, setFileKey] = useState(0)
  const query = usePaged<Artifact>(api, workspace.id, '/imports?limit=75', { poll: 3000 })
  const upload = useMutation({
    mutationFn: (source: File) => api.call<Artifact>('/imports', {
      method: 'POST', body: source, headers: { 'Content-Type': 'application/octet-stream', 'X-Chronos-Locator': source.name },
    }),
    onSuccess: artifact => {
      setSelected(artifact.id)
      setFile(undefined)
      setFileKey(previous => previous + 1)
      void client.invalidateQueries({ queryKey: ['workspace', workspace.id] })
    },
  })
  return <>
    <Heading title="Imports" description="Upload CloudTrail or AWS Config evidence and track normalization and projection." />
    {workspace.role !== 'analyst' && <section className="panel content-panel">
      <PanelTitle title="Upload evidence" detail={workspace.demo ? 'The demo accepts the bundled synthetic fixtures only.' : 'CloudTrail and AWS Config JSON or gzip, up to 32 MiB.'} />
      <form className="upload-form" onSubmit={event => {
        event.preventDefault()
        if (!file) { setFormError('Choose a JSON or gzip evidence file.'); return }
        if (file.size > 32 * 1024 * 1024) { setFormError('The file exceeds 32 MiB.'); return }
        if (!/^[\x20-\x7e]{1,160}$/.test(file.name)) { setFormError('Choose a filename of up to 160 printable ASCII characters.'); return }
        setFormError(undefined)
        upload.mutate(file)
      }}>
        <label className="field"><span>Evidence file</span><input key={fileKey} type="file" accept=".json,.gz,.gzip"
          onChange={event => { setFile(event.target.files?.[0]); setFormError(undefined); upload.reset() }} /></label>
        <button className="button button--primary" disabled={upload.isPending}><FileUp size={16} />
          {upload.isPending ? 'Uploading…' : 'Queue import'}</button>
      </form>
      <Failure error={formError ? new Error(formError) : upload.error} />
      {upload.isSuccess && <p role="status" className="panel-text muted">Import queued.</p>}
    </section>}
    <section className="panel content-panel">
      <PanelTitle title="Import jobs" detail="Select a file to see its record counts and processing status." />
      <QueryFeedback pending={query.isPending} error={query.error} retry={() => void query.refetch()} />
      {query.data && <DataTable data={items(query.data)} columns={artifactColumns(true, item => setSelected(item.id))}
        label="Import jobs" grid={grid} empty="No evidence has been submitted." />}
      {query.hasNextPage && <div className="panel-actions"><button className="button button--small"
        disabled={query.isFetchingNextPage} onClick={() => void query.fetchNextPage()}>Load more imports</button></div>}
    </section>
    {selected && <ArtifactView id={selected} key={selected} imports />}
  </>
}
