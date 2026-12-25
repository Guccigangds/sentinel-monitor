<script setup lang="ts">
defineProps<{ id: string; label: string; error?: string; hint?: string }>()
</script>

<template>
  <div>
    <label :for="id" class="field-label">{{ label }}</label>
    <slot />
    <p v-if="error" class="field-error" role="alert">{{ error }}</p>
    <p v-else-if="hint" class="mt-1 text-[0.86rem] text-ink-3">{{ hint }}</p>
  </div>
</template>
