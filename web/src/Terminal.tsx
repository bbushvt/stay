import { useContext, useEffect, useRef, useState } from "react";
import { Terminal as XTerm } from "@xterm/xterm";
import { FitAddon } from "@xterm/addon-fit";
import { WebglAddon } from "@xterm/addon-webgl";
import { ClipboardAddon } from "@xterm/addon-clipboard";
import { WebLinksAddon } from "@xterm/addon-web-links";
import "@xterm/xterm/css/xterm.css";
import { restartTerminal } from "./api";
import { isMac, keyAction } from "./keys";
import { decidePaste, encodeImage, encodeInput, pathInput } from "./paste";
import { PaneActionsContext } from "./actions";
import { type ClientMessage, type ServerMessage } from "./protocol";
import { type StatusEvent, connectTerminal } from "./connection";

// `active` is whether this pane's tab is showing. Hidden terminals stay
// connected (no replay on every tab switch) but skip fitting while zero-sized.
export function Terminal({ id, active }: { id: string; active: boolean }) {
  const host = useRef<HTMLDivElement>(null);
  const focusRef = useRef<() => void>(() => {});
  const { gone } = useContext(PaneActionsContext);
  const goneRef = useRef(gone);
  goneRef.current = gone;
  const [exitCode, setExitCode] = useState<number | null>(null);
  const [generation, setGeneration] = useState(0);
  const [conn, setConn] = useState<StatusEvent>({ status: "connecting" });
  const [now, setNow] = useState(() => Date.now());
  // Image paste feedback: shown while uploading and briefly on failure.
  const [pasteStatus, setPasteStatus] = useState<{ kind: "uploading" | "error"; text: string } | null>(null);

  useEffect(() => {
    const el = host.current!;
    setExitCode(null);
    const term = new XTerm({
      cursorBlink: true,
      fontFamily: 'ui-monospace, "SF Mono", Menlo, Consolas, monospace',
      fontSize: 14,
      scrollback: 5000,
      allowProposedApi: true,
    });
    const fit = new FitAddon();
    term.loadAddon(fit);
    term.loadAddon(new ClipboardAddon());
    term.loadAddon(new WebLinksAddon());
    term.open(el);
    try {
      const gl = new WebglAddon();
      gl.onContextLoss(() => gl.dispose());
      term.loadAddon(gl);
    } catch {
      // WebGL unavailable: xterm falls back to its DOM/canvas renderer.
    }
    const doFit = () => {
      if (el.clientWidth > 0 && el.clientHeight > 0) fit.fit();
    };
    doFit();
    focusRef.current = () => term.focus();

    // Copy/paste shortcuts (see keys.ts). Paste returns false without
    // preventDefault so the browser's native paste event reaches xterm, which
    // handles bracketed paste and needs no clipboard-read permission.
    term.attachCustomKeyEventHandler((e) => {
      const action = keyAction(e, term.hasSelection(), isMac);
      if (action === "copy") {
        e.preventDefault();
        void navigator.clipboard.writeText(term.getSelection()).catch(() => {});
        term.clearSelection();
      }
      return action === "pass";
    });

    const enc = new TextEncoder();
    let ws: WebSocket | null = null;
    let disposed = false;
    // True while replayed history is being parsed. History contains queries
    // (DA, OSC 10/11, CPR, DECRQM) that programs asked long ago; xterm would
    // answer them again and the replies would be typed into the live PTY.
    let replaying = false;

    // Uploads awaiting a paste_result/paste_error; the server answers in order.
    let inflight = 0;
    let pasteMax = 0;
    let statusTimer: number | undefined;
    const showError = (text: string) => {
      setPasteStatus({ kind: "error", text });
      window.clearTimeout(statusTimer);
      statusTimer = window.setTimeout(() => setPasteStatus(null), 5000);
    };
    const sendInput = (bytes: Uint8Array) => ws?.readyState === WebSocket.OPEN && ws.send(encodeInput(bytes));

    const send = (m: ClientMessage) => ws?.readyState === WebSocket.OPEN && ws.send(JSON.stringify(m));

    const onSocket = (sock: WebSocket) => {
      ws = sock;
      sock.onmessage = (ev) => {
        if (typeof ev.data !== "string") {
          term.write(new Uint8Array(ev.data as ArrayBuffer));
          return;
        }
        const msg = JSON.parse(ev.data) as ServerMessage;
        if (msg.type === "hello") {
          pasteMax = msg.paste_max_bytes ?? 0;
        } else if (msg.type === "paste_result" || msg.type === "paste_error") {
          inflight = Math.max(0, inflight - 1);
          if (inflight === 0 && msg.type === "paste_result") setPasteStatus(null);
          // Type the path only on success; nothing is ever written to the PTY on failure.
          if (msg.type === "paste_result") sendInput(enc.encode(pathInput(msg.path)));
          else showError(msg.message);
        } else if (msg.type === "sync" && msg.state === "start") {
          // Server is replaying history: start from a clean screen (SPEC §5).
          replaying = true;
          term.reset();
        } else if (msg.type === "sync" && msg.state === "end") {
          // Fit to this browser, then force SIGWINCH so TUIs repaint.
          // write() is async: clear the flag only once the parser has drained.
          term.write("", () => {
            replaying = false;
          });
          doFit();
          send({ type: "resize", cols: term.cols, rows: term.rows, redraw: true });
        } else if (msg.type === "exit") {
          connection.stopRetrying();
          setExitCode(msg.code);
        }
      };
    };
    // Reconnection (probe, handshake timeout, backoff, visibility) lives in connection.ts.
    const connection = connectTerminal(id, {
      onSocket,
      onStatus: (ev) => !disposed && setConn(ev),
      onDisconnect: () => {
        if (inflight > 0 && !disposed) {
          inflight = 0;
          showError("image upload interrupted");
        }
      },
      onGone: () => {
        // The shell was deleted (perhaps from another window): don't reconnect.
        disposed = true;
        goneRef.current();
      },
    });

    const subs = [
      term.onData((d) => !replaying && ws?.readyState === WebSocket.OPEN && ws.send(encodeInput(enc.encode(d)))),
      term.onBinary((d) => {
        if (!replaying && ws?.readyState === WebSocket.OPEN) ws.send(encodeInput(Uint8Array.from(d, (c) => c.charCodeAt(0))));
      }),
      term.onResize(({ cols, rows }) => send({ type: "resize", cols, rows })),
    ];

    // Image paste. Runs in the capture phase so that, for an image, xterm's own
    // paste handler never sees the event; text pastes fall through untouched.
    // The event fires on the terminal that has focus, so this is the right one.
    const onPaste = (e: ClipboardEvent) => {
      const d = decidePaste(e.clipboardData?.items, pasteMax);
      if (d.action === "default") return;
      e.preventDefault();
      e.stopPropagation();
      if (d.action === "reject") return showError(d.message);
      if (ws?.readyState !== WebSocket.OPEN) return showError("not connected");
      inflight++;
      window.clearTimeout(statusTimer);
      setPasteStatus({ kind: "uploading", text: "Uploading image…" });
      void d.file
        .arrayBuffer()
        .then((buf) => ws?.send(encodeImage(d.file.type, new Uint8Array(buf))))
        .catch(() => {
          inflight = Math.max(0, inflight - 1);
          showError("could not read the pasted image");
        });
    };
    el.addEventListener("paste", onPaste, true);

    const ro = new ResizeObserver(doFit);
    ro.observe(el);

    return () => {
      disposed = true;
      connection.close();
      el.removeEventListener("paste", onPaste, true);
      window.clearTimeout(statusTimer);
      ro.disconnect();
      subs.forEach((s) => s.dispose());
      term.dispose();
    };
  }, [id, generation]);

  // Tick once a second while a retry countdown is showing.
  const counting = conn.status === "retrying" && conn.retryAt !== undefined;
  useEffect(() => {
    if (!counting) return;
    const t = window.setInterval(() => setNow(Date.now()), 1000);
    return () => window.clearInterval(t);
  }, [counting]);

  useEffect(() => {
    if (active) focusRef.current();
  }, [active]);

  const restart = async () => {
    await restartTerminal(id);
    setGeneration((g) => g + 1);
  };

  return (
    <div className="term">
      <div ref={host} className="term-host" />
      {pasteStatus && (
        <div className={`term-toast ${pasteStatus.kind}`} role="status">
          {pasteStatus.text}
        </div>
      )}
      {exitCode === null && conn.status !== "connected" && (
        <div className="term-disconnected" role="status">
          {conn.status === "connecting" && "Connecting…"}
          {conn.status === "paused" && "Disconnected, retry paused while this tab is hidden"}
          {conn.status === "retrying" &&
            `Disconnected, retrying${
              conn.retryAt && conn.retryAt - now > 1000 ? ` in ${Math.ceil((conn.retryAt - now) / 1000)}s` : "…"
            }`}
        </div>
      )}
      {exitCode !== null && (
        <div className="term-exited">
          <span>process exited with code {exitCode}</span>
          <button onClick={restart}>Restart</button>
        </div>
      )}
    </div>
  );
}
