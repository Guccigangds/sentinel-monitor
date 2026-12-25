<script setup lang="ts">
import StateMessage from '@/components/common/StateMessage.vue'
</script>

<template>
  <StateMessage icon="pi-compass" title="This page does not exist">
    <RouterLink to="/dashboard" class="text-accent hover:underline">Go to the overview</RouterLink>
  </StateMessage>
</template>
