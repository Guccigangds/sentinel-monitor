# Sentinel dashboard

Vue 3, TypeScript, Vite, Pinia, PrimeVue 4 (see ADR 008 for the version), Tailwind CSS and ECharts.

```sh
npm ci
SENTINEL_DEV_BACKEND=http://localhost:18080 npm run dev   # proxies /api to the backend
npm run format:check && npm run lint && npm run typecheck && npm test && npm run build
```

| Folder | Contents |
|---|---|
| `services` | `http.ts`: the only place that calls `fetch`; `api.ts`: one typed function per endpoint |
| `types/api.ts` | API contracts, matching `docs/api/openapi.yaml` |
| `stores` | Session, live updates, time range, theme, metric catalogue |
| `composables` | `useLiveQuery` (load, refresh, cancel), `useMetricChart`, `useAction` (submit, toast, field errors) |
| `components`, `layouts`, `pages` | Pages compose panels; panels own their data |
| `utils` | Pure functions: formatting, chart options, forms |

**Live updates.** `stores/live.ts` holds one event stream. Events carry no data, only "metrics, hosts or alerts changed"; `useLiveQuery` then refetches what is on screen, at a rate suited to the time range and never in hidden tabs. If the stream fails, polling every 15 s takes over until it returns.

**Conventions.** Missing readings are shown as "–", never as 0. State is always given as icon and text, not colour alone. Every chart has a table view. Session tokens never reach JavaScript; only the theme and sidebar state are kept in `localStorage`.
