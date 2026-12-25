# 007: Server-side sessions for the dashboard

**Status:** accepted

**Context.** Browser authentication must not expose tokens to scripts and must allow immediate sign-out.

**Decision.** Random opaque session tokens in an `HttpOnly`, `SameSite=Strict` cookie, stored as hashes in the database, valid for 12 hours. Changes additionally need a CSRF token bound to the session. The first administrator is created with a one-time setup token from the server log, so there is no default password.

**Alternatives.** JWTs avoid a database lookup, but cannot be revoked without adding one.

**Consequences.** Each request reads the session table, which is a primary key lookup. The dashboard and API must share an origin; nginx provides that.
