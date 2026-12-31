<script setup lang="ts">
import { computed, defineAsyncComponent, onBeforeUnmount, onMounted, ref } from 'vue'
import { ArrowDown, ArrowUp, Ban, BellOff, Lock, Search, Star, Trash } from '@lucide/vue'
import { api } from '@/api/client'
import type { MeshNode, Waypoint } from '@/api/types'
import { live, on, radioName } from '@/store/live'
import NodeAvatar from '@/components/ui/NodeAvatar.vue'
import NodeDrawer from '@/components/nodes/NodeDrawer.vue'
import IgnoreNodeModal from '@/components/nodes/IgnoreNodeModal.vue'
import RadioFilter from '@/components/ui/RadioFilter.vue'
import Spinner from '@/components/ui/Spinner.vue'
import CleanUpModal from '@/components/nodes/CleanUpModal.vue'
import { setMarks } from '@/composables/marks'
import { now } from '@/composables/now'
import { hwLabel, relTime, roleLabel, snrClass } from '@/lib/format'

const NodeMap = defineAsyncComponent({
  loader: () => import('@/components/nodes/NodeMap.vue'),
  loadingComponent: Spinner,
  delay: 150,
})

type View = 'split' | 'list' | 'map'
function storedView(): View {
  try {
    const v = localStorage.getItem('rt-nodes-view')
    return v === 'list' || v === 'map' ? v : 'split'
  } catch {
    return 'split'
  }
}
const view = ref<View>(storedView())
function setView(v: View) {
  view.value = v
  try {
    localStorage.setItem('rt-nodes-view', v)
  } catch {
    /* ignore */
  }
}

const q = ref('')
const scope = ref<'all' | 'active' | 'starred' | 'local' | 'key' | 'ignored'>('all')
const radioFilter = ref('all')
const ignoring = ref(false)
const cleaning = ref(false)
const waypoints = ref<Waypoint[]>([])
async function loadWaypoints() {
  try {
    waypoints.value = await api.get<Waypoint[]>('/waypoints')
  } catch {
    /* the map works without them */
  }
}
onMounted(loadWaypoints)
const offWaypoint = on('waypoint', loadWaypoints)
onBeforeUnmount(() => offWaypoint())
const showLinks = ref(true)
const hasLinks = computed(() => filtered.value.some((n) => n.neighbors?.length))
const severalRadios = computed(() => live.radios.length > 1)
/** The radios that heard this node; own identities (empty heard_by) show their own radio. */
function nodeRadios(n: MeshNode): string[] {
  if (n.heard_by?.length) return n.heard_by.map((id) => radioName(id))
  const own = live.identities.find((i) => i.node_id === n.node_id)
  return own ? [radioName(own.radio_id ?? 'main')] : []
}
type SortKey = 'name' | 'last_heard' | 'snr' | 'hops' | 'role' | 'hw'
const sortKey = ref<SortKey>('last_heard')
const sortDir = ref<1 | -1>(-1)
const selected = ref<string | null>(null)

function sortBy(k: SortKey) {
  if (sortKey.value === k) sortDir.value = sortDir.value === 1 ? -1 : 1
  else {
    sortKey.value = k
    sortDir.value = k === 'name' || k === 'hops' || k === 'role' || k === 'hw' ? 1 : -1
  }
}

const all = computed(() => {
  const nodes = Object.values(live.nodes)
  if (radioFilter.value === 'all') return nodes
  return nodes.filter((n) => {
    if (n.heard_by?.length) return n.heard_by.includes(radioFilter.value)
    // Empty heard_by: one of the site's own identities. Keep only if it belongs to this radio.
    return live.identities.some((i) => i.node_id === n.node_id && i.radio_id === radioFilter.value)
  })
})
/** Ascending comparator for the sortable columns' string/number values. */
function compareVals(x: string | number, y: string | number) {
  if (x < y) return -1
  if (x > y) return 1
  return 0
}
const filtered = computed(() => {
  const term = q.value.trim().toLowerCase()
  const list = all.value.filter((n) => {
    if (scope.value === 'active' && (n.local || now.value - n.last_heard > 2 * 3_600_000)) return false
    if (scope.value === 'local' && !n.local) return false
    if (scope.value === 'starred' && !n.favorite) return false
    if (scope.value === 'ignored' && !n.ignored) return false
    if (scope.value === 'key' && !n.has_public_key) return false
    if (!term) return true
    return n.long_name.toLowerCase().includes(term) || n.short_name.toLowerCase().includes(term) || n.node_id.includes(term) || n.hw_model.toLowerCase().includes(term)
  })
  const val = (n: MeshNode): string | number => {
    switch (sortKey.value) {
      case 'name': return n.long_name.toLowerCase()
      case 'last_heard': return n.local ? Infinity : n.last_heard
      case 'snr': return n.snr ?? -999
      case 'hops': return n.hops_away ?? 99
      case 'role': return n.role
      case 'hw': return n.hw_model
    }
  }
  // Starred nodes stay on top whatever the column.
  return list.sort((a, b) => Number(!!b.favorite) - Number(!!a.favorite) || compareVals(val(a), val(b)) * sortDir.value)
})
const counts = computed(() => ({
  all: all.value.length,
  active: all.value.filter((n) => !n.local && now.value - n.last_heard < 2 * 3_600_000).length,
  local: all.value.filter((n) => n.local).length,
  key: all.value.filter((n) => n.has_public_key).length,
  starred: all.value.filter((n) => n.favorite).length,
  ignored: all.value.filter((n) => n.ignored).length,
  positioned: filtered.value.filter((n) => n.position).length,
}))

