import type { EntryRef } from "../../../bindings/github.com/C-Q-D/codex-prompt-enhancer/internal/manager/models";

export type OrganizeAction = {
  kind: "create-directory" | "rename" | "move";
  entry: EntryRef;
  directory: boolean;
};
