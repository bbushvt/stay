# Changelog

Each release's notes are taken from the matching `## vX.Y.Z` section below and published as
the GitHub release body (see `.github/workflows/release.yml`).

## v0.7.1

### Fixed
- **A STAY tab no longer starves other websockets in Firefox.** Firefox allows one websocket
  handshake in CONNECTING per server IP, and a tab left open across a workspace stop or
  restart kept hung handshakes going for minutes, stalling websockets in every other tab on
  that IP. The client now:
  - probes `api/layout` over HTTP (3s timeout) before opening any terminal websocket;
  - closes any websocket still CONNECTING after 5 seconds;
  - retries with exponential backoff and full jitter, capped at 30 seconds, with only one
    terminal websocket per tab connecting at a time;
  - pauses retries while the tab is hidden and resumes when it becomes visible.
- Panes show "Connecting…" / "Disconnected, retrying in Ns" instead of a blank terminal
  while the connection is down.

### Upgrading
Frontend change inside the binary; it takes effect the next time the daemon starts, which
ends running shells. To pin this release, set `ref=v0.7.1` in your template's
`module "stay"` source.

## v0.7.0

### Added
- **Add tabs and shells from the browser.** A **+** button adds a tab; **⇥** and **⤓** on each
  pane split a new shell to its right or below. Endpoints: `POST /api/tabs`,
  `POST /api/terminals`.
- **Delete shells and tabs.** A **✕** on each pane and tab (`DELETE /api/terminals/{id}`,
  `DELETE /api/tabs/{terminal}`). The last shell can't be deleted (409). Running shells get
  SIGHUP, then SIGKILL after 2 seconds for the shell's whole session. The browser asks first
  when a shell is still running. Websockets of deleted shells close with code 4404 and
  clients don't reconnect.
- **Save layout and Download.** `POST /api/layout/save` writes the live layout to the layout
  file (previous file kept as `.bak`); `GET /api/layout.yaml` downloads it.
  Browser changes are in memory until saved.

### Fixed
- The pane add buttons were covered by the terminal and did nothing.

### Upgrading
This is a daemon change inside the binary. A running daemon is never restarted by the
module, so the new version takes effect the next time the daemon starts. Restarting the
daemon ends running shells. To pin this release, set `ref=v0.7.0` in your template's
`module "stay"` source.

## v0.6.0

### Added
- **`wait_for` terminal option.** A terminal created before a tool finishes installing (for
  example `claude`, installed by another Coder script that runs at the same time) no longer
  starts with "command not found". With `wait_for: claude`, the shell prints
  `stay: waiting for claude...` and polls `PATH` once a second, running the `command` as soon
  as the program appears. After 5 minutes the command runs anyway, so its own error is
  visible. `wait_for` accepts a program name or a path, and needs a `command`.

### Upgrading
This is a daemon change inside the binary. A running daemon is never restarted by the
module, so the new version takes effect the next time the daemon starts (for example after a
workspace restart). Restarting the daemon ends running shells. To pin this release, set
`ref=v0.6.0` in your template's `module "stay"` source (`stay_version` defaults to `latest`).
Add `wait_for` to your layout file's terminal to use it.

## v0.5.0

### Added
- **Image paste.** Pasting an image into a terminal (Ctrl/Cmd-V) uploads it to the
  workspace and types its file path into that terminal, followed by a space and no newline,
  so Claude Code can read it. Text pastes are unchanged. Images are stored in `~/.stay/paste/`
  (mode `0700`) as png, jpg, gif or webp, limited to 20 MB, and deleted after 24 hours
  (checked at startup and hourly). A small note shows while uploading and on failure.
- **`paste:` config section** with `max_size_mb` (default 20) and `retention_hours`
  (default 24) in the layout file.
- **`--debug` flag** logs debug-level messages, such as which pasted files were cleaned up.

### Changed
- **Websocket protocol v2.** Client→server binary frames now start with a type byte
  (`0x00` input, `0x01` image), and `hello` carries `paste_max_bytes`. The frontend and
  daemon ship in one binary, so nothing needs changing on your side.

### Upgrading
This is a frontend and daemon change inside the binary. A running daemon is never restarted
by the module, so the new version takes effect the next time the daemon starts (for example
after a workspace restart). Restarting the daemon ends running shells. To pin this release,
set `ref=v0.5.0` in your template's `module "stay"` source (`stay_version` defaults to
`latest`).

