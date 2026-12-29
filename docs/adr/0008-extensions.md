# 0008. Extensions reuse the cortex plugin host

- Status: Proposed
- Date: 2026-12-29
- Deciders: XiChan

## Context

majortom needed an extension surface beyond shell hooks, MCP servers, skills
and roles: a way to contribute tools from an isolated process with managed
lifecycle, trust and inspection. cortex v1.75.11 already ships an extension
framework (`agent/extensions`: Registry, Dispatcher, event classes) and an
out-of-process plugin host (`agent/extensions/host`: length-prefixed stdio
protocol, `cortex-plugin.json` discovery, timeouts, crash detection,
`PluginExtension`), plus a session factory option `WithExtensionRegistry` that
exposes registry tools to sessions. The initial design proposed a second
JSON-RPC protocol and manifest; review rejected that as duplicating existing
infrastructure.

## Decision

1. Reuse cortex `extensions.Registry` + `extensions/host`; no new protocol or
   manifest format. majortom adds `internal/app/agent/adapters/extensions` for
   discovery (`~/.majortom/extensions`, `<project>/.mjt/extensions` gated by
   project trust), config merging, host lifecycle and audit.
2. Extension tools are namespaced `ext__<extension>__<tool>` via a thin
   in-process wrapper around `PluginExtension`, and collisions with builtin,
   host, MCP or other extension tools are rejected.
3. Extension tools require manual confirmation by default and are excluded from
   `--yes` auto-approval; explicit grants come only from `approve_tools` in
   `config.toml` (manifest permissions are untrusted). Plan mode and readonly
   profile deny them.
4. Disable revokes registrations immediately (`Registry.UnregisterExtension`)
   and rebuilds the session factory; crashes do not auto-restart in P0.
5. Child processes run without `MAJORTOM_*` or credential-like environment
   variables. Project packages need the existing project trust; the package
   digest is recorded in entries and audit.
6. P0 covers tools, trust, enable/disable/revoke, inspection via `/extensions`
   and audit. Commands, hook gating/transform, context events and provider
   contributions are deferred; hook gating on builtin tools and mutation
   transforms require cortex upstream changes (pipeline hook exposure,
   re-authorization after argument rewrite, command protocol).

## Consequences

- Extension support ships without changing cortex, using the same protocol as
  other cortex hosts.
- Hook/transform integration remains blocked on cortex pipeline work.
- Extension scenarios in the eval suite and archive installation are P1.
