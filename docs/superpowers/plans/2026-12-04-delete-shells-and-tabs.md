# Delete Shells and Tabs Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Let the browser delete a single shell or a whole tab, killing the processes, while never allowing the last shell to be deleted.

**Architecture:** `config.Live` computes the new layout on a clone (tree removal, collapse single-child splits, validate), then tells `terminal.Manager` to remove and kill the sessions, then adopts the clone. Two same-origin `DELETE` endpoints expose it. A websocket attached to a removed shell is closed with code 4404 so the frontend stops retrying and refetches the layout.

**Tech Stack:** Go (`net/http`, `coder/websocket`), React/TypeScript, vitest. No new dependencies.

**Spec:** `docs/superpowers/specs/2026-12-04-delete-shells-and-tabs-design.md`

## Global Constraints

- No new dependencies (CLAUDE.md: ask first).
- Frontend URLs are relative, no leading `/`.
- Keep `internal/server/protocol.go` and `web/src/protocol.ts` in sync.
- Tests must not need a browser; websocket tests use `coder/websocket` against `httptest`; shells in tests use `/bin/sh` with a temp dir.
- Process-affecting requests must be same-origin (403 otherwise).
- Delete never touches the layout file; only **Save layout** does.
- Test commands: `go test -race ./...`, `cd web && npx vitest run`, `make check` before the final commit.
- The working tree has an uncommitted `z-index: 20` change in `web/src/style.css` (pane buttons fix). Task 5 commits `style.css` and so includes it; mention that in the commit message.

## Review Focus

1. A shell ignoring SIGHUP (`trap '' HUP`) must still die after delete — SIGKILL fallback (Task 1 test).
2. Two browsers delete the same shell: the second gets 404 and its UI refetches the layout instead of showing a stale pane (Task 3 test; Task 5 behaviour).
3. A websocket attached to the deleted shell gets close code 4404, not "exit"/reconnect (Task 3 test).
4. Deleting inside nested splits: `split(h)[A, split(v)[B, C]]` minus B becomes `split(h)[A, C]`, keeping the outer split's size (Task 2 test).
5. Deleting a tab before the active tab keeps the same tab selected despite index-based ids (Task 4 test).

---

### Task 1: Manager.Remove with kill fallback

**Files:**
- Modify: `internal/terminal/manager.go` (add `Remove`)
- Modify: `internal/terminal/session.go` (add `Kill`, `killGrace`)
- Test: `internal/terminal/manager_test.go`

**Interfaces:**
- Produces: `func (m *Manager) Remove(ids ...string)` — forgets the terminals (unknown ids ignored), hangs up each session, and SIGKILLs its process group if it is still alive after `killGrace`. `func (s *Session) Kill()` — SIGKILL to the process group. `var killGrace = 2 * time.Second` (package var, like `waitPoll`).

