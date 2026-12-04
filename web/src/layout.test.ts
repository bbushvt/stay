import { describe, expect, it } from "vitest";
import { type Tab, selectAfterTabDelete, shellCount, tabIndexOf } from "./layout";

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
