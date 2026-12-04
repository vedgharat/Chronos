import { scaleUtc, select, utcFormat, zoom, zoomIdentity, type ZoomTransform } from 'd3'
import { Minus, Plus, ScanLine } from 'lucide-react'
import { useEffect, useMemo, useRef, useState, type KeyboardEvent, type MouseEvent } from 'react'
import { useWorkbench } from '../context'
import type { EvidenceRecord, TimelineActivity } from '../types'
import { formatClock, formatTime } from '../time'

type MarkerShape = 'circle' | 'diamond' | 'tick'
const lanes: { name: string; short: string; kinds: string[]; color: string; shape: MarkerShape }[] = [
  { name: 'Configuration', short: 'Config', kinds: ['configuration', 'deletion'], color: '--timeline-config', shape: 'circle' },
  { name: 'Audit activity', short: 'Audit', kinds: ['audit'], color: '--timeline-audit', shape: 'diamond' },
  { name: 'Recording status', short: 'Recording', kinds: ['coverage'], color: '--timeline-coverage', shape: 'circle' },
  { name: 'Unsupported', short: 'Unsupported', kinds: ['unsupported'], color: '--muted', shape: 'circle' },
  { name: 'Workspace activity', short: 'Workspace', kinds: ['rule_evaluation', 'evidence_ingestion', 'investigator_annotation'], color: '--timeline-workspace', shape: 'tick' },
]
const top = 47
const laneHeight = 30
const chartBottom = top + lanes.length * laneHeight
const height = chartBottom + 9

function drawMarker(context: CanvasRenderingContext2D, x: number, y: number, size: number, shape: MarkerShape) {
  context.beginPath()
  if (shape === 'diamond') {
    context.moveTo(x, y - size)
    context.lineTo(x + size, y)
    context.lineTo(x, y + size)
    context.lineTo(x - size, y)
    context.closePath()
  } else if (shape === 'tick') {
    context.rect(x - 1.5, y - size, 3, size * 2)
  } else {
    context.arc(x, y, size, 0, Math.PI * 2)
  }
  context.fill()
}

