import { describe, expect, it } from "vitest";
import { type Tab, selectAfterTabDelete, shellCount } from "./layout";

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
