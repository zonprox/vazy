import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { registerHooks } from "node:module";
import { resolve } from "node:path";
import { describe, it } from "node:test";
import { pathToFileURL } from "node:url";

const WEB_ROOT = resolve(import.meta.dirname, "..");
const REPO_ROOT = resolve(WEB_ROOT, "..");

registerHooks({
  resolve(specifier, ctx, next) {
    if (specifier.startsWith("@/")) {
      const target = `${resolve(WEB_ROOT, "src", specifier.slice(2))}.ts`;
      return { shortCircuit: true, url: pathToFileURL(target).href };
    }
    return next(specifier, ctx);
  },
});

const { isSafeExternalUrl, sanitizeImageSrc, sanitizeSameOriginMediaUrl } = await import(
  "../src/lib/media-url.ts"
);

function readRepoFile(relPath: string): string {
  return readFileSync(resolve(REPO_ROOT, relPath), "utf8");
}

describe("Gate 2 Challenger: URL Safety, Contracts, & Phases 1-4 Regressions", () => {
  it("blocks javascript:/data:/http:/protocol-relative URLs in isSafeExternalUrl, sanitizeImageSrc, and sanitizeSameOriginMediaUrl", () => {
    const xssPayloads = [
      "javascript:alert(1)",
      "JAVASCRIPT:alert(document.domain)",
      "vbscript:msgbox(1)",
      "data:text/html,<script>alert(1)</script>",
      "data:image/svg+xml,<svg onload=alert(1)>",
      "http://evil.example/phish",
      "//evil.example/open-redirect",
      "/\\evil.example/bypass",
      "https://evil.example/\nSet-Cookie: a=b",
      "blob:https://vazy.invalid/123",
    ];
    for (const payload of xssPayloads) {
      assert.equal(
        isSafeExternalUrl(payload),
        false,
        `isSafeExternalUrl must reject ${JSON.stringify(payload)}`,
      );
    }
    assert.equal(isSafeExternalUrl("https://maps.google.com/?q=10.77,106.70"), true);

    assert.equal(sanitizeImageSrc("javascript:alert(1)"), undefined);
    assert.equal(sanitizeImageSrc("data:image/svg+xml;base64,PHN2Zz4="), undefined);
    assert.equal(sanitizeImageSrc("//evil.example/x.png"), undefined);
    assert.equal(sanitizeImageSrc("/\\evil.example/x.png"), undefined);
    assert.equal(sanitizeImageSrc("http://evil.example/x.png"), undefined);
    assert.equal(
      sanitizeImageSrc("/api/v1/zalo/accounts/acc-1/media/proxy?token=abc"),
      "/api/v1/zalo/accounts/acc-1/media/proxy?token=abc",
    );

    assert.equal(sanitizeSameOriginMediaUrl("https://evil.example/video.mp4"), undefined);
    assert.equal(sanitizeSameOriginMediaUrl("/api/v1/auth/status"), undefined);
    assert.equal(
      sanitizeSameOriginMediaUrl("/api/v1/zalo/accounts/acc-1/media/proxy?token=abc"),
      "/api/v1/zalo/accounts/acc-1/media/proxy?token=abc",
    );
  });

  it("handles session_expired consistently in account-badge helpers and account-reconnect-banner", () => {
    const badgeSrc = readRepoFile("web/src/components/account-badge.tsx");
    assert.match(badgeSrc, /isAttentionAccountStatus[\s\S]*?"session_expired"/);
    assert.match(badgeSrc, /if\s*\(\s*acc\.status\s*===\s*"session_expired"\s*\)\s*return\s+false;/);
    assert.match(badgeSrc, /case\s+"session_expired":/);

    const bannerSrc = readRepoFile("web/src/components/account-reconnect-banner.tsx");
    assert.match(bannerSrc, /status\s*===\s*"session_expired"/);
    assert.match(bannerSrc, /err\.code\s*===\s*"session_expired"/);
  });

  it("preserves EditAccountDialog masked proxy testing and InfoDrawer/TasksView Phase 3-4 wiring", () => {
    const editDialogSrc = readRepoFile("web/src/features/connections/edit-account-dialog.tsx");
    assert.match(
      editDialogSrc,
      /trimmedProxy\s*\?\s*\{\s*proxy_url:\s*trimmedProxy\s*\}\s*:\s*\{\s*account_id:\s*account\.id\s*\}/,
    );
    assert.match(editDialogSrc, /auto_recover_kick/);

    const infoDrawerSrc = readRepoFile("web/src/features/inbox/info-drawer.tsx");
    assert.match(infoDrawerSrc, /field:\s*"lock_view_member"/);
    assert.match(infoDrawerSrc, /zaloApi\.groups\.addBlocked/);
    assert.match(infoDrawerSrc, /kind:\s*"edit_note"/);
    assert.match(infoDrawerSrc, /kind:\s*"edit_reminder"/);

    const tasksViewSrc = readRepoFile("web/src/features/tasks/tasks-view.tsx");
    assert.match(tasksViewSrc, /task\.zalo_todo_id/);
    assert.match(tasksViewSrc, /res\.zalo_sync_fallback/);
    assert.match(tasksViewSrc, /api\.tasks\.syncZalo/);
  });

  it("REGRESSION: RelinkQRDialogHost must not re-trigger startQR in a loop when refreshAccounts updates accounts", () => {
    const src = readRepoFile("web/src/components/relink-qr-dialog-host.tsx");
    const hookMatch = src.match(
      /const startRelinkForAccount = React\.useCallback\([\s\S]*?\},\s*\[([^\]]*)\]/,
    );
    assert.ok(hookMatch, "expected startRelinkForAccount useCallback in RelinkQRDialogHost");
    const deps = hookMatch[1] ?? "";
    const callsRefresh = /await\s+refreshAccounts\(\)/.test(hookMatch[0]);
    const effectDependsOnStart =
      /useEffect\([\s\S]*?startRelinkForAccount\([\s\S]*?\[relinkAccountId,\s*startRelinkForAccount\]/.test(
        src,
      );
    if (callsRefresh && effectDependsOnStart) {
      assert.equal(
        /\baccounts\b/.test(deps),
        false,
        "startRelinkForAccount must NOT list `accounts` in useCallback deps while calling refreshAccounts(), otherwise opening relink QR loops startQR infinitely",
      );
    }
  });

  it("REGRESSION: bank_card renderer must read backend payload.bank_bin and numeric-or-string amount", () => {
    const backendContent = readRepoFile("internal/zalo/content.go");
    const backendCore = readRepoFile("internal/server/handlers_core.go");
    assert.match(backendContent, /"bank_bin":\s*strings\.TrimSpace\(bin\)/);
    assert.match(backendCore, /keyBankBin\s*=\s*"bank_bin"|"bank_bin":\s*bin/);
    assert.match(backendCore, /(?:"bank_bin"|keyBankBin):\s*bin/);

    const richMsgSrc = readRepoFile("web/src/features/inbox/rich-message.tsx");
    const bankCase = richMsgSrc.match(/case\s+"bank_card":\s*\{[\s\S]*?\n\s{6}\}/);
    assert.ok(bankCase, "expected case \"bank_card\" in rich-message.tsx");
    assert.match(
      bankCase[0],
      /payload\.bank_bin/,
      "bank_card renderer must read payload.bank_bin emitted by parseWireBankCard and selfHealAttachment",
    );
    assert.match(
      bankCase[0],
      /Number\(payload\.amount\)/,
      "bank_card renderer should accept string amounts emitted by parseWireBankCard alongside numbers",
    );
  });

  it("REGRESSION: location cards must preserve a safe https:// map link after backend buildMessageDTO URL signing", () => {
    const backendCore = readRepoFile("internal/server/handlers_core.go");
    const richMsgSrc = readRepoFile("web/src/features/inbox/rich-message.tsx");

    // Backend signs att.URL -> /api/v1/.../media/proxy unless att.Kind == "location" is skipped or copied to att.Href.
    const signsAllUrlsWithoutHref =
      /if atts\[i\]\.URL != ""[\s\S]*?atts\[i\]\.URL = s\.signMediaURLWithBlobs/.test(
        backendCore,
      ) && !/att\.Kind\s*==\s*"location"|att\.Href\s*=\s*att\.URL/.test(backendCore);

    const locCase = richMsgSrc.match(/case\s+"location":\s*\{[\s\S]*?\n\s{6}\}/);
    assert.ok(locCase, "expected case \"location\" in rich-message.tsx");

    if (signsAllUrlsWithoutHref) {
      // Frontend must fall back to maps.google.com/?q=lat,lng when att.url is a relative media proxy path (not isSafeExternalUrl).
      assert.match(
        locCase[0],
        /isSafeExternalUrl\(att\.href\)|isSafeExternalUrl\(rawAttUrl\)/,
        "location renderer must check isSafeExternalUrl before preferring att.url over coords fallback, otherwise signed /media/proxy URLs disable the Open Map button",
      );
    }

    // Null-island guard: empty string or null lat/lng must NOT coerce to 0 via Number("").
    assert.doesNotMatch(
      locCase[0],
      /Number\(payload\.lat\s*\?\?\s*payload\.latitude\s*\?\?\s*Number\.NaN\)/,
      "location renderer must not pass empty string/null directly into Number() (which coerces '' and null to 0)",
    );
  });

  it("REGRESSION: ContactCardAttachment must validate QR/avatar URLs and avoid empty-string ?? masking", () => {
    const richMsgSrc = readRepoFile("web/src/features/inbox/rich-message.tsx");
    const cardFn = richMsgSrc.match(
      /function ContactCardAttachment\([\s\S]*?\nexport const RichMessageRow/,
    );
    assert.ok(cardFn, "expected ContactCardAttachment in rich-message.tsx");

    assert.doesNotMatch(
      cardFn[0],
      /att\.title\s*\?\?\s*payload\.display_name/,
      "ContactCardAttachment must use non-empty fallback (||) instead of ?? so att.title === '' does not blank cardName",
    );
    assert.match(
      cardFn[0],
      /att\.url|sanitizeImageSrc\(/,
      "ContactCardAttachment must prefer signed att.url or validate qrUrl via sanitizeImageSrc before rendering QR lightbox trigger",
    );
    const prefersRawQrOverSignedUrl = /payload\.qr_code_url\s*\?\?\s*payload\.qr_url\s*\?\?\s*att\.url/.test(
      cardFn[0],
    );
    assert.equal(
      prefersRawQrOverSignedUrl,
      false,
      "ContactCardAttachment must prefer backend-signed att.url (or sanitize qrUrl) instead of raw payload.qr_code_url",
    );
  });

  it("REGRESSION: legacy call placeholder check includes sendgroupcallmessage and edit_reminder preserves repeat_mode", () => {
    const richMsgSrc = readRepoFile("web/src/features/inbox/rich-message.tsx");
    assert.match(
      richMsgSrc,
      /sendgroupcallmessage/,
      "rich-message.tsx legacy call placeholder check must include sendgroupcallmessage alongside sendbubblemessage",
    );

    const infoDrawerSrc = readRepoFile("web/src/features/inbox/info-drawer.tsx");
    const editReminderCall = infoDrawerSrc.match(
      /kind:\s*"edit_reminder",\s*[\s\S]*?\}\)/,
    );
    assert.ok(editReminderCall, "expected edit_reminder modal trigger in info-drawer.tsx");
    assert.match(
      editReminderCall[0],
      /initialRepeat:\s*rem\.repeat_mode/,
      "edit_reminder must pass initialRepeat: rem.repeat_mode so editing does not reset repeat schedule to None",
    );
  });
});
