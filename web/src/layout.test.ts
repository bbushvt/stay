import { describe, expect, it } from "vitest";
import { type Node, type Tab, reselectAfterRefetch, selectAfterTabDelete, shellCount, tabIndexOf } from "./layout";

describe("shellCount", () => {
  it("counts panes across tabs and nested splits", () => {
    const tabs: Tab[] = [
      { id: "tab0", title: "a", root: { kind: "pane", terminal: "a" } },
      {
        id: "tab1",
        title: "b",
        root: {
          kind: "split",
          direction: "horizontal",
          children: [
            { kind: "pane", terminal: "b" },
            { kind: "split", direction: "vertical", children: [{ kind: "pane", terminal: "c" }, { kind: "pane", terminal: "d" }] },
          ],
        },
      },
    ];
    expect(shellCount(tabs)).toBe(4);
    expect(shellCount([])).toBe(0);
  });
});

describe("selectAfterTabDelete", () => {
  const cases: [string, string, number, number, string][] = [
    ["deleted tab before active shifts index down", "tab2", 0, 2, "tab1"],
    ["deleted tab after active keeps it", "tab1", 2, 2, "tab1"],
    ["active deleted: neighbour takes its index", "tab1", 1, 2, "tab1"],
    ["active last deleted: clamped", "tab2", 2, 2, "tab1"],
  ];
  it.each(cases)("%s", (_n, active, deleted, count, want) => {
    expect(selectAfterTabDelete(active, deleted, count)).toBe(want);
  });
});

describe("tabIndexOf", () => {
  const pane = (terminal: string) => ({ kind: "pane" as const, terminal });
  const tabs: Tab[] = ["a", "b", "c"].map((n, i) => ({ id: `tab${i}`, title: n, root: pane(n) }));
  it("finds the containing tab or -1", () => {
    expect(tabIndexOf(tabs, "b")).toBe(1);
    expect(tabIndexOf(tabs, "zz")).toBe(-1);
  });
  it("keeps the active tab when an earlier sole-shell tab vanishes", () => {
    // tab2 active, shell "b" (tab1) deleted -> 2 tabs remain, same tab is now tab1
    expect(selectAfterTabDelete("tab2", tabIndexOf(tabs, "b"), 2)).toBe("tab1");
    // tab1 active, shell "a" (tab0) deleted
    expect(selectAfterTabDelete("tab1", tabIndexOf(tabs, "a"), 2)).toBe("tab0");
  });
  it("selects the neighbour when the active tab vanishes", () => {
    expect(selectAfterTabDelete("tab1", tabIndexOf(tabs, "b"), 2)).toBe("tab1");
    expect(selectAfterTabDelete("tab2", tabIndexOf(tabs, "c"), 2)).toBe("tab1");
  });
});

describe("reselectAfterRefetch", () => {
  const pane = (terminal: string): Node => ({ kind: "pane", terminal });
  // Tabs as the server numbers them: ids follow position.
  const mk = (...roots: Node[]): Tab[] => roots.map((root, i) => ({ id: `tab${i}`, title: `t${i}`, root }));
  const split = (...terminals: string[]): Node => ({
    kind: "split",
    direction: "horizontal",
    children: terminals.map(pane),
  });
  const old = mk(pane("a"), pane("b"), split("c", "d"), pane("e"));

  it("follows the active tab when an earlier tab vanished", () => {
    expect(reselectAfterRefetch(old, "tab2", mk(pane("a"), split("c", "d"), pane("e")))).toBe("tab1");
  });
  it("follows the active tab when one of its shells vanished", () => {
    expect(reselectAfterRefetch(old, "tab2", mk(pane("b"), pane("d"), pane("e")))).toBe("tab1");
  });
  it("selects the neighbour when the active tab vanished", () => {
    expect(reselectAfterRefetch(old, "tab2", mk(pane("a"), pane("b"), pane("e")))).toBe("tab2");
    expect(reselectAfterRefetch(old, "tab3", mk(pane("a"), pane("b"), split("c", "d")))).toBe("tab2");
  });
  it("keeps the selection when nothing changed", () => {
    expect(reselectAfterRefetch(old, "tab1", mk(pane("a"), pane("b"), split("c", "d"), pane("e")))).toBe("tab1");
  });
  it("keeps the selection when a tab was appended", () => {
    expect(reselectAfterRefetch(old, "tab3", mk(pane("a"), pane("b"), split("c", "d"), pane("e"), pane("f")))).toBe(
      "tab3",
    );
  });
});
