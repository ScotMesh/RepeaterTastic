import { api, enc } from '@/api/client'
import type { MeshNode } from '@/api/types'
import { live, normalizeNode } from '@/store/live'
import { toast, toastError } from '@/composables/toast'

export type Marks = Partial<Pick<MeshNode, 'favorite' | 'ignored' | 'muted'>>

/** Stars, ignores or mutes a node for the whole site. Resolves to false when it wasn't saved. */
export async function setMarks(id: string, marks: Marks, done?: string): Promise<boolean> {
  try {
    const n = normalizeNode(await api.put<MeshNode>(`/nodes/${enc(id)}/marks`, marks))
    live.nodes[n.node_id] = n
    if (done) toast(done)
    return true
  } catch (e) {
    toastError(e)
    return false
  }
}
