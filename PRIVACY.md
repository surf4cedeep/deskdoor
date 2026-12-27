# Privacy

DeskDoor has no telemetry, no analytics and no account of its own.

- Nothing runs when the app is closed. No daemon, no startup entry.
- Sessions, approvals and the action stream live on your machine.
  Undo snapshots live in RAM only and die with the session.
- The tunnel is your own Tailscale node, embedded in the app, under
  your account. Session traffic goes through your tailnet and Funnel;
  DeskDoor operates no server in between.
- What the AI sees is what you gave the session: the folder, the level,
  and whatever it reads or runs inside that grant. That content goes to
  the AI provider you connected, under their terms — DeskDoor does not
  add a copy anywhere else.
- Optional relay mode sends session traffic through the relay URL you
  configured (self-hosted `deskdoor-relay` keeps tunnels in RAM only,
  no payload logs). No hosted DeskDoor relay exists today.
- Settings stay in the app's local data folder on your machine.

If a future premium feature ever changes any of this, it will say so
before you turn it on, not after.
