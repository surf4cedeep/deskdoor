# Support

DeskDoor is maintained by one person. Honest expectations:

- **Bugs:** open a GitHub issue with the **Bug report** template. Include
  OS, version/commit, freedom level, client, and steps. Never paste a
  session link, token, or key.
- **How-to:** read the [README FAQ](README.md#faq) and
  [docs/](docs/) first. If still stuck, open an issue with label
  `question` (or Discussions, if enabled).
- **Security:** [SECURITY.md](SECURITY.md) — private advisory for
  real holes. Do not post a working exploit in public first.
- **Response time:** best effort. No SLA and no paid tier today.

## Removing DeskDoor (Windows)

Uninstall from Windows Settings → Apps → DeskDoor, or run
`Desinstalar.exe` in the install folder
(`%LOCALAPPDATA%\Programs\DeskDoor`). Close the app first — the
uninstaller cannot remove files that are in use.

By default the uninstaller removes the program, shortcuts, and the
uninstall registry entry, and **keeps your data**:

- `%APPDATA%\deskdoor` — core config, upstream catalog, credential
  vault file, and the embedded Tailscale node state (`tsnet\`).
  Keeping it means reinstalling reuses the same node and hostname;
  no new Tailscale login.
- `%LOCALAPPDATA%\app.deskdoor.desktop` — desktop app/WebView data.

To remove the data too, tick **apagar dados** ("delete data") in the
uninstaller window, or run it silently with
`Desinstalar.exe --desinstalar /S --apagar-dados`. That deletes both
folders above. Deleting `%APPDATA%\deskdoor` destroys the node
identity: the next install creates a **new** Tailscale node and asks
you to authenticate again. The old node still exists in your tailnet
until you remove it in the Tailscale admin console (Machines) — the
uninstaller does not log the node out or delete it there. If you only
want a fresh node without uninstalling, use **Criar novo nó** in the
app instead; it logs the old node out and clears its state.
