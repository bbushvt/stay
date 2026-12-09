// Terminal websocket connection scheduler (one per browser tab).
//
// Firefox allows a single websocket handshake in CONNECTING per server IP, and
// a handshake to a stopped workspace can hang for minutes, starving every other
// websocket to that IP. So: probe over HTTP first, cap CONNECTING at 5s, keep
// at most one socket per tab in CONNECTING, back off with jitter, and stay
// quiet while the tab is hidden.
import { CLOSE_REMOVED, terminalSocketURL } from "./protocol";

export const PROBE_TIMEOUT_MS = 3000;
export const HANDSHAKE_TIMEOUT_MS = 5000;
export const MAX_BACKOFF_MS = 30000;

export type ConnStatus = "connecting" | "connected" | "retrying" | "paused";
export type StatusEvent = { status: ConnStatus; retryAt?: number };

export type Handlers = {
  // A fresh socket exists: attach onmessage here. (onopen/onclose are ours.)
  onSocket(sock: WebSocket): void;
  onStatus(ev: StatusEvent): void;
  // An established socket dropped (not called for failed handshakes).
  onDisconnect(): void;
  // Server closed with 4404: the shell is gone; no further attempts.
  onGone(): void;
};

export type Connection = {
  // Stop reconnecting but leave the current socket alone (the process exited).
  stopRetrying(): void;
  // Tear everything down, closing any socket.
  close(): void;
};

// Overridable for tests.
export const deps = {
  probe: (signal: AbortSignal) => fetch("api/layout", { cache: "no-store", signal }),
  open: (id: string) => new WebSocket(terminalSocketURL(id)),
  random: () => Math.random(),
  hidden: () => typeof document !== "undefined" && document.hidden,
};

export function backoffDelay(failures: number): number {
  // Full jitter: uniform in [0, min(cap, 1s * 2^failures)).
  return deps.random() * Math.min(MAX_BACKOFF_MS, 1000 * 2 ** failures);
}

type State = "waiting" | "paused" | "queued" | "probing" | "handshaking" | "open" | "done";

const conns = new Set<Conn>();
const queue: Conn[] = [];
let active: Conn | null = null; // the one connection allowed to be probing/CONNECTING

function pump() {
  if (active) return;
  const next = queue.shift();
  if (next) {
    active = next;
    next.begin();
  }
}

class Conn implements Connection {
  private state: State = "waiting";
  private failures = 0;
  private noRetry = false;
  private timer: ReturnType<typeof setTimeout> | undefined;
  private hsTimer: ReturnType<typeof setTimeout> | undefined;
  private abort: AbortController | undefined;
  private sock: WebSocket | null = null;

  constructor(
    private id: string,
    private h: Handlers,
  ) {}

  start() {
    conns.add(this);
    this.h.onStatus({ status: "connecting" });
    this.schedule(0, true);
  }

  // Wait `delay`, then take a turn in the queue.
  private schedule(delay: number, quiet = false) {
    clearTimeout(this.timer);
    if (this.noRetry || this.state === "done") return;
    if (deps.hidden()) return this.pause();
    this.state = "waiting";
    if (!quiet) this.h.onStatus({ status: "retrying", retryAt: Date.now() + delay });
    this.timer = setTimeout(() => {
      if (deps.hidden()) return this.pause();
      this.state = "queued";
      queue.push(this);
      pump();
    }, delay);
  }

  private pause() {
    this.state = "paused";
    this.h.onStatus({ status: "paused" });
  }

  private release() {
    if (active === this) {
      active = null;
      pump();
    }
  }

  begin() {
    this.state = "probing";
    const ac = (this.abort = new AbortController());
    const t = setTimeout(() => ac.abort(), PROBE_TIMEOUT_MS);
    deps
      .probe(ac.signal)
      .then((res) => {
        void res.body?.cancel().catch(() => {});
        if (!res.ok) throw new Error(`probe: ${res.status}`);
        return true;
      })
      .catch(() => false)
      .then((ok) => {
        clearTimeout(t);
        if (this.state !== "probing" || this.abort !== ac) return; // paused or closed meanwhile
        this.abort = undefined;
        if (ok) this.openSocket();
        else this.failed();
      });
  }

  private openSocket() {
    this.state = "handshaking";
    const sock = (this.sock = deps.open(this.id));
    sock.binaryType = "arraybuffer";
    this.h.onSocket(sock);
    this.hsTimer = setTimeout(() => {
      // Still CONNECTING: close explicitly so the browser frees its slot.
      this.dropSocket();
      this.failed();
    }, HANDSHAKE_TIMEOUT_MS);
    sock.onopen = () => {
      clearTimeout(this.hsTimer);
      this.state = "open";
      this.failures = 0;
      this.release();
      this.h.onStatus({ status: "connected" });
    };
    sock.onclose = (ev) => {
      clearTimeout(this.hsTimer);
      this.sock = null;
      if (ev.code === CLOSE_REMOVED) {
        this.finish();
        this.h.onGone();
        return;
      }
      const wasOpen = this.state === "open";
      if (wasOpen) this.h.onDisconnect();
      this.failed(wasOpen);
    };
  }

  // Detach and close the current socket without triggering our handlers.
  private dropSocket() {
    const s = this.sock;
    this.sock = null;
    clearTimeout(this.hsTimer);
    if (!s) return;
    s.onopen = s.onclose = s.onmessage = null;
    try {
      s.close();
    } catch {
      // already closed
    }
  }

  private failed(wasOpen = false) {
    this.release();
    // A drop after a good connection restarts the backoff curve.
    const delay = wasOpen ? backoffDelay(0) : backoffDelay(this.failures++);
    this.schedule(delay);
  }

  resume(stagger: number) {
    if (this.state === "paused") this.schedule(stagger);
  }

  // Tab hidden: quiet everything that is not an established connection.
  suspend() {
    switch (this.state) {
      case "waiting":
        clearTimeout(this.timer);
        break;
      case "queued":
        queue.splice(queue.indexOf(this), 1);
        break;
      case "probing":
        this.abort?.abort();
        this.abort = undefined;
        break;
      case "handshaking":
        this.dropSocket();
        break;
      default:
        return; // open, paused, done
    }
    this.release();
    this.pause();
  }

  private finish() {
    this.state = "done";
    conns.delete(this);
    clearTimeout(this.timer);
    const qi = queue.indexOf(this);
    if (qi >= 0) queue.splice(qi, 1);
    this.abort?.abort();
    this.release();
  }

  stopRetrying() {
    this.noRetry = true;
    clearTimeout(this.timer);
  }

  close() {
    this.finish();
    this.dropSocket();
  }
}

export function connectTerminal(id: string, handlers: Handlers): Connection {
  const c = new Conn(id, handlers);
  c.start();
  return c;
}

export function onVisibilityChange() {
  if (deps.hidden()) {
    conns.forEach((c) => c.suspend());
  } else {
    let i = 0;
    // Staggered; the one-at-a-time queue serialises the actual attempts.
    conns.forEach((c) => c.resume(deps.random() * 300 + i++ * 100));
  }
}

if (typeof document !== "undefined") document.addEventListener("visibilitychange", onVisibilityChange);
