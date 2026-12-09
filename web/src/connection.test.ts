import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { MAX_BACKOFF_MS, HANDSHAKE_TIMEOUT_MS, backoffDelay, connectTerminal, deps, onVisibilityChange, type Handlers } from "./connection";

class FakeSock {
  static all: FakeSock[] = [];
  onopen: (() => void) | null = null;
  onclose: ((ev: { code: number }) => void) | null = null;
  onmessage: unknown = null;
  binaryType = "";
  closed = false;
  constructor(public id: string) {
    FakeSock.all.push(this);
  }
  close() {
    this.closed = true;
  }
}

let probeOK = true;
let hidden = false;
const probes: number[] = [];
const orig = { ...deps };

beforeEach(() => {
  vi.useFakeTimers();
  FakeSock.all = [];
  probeOK = true;
  hidden = false;
  probes.length = 0;
  deps.probe = async () => {
    probes.push(Date.now());
    return { ok: probeOK, body: null } as unknown as Response;
  };
  deps.open = (id) => new FakeSock(id) as unknown as WebSocket;
  deps.random = () => 0.999;
  deps.hidden = () => hidden;
});
afterEach(() => {
  Object.assign(deps, orig);
  vi.useRealTimers();
});

const handlers = (over: Partial<Handlers> = {}): Handlers => ({
  onSocket: () => {},
  onStatus: () => {},
  onDisconnect: () => {},
  onGone: () => {},
  ...over,
});
const tick = (ms: number) => vi.advanceTimersByTimeAsync(ms);
const connecting = () => FakeSock.all.filter((s) => !s.closed && s.onopen && !(s as { opened?: boolean }).opened);
const open = (s: FakeSock) => {
  (s as { opened?: boolean }).opened = true;
  s.onopen?.();
};

describe("backoff", () => {
  it("is jittered and capped at 30s", () => {
    deps.random = () => 0.5;
    expect(backoffDelay(0)).toBe(500);
    expect(backoffDelay(3)).toBe(4000);
    expect(backoffDelay(20)).toBe(MAX_BACKOFF_MS / 2);
    deps.random = () => 0.9999;
    expect(backoffDelay(50)).toBeLessThan(MAX_BACKOFF_MS);
  });
});

describe("connectTerminal", () => {
  it("opens no socket when the probe fails, then retries", async () => {
    probeOK = false;
    const c = connectTerminal("a", handlers());
    await tick(0);
    expect(probes.length).toBe(1);
    expect(FakeSock.all.length).toBe(0);
    probeOK = true;
    await tick(1100);
    expect(FakeSock.all.length).toBe(1);
    c.close();
  });

  it("closes a socket stuck in CONNECTING after 5s", async () => {
    const c = connectTerminal("a", handlers());
    await tick(0);
    const s = FakeSock.all[0];
    await tick(HANDSHAKE_TIMEOUT_MS - 1);
    expect(s.closed).toBe(false);
    await tick(1);
    expect(s.closed).toBe(true);
    c.close();
  });

  it("keeps one socket per tab in CONNECTING", async () => {
    const cs = ["a", "b", "c"].map((id) => connectTerminal(id, handlers()));
    await tick(0);
    expect(FakeSock.all.length).toBe(1);
    open(FakeSock.all[0]);
    await tick(0);
    expect(FakeSock.all.length).toBe(2);
    expect(connecting().length).toBe(1);
    open(FakeSock.all[1]);
    await tick(0);
    expect(FakeSock.all.length).toBe(3);
    cs.forEach((c) => c.close());
  });

  it("a hung pane does not hold the slot while backing off", async () => {
    const a = connectTerminal("a", handlers());
    const b = connectTerminal("b", handlers());
    await tick(0);
    await tick(HANDSHAKE_TIMEOUT_MS); // a times out, b gets its turn
    expect(FakeSock.all.map((s) => s.id)).toEqual(["a", "b"]);
    a.close();
    b.close();
  });

  it("reconnects after an established socket drops", async () => {
    const onDisconnect = vi.fn();
    const c = connectTerminal("a", handlers({ onDisconnect }));
    await tick(0);
    open(FakeSock.all[0]);
    FakeSock.all[0].onclose?.({ code: 1006 });
    expect(onDisconnect).toHaveBeenCalled();
    await tick(1100);
    expect(FakeSock.all.length).toBe(2);
    c.close();
  });

  it("does not retry on 4404", async () => {
    const onGone = vi.fn();
    connectTerminal("a", handlers({ onGone }));
    await tick(0);
    FakeSock.all[0].onclose?.({ code: 4404 });
    await tick(60000);
    expect(onGone).toHaveBeenCalledTimes(1);
    expect(FakeSock.all.length).toBe(1);
  });

  it("does not retry after stopRetrying", async () => {
    const c = connectTerminal("a", handlers());
    await tick(0);
    open(FakeSock.all[0]);
    c.stopRetrying();
    FakeSock.all[0].onclose?.({ code: 1000 });
    await tick(60000);
    expect(FakeSock.all.length).toBe(1);
  });

  it("pauses while hidden and resumes when visible", async () => {
    const statuses: string[] = [];
    probeOK = false;
    const c = connectTerminal("a", handlers({ onStatus: (e) => statuses.push(e.status) }));
    await tick(0); // probe failed, waiting
    hidden = true;
    onVisibilityChange();
    expect(statuses.at(-1)).toBe("paused");
    const n = probes.length;
    probeOK = true;
    await tick(120000);
    expect(probes.length).toBe(n);
    expect(FakeSock.all.length).toBe(0);
    hidden = false;
    onVisibilityChange();
    await tick(1000);
    expect(FakeSock.all.length).toBe(1);
    c.close();
  });

  it("closes a CONNECTING socket when hidden", async () => {
    const c = connectTerminal("a", handlers());
    await tick(0);
    hidden = true;
    onVisibilityChange();
    expect(FakeSock.all[0].closed).toBe(true);
    c.close();
  });
});
