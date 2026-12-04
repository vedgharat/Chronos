import { ChevronDown, SlidersHorizontal } from 'lucide-react'
import type { ReactNode } from 'react'
import { useEndpoint } from '../api'
import { useWorkbench } from '../context'
import { formatTime } from '../time'
import type { Account, Page, Revision, Scope, Selection } from '../types'
import { UTCInput } from './ui'

export function KnowledgeField({ value, onChange }: { value: Selection; onChange: (value: Selection) => void }) {
  const { api, workspace } = useWorkbench()
  const revisions = useEndpoint<Page<Revision>>(api, workspace.id, '/revisions?limit=100')
  const listed = revisions.data?.items ?? []
  const current = value.revision !== undefined ? String(value.revision) : value.knownAt ? 'time' : 'latest'
  return <>
    <label className="field"><span>Knowledge</span>
      <select aria-label="Knowledge revision" value={current} onChange={event => {
        const next = event.target.value
        onChange({ ...value, knownAt: next === 'time' ? value.knownAt ?? new Date().toISOString() : undefined,
          revision: next === 'latest' || next === 'time' ? undefined : Number(next) })
      }}>
        <option value="latest">Latest knowledge</option>
        <option value="time">Known by UTC time</option>
        <option value="0">Revision 0 · no imports</option>
        {value.revision !== undefined && value.revision !== 0 && !listed.some(item => item.revision === value.revision) &&
          <option value={value.revision}>Revision {value.revision}</option>}
        {listed.map(item => <option key={item.revision} value={item.revision}>Revision {item.revision} · {formatTime(item.ingestedAt)}</option>)}
      </select>
    </label>
    {current === 'time' && <UTCInput name="Known by (UTC)" value={value.knownAt}
      onChange={knownAt => { if (knownAt) onChange({ ...value, revision: undefined, knownAt }) }} />}
  </>
}

export function FilterDisclosure({ title = 'Filters', detail, children }: { title?: string; detail?: ReactNode; children: ReactNode }) {
  return <details className="filters">
    <summary><SlidersHorizontal size={16} aria-hidden="true" /><strong>{title}</strong>
      {detail && <span>{detail}</span>}<ChevronDown size={15} aria-hidden="true" className="disclosure-chevron" />
    </summary>
    <div className="filters__body">{children}</div>
  </details>
}

export function ScopeFields({ value, onChange, includeType }: {
  value?: Scope; onChange: (value: Scope) => void; includeType?: boolean
}) {
  const { api, workspace } = useWorkbench()
  const accounts = useEndpoint<Page<Account>>(api, workspace.id, '/accounts')
  const entries = accounts.data?.items ?? []
  const accountChoices = [...new Set(entries.map(item => item.account))].sort()
  const regionChoices = [...new Set(entries.filter(item => !value?.account || item.account === value.account).map(item => item.region))].sort()
  function choices(values: string[], active?: string) {
    return [...new Set(active ? [...values, active] : values)].map(choice => <option key={choice}>{choice}</option>)
  }
  return <>
    <label className="field"><span>Account</span>
      <select value={value?.account ?? ''} onChange={event => onChange({ ...value, account: event.target.value || undefined, region: undefined })}>
        <option value="">All accounts</option>{choices(accountChoices, value?.account)}
      </select></label>
    <label className="field"><span>Region</span>
      <select value={value?.region ?? ''} onChange={event => onChange({ ...value, region: event.target.value || undefined })}>
        <option value="">All regions</option>{choices(regionChoices, value?.region)}
      </select></label>
    {includeType && <label className="field"><span>Resource type</span><select value={value?.type ?? ''}
      onChange={event => onChange({ ...value, type: event.target.value || undefined })}>
      <option value="">All types</option>
      {['EC2::Instance', 'EC2::SecurityGroup', 'EC2::VPC', 'EC2::Subnet', 'S3::Bucket', 'IAM::Role', 'IAM::User', 'IAM::Policy', 'RDS::DBInstance', 'CloudTrail::Trail']
        .map(type => <option value={'AWS::' + type} key={type}>{type.replace('::', ' / ')}</option>)}
    </select></label>}
  </>
}
