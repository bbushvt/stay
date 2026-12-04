import type { Layout, Tab } from "./layout";

type WireLayout = { workspace?: string; version?: string; tabs: Omit<Tab, "id">[] };

function toLayout(wire: WireLayout): Layout {
  // Tabs are identified by position; titles need not be unique.
  return { workspace: wire.workspace, version: wire.version ?? "unknown", tabs: wire.tabs.map((t, i) => ({ ...t, id: `tab${i}` })) };
}

export async function fetchLayout(): Promise<Layout> {
  const res = await fetch("api/layout");
  if (!res.ok) throw new Error(`layout: ${res.status}`);
  return toLayout(await res.json());
}

// What the user types in the add dialog; the server derives the terminal id.
export type NewShell = { name: string; dir: string; command: string };

async function request(method: string, url: string, body?: unknown): Promise<Response> {
  const res = await fetch(url, {
    method,
    headers: body === undefined ? undefined : { "Content-Type": "application/json" },
    body: body === undefined ? undefined : JSON.stringify(body),
  });
  if (!res.ok) throw new Error((await res.text()).trim() || `${url}: ${res.status}`);
  return res;
}

const post = (url: string, body?: unknown) => request("POST", url, body);

// Both return the updated layout.
export async function addTab(title: string, shell: NewShell): Promise<Layout> {
  return toLayout(await (await post("api/tabs", { title, ...shell })).json());
}

// Splits the pane showing `beside`: horizontal puts the new shell to its right, vertical below.
export async function addShell(beside: string, direction: "horizontal" | "vertical", shell: NewShell): Promise<Layout> {
  return toLayout(await (await post("api/terminals", { beside, direction, ...shell })).json());
}

// Delete a shell (kills its process) or a whole tab (identified by any terminal in it).
// Both return the updated layout.
export async function deleteShell(id: string): Promise<Layout> {
  return toLayout(await (await request("DELETE", `api/terminals/${encodeURIComponent(id)}`)).json());
}

export async function deleteTab(terminal: string): Promise<Layout> {
  return toLayout(await (await request("DELETE", `api/tabs/${encodeURIComponent(terminal)}`)).json());
}

export async function fetchTerminals(): Promise<{ id: string; exited: boolean }[]> {
  return (await request("GET", "api/terminals")).json();
}

// Writes the layout file on the workspace; resolves to its path.
export async function saveLayout(): Promise<string> {
  return (await (await post("api/layout/save")).json()).path;
}

// Relative URLs so the app works behind any proxy path prefix.
export async function restartTerminal(id: string): Promise<void> {
  const res = await fetch(`api/terminals/${encodeURIComponent(id)}/restart`, { method: "POST" });
  if (!res.ok && res.status !== 409) throw new Error(`restart ${id}: ${res.status}`);
}
