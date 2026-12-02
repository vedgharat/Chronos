export const timeLabels = new Intl.DateTimeFormat('en-GB', {
  day: '2-digit', month: 'short', year: 'numeric',
  hour: '2-digit', minute: '2-digit', second: '2-digit',
  hourCycle: 'h23', timeZone: 'UTC',
})
const clockLabels = new Intl.DateTimeFormat('en-GB', {
  hour: '2-digit', minute: '2-digit', second: '2-digit',
  hourCycle: 'h23', timeZone: 'UTC',
})

export function formatTime(value?: string): string {
  return value && Number.isFinite(Date.parse(value)) ? timeLabels.format(new Date(value)) + ' UTC' : 'Unknown'
}
export function formatClock(value?: string): string {
  return value && Number.isFinite(Date.parse(value)) ? clockLabels.format(new Date(value)) : 'Unknown'
}
export function toUtcInput(iso: string): string {
  const date = new Date(iso)
  return Number.isFinite(+date) ? date.toISOString().slice(0, 19) : ''
}
export function fromUtcInput(value: string): string | undefined {
  if (!value) return undefined
  const date = new Date(value + 'Z')
  return Number.isFinite(+date) ? date.toISOString() : undefined
}

export function defaultTimes(demo: boolean) {
  if (demo) return {
    from: '2026-01-15T08:30:00Z', to: '2026-01-15T13:30:00Z',
    at: '2026-01-15T11:00:00Z', before: '2026-01-15T09:00:00Z',
  }
  const now = new Date()
  const from = new Date(+now - 6 * 60 * 60 * 1000).toISOString()
  return { from, to: now.toISOString(), at: now.toISOString(), before: from }
}
