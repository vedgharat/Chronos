import { expect, test } from 'vitest'
import { formatEvidenceJSON, readEvidenceJSON } from './evidence-json'

test('formats distinct wide JSON numbers without rounding or string conversion', () => {
  const raw = '{"before":9007199254740992,"after":9007199254740993,"ratio":0.123456789012345678901,"revision":42}'
  const parsed = readEvidenceJSON(raw) as { revision: number }
  expect(parsed.revision).toBe(42)
  expect(formatEvidenceJSON(parsed)).toContain('"before": 9007199254740992')
  expect(formatEvidenceJSON(parsed)).toContain('"after": 9007199254740993')
  expect(formatEvidenceJSON(parsed)).toContain('"ratio": 0.123456789012345678901')
})
