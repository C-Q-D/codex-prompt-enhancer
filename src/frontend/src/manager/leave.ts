// M04 supplies this callback from the current editor. A failed save or a
// cancelled prompt returns false and leaves the existing view and draft intact.
export type LeaveReason =
  | "navigate"
  | "locate-active"
  | "close-window"
  | "mutate-entry"
  | "change-library";

export type CheckCanLeave = (reason: LeaveReason) => Promise<boolean>;
