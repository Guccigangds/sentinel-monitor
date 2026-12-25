import { useConfirm } from 'primevue/useconfirm'
import { ref } from 'vue'
import { useAction } from './useAction'
import { api } from '@/services/api'
import type { Enrollment, Host } from '@/types/api'

/** Credential and removal actions shared by the host list and host page. */
export function useHostActions(changed: () => void, removed: () => void = changed) {
  const confirm = useConfirm()
  const { run } = useAction()
  const enrollment = ref<Enrollment | null>(null)

  function ask(header: string, message: string, label: string, accept: () => void) {
    confirm.require({
      header,
      message,
      accept,
      acceptProps: { label, severity: 'danger' },
      rejectProps: { label: 'Cancel', severity: 'secondary', text: true },
    })
  }
  const rotate = (h: Host) =>
    ask(
      `Rotate the token of ${h.display_name}?`,
      'The current token stops working immediately. The agent reports again once it is configured with the new one.',
      'Rotate token',
      () => void run(async () => (enrollment.value = await api.rotateAgent(h.id))).then((ok) => void (ok && changed())),
    )
  const revoke = (h: Host) =>
    ask(
      `Revoke the agent of ${h.display_name}?`,
      'The agent can no longer send data. The host and its history are kept.',
      'Revoke agent',
      () => void run(() => api.revokeAgent(h.id), 'Agent revoked').then((ok) => void (ok && changed())),
    )
  const remove = (h: Host) =>
    ask(
      `Remove ${h.display_name}?`,
      'This deletes the host with all its metrics and alerts. It cannot be undone.',
      'Remove host',
      () => void run(() => api.deleteHost(h.id), 'Host removed').then((ok) => void (ok && removed())),
    )

  function menu(h: Host) {
    return [
      { label: 'Rotate token', icon: 'pi pi-refresh', command: () => rotate(h) },
      { label: 'Revoke agent', icon: 'pi pi-ban', disabled: h.agent_status === 'revoked', command: () => revoke(h) },
      { separator: true },
      { label: 'Remove host', icon: 'pi pi-trash', command: () => remove(h) },
    ]
  }
  return { enrollment, menu }
}