export function TimelineChart({ records, activities, from, to, at, pending, onSelect, onActivity, onTime }: {
  records: EvidenceRecord[]; activities: TimelineActivity[]; from: string; to: string; at: string;
  pending: boolean;
  onSelect: (record: EvidenceRecord) => void; onActivity: (activity: TimelineActivity) => void; onTime: (value: string) => void;
}) {
  const canvas = useRef<HTMLCanvasElement>(null)
  const { theme } = useWorkbench()
  const [width, setWidth] = useState(900)
  const [transform, setTransform] = useState<ZoomTransform>(zoomIdentity)
  const points = useMemo(() => [
    ...records.map(record => ({ kind: record.kind, at: record.observedAt, record, activity: undefined })),
    ...activities.map(activity => ({ kind: activity.category, at: activity.at, record: undefined, activity })),
  ], [records, activities])
  const compact = width < 480
  const left = compact ? 95 : 137
  const right = width - (compact ? 14 : 30)
  const scale = useMemo(() => scaleUtc().domain([new Date(from), new Date(to)]).range([left, right]), [from, to, left, right])
  const scaleAt = useMemo(() => transform.rescaleX(scale), [transform, scale])
  const behavior = useMemo(() => zoom<HTMLCanvasElement, unknown>()
    .scaleExtent([1, 80]).extent([[left, top], [right, chartBottom]])
    .translateExtent([[left, top], [right, chartBottom]])
    .filter(event => event.type !== 'wheel' || event.ctrlKey)
    .on('zoom', ({ transform }: { transform: ZoomTransform }) => setTransform(transform)), [left, right])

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
    const marker = scaleAt(new Date(at))
    const markerVisible = marker >= left && marker <= right
    context.fillStyle = color('--surface-raised')
    context.fillRect(0, top, left, chartBottom - top)
    context.font = '11px "IBM Plex Mono", monospace'
    context.textBaseline = 'middle'
    context.lineWidth = 1
    context.strokeStyle = color('--chart-line')
    context.fillStyle = color('--subtle')
    context.textAlign = 'center'
    let previousLabelEdge = left - 16
    for (const tick of scaleAt.ticks(compact ? 3 : 8)) {
      const x = Math.round(scaleAt(tick)) + 0.5
      if (x < left || x > right) continue
      context.beginPath()
      context.moveTo(x, top - 8)
      context.lineTo(x, chartBottom)
      context.stroke()
      const time = format(tick)
      const half = context.measureText(time).width / 2
      if (x + half < width && x - half > previousLabelEdge && (!markerVisible || Math.abs(x - marker) > half + 4)) {
        context.fillText(time, x, 32)
        previousLabelEdge = x + half + 8
      }
    }
    context.beginPath()
    context.moveTo(left + 0.5, top - 8)
    context.lineTo(left + 0.5, chartBottom)
    context.stroke()
    context.textAlign = 'left'
    context.font = compact ? '600 11px "Geist Variable", sans-serif' : '600 12px "Geist Variable", sans-serif'
    for (const [index, lane] of lanes.entries()) {
      const y = top + index * laneHeight
      context.fillStyle = color(lane.color)
      drawMarker(context, 8, y + 15, 3.4, lane.shape)
      context.fillStyle = color('--text')
      context.fillText(compact ? lane.short : lane.name, 19, y + 15)
      context.beginPath()
      context.moveTo(0, y + laneHeight + 0.5)
      context.lineTo(right, y + laneHeight + 0.5)
      context.stroke()
    }
    context.font = '11px "IBM Plex Mono", monospace'
    const markers = new Map<string, { x: number; lane: number; count: number }>()
    for (const event of points) {
      const lane = lanes.findIndex(candidate => candidate.kinds.includes(event.kind))
      const x = scaleAt(new Date(event.at))
      if (lane < 0 || x < left || x > right || !Number.isFinite(x)) continue
      const key = `${Math.floor(x / 9)}:${lane}`
      const previous = markers.get(key)
      if (previous) previous.count++
      else markers.set(key, { x, lane, count: 1 })
    }
    const orderedMarks = Array.from(markers.values()).sort((a, b) => a.lane - b.lane || a.x - b.x)
    for (const [index, mark] of orderedMarks.entries()) {
      const y = top + mark.lane * laneHeight + 16
      const lane = lanes[mark.lane]
      context.fillStyle = color(lane.color)
      drawMarker(context, mark.x, y, Math.min(6.6, 3.8 + Math.log2(mark.count)), lane.shape)
      const next = orderedMarks[index + 1]
      const labelEnd = next?.lane === mark.lane ? next.x - 8 : right
      const count = String(mark.count)
      if (mark.count > 1 && mark.x + 8 + context.measureText(count).width < labelEnd) {
        context.fillStyle = color('--text')
        context.fillText(count, mark.x + 8, y)
      }
    }
    if (markerVisible) {
      context.strokeStyle = color('--accent')
      context.lineWidth = 1.5
      context.beginPath()
      context.moveTo(marker, 23)
      context.lineTo(marker, chartBottom)
      context.stroke()
      context.fillStyle = color('--accent')
      context.beginPath()
      context.moveTo(marker - 4, 43)
      context.lineTo(marker + 4, 43)
      context.lineTo(marker, top + 1)
      context.closePath()
      context.fill()
      const time = formatClock(at)
      const half = context.measureText(time).width / 2 + 7
      const center = Math.min(width - half - 1, Math.max(left - 6 + half, marker))
      context.fillStyle = color('--primary')
      context.beginPath()
      context.roundRect(center - half, 2, half * 2, 19, 4)
      context.fill()
      context.fillStyle = color('--accent-ink')
      context.textAlign = 'center'
      context.fillText(time, center, 12)
    }
  }, [scaleAt, at, compact, left, points, right, width, theme])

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
      <span>{pending ? 'Loading source records…' : `${records.length} source ${records.length === 1 ? 'record' : 'records'} loaded`}
        {!pending && activities.length > 0 && ` · ${activities.length} workspace ${activities.length === 1 ? 'activity' : 'activities'}`}</span>
      <div className="actions">
        <button className="icon-button" type="button" aria-label="Zoom out timeline" title="Zoom out timeline" disabled={transform.k <= 1}
          onClick={() => resize(1 / 1.6)}><Minus size={15} aria-hidden="true" /></button>
        <button className="icon-button" type="button" aria-label="Zoom in timeline" title="Zoom in timeline" disabled={transform.k >= 80}
          onClick={() => resize(1.6)}><Plus size={15} aria-hidden="true" /></button>
        <button className="icon-button" type="button" aria-label="Reset timeline view" title="Reset timeline view" disabled={transform.k === 1 && transform.x === 0}
          onClick={() => resize()}><ScanLine size={15} aria-hidden="true" /></button>
      </div>
    </div>
    <div className="chart-frame">
      <canvas className="timeline-chart" style={{ height }} ref={canvas} tabIndex={0} onClick={selectPosition} onKeyDown={nudge}
        aria-label={`Historical timeline. Selected ${formatTime(at)}. Use the arrow keys to move the observation time.`}>
        Configuration, audit, recording, and unsupported evidence appear in the activity records table.
      </canvas>
    </div>
  </>
}
