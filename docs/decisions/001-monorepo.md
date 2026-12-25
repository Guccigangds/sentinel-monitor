# 001: One repository

**Status:** accepted

**Context.** Agent, backend and dashboard share one API and are released together by a small team.

**Decision.** One repository. Agent and backend are separate Go modules, so the agent does not inherit the server's dependencies.

**Consequences.** An API change and its clients fit in one commit, and one CI run tests them together. The ingestion types exist twice (agent and backend) on purpose: the wire format, not a shared package, is the contract, because old agents must keep working with new servers.
