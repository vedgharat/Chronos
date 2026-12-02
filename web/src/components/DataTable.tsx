import { tableFeatures, useTable, type ColumnDef, type RowData } from '@tanstack/react-table'
import { useVirtualizer } from '@tanstack/react-virtual'
import { useRef } from 'react'
import { Empty } from './ui'

const features = tableFeatures({})
export type DataColumn<T extends RowData> = ColumnDef<typeof features, T>

export function DataTable<T extends RowData>({ data, columns, grid, height = 320, label, empty }: {
  data: T[]
  columns: DataColumn<T>[]
  grid: string
  height?: number
  label: string
  empty: string
}) {
  const viewport = useRef<HTMLDivElement>(null)
  const table = useTable({ features, data, columns })
  const { rows } = table.getRowModel()
  const virtual = useVirtualizer({
    count: rows.length,
    getScrollElement: () => viewport.current,
    estimateSize: () => 49,
    overscan: 8,
  })
  const gridTemplateColumns = grid

  return <div className="grid-table" role="table" aria-label={label} aria-rowcount={rows.length + 1}>
    {table.getHeaderGroups().map(group => <div className="grid-table__head" role="row" key={group.id} style={{ gridTemplateColumns }}>
      {group.headers.map(header => <div key={header.id} role="columnheader">
        {!header.isPlaceholder && <table.FlexRender header={header} />}
      </div>)}
    </div>)}
    {rows.length === 0 ? <Empty>{empty}</Empty> :
      <div className="grid-table__viewport" ref={viewport} style={{ maxHeight: height }}>
        <div className="grid-table__body" role="rowgroup" style={{ height: virtual.getTotalSize() }}>
          {virtual.getVirtualItems().map(virtualRow => {
            const row = rows[virtualRow.index]
            return <div className="grid-table__row" key={row.id} role="row" aria-rowindex={virtualRow.index + 2}
              style={{ gridTemplateColumns, transform: `translateY(${virtualRow.start}px)`, height: virtualRow.size }}>
              {row.getAllCells().map(cell => <div role="cell" key={cell.id}>
                {<table.FlexRender cell={cell} />}
              </div>)}
            </div>
          })}
        </div>
      </div>}
  </div>
}
