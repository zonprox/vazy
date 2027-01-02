export const ZALO_MY_DOCUMENTS_TITLE = "My Documents";

const LEGACY_MY_CLOUD_TITLES = new Set(["My Cloud", "Cloud của tôi"]);

export interface MyCloudNamedThread {
  thread_id: string;
  display_name?: string | undefined;
  original_name?: string | undefined;
  is_my_cloud?: boolean | undefined;
}

/**
 * Resolves the native Zalo name for the user's My Documents (`send2me_id`) thread,
 * preferring the original `display_name`/`original_name` from Zalo over legacy custom labels.
 */
export function resolveMyCloudDisplayName(
  thread: MyCloudNamedThread,
  fallback = ZALO_MY_DOCUMENTS_TITLE,
): string {
  for (const raw of [thread.display_name, thread.original_name]) {
    const trimmed = (raw ?? "").trim();
    if (trimmed && trimmed !== thread.thread_id && !LEGACY_MY_CLOUD_TITLES.has(trimmed)) {
      return trimmed;
    }
  }
  return fallback;
}

export function resolveThreadTitleWithCloud(
  thread: MyCloudNamedThread,
  myCloudFallback = ZALO_MY_DOCUMENTS_TITLE,
): string {
  return thread.is_my_cloud
    ? resolveMyCloudDisplayName(thread, myCloudFallback)
    : thread.display_name || thread.thread_id;
}
