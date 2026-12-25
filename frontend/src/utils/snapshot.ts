import type { LatestSample } from '@/types/api'

export interface FilesystemRow {
  mountpoint: string
  used: number | null
  free: number | null
  limit: number | null
  utilization: number | null
}

/** Pivots the latest filesystem samples into one row per mount point. */
export function filesystems(samples: LatestSample[]): FilesystemRow[] {
  const rows = new Map<string, FilesystemRow>()
  for (const s of samples) {
    const mountpoint = s.attributes.mountpoint
    if (!mountpoint) continue
    const row = rows.get(mountpoint) ?? { mountpoint, used: null, free: null, limit: null, utilization: null }
    if (s.metric === 'system.filesystem.limit') row.limit = s.value
    if (s.metric === 'system.filesystem.utilization') row.utilization = s.value
    if (s.metric === 'system.filesystem.usage' && s.attributes.state === 'used') row.used = s.value
    if (s.metric === 'system.filesystem.usage' && s.attributes.state === 'free') row.free = s.value
    rows.set(mountpoint, row)
  }
  return [...rows.values()].sort((a, b) => (b.utilization ?? 0) - (a.utilization ?? 0))
}
