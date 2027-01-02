import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { resolve } from "node:path";
import { describe, it } from "node:test";
import {
  resolveMyCloudDisplayName,
  resolveThreadTitleWithCloud,
  ZALO_MY_DOCUMENTS_TITLE,
} from "../src/lib/my-documents.ts";
import { en } from "../src/i18n/en.ts";
import { vi } from "../src/i18n/vi.ts";

const WEB_ROOT = resolve(import.meta.dirname, "..");

describe("My Documents (Zalo native name) and non-sticky top placement", () => {
  it("uses Zalo original name 'My Documents' in both EN and VI i18n dictionaries", () => {
    assert.equal(ZALO_MY_DOCUMENTS_TITLE, "My Documents");
    assert.equal(en.inbox.myCloudTitle, "My Documents");
    assert.equal(vi.inbox.myCloudTitle, "My Documents");
  });

  it("prefers Zalo's original display_name and normalizes legacy custom names to My Documents", () => {
    assert.equal(
      resolveMyCloudDisplayName({ thread_id: "cloud-1", display_name: "My Documents" }),
      "My Documents",
    );
    assert.equal(
      resolveMyCloudDisplayName({ thread_id: "cloud-1", display_name: "Truyền File" }),
      "Truyền File",
    );
    assert.equal(
      resolveMyCloudDisplayName({ thread_id: "cloud-1", display_name: "My Cloud" }),
      "My Documents",
    );
    assert.equal(
      resolveMyCloudDisplayName({ thread_id: "cloud-1", display_name: "Cloud của tôi" }),
      "My Documents",
    );
    assert.equal(
      resolveMyCloudDisplayName({ thread_id: "cloud-1", display_name: "" }),
      "My Documents",
    );
    assert.equal(
      resolveMyCloudDisplayName({ thread_id: "cloud-1", display_name: "cloud-1" }),
      "My Documents",
    );
  });

  it("resolveThreadTitleWithCloud delegates is_my_cloud threads to resolveMyCloudDisplayName", () => {
    assert.equal(
      resolveThreadTitleWithCloud({
        thread_id: "cloud-1",
        display_name: "My Cloud",
        is_my_cloud: true,
      }),
      "My Documents",
    );
    assert.equal(
      resolveThreadTitleWithCloud({
        thread_id: "u-1",
        display_name: "Alice",
        is_my_cloud: false,
      }),
      "Alice",
    );
  });

  it("renders My Documents inside ScrollArea virtualItems rather than a fixed non-scrolling rail header", () => {
    const railSrc = readFileSync(
      resolve(WEB_ROOT, "src/features/inbox/thread-rail.tsx"),
      "utf8",
    );
    assert.equal(
      railSrc.includes("myCloudShortcuts"),
      false,
      "thread-rail.tsx must not render a separate fixed myCloudShortcuts container outside ScrollArea",
    );
  });
});
