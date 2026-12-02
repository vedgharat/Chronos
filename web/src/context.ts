import { createContext, useContext } from 'react'
import type { API } from './api'
import type { Identity, Workspace } from './types'

export const WorkbenchContext = createContext<{
  identity: Identity
  workspace: Workspace
  api: API
  theme: string
} | null>(null)

export function useWorkbench() {
  const context = useContext(WorkbenchContext)
  if (!context) throw new Error('The workspace is unavailable.')
  return context
}
