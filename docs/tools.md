# Tools

Native tools are exposed over Streamable HTTP MCP (`tools/list`,
`tools/call`). Aggregated upstream tools are prefixed `alias__` and
never override native names.

## Filesystem

| Tool | Role |
| --- | --- |
| `fs_list` / `fs_glob` | List / glob (gitignore-aware where applicable) |
| `fs_read` | Read (batch supported) |
| `fs_write` / `fs_patch` | Write / atomic multi-file patch |
| `fs_manage` | Delete / move |
| `fs_search` | Pure-Go search; skips protected paths |
| `fs_read_image` | Image block for MCP clients |

## Shell and processes

| Tool | Role |
| --- | --- |
| `shell_exec` | Shell under policy / approval |
| `proc_start` / `proc_read` / `proc_stop` | Background processes; killed on STOP ALL |

## Typed (no shell)

| Tool | Role |
| --- | --- |
| `git_read` | `status`, `diff`, `log`, `branch` |
| `test_run` | `go`, `cargo`, `npm`, `pytest` |
| `check_run` | Presets `build` / `typecheck` / `lint` / `test` or `bin`+`args` |

## Session coordination

| Tool | Role |
| --- | --- |
| `blackboard_read` / `blackboard_write` | In-RAM notes per workspace |
| `session_handoff` | Structured handoff bundle |

Solo sessions can hide blackboard/handoff. Optional **compact mode**
exposes only `deskdoor_read` + `deskdoor_act` so web clients approve once.

## Aggregation rules

- Local stdio + remote Streamable HTTP upstreams.
- Schema pin (name/description/inputSchema hash); drift blocks until
  re-approved.
- Credentials only in OS vault (DPAPI / Secret Service).
- `sampling` rejected; resources/prompts omitted.
