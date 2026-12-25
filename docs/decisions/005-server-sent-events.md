# 005: Server-Sent Events carrying hints

**Status:** accepted

**Context.** The dashboard should update by itself. Data only flows from server to browser.

**Decision.** One SSE stream per browser tab announcing only *what kind* of data changed. The browser refetches through the normal API, and polls every 15 s if the stream is unavailable.

**Alternatives.** WebSockets are bidirectional, which is not needed, and handle proxies and reconnects less simply. Sending the readings themselves would create a second data path with its own filtering and authorisation, and ordering problems after reconnects.

**Consequences.** Missed events do no harm. There is an additional request per update, limited by merging events and by refreshing long ranges less often. The hub lives in memory, so several backend instances would need PostgreSQL `LISTEN/NOTIFY` or similar.
