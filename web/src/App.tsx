import { useEffect, useState } from "react";
import {
  addShell,
  addTab,
  fetchLayout,
  saveLayout,
  type NewShell,
} from "./api";
import { AddDialog, type AddTarget } from "./AddDialog";
import type { Tab } from "./layout";
import { About } from "./About";
import { Panes, SplitContext } from "./Panes";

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

  const save = () =>
    saveLayout().then(
      (path) => flash(`Saved to ${path}`),
      (e) => flash(`Save failed: ${e.message}`, true),
    );

  return (
    <SplitContext.Provider
      value={(beside, direction) =>
        setAdding({ kind: "split", beside, direction })
      }
    >
      <div className="app">
        <nav className="tabs">
          <button className="about-btn" onClick={() => setAboutOpen(true)}>
            About
          </button>
          {tabs.map((t) => (
            <button
              key={t.id}
              className={t.id === current ? "tab selected" : "tab"}
              onClick={() => select(t.id)}
            >
              {t.title}
            </button>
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
    </SplitContext.Provider>
  );
}
