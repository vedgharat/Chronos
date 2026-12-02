import { scaleUtc, select, utcFormat, zoom, zoomIdentity, type ZoomTransform } from 'd3'
import { Minus, Plus, ScanLine } from 'lucide-react'
import { useEffect, useMemo, useRef, useState, type KeyboardEvent, type MouseEvent } from 'react'
import type { EvidenceRecord, TimelineActivity } from '../types'
import { formatTime } from '../time'

const baseLanes = [
  { name: 'Configuration', kinds: ['configuration', 'deletion'], color: '--timeline-config' },
  { name: 'Audit activity', kinds: ['audit'], color: '--timeline-audit' },
  { name: 'Recording status', kinds: ['coverage'], color: '--timeline-coverage' },
  { name: 'Unsupported', kinds: ['unsupported'], color: '--muted' },
]
const activityLane = {
  name: 'Workspace activity', kinds: ['rule_evaluation', 'evidence_ingestion', 'investigator_annotation'], color: '--timeline-workspace',
}
const top = 39
const laneHeight = 33

export function TimelineChart({ records, activities, from, to, at, onSelect, onActivity, onTime }: {
  records: EvidenceRecord[]; activities: TimelineActivity[]; from: string; to: string; at: string;
  onSelect: (record: EvidenceRecord) => void; onActivity: (activity: TimelineActivity) => void; onTime: (value: string) => void;
}) {
  const canvas = useRef<HTMLCanvasElement>(null)
  const [width, setWidth] = useState(900)
  const [transform, setTransform] = useState<ZoomTransform>(zoomIdentity)
  const hasActivities = activities.length > 0
  const lanes = useMemo(() => hasActivities ? [...baseLanes, activityLane] : baseLanes, [hasActivities])
  const height = 210 + (hasActivities ? laneHeight : 0)
  const points = useMemo(() => [
    ...records.map(record => ({ kind: record.kind, at: record.observedAt, record, activity: undefined })),
    ...activities.map(activity => ({ kind: activity.category, at: activity.at, record: undefined, activity })),
  ], [records, activities])
  const left = width < 545 ? 115 : 155
  const right = width - 26
  const scale = useMemo(() => scaleUtc().domain([new Date(from), new Date(to)]).range([left, right]), [from, to, left, right])
  const scaleAt = transform.rescaleX(scale)
  const behavior = useMemo(() => zoom<HTMLCanvasElement, unknown>()
    .scaleExtent([1, 80]).extent([[left, top], [right, height - 16]])
    .translateExtent([[left, top], [right, height - 16]])
    .filter(event => event.type !== 'wheel' || event.ctrlKey)
    .on('zoom', ({ transform }: { transform: ZoomTransform }) => setTransform(transform)), [height, left, right])

  useEffect(() => {
    const element = canvas.current
    if (!element) return
    const observer = new ResizeObserver(entries => {
      const current = entries[0].contentRect.width
      if (current > 180) setWidth(Math.round(current))
    })
    observer.observe(element)
    select(element).call(behavior)
    return () => { observer.disconnect(); select(element).on('.zoom', null) }
  }, [behavior])

  useEffect(() => {
    const element = canvas.current
    const context = element?.getContext('2d')
    if (!element || !context) return
    const pixelRatio = window.devicePixelRatio || 1
    element.width = Math.round(width * pixelRatio)
    element.height = Math.round(height * pixelRatio)
    context.scale(pixelRatio, pixelRatio)
    const colors = getComputedStyle(element)
    const color = (name: string) => colors.getPropertyValue(name).trim()
    const format = utcFormat(+scaleAt.domain()[1] - +scaleAt.domain()[0] > 86400000 ? '%b %d %H:%M' : '%H:%M')
    context.font = '11px "IBM Plex Mono", monospace'
    context.textBaseline = 'middle'
    context.lineWidth = 1
    context.strokeStyle = color('--line')
    context.fillStyle = color('--subtle')
    context.textAlign = 'center'
    for (const tick of scaleAt.ticks(width < 570 ? 4 : 7)) {
      const x = Math.round(scaleAt(tick)) + 0.5
      if (x < left || x > right) continue
      context.beginPath()
      context.moveTo(x, top - 8)
      context.lineTo(x, height - 27)
      context.stroke()
      context.fillText(format(tick), x, 15)
    }
    context.textAlign = 'left'
    for (const [index, lane] of lanes.entries()) {
      const y = top + index * laneHeight
      context.fillStyle = color(lane.color)
      context.fillRect(12, y + 13, 4, 4)
      context.fillStyle = color('--muted')
      context.fillText(lane.name, 23, y + 15)
      context.beginPath()
      context.moveTo(0, y + laneHeight + 0.5)
      context.lineTo(right, y + laneHeight + 0.5)
      context.stroke()
    }
    const markers = new Map<string, { x: number; lane: number; count: number }>()
    for (const event of points) {
      const lane = lanes.findIndex(candidate => candidate.kinds.includes(event.kind))
      const x = scaleAt(new Date(event.at))
      if (lane < 0 || x < left || x > right || !Number.isFinite(x)) continue
      const key = `${Math.floor(x / 7)}:${lane}`
      const previous = markers.get(key)
      if (previous) previous.count++
      else markers.set(key, { x, lane, count: 1 })
    }
    for (const mark of markers.values()) {
      const y = top + mark.lane * laneHeight + 16
      context.fillStyle = color(lanes[mark.lane].color)
      context.beginPath()
      context.arc(mark.x, y, Math.min(7, 3.6 + Math.log2(mark.count)), 0, 2 * Math.PI)
      context.fill()
      if (mark.count > 1) {
        context.fillStyle = color('--text')
        context.fillText(String(mark.count), mark.x + 8, y)
      }
    }
    const marker = scaleAt(new Date(at))
    if (marker >= left && marker <= right) {
      context.strokeStyle = color('--accent')
      context.fillStyle = color('--accent')
      context.beginPath()
      context.moveTo(marker, 29)
      context.lineTo(marker, height - 24)
      context.stroke()
      context.beginPath()
      context.moveTo(marker - 5.5, 27)
      context.lineTo(marker + 5.5, 27)
      context.lineTo(marker, 34)
      context.closePath()
      context.fill()
    }
  }, [scaleAt, at, height, lanes, left, points, right, width])

  function selectPosition(event: MouseEvent<HTMLCanvasElement>) {
    const box = event.currentTarget.getBoundingClientRect()
    const x = event.clientX - box.left
    const lane = Math.floor((event.clientY - box.top - top) / laneHeight)
    if (x < left || x > right) return
    let closest: typeof points[number] | undefined
    let distance = 10
    const laneInfo = lanes[lane]
    if (laneInfo) {
      for (const event of points) {
        if (!laneInfo.kinds.includes(event.kind)) continue
        const delta = Math.abs(scaleAt(new Date(event.at)) - x)
        if (delta < distance) { distance = delta; closest = event }
      }
    }
    if (closest?.record) onSelect(closest.record)
    else if (closest?.activity) onActivity(closest.activity)
    else onTime(scaleAt.invert(x).toISOString())
  }

  function nudge(event: KeyboardEvent<HTMLCanvasElement>) {
    if (!['ArrowLeft', 'ArrowRight'].includes(event.key)) return
    event.preventDefault()
    const sign = event.key === 'ArrowLeft' ? -1 : 1
    const [start, end] = scaleAt.domain().map(date => +date)
    const next = Math.min(end, Math.max(start, Date.parse(at) + sign * (end - start) / 20))
    onTime(new Date(next).toISOString())
  }

  function resize(factor?: number) {
    if (!canvas.current) return
    if (factor) select(canvas.current).call(behavior.scaleBy, factor)
    else select(canvas.current).call(behavior.transform, zoomIdentity)
  }

  return <>
    <div className="chart-controls">
      <span>{records.length} loaded source {records.length === 1 ? 'record' : 'records'}{hasActivities && ' · ' + activities.length + ' workspace activities'}</span>
      <div className="actions">
        <button className="icon-button" type="button" aria-label="Zoom out timeline" title="Zoom out timeline" onClick={() => resize(1 / 1.6)}><Minus size={15} /></button>
        <button className="icon-button" type="button" aria-label="Zoom in timeline" title="Zoom in timeline" onClick={() => resize(1.6)}><Plus size={15} /></button>
        <button className="icon-button" type="button" aria-label="Reset timeline view" title="Reset timeline view" onClick={() => resize()}><ScanLine size={15} /></button>
      </div>
    </div>
    <canvas className="timeline-chart" style={{ height }} ref={canvas} tabIndex={0} onClick={selectPosition} onKeyDown={nudge}
      aria-label={`Historical timeline. Selected ${formatTime(at)}. Use the arrow keys to move the observation time.`}>
      Configuration, audit, recording and unsupported evidence appear in the activity table.
    </canvas>
  </>
}
