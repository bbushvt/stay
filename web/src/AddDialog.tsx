import { useEffect, useRef, useState } from "react";
import type { NewShell } from "./api";

// What the dialog is adding: a tab, or a shell split off an existing pane.
export type AddTarget = { kind: "tab" } | { kind: "split"; beside: string; direction: "horizontal" | "vertical" };

type Props = {
  target: AddTarget | null;
  onSubmit: (target: AddTarget, shell: NewShell, title: string) => Promise<void>;
  onClose: () => void;
};

export function AddDialog({ target, onSubmit, onClose }: Props) {
  const dlg = useRef<HTMLDialogElement>(null);
  const [title, setTitle] = useState("");
  const [name, setName] = useState("");
  const [dir, setDir] = useState("");
  const [command, setCommand] = useState("");
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);

  useEffect(() => {
    const d = dlg.current!;
    if (target && !d.open) {
      setTitle("");
      setName("");
      setDir("");
      setCommand("");
      setError("");
      d.showModal();
    }
    if (!target && d.open) d.close();
  }, [target]);

  const isTab = target?.kind === "tab";
  const submit = async (e: React.FormEvent) => {
    e.preventDefault();
    if (!target) return;
    setBusy(true);
    setError("");
    try {
      // A new tab's shell takes the tab's title unless named separately.
      await onSubmit(target, { name: name || title, dir, command }, title);
    } catch (err) {
      setError(err instanceof Error ? err.message : String(err));
    } finally {
      setBusy(false);
    }
  };

  const heading = !target
    ? ""
    : isTab
      ? "New tab"
      : target.direction === "horizontal"
        ? "New shell to the right"
        : "New shell below";

  return (
    <dialog ref={dlg} className="about add" onClose={onClose} onClick={(e) => e.target === dlg.current && onClose()}>
      <form onSubmit={submit}>
        <h2>{heading}</h2>
        {isTab && (
          <label>
            Tab title
            <input value={title} onChange={(e) => setTitle(e.target.value)} autoFocus required />
          </label>
        )}
        <label>
          {isTab ? "Shell name (defaults to the title)" : "Shell name"}
          <input value={name} onChange={(e) => setName(e.target.value)} autoFocus={!isTab} required={!isTab} />
        </label>
        <label>
          Directory (optional)
          <input value={dir} onChange={(e) => setDir(e.target.value)} placeholder="~/project, or relative to the repo" />
        </label>
        <label>
          Startup command (optional)
          <input value={command} onChange={(e) => setCommand(e.target.value)} spellCheck={false} />
        </label>
        {error && <p className="form-error">{error}</p>}
        <div className="form-buttons">
          <button type="submit" disabled={busy}>
            Add
          </button>
          <button type="button" onClick={onClose}>
            Cancel
          </button>
        </div>
      </form>
    </dialog>
  );
}
