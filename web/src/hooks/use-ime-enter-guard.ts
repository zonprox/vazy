import * as React from "react";

const IME_COMPOSITION_END_WINDOW_MS = 50;

/**
 * Detects IME composition confirmation Enter presses without deprecated key codes.
 * Combines native KeyboardEvent.isComposing with a 50ms compositionend event.timeStamp
 * window to handle Safari's inverted compositionend/keydown order (WebKit bug 165004),
 * critical for Vietnamese Telex/VNI and CJK input methods.
 */
export function useImeEnterGuard() {
  const lastCompositionEndAtRef = React.useRef<number | null>(null);

  const onCompositionEnd = React.useCallback((event: React.CompositionEvent<HTMLElement>) => {
    lastCompositionEndAtRef.current = event.timeStamp;
  }, []);

  const isImeComposing = React.useCallback((event: React.KeyboardEvent<HTMLElement>): boolean => {
    if (event.nativeEvent.isComposing) {
      return true;
    }
    const lastEnded = lastCompositionEndAtRef.current;
    return (
      lastEnded !== null && Math.abs(event.timeStamp - lastEnded) < IME_COMPOSITION_END_WINDOW_MS
    );
  }, []);

  const blockImeEnter = React.useCallback(
    (event: React.KeyboardEvent<HTMLElement>) => {
      if (event.key === "Enter" && isImeComposing(event)) {
        event.preventDefault();
      }
    },
    [isImeComposing],
  );

  return { onCompositionEnd, isImeComposing, blockImeEnter };
}
