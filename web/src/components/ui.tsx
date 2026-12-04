import { AlertCircle, ArrowUpRight, CircleCheck, Inbox, LoaderCircle, Vault } from 'lucide-react'
import type { ReactNode } from 'react'
import { Link } from 'react-router-dom'
import { formatEvidenceJSON } from '../evidence-json'
import type { Ref } from '../types'
import { fromUtcInput, toUtcInput } from '../time'

export function Heading({ title, description, actions }: { title: string; description?: string; actions?: ReactNode }) {
  return <div className="page-heading">
    <div><h1>{title}</h1>{description && <p>{description}</p>}</div>
    {actions && <div className="actions">{actions}</div>}
  </div>
}

export function PanelTitle({ title, detail, action }: { title: string; detail?: ReactNode; action?: ReactNode }) {
  return <div className="panel-title">
    <div><h2>{title}</h2>{detail && <p>{detail}</p>}</div>
    {action && <div className="actions">{action}</div>}
  </div>
}

const toneByStatus: Record<string, string> = {
  success: 'good', succeeded: 'good', verified: 'good', pass: 'good', completed: 'good', present: 'good', recording: 'good', ready: 'good',
  fail: 'danger', failed: 'danger', rejected: 'danger', high: 'danger', conflicting: 'danger',
  unknown: 'warn', resource_not_recorded: 'warn', last_known: 'warn', medium: 'warn', stopped: 'warn', gap: 'warn', unverified: 'warn', incomplete: 'warn',
  configuration: 'info', deletion: 'danger', audit: 'audit', coverage: 'purple', observed: 'info',
}
export function label(value: string) {
  return value.replaceAll('_', ' ').replace(/^./, char => char.toUpperCase())
}
export function Badge({ value, tone }: { value: string; tone?: string }) {
  return <span className={`badge badge--${tone || toneByStatus[value.toLowerCase()] || 'neutral'}`}>
    <span aria-hidden="true" />{label(value)}
  </span>
}

export function Loading({ text = 'Loading…' }: { text?: string }) {
  return <div className="message message--loading" role="status"><LoaderCircle size={16} className="spin" aria-hidden="true" />{text}</div>
}
export function Empty({ children }: { children: ReactNode }) {
  return <div className="message message--empty"><Inbox size={18} aria-hidden="true" /><div>{children}</div></div>
}
export function Success({ children }: { children: ReactNode }) {
  return <div className="message message--success" role="status"><CircleCheck size={16} aria-hidden="true" /><span>{children}</span></div>
}
export function Failure({ error, retry }: { error: unknown; retry?: () => void }) {
  if (!error) return null
  return <div className="message message--error" role="alert">
    <AlertCircle size={16} aria-hidden="true" /><span>{error instanceof Error ? error.message : 'The request failed.'}</span>
    {retry && <button className="button button--small" type="button" onClick={retry}>Retry</button>}
  </div>
}
export function JsonView({ value }: { value: unknown }) {
  return value === undefined ? <p className="muted">Unknown</p> : <pre className="json">{formatEvidenceJSON(value)}</pre>
}
export function EvidenceLinks({ evidence }: { evidence?: Ref[] | null }) {
  const unique = [...new Map(evidence?.map(ref => [JSON.stringify([ref.artifactId, ref.locator]), ref])).values()]
  return unique.length ? <ul className="evidence-links">{unique.map(ref =>
    <li key={`${ref.artifactId}:${ref.locator}`}><Link to={'/evidence/' + encodeURIComponent(ref.artifactId)}>
      <Vault size={14} aria-hidden="true" /><span>{ref.locator || ref.artifactId}</span><ArrowUpRight size={13} aria-hidden="true" />
    </Link></li>,
  )}</ul> : <span className="muted">No eligible evidence</span>
}

export function UTCInput({ name, caption = name, value, onChange }: {
  name: string; caption?: string; value?: string; onChange: (value?: string) => void
}) {
  return <label className="field"><span>{caption}</span><input aria-label={name} type="datetime-local" step="1"
    value={value ? toUtcInput(value) : ''} onChange={event => onChange(fromUtcInput(event.currentTarget.value))} /></label>
}
export function QueryFeedback({ pending, error, retry, text }: { pending: boolean; error: unknown; retry?: () => void; text?: string }) {
  return pending ? <Loading text={text} /> : <Failure error={error} retry={retry} />
}

export function revealInspector(element: HTMLElement | null) {
  if (!element) return
  const bounds = element.getBoundingClientRect()
  if (bounds.top >= 64 && bounds.top < window.innerHeight - 140) return
  element.focus({ preventScroll: true })
  element.scrollIntoView({ block: 'start' })
}
export function humanBytes(bytes: number) {
  const units = ['B', 'KiB', 'MiB', 'GiB']
  let magnitude = 0
  while (bytes >= 1024 && magnitude < units.length - 1) { bytes /= 1024; magnitude++ }
  return `${new Intl.NumberFormat(undefined, { maximumFractionDigits: 1 }).format(bytes)} ${units[magnitude]}`
}
