import '@testing-library/jest-dom/vitest'
import { cleanup, fireEvent, render, screen } from '@testing-library/react'
import { afterEach, expect, it, vi } from 'vitest'
import { Badge, Failure, JsonView, UTCInput } from './components/ui'
import { formatTime, fromUtcInput, toUtcInput } from './time'

afterEach(cleanup)

it('keeps the requested UTC instant when the historical control changes', () => {
  const update = vi.fn()
  render(<UTCInput name="Observation time (UTC)" value="2026-01-15T11:00:00Z" onChange={update} />)
  const input = screen.getByLabelText('Observation time (UTC)')
  expect(input).toHaveValue('2026-01-15T11:00')
  fireEvent.change(input, { target: { value: '2026-01-15T09:13:24' } })
  expect(update).toHaveBeenCalledOnce()
  expect(update).toHaveBeenCalledWith('2026-01-15T09:13:24.000Z')
  expect(toUtcInput('2026-01-15T09:13:24.250Z')).toBe('2026-01-15T09:13:24')
  expect(fromUtcInput('')).toBeUndefined()
  expect(formatTime('2026-01-15T14:43:24+05:30')).toContain('09:13:24 UTC')
})

it('distinguishes missing provenance attributes from explicit null and false values', () => {
  render(<><Badge value="unknown" /><JsonView value={undefined} /><JsonView value={null} /><JsonView value={false} /></>)
  expect(screen.getAllByText('Unknown')).toHaveLength(2)
  expect(screen.getByText('null')).toBeVisible()
  expect(screen.getByText('false')).toBeVisible()
})

it('presents a retry action for a failed request', () => {
  const retry = vi.fn()
  render(<Failure error={new Error('Evidence is no longer available.')} retry={retry} />)
  expect(screen.getByRole('alert')).toHaveTextContent('Evidence is no longer available.')
  fireEvent.click(screen.getByRole('button', { name: 'Retry' }))
  expect(retry).toHaveBeenCalledOnce()
})
