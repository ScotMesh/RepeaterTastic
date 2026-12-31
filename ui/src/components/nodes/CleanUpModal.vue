<script setup lang="ts">
// Removes nodes nobody has heard for a while. Settings save as they change; the list says what goes.
import { computed, onBeforeUnmount, ref, watch } from 'vue'
import { api } from '@/api/client'
import type { CleanupSettings, MeshNode } from '@/api/types'
import Modal from '@/components/ui/Modal.vue'
import NodeAvatar from '@/components/ui/NodeAvatar.vue'
import Spinner from '@/components/ui/Spinner.vue'
import Toggle from '@/components/ui/Toggle.vue'
import { now } from '@/composables/now'
import { toast, toastError } from '@/composables/toast'
import { relTime } from '@/lib/format'
import { live, normalizeNode, refreshNodes } from '@/store/live'

type Answer = { settings: CleanupSettings; nodes: MeshNode[] }
const open = defineModel<boolean>({ required: true })
const form = ref<CleanupSettings>({ auto: false, days: 7, no_name: false, mqtt_only: false })
const nodes = ref<MeshNode[]>([])
/** What the list was made from: it only counts while it matches the form. */
const listed = ref('')
const busy = ref(false)
let timer: number | undefined

const key = computed(() => JSON.stringify(form.value))
const daysOk = computed(() => Number.isInteger(form.value.days) && form.value.days >= 1 && form.value.days <= 365)
const ready = computed(() => daysOk.value && listed.value === key.value)
const oldest = computed(() => [...nodes.value].sort((a, b) => (a.last_heard ?? 0) - (b.last_heard ?? 0)))

function take(a: Answer) {
  nodes.value = a.nodes.map(normalizeNode)
  listed.value = JSON.stringify(a.settings)
}

watch(open, async (o) => {
  clearTimeout(timer)
  listed.value = ''
  if (!o) return
  try {
    const a = await api.get<Answer>('/nodes/cleanup')
    form.value = { ...a.settings }
    take(a)
  } catch (e) {
    toastError(e)
  }
})
watch(key, () => {
  clearTimeout(timer)
  if (!open.value || !daysOk.value || listed.value === key.value) return
  timer = window.setTimeout(async () => {
    const sent = key.value
    try {
      const a = await api.put<Answer>('/nodes/cleanup', form.value)
      if (sent === key.value) take(a)
    } catch (e) {
      toastError(e)
    }
  }, 400)
})
onBeforeUnmount(() => clearTimeout(timer))

async function remove() {
  busy.value = true
  try {
    const ids = nodes.value.map((n) => n.node_id)
    const r = await api.post<{ removed: number }>('/nodes/forget', { node_ids: ids })
    for (const id of ids) delete live.nodes[id]
    toast(`${r.removed} node${r.removed === 1 ? '' : 's'} removed`)
    open.value = false
    await refreshNodes()
  } catch (e) {
    toastError(e)
  } finally {
    busy.value = false
  }
}
</script>

<template>
  <Modal :open="open" title="Clean up old nodes" @close="open = false">
    <div class="space-y-4">
      <div>
        <label class="flex flex-wrap items-center gap-2 text-[13px]" for="cu-days">
          Not heard for
          <input id="cu-days" v-model.number="form.days" type="number" min="1" max="365" class="input w-20" />
          days
        </label>
        <p v-if="!daysOk" class="mt-1 text-xs text-bad">Between 1 and 365 days.</p>
      </div>
      <div class="space-y-2 text-[13px]">
        <label class="flex items-center gap-2"><input v-model="form.no_name" type="checkbox" class="accent-[var(--brand)]" />Also nodes without a name</label>
        <label class="flex items-center gap-2"><input v-model="form.mqtt_only" type="checkbox" class="accent-[var(--brand)]" />Also MQTT-only nodes</label>
      </div>

      <div class="rounded-xl border border-line-soft">
        <div class="flex items-center gap-2 border-b border-line-soft px-3 py-2 text-[13px] font-medium">
          <template v-if="ready">{{ nodes.length ? `${nodes.length} to remove` : 'Nothing to remove' }}</template>
          <template v-else-if="daysOk"><Spinner />Looking…</template>
          <template v-else>—</template>
        </div>
        <ul v-if="ready && nodes.length" class="scroll-thin max-h-60 overflow-y-auto">
          <li v-for="n in oldest" :key="n.node_id" class="flex items-center gap-2.5 px-3 py-1.5 text-xs">
            <NodeAvatar :id="n.node_id" :short="n.short_name" size="sm" />
            <span class="min-w-0 flex-1 truncate font-medium">{{ n.long_name }}</span>
            <span class="shrink-0 tabular-nums text-ink-3">{{ relTime(n.last_heard, now) }}</span>
          </li>
        </ul>
      </div>
      <p class="hint">Starred, ignored and your own nodes stay. A removed node comes back when it's heard, but you can't send it an encrypted message until it announces itself.</p>

      <div class="flex items-center justify-between gap-3 border-t border-line-soft pt-4 text-[13px]">
        <span>Clean up every day</span>
        <Toggle v-model="form.auto" label="Clean up every day" />
      </div>
    </div>
    <template #footer>
      <button type="button" class="btn" @click="open = false">Close</button>
      <button type="button" class="btn btn-danger" :disabled="!ready || !nodes.length || busy" @click="remove"><Spinner v-if="busy" />Remove {{ ready && nodes.length ? nodes.length : '' }}</button>
    </template>
  </Modal>
</template>
