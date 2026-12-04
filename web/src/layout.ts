// Mirrors internal/config (JSON form). The server owns the layout; see docs/SPEC.md §6.
// `size` is the node's percentage of its parent split (absent = unset).
export type Node =
  | { kind: "pane"; terminal: string; size?: number }
  | { kind: "split"; direction: "horizontal" | "vertical"; children: Node[]; size?: number };

export type Tab = { id: string; title: string; root: Node };

export type Layout = { workspace?: string; version: string; tabs: Tab[] };

export function paneIds(node: Node): string[] {
  return node.kind === "pane" ? [node.terminal] : node.children.flatMap(paneIds);
}

// Percent for each child of a split: configured sizes as given, the rest shared
// equally among unsized children. Returns undefined when no child has a size.
export function childSizes(children: Node[]): number[] | undefined {
  if (!children.some((c) => c.size)) return undefined;
  const set = children.reduce((sum, c) => sum + (c.size ?? 0), 0);
  const unsized = children.filter((c) => !c.size).length;
  const share = unsized ? (100 - set) / unsized : 0;
  return children.map((c) => c.size ?? share);
}

// Total shells (panes) across all tabs.
export function shellCount(tabs: Tab[]): number {
  return tabs.reduce((n, t) => n + paneIds(t.root).length, 0);
}

// Tab ids are `tab<index>`, so they shift when a tab is removed. Keep the same
// tab selected, or the neighbour that took the deleted tab's index.
export function selectAfterTabDelete(activeId: string, deletedIndex: number, newTabCount: number): string {
  const active = Number(activeId.replace(/^tab/, ""));
  let next = active > deletedIndex ? active - 1 : active;
  next = Math.max(0, Math.min(next, newTabCount - 1));
  return `tab${next}`;
}

// Index of the tab whose panes include the terminal `id`, or -1.
export function tabIndexOf(tabs: Tab[], id: string): number {
  return tabs.findIndex((t) => paneIds(t.root).includes(id));
}
