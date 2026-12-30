import * as React from "react";

export interface UseVirtualListOptions<T> {
  items: readonly T[];
  getItemKey: (item: T, index: number) => string;
  estimateSize: (item: T, index: number) => number;
  gapPx?: number;
  overscan?: number;
  fallbackViewportHeight?: number;
}

export interface VirtualListRange<T> {
  viewportRef: React.RefCallback<HTMLDivElement>;
  spacerRef: React.RefCallback<HTMLDivElement>;
  windowRef: React.RefCallback<HTMLDivElement>;
  startIndex: number;
  endIndex: number;
  totalHeight: number;
  offsetY: number;
  visibleItems: Array<{ item: T; index: number; key: string }>;
  measureItem: (key: string) => (el: HTMLElement | null) => void;
  scrollTop: number;
  clientHeight: number;
}

function findIndexForOffset(offsets: readonly number[], targetOffset: number): number {
  const count = Math.max(0, offsets.length - 1);
  if (count === 0) return 0;
  let low = 0;
  let high = count - 1;
  while (low <= high) {
    const mid = (low + high) >>> 1;
    const start = offsets[mid] ?? 0;
    const end = offsets[mid + 1] ?? start;
    if (end <= targetOffset) {
      low = mid + 1;
    } else if (start > targetOffset) {
      high = mid - 1;
    } else {
      return mid;
    }
  }
  return Math.min(low, count - 1);
}

