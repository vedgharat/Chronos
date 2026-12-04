import { tableFeatures, useTable, type ColumnDef, type RowData } from '@tanstack/react-table'
import { useVirtualizer } from '@tanstack/react-virtual'
import { useEffect, useId, useRef, useState, type CSSProperties } from 'react'
import { Empty } from './ui'

const features = tableFeatures({})
const headerHeight = 38
const rowHeight = 46
export type DataColumn<T extends RowData> = ColumnDef<typeof features, T>

export function DataTable<T extends RowData>({ data, columns, grid, height = 320, label, empty, isSelected }: {
  data: T[]
  columns: DataColumn<T>[]
  grid: string
  height?: number
  label: string
  empty: string
  isSelected?: (row: T) => boolean
}) {
  const viewport = useRef<HTMLDivElement>(null)
  const tableElement = useRef<HTMLDivElement>(null)
  const hintId = useId()
  const [scrollsAcross, setScrollsAcross] = useState(false)
  const table = useTable({ features, data, columns })
  const { rows } = table.getRowModel()
  const virtual = useVirtualizer({
    count: rows.length,
    getScrollElement: () => viewport.current,
    estimateSize: () => rowHeight,
    scrollMargin: headerHeight,
    scrollPaddingStart: headerHeight,
    overscan: 8,
  })
  useEffect(() => {
    const frame = viewport.current
    const content = tableElement.current
    if (!frame || !content) return
    const measure = () => setScrollsAcross(frame.scrollWidth > frame.clientWidth + 1)
    const observer = new ResizeObserver(measure)
    observer.observe(frame)
    observer.observe(content)
    return () => observer.disconnect()
  }, [])

  return <>
    <div className="grid-table-scroll" ref={viewport} role="region" aria-label={label + ' table scroll area'}
      aria-describedby={scrollsAcross ? hintId : undefined} tabIndex={scrollsAcross || rows.length * rowHeight > height ? 0 : undefined}
      style={{ maxHeight: height + headerHeight, '--table-header-height': headerHeight + 'px' } as CSSProperties}>
      <div className="grid-table" ref={tableElement} role="table" aria-label={label} aria-rowcount={rows.length + 1}
        style={{ '--table-columns': grid } as CSSProperties}>
        {table.getHeaderGroups().map(group => <div className="grid-table__head" role="row" aria-rowindex={1} key={group.id}>
          {group.headers.map(header => <div key={header.id} role="columnheader">
            {!header.isPlaceholder && <table.FlexRender header={header} />}
          </div>)}
        </div>)}
        <div className="grid-table__body" role="rowgroup" style={{ height: virtual.getTotalSize() }}>
          {virtual.getVirtualItems().map(virtualRow => {
            const row = rows[virtualRow.index]
            return <div className="grid-table__row" key={row.id} role="row" aria-rowindex={virtualRow.index + 2}
              data-selected={isSelected?.(row.original) || undefined}
              style={{ transform: `translateY(${virtualRow.start - headerHeight}px)`, height: virtualRow.size }}>
              {row.getAllCells().map(cell => <div role="cell" key={cell.id}>
                <table.FlexRender cell={cell} />
              </div>)}
            </div>
          })}
        </div>
      </div>
    </div>
    {rows.length === 0 && <Empty>{empty}</Empty>}
    {rows.length > 0 && scrollsAcross && <p className="table-hint" id={hintId}>Scroll horizontally for more columns.</p>}
  </>
}