## v0.4.0

### Added
- **About button.** The left end of the tab bar has an **About** button. It opens a small
  dialog with the running STAY version, who created it, a link to the repository and the
  license. Esc or a click outside closes it. `GET /api/layout` now also returns the daemon's
  `version`.
- **MIT license.** The repository now includes a `LICENSE` file (MIT, Bryan Bush).

### Upgrading
This is a frontend and daemon change inside the binary. A running daemon is never restarted
by the module, so the new version takes effect the next time the daemon starts (for example
after a workspace restart). Restarting the daemon ends running shells. To pin this release,
set `ref=v0.4.0` in your template's `module "stay"` source (`stay_version` defaults to
`latest`).

## v0.3.2

### Development
- `mise.toml` now also installs the GitHub CLI (`gh`), used for checking CI and release runs.

### Upgrading
No change to the daemon or the module; nothing needs to be done. To pin this release, set
`ref=v0.3.2` in your template's `module "stay"` source.

## v0.3.1

### Fixed
- **Garbage text after reconnecting.** Reopening the browser could print strings like
  `10;rgb:ffff/ffff/ffff11;rgb:0000/0000/0000` and `2RR0;276;0c` into a terminal. The replayed
  history contains questions programs once asked the terminal (colors, cursor position,
  capabilities); the browser answered them again and the answers were typed into the live
  shell. The browser now ignores those automatic answers while history is replaying. Text
  typed during the brief replay is dropped. Garbage already in a terminal's history stays
  until it scrolls off or the terminal restarts.

### Upgrading
This is a frontend change inside the daemon binary. A running daemon is never restarted by
the module, so the new version takes effect the next time the daemon starts (for example
after a workspace restart). Restarting the daemon ends running shells. To use this release,
set `ref=v0.3.1` in your template's `module "stay"` source (`stay_version` defaults to
`latest`).

## v0.3.0

### Added
- **Copy and paste shortcuts in the terminal.** On Linux and Windows, Ctrl-C copies when text
  is selected (with no selection it still sends an interrupt to the program) and Ctrl-V
  pastes. Ctrl-Shift-C and Ctrl-Shift-V always copy and paste. On macOS, Cmd-C and Cmd-V
  copy and paste, and Ctrl-C always interrupts. Paste uses the browser's native paste event,
  so bracketed paste works and no clipboard permission prompt appears.

### Changed
- Ctrl-V now pastes on Linux and Windows instead of sending the literal-next character
  (`^V`) to the shell. Use Ctrl-Shift-V or your shell's own binding if you relied on it.

### Development
- Added `vitest` (dev dependency) with unit tests for the key handling; `make check` runs it.

### Documentation
- README: the new shortcuts are described under "Using STAY".

### Upgrading
This is a frontend change inside the daemon binary. A running daemon is never restarted by
the module, so the new version takes effect the next time the daemon starts (for example
after a workspace restart). Restarting the daemon ends running shells. To use this release,
set `ref=v0.3.0` in your template's `module "stay"` source (`stay_version` defaults to
`latest`).

## v0.2.0

### Added
- **Layout `size` option.** Any child of a split can set `size: <percent>` (above 0, below
  100) to choose its share of the split, e.g. `{pane: dev, size: 70}`. If every child is
  sized the sizes must add up to 100; otherwise unsized children share the remainder equally.
  Sizes are starting values: you can still drag dividers, and the browser remembers your
  dragged sizes. Changing a `size` in the layout file resets that split to the new values.
- Layout validation errors for `size` (out of range, sizes not adding up, no room for
  unsized children, `size` on a tab root).

### Documentation
- README: a full "Configure terminals and layout" reference with field tables, sizing rules,
  six copy-ready examples and a table of validation errors.
- README and `terraform/README.md`: the `order` and `group` module inputs are explained
  separately (button sort position, and grouping under a named section).
- `docs/SPEC.md` and `examples/layout.yaml` describe `size`.

### Upgrading
Existing layouts keep working unchanged. A running daemon is never restarted by the module,
so the new binary and any layout change take effect the next time the daemon starts (for
example after a workspace restart). Restarting the daemon ends running shells.
To use the new module docs and binary, set `ref=v0.2.0` in your template's `module "stay"`
source (`stay_version` defaults to `latest`).

## v0.1.0

Initial release: persistent browser terminals backed by a Go daemon, tabs and splits, YAML
layout, Coder Terraform module, GoReleaser releases.
