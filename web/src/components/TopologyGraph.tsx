import cytoscape, { type Core, type ElementDefinition } from 'cytoscape'
import { Focus, Minus, Plus, Search } from 'lucide-react'
import { useEffect, useMemo, useRef, useState } from 'react'
import type { Graph, GraphNode, ResourceState } from '../types'
import { Badge, Empty, EvidenceLinks } from './ui'
import { formatTime } from '../time'
import { useWorkbench } from '../context'

export function TopologyGraph({ graph, onSelect }: { graph: Graph; onSelect: (id: string) => void }) {
  const { theme } = useWorkbench()
  const element = useRef<HTMLDivElement>(null)
  const instance = useRef<Core>(null)
  const [search, setSearch] = useState('')
  const [edgeId, setEdgeId] = useState('')
  const onNode = useRef(onSelect)
  useEffect(() => { onNode.current = onSelect }, [onSelect])
  const matches = useMemo(() => graph.nodes.filter(node => {
    const term = search.trim().toLowerCase()
    return !term || [node.name, node.key.id, node.key.type].some(value => value.toLowerCase().includes(term))
  }), [graph.nodes, search])
  const edge = graph.edges.find(item => item.id === edgeId)
  const nodes = useMemo(() => new Map(graph.nodes.map(node => [node.id, node])), [graph.nodes])

  useEffect(() => {
    if (!element.current || !graph.nodes.length) return
    const container = element.current
    const colors = getComputedStyle(container)
    const color = (name: string) => colors.getPropertyValue(name).trim()
    const elements: ElementDefinition[] = [
      ...graph.nodes.map(node => ({
        data: { id: node.id, label: node.name || node.key.id, status: node.status, provenance: node.provenance, kind: node.key.type },
      })),
      ...graph.edges.map(edge => ({
        data: { id: edge.id, source: edge.source, target: edge.target, uncertain: Number(Boolean(edge.uncertainty)), type: edge.type },
      })),
    ]
    const graphView = cytoscape({
      container, elements, layout: { name: 'breadthfirst', directed: true, spacingFactor: 1.6, padding: 40 },
      minZoom: 0.1, maxZoom: 3.5, autoungrabify: false, boxSelectionEnabled: false,
      style: [
        { selector: 'node', style: {
          label: 'data(label)', color: color('--text'), 'font-family': 'Geist Variable, sans-serif', 'font-size': 13,
          'background-color': color('--surface-raised'), 'border-color': color('--graph-node'), 'border-width': 2,
          'text-margin-y': 4, 'text-valign': 'bottom', 'text-wrap': 'ellipsis', 'text-max-width': '100px', width: 29, height: 29,
        } },
        { selector: 'node[status = "unknown"], node[status = "deleted"]', style: { 'border-style': 'dashed', 'border-color': color('--warn') } },
        { selector: 'node[provenance = "conflicting"]', style: { 'border-color': color('--danger') } },
        { selector: 'node:selected', style: { 'background-color': color('--accent'), 'border-color': color('--accent') } },
        { selector: 'edge', style: { 'line-color': color('--graph-edge'), 'target-arrow-shape': 'triangle',
          'target-arrow-color': color('--graph-edge'), width: 1.2, 'curve-style': 'bezier' } },
        { selector: 'edge[uncertain = 1]', style: { 'line-style': 'dashed' } },
        { selector: 'edge:selected', style: { 'line-color': color('--accent'), 'target-arrow-color': color('--accent') } },
        { selector: '.unmatched', style: { opacity: 0.22 } },
      ],
    })
    graphView.on('tap', 'node', event => onNode.current(event.target.id()))
    graphView.on('tap', 'edge', event => setEdgeId(event.target.id()))
    const observer = new ResizeObserver(() => { graphView.resize() })
    observer.observe(container)
    instance.current = graphView
    return () => { observer.disconnect(); graphView.destroy(); instance.current = null }
  }, [graph, theme])

  useEffect(() => {
    const current = instance.current
    if (!current) return
    const found = new Set(matches.map(item => item.id))
    current.nodes().forEach(node => { node.toggleClass('unmatched', !found.has(node.id())) })
  }, [matches, theme])

  function zoomBy(factor: number) {
    const current = instance.current
    if (!current) return
    current.zoom({ level: current.zoom() * factor, renderedPosition: { x: current.width() / 2, y: current.height() / 2 } })
  }

  if (!graph.nodes.length) return <Empty>No topology is supported at this selection.</Empty>
  return <div className="graph-section">
    <div className="graph-tools">
      <label className="searchbox"><Search size={15} aria-hidden="true" /><input type="search" aria-label="Search graph nodes" placeholder="Find a resource" value={search}
        onChange={event => setSearch(event.currentTarget.value)} /></label>
      <div className="actions">
        <button className="icon-button" aria-label="Zoom out graph" title="Zoom out graph" onClick={() => zoomBy(0.75)}><Minus size={15} /></button>
        <button className="icon-button" aria-label="Zoom in graph" title="Zoom in graph" onClick={() => zoomBy(1.33)}><Plus size={15} /></button>
        <button className="icon-button" aria-label="Fit graph" title="Fit graph" onClick={() => instance.current?.fit(undefined, 34)}><Focus size={15} /></button>
      </div>
    </div>
    <div className="graph" ref={element} role="img" aria-label="Evidence-backed cloud infrastructure graph" />
    <div className="graph-footer"><span>{graph.nodes.length} resources · {graph.edges.length} relationships</span>
      {graph.truncated && <Badge value="Display limit reached" tone="warn" />}<span>Dashed relationships carry uncertainty</span></div>
    {search.trim() && <div className="chip-list">{matches.length ? matches.map(node => <button key={node.id} className="button button--small"
      onClick={() => onSelect(node.id)}>{node.name || node.key.id}</button>) : <span className="muted">No matching resources.</span>}</div>}
    {graph.edges.length > 0 && <details className="disclosure">
      <summary>Browse relationships</summary>
      <div className="chip-list">{graph.edges.map(item => <button className="button button--small" key={item.id} onClick={() => setEdgeId(item.id)}>
        {displayNode(nodes.get(item.source))} → {displayNode(nodes.get(item.target))}
      </button>)}</div>
    </details>}
    {edge && <div className="relationship" aria-live="polite">
      <Badge value={edge.provenance} /><h3>{edge.type}</h3>
      <p>{displayNode(nodes.get(edge.source))} → {displayNode(nodes.get(edge.target))}</p>
      <p className="muted">{formatTime(edge.from)} · Revision {edge.revision}</p>
      {edge.uncertainty && <p className="warning-text">{edge.uncertainty}</p>}
      <EvidenceLinks evidence={edge.evidence} />
    </div>}
  </div>
}

function displayNode(node?: GraphNode) { return node?.name || node?.key.id || 'Unknown' }

export function nodeReference(graph?: Graph, id?: string): ResourceState | undefined {
  const node = graph?.nodes.find(item => item.id === id && item.provenance === 'reference')
  return node && {
    id: node.id, key: node.key, name: node.name, status: node.status, provenance: node.provenance,
    relationships: null, evidence: node.evidence,
    unknown: ['A relationship refers to this resource. The selected evidence contains no eligible configuration capture for it.'],
  }
}
