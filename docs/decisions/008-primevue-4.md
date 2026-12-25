# 008: PrimeVue 4, not 5

**Status:** accepted

**Context.** The project is MIT-licensed and asks for PrimeVue. From version 5, PrimeVue is distributed under a commercial licence and needs a licence key.

**Decision.** Pin `primevue` 4.5.5, `@primeuix/themes` 2.0.3 and `primeicons` 7.0.0, the last MIT releases, without version ranges.

**Consequences.** Anybody can build and share Sentinel freely. New features and eventually fixes will not arrive. PrimeVue is used through its public components in our own wrappers and theme, which limits the work if it must be replaced.
