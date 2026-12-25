<script setup lang="ts">
import { computed } from 'vue'
import PanelCard from '@/components/common/PanelCard.vue'
import StateMessage from '@/components/common/StateMessage.vue'
import UsageMeter from '@/components/common/UsageMeter.vue'
import type { LatestSample } from '@/types/api'
import { formatBytes, NO_DATA } from '@/utils/format'
import { filesystems } from '@/utils/snapshot'

const props = defineProps<{ samples: LatestSample[] | null; error: unknown }>()
defineEmits<{ retry: [] }>()
const rows = computed(() => filesystems(props.samples ?? []))
const bytes = (v: number | null) => (v === null ? NO_DATA : formatBytes(v))
</script>

<template>
  <PanelCard title="Filesystems">
    <StateMessage v-if="error && !samples" :error="error" @retry="$emit('retry')" />
    <StateMessage v-else-if="samples && rows.length === 0" icon="pi-box" title="No filesystem data" />
    <div v-else class="overflow-x-auto">
      <table class="w-full text-left">
        <thead class="text-ink-2">
          <tr>
            <th scope="col" class="pb-1 font-medium">Mount point</th>
            <th scope="col" class="pb-1 font-medium">Usage</th>
            <th scope="col" class="pb-1 text-right font-medium">Used</th>
            <th scope="col" class="pb-1 text-right font-medium">Free</th>
            <th scope="col" class="pb-1 text-right font-medium">Capacity</th>
          </tr>
        </thead>
        <tbody class="tabular-nums">
          <tr v-for="f in rows" :key="f.mountpoint" class="border-t border-line">
            <td class="py-1.5 pr-3 break-all">{{ f.mountpoint }}</td>
            <td class="py-1.5 pr-3"><UsageMeter :value="f.utilization" :label="`Usage of ${f.mountpoint}`" /></td>
            <td class="py-1.5 pr-3 text-right whitespace-nowrap">{{ bytes(f.used) }}</td>
            <td class="py-1.5 pr-3 text-right whitespace-nowrap">{{ bytes(f.free) }}</td>
            <td class="py-1.5 text-right whitespace-nowrap">{{ bytes(f.limit) }}</td>
          </tr>
        </tbody>
      </table>
    </div>
  </PanelCard>
</template>