/** Text colour for the hops column: dimmed when unknown, full strength at zero hops. */
function hopCls(h: number | null) {
  if (h === null) return 'text-ink-3'
  return h === 0 ? 'text-ink' : 'text-ink-2'
}
const roleCls = computed(() => (view.value === 'split' ? 'max-md:hidden lg:max-2xl:hidden' : 'max-md:hidden'))
const hwCls = computed(() => (view.value === 'split' ? 'hidden' : 'max-xl:hidden'))
const cols = computed<{ key: SortKey; label: string; cls?: string }[]>(() => [
  { key: 'name', label: 'Node' },
  { key: 'role', label: 'Role', cls: roleCls.value },
  { key: 'hw', label: 'Hardware', cls: hwCls.value },
  { key: 'last_heard', label: 'Last heard' },
  { key: 'snr', label: 'SNR', cls: 'num' },
  { key: 'hops', label: 'Hops', cls: 'num' },
])
</script>

<template>
  <div>
    <div class="page-head">
      <div>
        <h2 class="page-title">Nodes &amp; map</h2>
        <p class="page-sub">The shared node DB every identity sees · {{ counts.active }} heard in the last 2 h</p>
      </div>
      <div class="flex flex-wrap items-center gap-2">
      <button type="button" class="btn btn-sm" @click="cleaning = true"><Trash class="size-3.5" />Clean up</button>
      <fieldset class="seg">
        <legend class="sr-only">Layout</legend>
        <button type="button" :aria-pressed="view === 'split'" class="max-lg:hidden" @click="setView('split')">Split</button>
        <button type="button" :aria-pressed="view === 'list'" @click="setView('list')">List</button>
        <button type="button" :aria-pressed="view === 'map'" @click="setView('map')">Map</button>
      </fieldset>
      </div>
    </div>

    <div class="mb-3 flex flex-wrap items-center gap-2">
      <div class="relative w-full sm:w-72">
        <Search class="pointer-events-none absolute left-3 top-2.5 size-4 text-ink-3" />
        <input id="nodes-search" v-model="q" aria-label="Search nodes" class="input pl-9" placeholder="Search name, id or hardware" />
      </div>
      <div class="seg max-w-full overflow-x-auto [&>button]:shrink-0 [&>button]:whitespace-nowrap">
        <button type="button" :aria-pressed="scope === 'all'" @click="scope = 'all'">All {{ counts.all }}</button>
        <button type="button" :aria-pressed="scope === 'active'" @click="scope = 'active'">Active {{ counts.active }}</button>
        <button type="button" :aria-pressed="scope === 'starred'" @click="scope = 'starred'">Starred {{ counts.starred }}</button>
        <button type="button" :aria-pressed="scope === 'local'" @click="scope = 'local'">Local {{ counts.local }}</button>
        <button type="button" :aria-pressed="scope === 'key'" @click="scope = 'key'">With key {{ counts.key }}</button>
        <button type="button" :aria-pressed="scope === 'ignored'" @click="scope = 'ignored'">Ignored {{ counts.ignored }}</button>
      </div>
      <button v-if="scope === 'ignored'" type="button" class="btn btn-sm" @click="ignoring = true"><Ban class="size-3.5" />Ignore by ID</button>
      <RadioFilter v-model="radioFilter" id="nodes-radio" />
    </div>

    <div :class="['grid gap-4', view === 'split' ? 'lg:grid-cols-[minmax(0,1.15fr)_minmax(0,1fr)]' : '']">
      <section v-if="view !== 'map'" :class="['card overflow-hidden', view === 'split' ? 'lg:h-[calc(100dvh-14rem)] lg:min-h-[520px]' : '']">
        <div :class="['scroll-thin overflow-auto', view === 'split' ? 'max-h-[70dvh] lg:h-full lg:max-h-none' : '']">
          <table class="tbl">
            <thead>
              <tr>
                <th v-for="c in cols" :key="c.key" :class="c.cls">
                  <button type="button" class="inline-flex items-center gap-1 uppercase hover:text-ink" @click="sortBy(c.key)">
                    {{ c.label }}
                    <template v-if="sortKey === c.key"><ArrowUp v-if="sortDir === 1" class="size-3" /><ArrowDown v-else class="size-3" /></template>
                  </button>
                </th>
                <th v-if="severalRadios" class="max-lg:hidden">Radios</th>
                <th class="text-center">Key</th>
              </tr>
            </thead>
            <tbody>
              <tr
                v-for="n in filtered"
                :key="n.node_id"
                :class="['row-link', selected === n.node_id ? '!bg-brand/8' : '', n.ignored ? 'opacity-55' : '']"
                @click="selected = n.node_id"
              >
                <td class="min-w-52">
                  <div class="flex items-center gap-2.5">
                    <button
                      v-if="!n.local"
                      type="button"
                      class="-m-1.5 shrink-0 p-1.5 hover:text-warn"
                      :class="n.favorite ? 'text-warn' : 'text-ink-3/60'"
                      :aria-pressed="!!n.favorite"
                      :aria-label="`Star ${n.long_name}`"
                      :title="n.favorite ? 'Remove star' : 'Star'"
                      @click.stop="setMarks(n.node_id, { favorite: !n.favorite })"
                    ><Star class="size-4" :fill="n.favorite ? 'currentColor' : 'none'" /></button>
                    <span v-else class="w-4 shrink-0" />
                    <NodeAvatar :id="n.node_id" :short="n.short_name" size="sm" :local="n.local" />
                    <div class="min-w-0 leading-tight">
                      <div class="truncate font-medium">{{ n.long_name }}</div>
                      <div class="mono text-2xs text-ink-3">{{ n.node_id }}<span v-if="n.via_mqtt" class="font-sans"> · MQTT</span><BellOff v-if="n.muted" class="ml-1 inline size-3" aria-label="muted" /><Ban v-if="n.ignored" class="ml-1 inline size-3" aria-label="ignored" /></div>
                    </div>
                  </div>
                </td>
                <td :class="['text-ink-2', roleCls]">{{ roleLabel(n.role) }}</td>
                <td :class="['text-ink-2', hwCls]">{{ hwLabel(n.hw_model) }}</td>
                <td class="whitespace-nowrap tabular-nums text-ink-2">
                  <span v-if="n.local" class="chip bg-brand/14 text-brand">local</span>
                  <span v-else :class="now - n.last_heard > 2 * 3_600_000 ? 'text-ink-3' : ''">{{ relTime(n.last_heard, now) }}</span>
                </td>
                <td :class="['num', snrClass(n.snr)]">{{ n.snr?.toFixed(1) ?? '—' }}</td>
                <td :class="['num', hopCls(n.hops_away)]">{{ n.hops_away ?? '—' }}</td>
                <td v-if="severalRadios" class="max-lg:hidden">
                  <div class="flex flex-wrap gap-1">
                    <span v-for="r in nodeRadios(n)" :key="r" class="chip bg-sunken text-ink-2">{{ r }}</span>
                  </div>
                </td>
                <td class="text-center">
                  <Lock v-if="n.has_public_key" class="inline size-3.5 text-ok" aria-label="public key known" />
                  <span v-else class="text-ink-3">—</span>
                </td>
              </tr>
            </tbody>
          </table>
          <div v-if="!filtered.length" class="empty">
            {{ scope === 'starred' && !counts.starred ? 'No starred nodes yet. Press the star next to a node to keep it on top.' : scope === 'ignored' && !counts.ignored ? 'No ignored nodes.' : 'No nodes match.' }}
          </div>
        </div>
      </section>

      <section v-if="view !== 'list'" :class="['card relative overflow-hidden', view === 'split' ? 'h-[420px] lg:h-[calc(100dvh-14rem)] lg:min-h-[520px]' : 'h-[calc(100dvh-14rem)] min-h-[420px]']">
        <NodeMap :nodes="filtered" :selected="selected" :waypoints="waypoints" :links="showLinks" @select="selected = $event" />
        <div class="pointer-events-none absolute bottom-2 left-2 z-[500] rounded-lg border border-line bg-surface-solid/90 px-2.5 py-1.5 text-2xs text-ink-2 backdrop-blur">
          <div class="mb-1 font-medium text-ink">{{ counts.positioned }} with position</div>
          <div class="flex flex-wrap gap-x-3 gap-y-0.5">
            <span class="inline-flex items-center gap-1"><span class="dot bg-brand" />local</span>
            <span class="inline-flex items-center gap-1"><span class="dot bg-s1" />direct</span>
            <span class="inline-flex items-center gap-1"><span class="dot bg-s3" />1 hop</span>
            <span class="inline-flex items-center gap-1"><span class="dot bg-s4" />2 hops</span>
            <span class="inline-flex items-center gap-1"><span class="dot bg-s5" />3+</span>
          </div>
          <label v-if="hasLinks" class="pointer-events-auto mt-1 flex items-center gap-1.5"><input v-model="showLinks" type="checkbox" class="accent-[var(--brand)]" />Neighbour links</label>
        </div>
      </section>
    </div>

    <NodeDrawer :node-id="selected" @close="selected = null" />
    <CleanUpModal v-model="cleaning" />
    <IgnoreNodeModal v-model="ignoring" />
  </div>
</template>