export function useVirtualList<T>({
  items,
  getItemKey,
  estimateSize,
  gapPx = 4,
  overscan = 6,
  fallbackViewportHeight = 640,
}: UseVirtualListOptions<T>): VirtualListRange<T> {
  const viewportElRef = React.useRef<HTMLDivElement | null>(null);
  const spacerElRef = React.useRef<HTMLDivElement | null>(null);
  const windowElRef = React.useRef<HTMLDivElement | null>(null);
  const latestTotalHeightRef = React.useRef<number>(0);
  const latestOffsetYRef = React.useRef<number>(0);

  const [scrollTop, setScrollTop] = React.useState(0);
  const [clientHeight, setClientHeight] = React.useState(fallbackViewportHeight);
  const [measureVersion, setMeasureVersion] = React.useState(0);

  const measuredHeightsRef = React.useRef<Map<string, number>>(new Map());
  const elementByKeyRef = React.useRef<Map<string, HTMLElement>>(new Map());
  const keyByElementRef = React.useRef<WeakMap<Element, string>>(new WeakMap());
  const refCallbackCacheRef = React.useRef<Map<string, (el: HTMLElement | null) => void>>(new Map());
  const pendingRafRef = React.useRef<number | null>(null);
  const resizeObserverRef = React.useRef<ResizeObserver | null>(null);

  const scheduleMeasureFlush = React.useCallback(() => {
    if (pendingRafRef.current !== null) return;
    if (typeof window === "undefined" || typeof window.requestAnimationFrame !== "function") {
      setMeasureVersion((v) => v + 1);
      return;
    }
    pendingRafRef.current = window.requestAnimationFrame(() => {
      pendingRafRef.current = null;
      setMeasureVersion((v) => v + 1);
    });
  }, []);

  React.useEffect(() => {
    if (typeof ResizeObserver === "undefined") return;
    const ro = new ResizeObserver((entries) => {
      let changed = false;
      for (const entry of entries) {
        const key = keyByElementRef.current.get(entry.target);
        if (!key) continue;
        const borderSize = entry.borderBoxSize?.[0]?.blockSize;
        const height =
          typeof borderSize === "number" && borderSize > 0
            ? borderSize
            : entry.target.getBoundingClientRect().height;
        if (height <= 0) continue;
        const prev = measuredHeightsRef.current.get(key);
        if (prev === undefined || Math.abs(prev - height) >= 0.5) {
          measuredHeightsRef.current.set(key, height);
          changed = true;
        }
      }
      if (changed) {
        scheduleMeasureFlush();
      }
    });
    resizeObserverRef.current = ro;
    for (const el of elementByKeyRef.current.values()) {
      ro.observe(el);
    }
    return () => {
      ro.disconnect();
      resizeObserverRef.current = null;
      if (pendingRafRef.current !== null && typeof window !== "undefined") {
        window.cancelAnimationFrame(pendingRafRef.current);
        pendingRafRef.current = null;
      }
    };
  }, [scheduleMeasureFlush]);

  // Prune stale measurements when item set shrinks significantly
  React.useEffect(() => {
    if (measuredHeightsRef.current.size <= Math.max(items.length * 2, 200)) return;
    const activeKeys = new Set<string>();
    for (let i = 0; i < items.length; i += 1) {
      const item = items[i];
      if (item !== undefined) {
        activeKeys.add(getItemKey(item, i));
      }
    }
    for (const key of measuredHeightsRef.current.keys()) {
      if (!activeKeys.has(key)) {
        measuredHeightsRef.current.delete(key);
      }
    }
    for (const key of refCallbackCacheRef.current.keys()) {
      if (!activeKeys.has(key)) {
        refCallbackCacheRef.current.delete(key);
      }
    }
  }, [items, getItemKey]);

  const viewportRef = React.useCallback((el: HTMLDivElement | null) => {
    viewportElRef.current = el;
    if (!el) return;

    const updateViewportMetrics = () => {
      setScrollTop(el.scrollTop);
      if (el.clientHeight > 0) {
        setClientHeight(el.clientHeight);
      }
    };

    let scrollRafId: number | null = null;
    const onScroll = () => {
      if (typeof window === "undefined" || typeof window.requestAnimationFrame !== "function") {
        setScrollTop(el.scrollTop);
        return;
      }
      if (scrollRafId !== null) return;
      scrollRafId = window.requestAnimationFrame(() => {
        scrollRafId = null;
        setScrollTop(el.scrollTop);
      });
    };

    updateViewportMetrics();
    el.addEventListener("scroll", onScroll, { passive: true });

    let ro: ResizeObserver | null = null;
    if (typeof ResizeObserver !== "undefined") {
      ro = new ResizeObserver(() => {
        if (el.clientHeight > 0) {
          setClientHeight(el.clientHeight);
        }
      });
      ro.observe(el);
    }

    return () => {
      el.removeEventListener("scroll", onScroll);
      if (scrollRafId !== null && typeof window !== "undefined") {
        window.cancelAnimationFrame(scrollRafId);
        scrollRafId = null;
      }
      ro?.disconnect();
      if (viewportElRef.current === el) {
        viewportElRef.current = null;
      }
    };
  }, []);

  const spacerRef = React.useCallback((el: HTMLDivElement | null) => {
    spacerElRef.current = el;
    if (el) {
      el.style.setProperty("--virtual-total-h", `${latestTotalHeightRef.current}px`);
    }
  }, []);

  const windowRef = React.useCallback((el: HTMLDivElement | null) => {
    windowElRef.current = el;
    if (el) {
      el.style.setProperty("--virtual-offset-y", `${latestOffsetYRef.current}px`);
    }
  }, []);

  const measureItem = React.useCallback((key: string) => {
    const cached = refCallbackCacheRef.current.get(key);
    if (cached) return cached;
    const cb = (el: HTMLElement | null) => {
      const prevEl = elementByKeyRef.current.get(key);
      if (prevEl && prevEl !== el) {
        resizeObserverRef.current?.unobserve(prevEl);
        elementByKeyRef.current.delete(key);
      }
      if (el) {
        elementByKeyRef.current.set(key, el);
        keyByElementRef.current.set(el, key);
        resizeObserverRef.current?.observe(el);
        const h = el.getBoundingClientRect().height;
        if (h > 0) {
          const prev = measuredHeightsRef.current.get(key);
          if (prev === undefined || Math.abs(prev - h) >= 0.5) {
            measuredHeightsRef.current.set(key, h);
            scheduleMeasureFlush();
          }
        }
      }
    };
    refCallbackCacheRef.current.set(key, cb);
    return cb;
  }, [scheduleMeasureFlush]);

  const { offsets, keys, totalHeight } = React.useMemo(() => {
    void measureVersion;
    const count = items.length;
    const nextOffsets = new Array<number>(count + 1);
    const nextKeys = new Array<string>(count);
    nextOffsets[0] = 0;
    let cursor = 0;
    for (let i = 0; i < count; i += 1) {
      const item = items[i];
      if (item === undefined) continue;
      const key = getItemKey(item, i);
      nextKeys[i] = key;
      const h = measuredHeightsRef.current.get(key) ?? estimateSize(item, i);
      cursor += h + (i < count - 1 ? gapPx : 0);
      nextOffsets[i + 1] = cursor;
    }
    return {
      offsets: nextOffsets,
      keys: nextKeys,
      totalHeight: cursor,
    };
  }, [items, getItemKey, estimateSize, gapPx, measureVersion]);

  const effectiveHeight = clientHeight > 0 ? clientHeight : fallbackViewportHeight;
  const maxScrollTop = Math.max(0, totalHeight - effectiveHeight);
  const clampedScrollTop = Math.min(scrollTop, maxScrollTop);

  const startIndex = React.useMemo(() => {
    if (items.length === 0) return 0;
    const firstVisible = findIndexForOffset(offsets, clampedScrollTop);
    return Math.max(0, firstVisible - overscan);
  }, [items.length, offsets, clampedScrollTop, overscan]);

  const endIndex = React.useMemo(() => {
    if (items.length === 0) return 0;
    const bottomOffset = clampedScrollTop + effectiveHeight;
    const lastVisible = findIndexForOffset(offsets, bottomOffset);
    return Math.min(items.length, lastVisible + 1 + overscan);
  }, [items.length, offsets, clampedScrollTop, effectiveHeight, overscan]);

  const offsetY = offsets[startIndex] ?? 0;

  React.useLayoutEffect(() => {
    latestTotalHeightRef.current = totalHeight;
    latestOffsetYRef.current = offsetY;
    spacerElRef.current?.style.setProperty("--virtual-total-h", `${totalHeight}px`);
    windowElRef.current?.style.setProperty("--virtual-offset-y", `${offsetY}px`);
  }, [totalHeight, offsetY]);

  const visibleItems = React.useMemo(() => {
    const slice: Array<{ item: T; index: number; key: string }> = [];
    for (let i = startIndex; i < endIndex; i += 1) {
      const item = items[i];
      const key = keys[i];
      if (item !== undefined && key !== undefined) {
        slice.push({ item, index: i, key });
      }
    }
    return slice;
  }, [items, keys, startIndex, endIndex]);

  return {
    viewportRef,
    spacerRef,
    windowRef,
    startIndex,
    endIndex,
    totalHeight,
    offsetY,
    visibleItems,
    measureItem,
    scrollTop: clampedScrollTop,
    clientHeight: effectiveHeight,
  };
}
