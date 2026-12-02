import { isSafeNumber, LosslessNumber, parse, stringify } from 'lossless-json'

export function readEvidenceJSON(text: string): unknown {
  return parse(text, null, {
    numberParser: (literal) => isSafeNumber(literal) ? Number(literal) : new LosslessNumber(literal),
  })
}

export function formatEvidenceJSON(value: unknown): string | undefined {
  return stringify(value, null, 2)
}
