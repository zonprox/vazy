import * as React from "react";

/**
 * Coordinates focus handoff when a menu item (DropdownMenu / ContextMenu / Popover)
 * opens a modal Dialog or AlertDialog (DESIGN.md §4).
 *
 * Wrap menu actions that open a modal in `runDialogAction(...)` and pass
 * `menuFinalFocus` to `<DropdownMenuContent finalFocus={menuFinalFocus}>` or
 * `<ContextMenuContent finalFocus={menuFinalFocus}>` so focus moves into the
 * newly opened modal instead of jumping back to the menu trigger.
 */
export function useMenuDialogFocusHandoff() {
  const suppressFinalFocusRef = React.useRef(false);

  const runDialogAction = React.useCallback((action: () => void) => {
    suppressFinalFocusRef.current = true;
    action();
  }, []);

  const menuFinalFocus = React.useCallback(() => {
    if (suppressFinalFocusRef.current) {
      suppressFinalFocusRef.current = false;
      return false;
    }
    return true;
  }, []);

  return { runDialogAction, menuFinalFocus };
}
