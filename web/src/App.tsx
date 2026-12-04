import { useEffect, useRef, useState } from "react";
import {
  addShell,
  addTab,
  deleteShell,
  deleteTab,
  fetchLayout,
  fetchTerminals,
  saveLayout,
  type NewShell,
} from "./api";
import { AddDialog, type AddTarget } from "./AddDialog";
import {
  type Layout,
  paneIds,
  reselectAfterRefetch,
  selectAfterTabDelete,
  shellCount,
  tabIndexOf,
  type Tab,
} from "./layout";
import { About } from "./About";
import { Panes } from "./Panes";
import { PaneActionsContext } from "./actions";

const ACTIVE_TAB_KEY = "stay:activeTab";

function loadActive(): string | null {
  try {
    return localStorage.getItem(ACTIVE_TAB_KEY);
  } catch {
    return null;
  }
}

export function App() {
  const [tabs, setTabs] = useState<Tab[] | null>(null);
  const [error, setError] = useState<string | null>(null);
  const [active, setActive] = useState<string | null>(loadActive);
  const [version, setVersion] = useState("");
  const [aboutOpen, setAboutOpen] = useState(false);
  const [adding, setAdding] = useState<AddTarget | null>(null);
  const [notice, setNotice] = useState<{
    text: string;
    error?: boolean;
  } | null>(null);

  const deleting = useRef(false);

  useEffect(() => {
    fetchLayout()
      .then((layout) => {
        setTabs(layout.tabs);
        setVersion(layout.version);
        document.title = layout.workspace
          ? `STAY — ${layout.workspace}`
          : "STAY";
      })
      .catch((e) => setError(String(e)));
  }, []);

  if (error) return <div className="notice">{error}</div>;
  if (!tabs) return null;
  if (tabs.length === 0)
    return <div className="notice">No terminals configured.</div>;

  const current = tabs.some((t) => t.id === active) ? active! : tabs[0].id;
  const select = (id: string) => {
    setActive(id);
    try {
      localStorage.setItem(ACTIVE_TAB_KEY, id);
    } catch {
      // per-viewer convenience only
    }
  };

  const flash = (text: string, error = false) => {
    setNotice({ text, error });
    window.setTimeout(
      () => setNotice((n) => (n?.text === text ? null : n)),
      4000,
    );
  };

  const add = async (target: AddTarget, shell: NewShell, title: string) => {
    const layout =
      target.kind === "tab"
        ? await addTab(title, shell)
        : await addShell(target.beside, target.direction, shell);
    setTabs(layout.tabs);
    if (target.kind === "tab") select(layout.tabs[layout.tabs.length - 1].id);
    setAdding(null);
  };

  // Adopt the server's layout after a change made elsewhere (another window, or
  // a failed delete). Tab ids shift when tabs go, so follow the active tab's
  // shells rather than its id; otherwise focus could land in another shell.
  const refetch = () => {
    const oldTabs = tabs;
    const oldActive = current;
    return fetchLayout().then(
      (layout) => {
        setTabs(layout.tabs);
        const next = reselectAfterRefetch(oldTabs, oldActive, layout.tabs);
        if (next !== oldActive) select(next);
      },
      () => {},
    );
  };

  // Confirm (only if a targeted shell is still running), delete, then adopt the server's
  // layout. Any failure flashes the error and refetches so the UI matches the server.
  const confirmAndDelete = async (
    ids: string[],
    what: string,
    run: () => Promise<Layout>,
    after?: (layout: Layout) => void,
  ) => {
    if (deleting.current) return;
    deleting.current = true;
    try {
      const states = await fetchTerminals();
      const running = states.filter((s) => ids.includes(s.id) && !s.exited).length;
      if (
        running > 0 &&
        !window.confirm(
          `${what} has ${running} running ${running === 1 ? "process" : "processes"}. Deleting it will kill ${running === 1 ? "that process" : "those processes"}. Continue?`,
        )
      )
        return;
      const layout = await run();
      setTabs(layout.tabs);
      after?.(layout);
    } catch (e) {
      flash(`Delete failed: ${e instanceof Error ? e.message : String(e)}`, true);
      await refetch();
    } finally {
      deleting.current = false;
    }
  };

  const removeShell = (id: string) =>
    confirmAndDelete(
      [id],
      "This shell",
      () => deleteShell(id),
      (layout) => {
        // Deleting a tab's only shell removes the tab and renumbers the later ones.
        const index = tabIndexOf(tabs, id);
        if (index >= 0 && layout.tabs.length < tabs.length)
          select(selectAfterTabDelete(current, index, layout.tabs.length));
      },
    );

  const removeTab = (tab: Tab, index: number) =>
    confirmAndDelete(
      paneIds(tab.root),
      "This tab",
      () => deleteTab(paneIds(tab.root)[0]),
      (layout) => select(selectAfterTabDelete(current, index, layout.tabs.length)),
    );

  const save = () =>
    saveLayout().then(
      (path) => flash(`Saved to ${path}`),
      (e) => flash(`Save failed: ${e.message}`, true),
    );

  return (
    <PaneActionsContext.Provider
      value={{
        split: (beside, direction) =>
          setAdding({ kind: "split", beside, direction }),
        remove: (id) => void removeShell(id),
        gone: () => void refetch(),
        canDelete: shellCount(tabs) > 1,
      }}
    >
      <div className="app">
        <nav className="tabs">
          <button className="about-btn" onClick={() => setAboutOpen(true)}>
            About
          </button>
          {tabs.map((t, i) => (
            <div key={t.id} className="tab-wrap">
              <button
                className={t.id === current ? "tab selected" : "tab"}
                onClick={() => select(t.id)}
              >
                {t.title}
              </button>
              {tabs.length > 1 && (
                <button
                  className="tab-close"
                  title="Delete this tab"
                  onClick={(e) => {
                    e.stopPropagation();
                    void removeTab(t, i);
                  }}
                >
                  ✕
                </button>
              )}
            </div>
          ))}
          <button
            className="tab add-tab"
            title="New tab"
            onClick={() => setAdding({ kind: "tab" })}
          >
            +
          </button>
          <span className="spacer" />
          {notice && (
            <span
              className={notice.error ? "notice-inline error" : "notice-inline"}
              role="status"
            >
              {notice.text}
            </span>
          )}
          <button
            className="about-btn"
            title="Write the current layout to the workspace's layout file"
            onClick={save}
          >
            Save layout
          </button>
          <a
            className="about-btn"
            href="api/layout.yaml"
            download="layout.yaml"
            title="Download the current layout"
          >
            Download
          </a>
        </nav>
        <AddDialog
          target={adding}
          onSubmit={add}
          onClose={() => setAdding(null)}
        />
        <About
          version={version}
          open={aboutOpen}
          onClose={() => setAboutOpen(false)}
        />
        <div className="stage">
          {tabs.map((t) => (
            <div
              key={t.id}
              className="tab-body"
              style={{ display: t.id === current ? "block" : "none" }}
            >
              <Panes node={t.root} active={t.id === current} path={t.id} />
            </div>
          ))}
        </div>
      </div>
    </PaneActionsContext.Provider>
  );
}
