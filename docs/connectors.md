# Connectors

Honest matrix. “Tested” means list/read/write/shell (or compact mode)
worked end to end against a live DeskDoor session URL.

| Client | Status |
| --- | --- |
| Claude (web) | Tested |
| Gemini (web) | Tested (including compact mode) |
| Grok (web) | Tested |
| ChatGPT (web) | **Unsupported** until validated |
| Other MCP clients | Streamable HTTP; untested unless listed |

## General steps

1. Create a session in DeskDoor (pick workspace + freedom level + TTL).
2. Copy the session MCP URL (`/mcp/<token>`).
3. Paste into the client’s custom MCP / connector field.
4. Prefer the lowest freedom level that works for the task.
5. Never paste the URL into an untrusted page (CORS is `*`).

## ChatGPT

Not claimed supported. Do not file “ChatGPT broken” as a DeskDoor bug
until this doc marks it tested.
