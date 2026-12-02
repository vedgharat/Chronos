import { useInfiniteQuery, useQuery } from '@tanstack/react-query'
import { readEvidenceJSON } from './evidence-json'
import type { Identity, Page, Selection, Workspace } from './types'

export class APIError extends Error {
  readonly status: number

  constructor(status: number, message: string) {
    super(message)
    this.status = status
  }
}

export interface API {
  call: <T>(path: string, init?: RequestInit) => Promise<T>
  download: (path: string, name: string) => Promise<void>
}

async function errorFrom(response: Response) {
  const body: { detail?: string; title?: string } = await response.json().catch(() => ({}))
  return new APIError(response.status, body.detail || body.title || `Request failed (${response.status}).`)
}

async function request(path: string, init?: RequestInit, workspace?: Workspace, identity?: Identity) {
  const headers = new Headers(init?.headers)
  if (workspace) headers.set('X-Chronos-Workspace', workspace.id)
  if (identity) headers.set('X-Chronos-CSRF', identity.csrf)
  const response = await fetch('/api/v1' + path, { ...init, headers, credentials: 'same-origin' })
  if (response.status === 401 && identity) window.dispatchEvent(new Event('chronos-session-expired'))
  if (!response.ok) throw await errorFrom(response)
  return response
}

export function apiFor(workspace?: Workspace, identity?: Identity): API {
  return {
    async call<T>(path: string, init?: RequestInit): Promise<T> {
      const response = await request(path, init, workspace, identity)
      if (response.status === 204 || !response.headers.get('Content-Type')?.includes('json')) return undefined as T
      return readEvidenceJSON(await response.text()) as T
    },
    async download(path: string, name: string) {
      const response = await request(path, {}, workspace, identity)
      if (!response.body) throw new Error('The download response was empty.')
      const reader = response.body.getReader()
      const parts: BlobPart[] = []
      let bytes = 0
      try {
        for (;;) {
          const { done, value } = await reader.read()
          if (done) break
          bytes += value.length
          if (bytes > 256 * 1024 * 1024) {
            await reader.cancel()
            throw new Error('Use the Chronos CLI to download an export larger than 256 MiB.')
          }
          parts.push(value)
        }
      } finally {
        reader.releaseLock()
      }
      const url = URL.createObjectURL(new Blob(parts))
      const anchor = document.createElement('a')
      anchor.href = url
      anchor.download = name
      document.body.appendChild(anchor)
      anchor.click()
      anchor.remove()
      window.setTimeout(() => URL.revokeObjectURL(url), 1000)
    },
  }
}

export function requestJSON(data: object, method = 'POST'): RequestInit {
  return { method, headers: { 'Content-Type': 'application/json' }, body: JSON.stringify(data) }
}

export function parameters(values: Record<string, string | number | undefined>): string {
  const params = new URLSearchParams()
  for (const [key, value] of Object.entries(values)) {
    if (value !== undefined && value !== '') params.set(key, String(value))
  }
  const text = params.toString()
  return text ? '?' + text : ''
}

export function selectionParams(value: Selection) {
  return parameters({ ...value.scope, at: value.at, revision: value.revision, knownAt: value.knownAt })
}

export function useEndpoint<T>(api: API, workspace: string, path: string, options?: { poll?: number; enabled?: boolean }) {
  return useQuery({
    queryKey: ['workspace', workspace, path],
    queryFn: ({ signal }) => api.call<T>(path, { signal }),
    enabled: options?.enabled,
    refetchInterval: options?.poll,
  })
}

export function usePaged<T>(api: API, workspace: string, path: string, options?: { poll?: number; enabled?: boolean }) {
  return useInfiniteQuery({
    queryKey: ['workspace', workspace, path, 'paged'],
    queryFn: ({ signal, pageParam }) => api.call<Page<T>>(path + (pageParam
      ? (path.includes('?') ? '&' : '?') + 'cursor=' + encodeURIComponent(pageParam) : ''), { signal }),
    initialPageParam: '',
    getNextPageParam: page => page.nextCursor || undefined,
    enabled: options?.enabled,
    refetchInterval: options?.poll,
  })
}

export function items<T>(data?: { pages: Page<T>[] }): T[] {
  return data?.pages.flatMap(page => page.items ?? []) ?? []
}