- [ ] **Step 1: Write failing tests** in `manager_test.go`: `TestRemoveForgetsAndStops` (start two `/bin/sh` terminals; `Remove("a")`; `Get("a")` is not ok, `List()` has only `b`, session `a`'s `Done()` closes within 3s) and `TestRemoveKillsHupIgnoringShell` (set `killGrace = 200ms`; terminal with `Command: "trap '' HUP; sleep 300"`; wait for the trap to be active by `Attach`ing and reading output until the prompt, or sleeping 300ms; `Remove`; `Done()` closes within 3s).
- [ ] **Step 2: Run** `go test -race ./internal/terminal -run Remove` — expect FAIL (undefined `Remove`).
- [ ] **Step 3: Implement** `Remove` and `Kill` as specified. `Remove` deletes from `order`, `defs`, `sess` under the lock, then outside the lock calls `Close()` on each removed session and starts one goroutine per session that waits on `Done()` or `killGrace`, calling `Kill()` on timeout.
- [ ] **Step 4: Run** `go test -race ./internal/terminal` — expect PASS.
- [ ] **Step 5: Commit** `git add internal/terminal && git commit -m "terminal: Manager.Remove hangs up then kills removed shells"` (add the Co-Authored-By line from the session instructions).

### Task 2: Live.RemoveTerminal / RemoveTab

**Files:**
- Modify: `internal/config/live.go`
- Test: `internal/config/live_test.go` (create; reuse any existing test helper for building a `Live` with a real `terminal.Manager`, see `config_test.go`)

**Interfaces:**
- Consumes: `terminal.Manager.Remove` (Task 1), existing `Live.add` patterns, `Config.clone`, `Config.Validate`, `ErrInvalid`.
- Produces: `var ErrNotFound = errors.New("not found")`, `var ErrLast = errors.New("cannot delete the last shell")`; `func (l *Live) RemoveTerminal(id string) (Layout, error)`; `func (l *Live) RemoveTab(terminal string) (Layout, error)` where `terminal` is the id of any terminal shown by the tab. Both return the new layout; `ErrNotFound` if the id is unknown (tab: no tab shows it); `ErrLast` if the result would have zero tabs. On any error nothing changes: no session killed, config untouched.
- Internal: `func removePane(n *Node, id string) (kept bool)` — removes the pane showing `id` from the tree; a split left with one child is replaced by that child, which inherits the split's `Size`; when a child is removed, the remaining siblings' `Size` is zeroed (even share, as `splitPane` does); returns false when `n` itself disappears.

- [ ] **Step 1: Write failing table tests** `TestRemoveTerminal` and `TestRemoveTab` asserting resulting `Layout.Tabs` and `Terminals`:
  - pane in a 2-child split → split replaced by the sibling pane, inheriting the split's `Size`;
  - `split(h)[A, split(v)[B, C]]` minus B → `split(h)[A, C]` with sizes zeroed;
  - only pane of a tab, another tab exists → tab dropped;
  - only pane of the only tab → `ErrLast`, config and manager unchanged;
  - unplaced terminal (in `Terminals` but no tab) → removed from `Terminals`, tabs unchanged;
  - unknown id → `ErrNotFound`;
  - `RemoveTab` kills all its shells (`mgr.Get` not ok for each) and refuses the only tab with `ErrLast`.
- [ ] **Step 2: Run** `go test -race ./internal/config -run Remove` — expect FAIL.
- [ ] **Step 3: Implement** both methods: lock, clone, remove, check zero tabs → `ErrLast`, `Validate` (wrap failure with `invalid`), call `l.terms.Remove(ids...)`, adopt the clone, return its layout. The Manager call comes last so a refused delete kills nothing.
- [ ] **Step 4: Run** `go test -race ./internal/config` — expect PASS.
- [ ] **Step 5: Commit** `config: Live.RemoveTerminal and RemoveTab`.

### Task 3: HTTP endpoints and websocket close

**Files:**
- Modify: `internal/server/server.go` (routes, handlers, `replyLayout` error mapping, `finish`)
- Modify: `internal/server/protocol.go` (const), `web/src/protocol.ts` (mirror)
- Test: `internal/server/layout_edit_test.go`

**Interfaces:**
- Consumes: `Live.RemoveTerminal`, `Live.RemoveTab`, `ErrNotFound`, `ErrLast`.
- Produces: `DELETE /api/terminals/{id}` and `DELETE /api/tabs/{terminal}` returning the layout JSON like the add endpoints. Status: 403 cross-origin, 404 `ErrNotFound`, 409 `ErrLast`, 200 otherwise. `const CloseRemoved websocket.StatusCode = 4404` in `protocol.go` (reason string "removed"); `export const CLOSE_REMOVED = 4404` in `protocol.ts`.
- `finish` closes with `CloseRemoved` when the terminal id is no longer known to the Manager (check with `terms.Get(id)`), instead of sending `exit`. Change its signature as needed.

- [ ] **Step 1: Write failing tests** (reuse `postJSON`-style helpers; add a `del(t, url, hdr)` helper): `TestDeleteShell` (add a tab with shell `x`, delete `x` → 200, layout has one tab, `mgr.Get("x")` not ok), `TestDeleteTab` (add tab with two shells via split, `DELETE /api/tabs/<either id>` → both gone), `TestDeleteRejects` (cross-origin 403; unknown id 404; the only shell `main` 409 and still present; deleting `x` twice → 200 then 404), `TestDeleteClosesWebsocket` (dial `/ws/terminals/x`, read until the `sync end`, delete `x`, next read fails with `websocket.CloseStatus(err) == 4404`).
- [ ] **Step 2: Run** `go test -race ./internal/server -run Delete` — expect FAIL.
- [ ] **Step 3: Implement** the routes, handlers (same-origin via `sameOrigin`, then call the Live method, reply through `replyLayout` extended with the two new errors), and the `finish` change.
- [ ] **Step 4: Run** `go test -race ./...` — expect PASS.
- [ ] **Step 5: Commit** `server: DELETE endpoints for shells and tabs; close 4404 for removed shells`.

### Task 4: Frontend helpers and API

**Files:**
- Modify: `web/src/layout.ts`, `web/src/api.ts`
- Test: `web/src/layout.test.ts` (create)

**Interfaces:**
- Produces in `layout.ts`: `export function shellCount(tabs: Tab[]): number` (total panes across tabs); `export function selectAfterTabDelete(activeId: string, deletedIndex: number, newTabCount: number): string` — ids are `tab<index>`; same tab stays selected (index shifts down when `deletedIndex` is before it); if the active tab itself was deleted, select the neighbour that took its index, clamped to `newTabCount - 1`.
- Produces in `api.ts`: `deleteShell(id: string): Promise<Layout>`, `deleteTab(terminal: string): Promise<Layout>` (both `DELETE` via a shared `request(method, url)` helper that throws `Error(text)` on non-2xx, and return `toLayout(...)`), and `fetchTerminals(): Promise<{id: string; exited: boolean}[]>` from `GET api/terminals`.

- [ ] **Step 1: Write failing vitest tests**: `shellCount` over a tree with nested splits; `selectAfterTabDelete("tab2", 0, 2) === "tab1"`, `("tab1", 2, 2) === "tab1"`, `("tab1", 1, 2) === "tab1"` (neighbour took index 1), `("tab2", 2, 2) === "tab1"` (clamped).
- [ ] **Step 2: Run** `cd web && npx vitest run layout` — expect FAIL.
- [ ] **Step 3: Implement** the functions above.
- [ ] **Step 4: Run** `cd web && npx vitest run && npx tsc --noEmit` — expect PASS, no type errors.
- [ ] **Step 5: Commit** `web: delete API calls and tab-selection helpers`.

### Task 5: Delete UI

**Files:**
- Create: `web/src/actions.ts` (a `PaneActions` React context)
- Modify: `web/src/Panes.tsx`, `web/src/App.tsx`, `web/src/Terminal.tsx`, `web/src/style.css`

**Interfaces:**
- Consumes: Task 4 helpers, `CLOSE_REMOVED`.
- Produces: `PaneActions` context value `{ split(beside, direction): void; remove(id): void; gone(): void; canDelete: boolean }`, replacing `SplitContext` (move its use to the new context). `canDelete` is `shellCount(tabs) > 1`.

- [ ] **Step 1: Wire the context**: `App` provides it; `Pane` renders a ✕ button (`title="Delete this shell"`) after the add buttons only when `canDelete`; `Pane` keys `<Terminal key={id} …>` so a pane showing a different terminal remounts. `Terminal` calls `gone()` and does not reconnect when the socket closes with `CLOSE_REMOVED`.
- [ ] **Step 2: Tab ✕**: each tab button gets a ✕ (`title="Delete this tab"`, `stopPropagation` on click) shown on hover, hidden when only one tab remains. It calls `deleteTab(firstTerminalOf(tab))`.
- [ ] **Step 3: Confirm and apply**: `remove(id)` and the tab ✕ call `fetchTerminals()` first and use `window.confirm` only when a targeted shell has `exited === false` (wording: say the processes will be killed). On success `setTabs(layout.tabs)` and, for tab deletes, `select(selectAfterTabDelete(...))`. On any failure (including 404/409) show the error with the existing `flash(text, true)` and refetch the layout with `fetchLayout()` so the UI reflects the server. `gone()` also refetches the layout.
- [ ] **Step 4: Style** the ✕ buttons consistently with `.pane-add button` (same hover reveal) and the tab ✕ (small, muted, visible on `.tab:hover`).
- [ ] **Step 5: Verify** `cd web && npx tsc --noEmit && npx vitest run` pass, then `make build`, restart the dev server on 7682 (the one started earlier in this session only), and check by hand: delete an extra shell (split collapses), delete a tab, last-shell ✕ absent, two browser windows (delete in one; the other refetches), deleting a running shell prompts and an exited one doesn't.
- [ ] **Step 6: Commit** `web: delete buttons for shells and tabs` (message notes it includes the pane-button z-index fix).

### Task 6: Docs and final check

**Files:**
- Modify: `docs/SPEC.md` (§3a endpoints; websocket close code 4404 in §3), `CLAUDE.md` (HTTP API line)

- [ ] **Step 1:** Document `DELETE /api/terminals/{id}` and `DELETE /api/tabs/{terminal}` (status codes, last-shell rule, kill with SIGKILL fallback after 2s) and close code 4404.
- [ ] **Step 2:** Run `make check` — expect all green.
- [ ] **Step 3: Commit** `docs: delete endpoints`.
