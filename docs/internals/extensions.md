# Extensions

Extensions add tools to the agent from an isolated child process. majortom
reuses cortex's extension host (`agent/extensions` and `agent/extensions/host`)
instead of defining its own protocol: the plugin speaks the cortex
length-prefixed stdio frame protocol (initialize / tools/list / tools/call /
hooks/emit / resources/list / shutdown), and its tools are registered in the
cortex `extensions.Registry` that the session factory consumes.

Code: `internal/app/agent/adapters/extensions` (discovery, trust, host
lifecycle, registry, audit), `internal/app/agent/core/extensions.go`
(runtime wiring, tool policy, `/extensions` summary), `policy/bridge.go`
(approval rules for extension tools).

## Package layout

```
~/.majortom/extensions/<name>/       # user level
<project>/.mjt/extensions/<name>/    # project level (trusted projects only)
  cortex-plugin.json                 # manifest: name, version, description, entry, args, env
  <entry executable>
```

- `entry` must stay inside the package directory, be a regular file and (on
  Unix) be executable; symlink escapes are rejected.
- Each package is identified by its manifest `name` (letters, digits, `_`, `-`,
  `.`). Project packages override user packages with the same name.
- Project packages load only when the project is trusted (`/trust on`,
  `trust_project = true`, or `MAJORTOM_TRUST_PROJECT=1`); otherwise they show
  status `untrusted` and never start.
- A package digest (sha256 of manifest + entry) is recorded in snapshots and
  audit entries so changes are visible.

## Tool naming and policy

Plugin tools are exposed to the model as `ext__<extension>__<tool>`. The prefix
prevents shadowing builtin, host or MCP tools; collisions and invalid names are
rejected and mark the extension `error`.

- Extension tools are **never** auto-approved by the model or by `--yes`:
  the session tool policy puts them in `ApprovalRequired`, and the approval
  bridge sets `DefaultDeny` for them so only a human decision or an explicit
  grant allows execution.
- Explicit grants live in `config.toml`:

  ```toml
  [[extensions]]
  name = "builder"
  approve_tools = ["echo", "ext__builder__lint", "ext__builder__*"]
  ```

  Raw tool name, full namespaced name, or a trailing `*` pattern are accepted.
  Manifest `capabilities`/self-declared permissions are not consulted.
- Plan mode and the `readonly` permission profile deny extension tools.
- Extension tools pass through the normal validation, loop guard, dedup and
  audit pipeline; tool calls are audited like builtin tools (`Event:"tool"`),
  lifecycle events use `Event:"extension"`.

## Configuration

`[[extensions]]` entries in `config.toml`:

| Key | Meaning |
|---|---|
| `name` | package name (matches a discovered package, or the manifest name with `path`) |
| `path` | optional explicit package directory (relative to workspace or absolute) |
| `enabled` | default `true`; `false` skips loading (status `disabled`) |
| `env` | extra `KEY=VALUE` entries appended to the sanitized environment |
| `timeout_seconds` | protocol request timeout for this extension |
| `approve_tools` | explicit auto-approval grants (see above) |

Environment: child processes inherit the current environment minus `MAJORTOM_*`
and variables whose names contain `API_KEY`, `TOKEN`, `SECRET` or `PASSWORD`;
manifest/config `env` entries are appended.

Discovery and startup happen when the runtime is created. Per-package failures
(invalid manifest, entry missing/not executable, handshake failure, tool name
collision) are recorded on the entry (status `error`) and never prevent the
runtime from starting. A crashed plugin does not auto-restart in this phase.

## Runtime management

- `/extensions` (TUI, plain REPL, web console, WS handler) prints every entry:
  name, status, source, version, directory, digest, tools, grants and errors.
- `Runtime.SetExtensionEnabled(ctx, name, enabled)` revokes the registrations
  immediately (the plugin is shut down on disable) and rebuilds the session
  factory so active sessions stop seeing the tools. Enable starts the host
  again. Per-session runtimes share the parent's manager; closing the parent
  closes all hosts.
- Audit log entries (`event: "extension"`) cover load, untrusted, disabled,
  enable/disable, error and close.

## Limits (P0)

- Tools only: extension commands, hook gating/transform, context/compaction
  hooks and resources are not wired into majortom yet. The cortex factory's
  session extension event bridge is notification-only; `before_tool` gating for
  builtin tools needs upstream pipeline hooks (see the extensions design
  review in `docs/adr/0008-extensions.md`).
- No archive installation, marketplace or settings-panel UI yet.
- Non-interactive hosts share the parent runtime's loaded extensions; project
  extensions still require project trust.
