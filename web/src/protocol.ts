// Mirrors internal/server/protocol.go; see docs/SPEC.md §3.

// Websocket close code for a deleted terminal; mirrors CloseRemoved in
// internal/server/protocol.go. Keep in sync.
export const CLOSE_REMOVED = 4404;

export type ClientMessage = { type: "resize"; cols: number; rows: number; redraw?: boolean };

export type ServerMessage =
  | { type: "hello"; version: number; id: string; name: string; paste_max_bytes?: number }
  | { type: "sync"; state: "start" | "end" }
  | { type: "exit"; code: number }
  | { type: "paste_result"; path: string }
  | { type: "paste_error"; message: string };

export function terminalSocketURL(id: string): string {
  // Relative to the page so it works behind any proxy path prefix.
  const url = new URL(`ws/terminals/${encodeURIComponent(id)}`, window.location.href);
  url.protocol = url.protocol === "https:" ? "wss:" : "ws:";
  return url.toString();
}
