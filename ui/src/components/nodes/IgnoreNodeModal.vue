<script setup lang="ts">
// Ignores a node by its ID, heard or not.
import { computed, ref, watch } from 'vue'
import Modal from '@/components/ui/Modal.vue'
import { setMarks } from '@/composables/marks'

const open = defineModel<boolean>({ required: true })
const text = ref('')
const busy = ref(false)
watch(open, () => (text.value = ''))

const id = computed(() => {
  const hex = text.value.trim().toLowerCase().replace(/^!/, '')
  return /^[0-9a-f]{8}$/.test(hex) ? `!${hex}` : ''
})

async function save() {
  if (!id.value || busy.value) return
  busy.value = true
  if (await setMarks(id.value, { ignored: true }, `${id.value} ignored`)) open.value = false
  busy.value = false
}
</script>

<template>
  <Modal :open="open" title="Ignore a node" @close="open = false">
    <form id="ignore-form" @submit.prevent="save">
      <label class="label" for="ignore-id">Node ID</label>
      <input id="ignore-id" v-model="text" class="input mono" placeholder="!a1c40e07" autocomplete="off" autocapitalize="off" spellcheck="false" />
      <p class="hint">Works before the node has been heard. Nothing it sends is received, relayed or passed to MQTT.</p>
    </form>
    <template #footer>
      <button type="button" class="btn" @click="open = false">Cancel</button>
      <button type="submit" form="ignore-form" class="btn btn-primary" :disabled="!id || busy">Ignore</button>
    </template>
  </Modal>
</template>
