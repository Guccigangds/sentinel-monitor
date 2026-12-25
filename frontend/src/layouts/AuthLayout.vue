<script setup lang="ts">
import SentinelLogo from '@/components/common/SentinelLogo.vue'
import { useUiStore } from '@/stores/ui'
useUiStore() // applies the saved theme
defineProps<{ title: string; text?: string }>()
</script>

<template>
  <main class="flex min-h-screen items-center justify-center p-4">
    <div class="w-full max-w-sm">
      <div class="mb-5 flex items-center gap-2 text-lg font-semibold"><SentinelLogo />Sentinel Observability</div>
      <div class="panel p-5">
        <h1 class="text-lg font-semibold">{{ title }}</h1>
        <p v-if="text" class="mt-1 text-ink-2">{{ text }}</p>
        <div class="mt-4"><slot /></div>
      </div>
    </div>
  </main>
</template>
