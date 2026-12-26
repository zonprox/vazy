interface SchedulerLike {
  yield?: () => Promise<void>;
  postTask?: (callback: () => void, options?: { priority?: "user-blocking" | "user-visible" | "background" }) => Promise<void>;
}

/**
 * Cooperatively yields control back to the browser main thread so input events
 * and painting stay responsive during large batch state merges or sorts.
 */
export function yieldToMain(): Promise<void> {
  const sched = (globalThis as { scheduler?: SchedulerLike }).scheduler;
  if (sched && typeof sched.yield === "function") {
    return sched.yield();
  }
  if (sched && typeof sched.postTask === "function") {
    return sched.postTask(() => {}, { priority: "background" });
  }
  return new Promise((resolve) => {
    setTimeout(resolve, 0);
  });
}
