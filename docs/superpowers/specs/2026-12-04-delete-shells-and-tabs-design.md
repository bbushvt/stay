# Delete shells and tabs — short design

## Why
Shells and tabs can now be added from the browser. People add extras for temporary work
and need to shut them down again. Anything that is only hidden would keep running, so
deleting must kill the process.

## Goals
- Delete a single shell: kills its process and removes its pane. The sibling pane takes
  the space (a split left with one child collapses into that child).
- Delete a tab: kills every shell in it and removes the tab.
- Refuse to delete the last shell. Consequently the last tab can't be deleted either; a tab
  with one shell can go while another tab remains.
- A refused or failed delete changes nothing.
- Other browsers viewing a deleted shell are disconnected cleanly and don't retry forever.

## Non-goals / anti-goals
- No undo, no trash. Delete is final for the running process.
- Closing a browser must still never kill anything; only an explicit delete does.
- Deleting does not touch the layout file until the user clicks **Save layout**
  (same as adds; the previous file is kept as `.bak`).

## Approaches considered
1. **Two endpoints, each one atomic step (chosen).** `DELETE /api/terminals/{id}` and
   `DELETE /api/tabs/{terminal}`. The "last shell" rule is easy to enforce in one step.
2. One endpoint, shells only; UI deletes a tab's shells one by one. Smaller server, but not
   atomic (half-deleted tabs on failure) and the last-shell rule gets awkward. Rejected.
3. Hide without killing. Contradicts "shut them down". Rejected.

## Design
- **API.** Both require same-origin (403 otherwise). No body, so no JSON content-type
  check; a cross-site `<form>` can't send DELETE. Each returns the new layout (as the add
  endpoints do), 404 for an unknown id, 409 when it would remove the last shell.
  *My call:* a tab is addressed by the id of any terminal it shows, since tabs have no
  server-side id and an index would race between browsers.
- **`config.Live`.** `RemoveTerminal(id)` and `RemoveTab(terminal)`: clone the config,
  remove from the tree (collapse single-child splits, drop empty tabs), remove from
  `Terminals`, run `Validate`, then ask the manager to remove, and adopt only on success.
  Redistributing sizes: drop sibling sizes as `splitPane` does, so they share evenly.
- **`terminal.Manager`.** `Remove(ids ...string)` closes the sessions and forgets them.
  Closing a session ends its `Done()`; the websocket handler already tells clients the
  shell exited. *My call:* add a distinct close reason ("removed") so the frontend doesn't
  offer Restart or reconnect for a deleted shell, and re-fetches the layout instead.
- **Frontend.** ✕ on each pane (next to the add buttons) and ✕ on each tab on hover.
  Both are hidden when it's the last shell or last tab. Confirm only when the process is
  still running (exited shells delete without asking). After success, replace the layout
  state; if the active tab was deleted, select a neighbour.
- **Docs.** Update `docs/SPEC.md` §3a and the HTTP API line in `CLAUDE.md`.

## Constraints and known wrinkles
- Frontend tab ids are `tab<index>` and split sizes are stored in localStorage under keys
  built from them, so deleting a tab shifts later tabs' ids and may reset their remembered
  split sizes in that browser. Accepted for now; not worth a stable-id change.
- A browser that doesn't know about the delete (another window) learns at its next
  websocket event or reload; it must not loop on reconnect.

## Tests
Table tests for `Live` (collapse cases, last-shell refusal, unknown ids, atomicity),
`Manager.Remove`, and `httptest` handler tests (403, 404, 409, success, websocket closed
for a deleted shell). No browser needed.

## Left to the builder
Exact wording of the confirm text, button glyphs, and the websocket close code number.
