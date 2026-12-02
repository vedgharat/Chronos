export interface Workspace {
  id: string
  name: string
  role: string
  demo: boolean
}
export interface Identity {
  id: string
  name: string
  csrf: string
  workspaces: Workspace[]
}
export interface Page<T> {
  items: T[]
  nextCursor?: string
  revision?: number
  activities?: TimelineActivity[]
  activitiesTruncated?: boolean
}
export interface Scope { account?: string; region?: string; type?: string }
export interface Selection {
  at: string
  revision?: number
  knownAt?: string
  scope?: Scope
}
export interface Revision {
  revision: number
  ingestedAt: string
  knownBy?: string
}
export interface Account { account: string; region: string }
export interface ResourceKey {
  provider: string
  account: string
  region: string
  type: string
  id: string
}
export interface Ref { artifactId: string; locator: string }
export interface Relation { target: ResourceKey; type: string }
export interface ResourceState {
  id?: string
  key: ResourceKey
  status: string
  provenance: string
  name?: string
  lifecycle?: string
  observedAt?: string
  until?: string
  previousAt?: string
  frequency?: string
  configuration?: unknown
  supplementary?: unknown
  relationships: Relation[] | null
  evidence: Ref[] | null
  conflicts?: string[]
  unknown?: string[]
}
export interface CoverageState {
  account: string
  region: string
  status: string
  observedAt: string
  resource?: ResourceKey
  frequency?: string
  gapAt?: string
  gapUntil?: string
  evidence: Ref
  gapEvidence?: Ref[]
}
export interface Snapshot {
  at: string
  revision: number
  resources: ResourceState[]
  coverage: CoverageState[]
  nextCursor?: string
}
export interface EvidenceRecord {
  id: string
  provider: string
  source: string
  sourceId: string
  account: string
  region: string
  kind: string
  operation: string
  observedAt: string
  ingestedAt: string
  revision: number
  outcome: string
  actor?: string
  requestId?: string
  sharedEventId?: string
  resources?: ResourceKey[]
  configuration?: unknown
  relationships?: Relation[] | null
  attributes?: unknown
  status?: string
  frequency?: string
  evidence: Ref
  schemaVersion: string
  adapterVersion: string
  identityConflict?: boolean
}
export interface GraphNode {
  id: string
  key: ResourceKey
  name: string
  status: string
  provenance: string
  evidence: Ref[] | null
}
export interface GraphEdge {
  id: string
  source: string
  target: string
  type: string
  from: string
  until?: string
  revision: number
  provenance: string
  uncertainty?: string
  evidence: Ref[] | null
}
export interface Graph {
  at: string
  revision: number
  nodes: GraphNode[]
  edges: GraphEdge[]
  truncated: boolean
}
export interface Summary {
  encountered: number
  accepted: number
  duplicate: number
  conflicting: number
  unsupported: number
  rejected: number
  projection: string
}
export interface Artifact {
  id: string
  workspace: string
  locator: string
  sha256: string
  size: number
  encoding: string
  submittedAt: string
  source: string
  integrity: string
  status: string
  jobId?: number
  revision?: number
  summary?: Summary
  error?: string
}
export interface Occurrence {
  locator: string
  recordId?: string
  disposition: string
  reason?: string
}
export interface Finding {
  id: string
  ruleId: string
  version: number
  name: string
  description: string
  severity: string
  outcome: string
  detail: string
  resource: ResourceKey
  resourceId: string
  provenance: string
  evidence: Ref[] | null
  requiredAttributes: string[]
  documentation: string
  remediation: string
  evaluation?: 'recorded' | 'reevaluated'
}
export interface ComparisonRequest { before: Selection; after: Selection }
export interface Note { at: string; text: string }
export interface Draft {
  title: string
  status: string
  description: string
  selection: Selection
  from?: string
  resourceIds: string[]
  artifactIds: string[]
  recordIds: string[]
  findingIds: string[]
  notes: Note[]
  comparisons: ComparisonRequest[]
}
export interface Investigation extends Draft {
  id: string
  version: number
  createdAt: string
  updatedAt: string
}
export interface CaseExport {
  id: string
  caseId: string
  caseVersion: number
  status: string
  requestedAt: string
  jobId?: number
  sha256?: string
  size?: number
  error?: string
}
export interface Correlation {
  category: string
  event: EvidenceRecord
  resource: ResourceKey
  evidence: Ref[]
  reasons: { code: string; description: string }[]
}
export interface ChangedValue { present: boolean; value?: unknown }
export interface ChangedField { path: string; before: ChangedValue; after: ChangedValue }
export interface ResourceChange {
  key: ResourceKey
  resourceId: string
  kind: string
  basis: string
  before?: ResourceState
  after?: ResourceState
  lifecycleChanged: boolean
  evidenceQualityChanged: boolean
  configuration?: ChangedField[]
  supplementary?: ChangedField[]
  relationships?: { kind: string; relationship: Relation }[]
  findings?: { ruleId: string; version: number; kind: string; before?: string; after?: string; evidence?: Ref[] }[]
  truncated?: boolean
}
export interface Comparison {
  before: { at: string; revision: number }
  after: { at: string; revision: number }
  knowledgeChanged: boolean
  coverageChanged: boolean
  changes: ResourceChange[]
}

export interface TimelineActivity {
  id: string
  category: 'rule_evaluation' | 'evidence_ingestion' | 'investigator_annotation'
  at: string
  recordedAt: string
  label: string
  detail?: string
  actor?: string
  artifactId?: string
  resourceId?: string
  investigationId?: string
  revision?: number
  finding?: Finding
}
