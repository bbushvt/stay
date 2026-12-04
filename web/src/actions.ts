import { createContext } from "react";

// What a pane can ask of the app: open the add dialog beside it, delete its shell, or
// report that its shell was deleted elsewhere (websocket closed with CLOSE_REMOVED).
export type PaneActions = {
  split(beside: string, direction: "horizontal" | "vertical"): void;
  remove(id: string): void;
  gone(): void;
  canDelete: boolean;
};

export const PaneActionsContext = createContext<PaneActions>({
  split: () => {},
  remove: () => {},
  gone: () => {},
  canDelete: false,
});
