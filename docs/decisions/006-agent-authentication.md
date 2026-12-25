# 006: One bearer token per agent

**Status:** accepted

**Context.** An agent runs on machines that may be compromised. Losing one must not affect others.

**Decision.** An administrator creates a host and receives a random 256-bit token once. The server stores its SHA-256 hash. The token is tied to one host; rotating or revoking takes effect at the next request.

**Alternatives.** A shared enrollment key is easier to roll out but lets any holder add hosts. Mutual TLS is stronger but requires running a certificate authority. A slow password hash is unnecessary for 256 bits of randomness and would burden every request.

**Consequences.** Hosts are added one at a time. The token travels with each request, so TLS is needed beyond a trusted network. A stolen token allows false data for one host, not reading anything.
