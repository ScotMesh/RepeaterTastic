<script setup lang="ts">
// Whether a newer meshtasticd is out, and how to update this one. RepeaterTastic never updates it.
import { computed, ref } from 'vue'
import { api } from '@/api/client'
import type { HostedSettings, NodesHealth } from '@/api/types'
import CopyButton from '@/components/ui/CopyButton.vue'
import Spinner from '@/components/ui/Spinner.vue'
import { now } from '@/composables/now'
import { toastError } from '@/composables/toast'
import { relTime } from '@/lib/format'
import { live, refreshStatus } from '@/store/live'

const props = defineProps<{ health: NodesHealth; settings: HostedSettings }>()
const emit = defineEmits<{ saved: [HostedSettings] }>()

const update = computed(() => props.health.update)
const latest = computed(() => update.value?.latest)
const checking = ref(false)
const saving = ref(false)

/** The command that updates meshtasticd, "" when it comes with the RepeaterTastic image. */
const command = computed(() => {
  const s = props.settings
  if (s.docker_image) return `docker pull ${pinned.value ? s.default_image : s.docker_image}`
  return s.in_container ? '' : 'sudo apt update && sudo apt install --only-upgrade meshtasticd'
})
// An image tag with a version in it never gets newer by pulling it again.
const pinned = computed(() => /:\d+\.\d+/.test(props.settings.docker_image))
const published = computed(() => (latest.value ? new Date(latest.value.published).toLocaleDateString(undefined, { day: 'numeric', month: 'short', year: 'numeric' }) : ''))
const headline = computed(() => {
  const v = props.health.version ?? ''
  if (update.value?.revoked) return `Meshtastic has withdrawn ${v}`
  if (update.value?.available) return `meshtasticd ${latest.value?.version} is out`
  if (!latest.value) return 'Not checked yet'
  return v ? `${v} is up to date` : `Newest: ${latest.value.version}`
})

async function check() {
  checking.value = true
  try {
    const nodes = await api.post<NodesHealth>('/hosted/check-update', {})
    if (live.status) live.status.nodes = nodes
  } catch (e) {
    toastError(e)
  } finally {
    checking.value = false
  }
}

async function toggle(e: Event) {
  const box = e.target as HTMLInputElement
  saving.value = true
  try {
    const { meshtasticd, docker_image, port_base } = props.settings
    emit('saved', await api.put<HostedSettings>('/hosted', { meshtasticd, docker_image, port_base, skip_update_check: !box.checked }))
    await refreshStatus()
  } catch (err) {
    box.checked = !box.checked
    toastError(err)
  } finally {
    saving.value = false
  }
}
</script>

<template>
  <div class="rounded-xl border border-line-soft px-4 py-3.5">
    <div class="flex flex-wrap items-center gap-x-3 gap-y-2">
      <div class="text-[13px] font-medium">Updates</div>
      <label class="flex items-center gap-1.5 text-xs text-ink-2" title="Looks at Meshtastic's releases on GitHub once a day">
        <input type="checkbox" class="accent-[var(--brand)]" :checked="!settings.skip_update_check" :disabled="saving" @change="toggle" />Check daily
      </label>
      <button v-if="!settings.skip_update_check" type="button" class="btn btn-sm ml-auto" :disabled="checking" @click="check"><Spinner v-if="checking" />Check now</button>
    </div>
    <template v-if="update">
      <p class="mt-2 text-[13px]" :class="update.revoked ? 'text-bad' : update.available ? 'text-warn' : 'text-ink-2'">{{ headline }}</p>
      <template v-if="update.available && latest">
        <p class="mt-1 text-xs text-ink-2">
          <template v-if="update.revoked">Update to {{ latest.version }}.</template>
          Released {{ published }}<template v-if="latest.prerelease">, still marked as a pre-release by Meshtastic</template>.
          <a v-if="latest.url" :href="latest.url" target="_blank" rel="noopener noreferrer" class="text-brand hover:underline">What changed</a>
        </p>
        <div v-if="command" class="mt-2 flex items-center gap-2 rounded-lg bg-sunken px-3 py-2">
          <code class="mono min-w-0 flex-1 break-all text-xs">{{ command }}</code>
          <CopyButton :text="command" />
        </div>
        <p class="hint mt-1.5">
          <template v-if="!command">meshtasticd comes with the RepeaterTastic image: pull a newer one and recreate the container.</template>
          <template v-else>Run it on this machine, then restart RepeaterTastic.<template v-if="settings.docker_image && pinned"> Set the image below to {{ settings.default_image }} first: the one you have is fixed to a version.</template></template>
          Every node goes off air for about a minute.
        </p>
      </template>
      <p v-if="update.untested" class="hint mt-1">This is newer than the version this RepeaterTastic was tested with. It should work; if something doesn't, please report it.</p>
      <p v-if="update.error" class="hint mt-1 !text-warn">{{ update.error }}</p>
      <p v-else-if="update.checked" class="hint mt-1">Checked {{ relTime(update.checked, now) }}</p>
    </template>
  </div>
</template>
