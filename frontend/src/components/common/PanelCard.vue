<script setup lang="ts">
defineProps<{ title: string; hint?: string }>()
</script>

<template>
  <section class="panel flex min-w-0 flex-col">
    <header class="flex min-h-10 items-center gap-2 border-b border-line px-3 py-1.5">
      <h2 class="truncate font-semibold">{{ title }}</h2>
      <span v-if="hint" class="truncate text-ink-3">{{ hint }}</span>
      <div class="ml-auto flex items-center gap-1"><slot name="actions" /></div>
    </header>
    <div class="min-h-0 flex-1 p-3"><slot /></div>
  </section>
</template>
