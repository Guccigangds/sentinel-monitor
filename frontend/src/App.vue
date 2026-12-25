<script setup lang="ts">
import ConfirmDialog from 'primevue/confirmdialog'
import Toast from 'primevue/toast'
</script>

<template>
  <RouterView />
  <Toast position="bottom-right" />
  <ConfirmDialog class="w-[28rem] max-w-[calc(100vw-2rem)]" />
</template>
