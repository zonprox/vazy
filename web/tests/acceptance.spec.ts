import { execFileSync, spawn, type ChildProcessWithoutNullStreams } from "node:child_process";
import crypto from "node:crypto";
import fs from "node:fs";
import net from "node:net";
import os from "node:os";
import path from "node:path";
import AxeBuilder from "@axe-core/playwright";
import { expect, test } from "@playwright/test";

const REPO_ROOT = path.resolve(import.meta.dirname, "../..");

async function findFreePort(): Promise<number> {
  return await new Promise((resolve, reject) => {
    const srv = net.createServer();
    srv.unref();
    srv.on("error", reject);
    srv.listen(0, "127.0.0.1", () => {
      const addr = srv.address();
      if (addr && typeof addr === "object") {
        const port = addr.port;
        srv.close(() => resolve(port));
      } else {
        srv.close(() => reject(new Error("failed to acquire ephemeral port")));
      }
    });
  });
}

async function waitForHealthz(baseURL: string, proc: ChildProcessWithoutNullStreams): Promise<void> {
  const deadline = Date.now() + 20_000;
  while (Date.now() < deadline) {
    if (proc.exitCode !== null) {
      throw new Error(`vazy serve exited prematurely with code ${proc.exitCode}`);
    }
    try {
      const res = await fetch(`${baseURL}/healthz`);
      if (res.ok) {
        return;
      }
    } catch {
      // Server still booting
    }
    await new Promise((r) => setTimeout(r, 100));
  }
  throw new Error(`timed out waiting for ${baseURL}/healthz`);
}

test.describe("Vazy Full-Stack Real Binary E2E Acceptance", () => {
  test.describe.configure({ mode: "serial" });

  let workDir = "";
  let binPath = "";
  let dataDir = "";
  let baseURL = "";
  let setupCode = "";
  let serverProc: ChildProcessWithoutNullStreams | null = null;

  test.beforeAll(async () => {
    test.setTimeout(180_000);
    workDir = fs.mkdtempSync(path.join(os.tmpdir(), "vazy-e2e-"));
    dataDir = path.join(workDir, "data");
    fs.mkdirSync(dataDir, { recursive: true });

    const prebuiltBin = process.env.VAZY_E2E_BIN?.trim();
    if (prebuiltBin && fs.existsSync(prebuiltBin)) {
      binPath = prebuiltBin;
    } else {
      binPath = path.join(workDir, "vazy");
      execFileSync("go", ["build", "-o", binPath, "./cmd/vazy"], {
        cwd: REPO_ROOT,
        env: { ...process.env, CGO_ENABLED: "0" },
        stdio: "pipe",
      });
    }

    const port = await findFreePort();
    baseURL = `http://127.0.0.1:${port}`;
    const masterKeyHex = crypto.randomBytes(32).toString("hex");

    const proc = spawn(binPath, ["serve"], {
      cwd: REPO_ROOT,
      env: {
        ...process.env,
        VAZY_LISTEN_ADDR: `127.0.0.1:${port}`,
        VAZY_DATA_DIR: dataDir,
        VAZY_MASTER_KEY: masterKeyHex,
        VAZY_REQUIRE_SETUP_CODE: "true",
        VAZY_ALLOWED_ORIGINS: baseURL,
        VAZY_TZ: "Asia/Ho_Chi_Minh",
      },
      stdio: ["pipe", "pipe", "pipe"],
    });
    serverProc = proc;

    let stdoutBuf = "";
    let stderrBuf = "";
    const setupCodePromise = new Promise<string>((resolve, reject) => {
      const timeout = setTimeout(() => {
        reject(new Error(`Timed out waiting for Setup Code. stdout=${stdoutBuf} stderr=${stderrBuf}`));
      }, 15_000);

      proc.stdout.on("data", (chunk: Buffer) => {
        stdoutBuf += chunk.toString("utf8");
        const m = /\[VAZY_BOOTSTRAP\] One-time Setup Code:\s*([A-Za-z0-9]+)/.exec(stdoutBuf);
        if (m?.[1]) {
          clearTimeout(timeout);
          resolve(m[1]);
        }
      });
      proc.stderr.on("data", (chunk: Buffer) => {
        stderrBuf += chunk.toString("utf8");
      });
      proc.once("exit", (code) => {
        clearTimeout(timeout);
        reject(new Error(`vazy exited (${code}) before emitting setup code. stderr=${stderrBuf}`));
      });
    });

    setupCode = await setupCodePromise;
    await waitForHealthz(baseURL, proc);
  });

  test.afterAll(async () => {
    if (serverProc && serverProc.exitCode === null) {
      serverProc.kill("SIGTERM");
      await new Promise<void>((resolve) => {
        const timer = setTimeout(() => {
          serverProc?.kill("SIGKILL");
          resolve();
        }, 5_000);
        serverProc?.once("exit", () => {
          clearTimeout(timer);
          resolve();
        });
      });
    }
    if (workDir) {
      fs.rmSync(workDir, { recursive: true, force: true });
    }
  });

  test("boots real Go binary, enforces strict CSP/Trusted Types, completes /setup with Setup Code, switches EN/VI, navigates all views, and passes WCAG 2.2 AA", async ({
    page,
  }, testInfo) => {
    test.setTimeout(90_000);
    if (testInfo.project.name.includes("mobile")) {
      await page.setViewportSize({ width: 390, height: 844 });
    } else {
      await page.setViewportSize({ width: 1440, height: 900 });
    }

    const consoleErrors: string[] = [];
    const pageErrors: string[] = [];
    const failedRequests: string[] = [];

    page.on("console", (msg) => {
      if (msg.type() === "error") {
        consoleErrors.push(msg.text());
      }
    });
    page.on("pageerror", (err) => {
      pageErrors.push(err.message);
    });
    page.on("requestfailed", (req) => {
      failedRequests.push(`${req.method()} ${req.url()}: ${req.failure()?.errorText ?? "failed"}`);
    });
    page.on("response", (res) => {
      if (res.status() >= 500) {
        failedRequests.push(`HTTP ${res.status()} ${res.url()}`);
      }
    });

    // 1. Navigate to real server root & assert active CSP + Trusted Types headers.
    const rootResponse = await page.goto(baseURL, { waitUntil: "networkidle" });
    expect(rootResponse).not.toBeNull();
    expect(rootResponse?.status()).toBe(200);

    const headers = rootResponse?.headers() ?? {};
    const csp = headers["content-security-policy"] ?? "";
    expect(csp).toContain("img-src 'self' data: blob:");
    expect(csp).toContain("media-src 'self' blob:");
    expect(csp).toContain("require-trusted-types-for 'script'");
    expect(csp).toContain("trusted-types vazy-turnstile");
    expect(csp).not.toContain("'unsafe-inline'");
    expect(headers["permissions-policy"]).toBe("camera=(), geolocation=(), microphone=()");
    expect(headers["x-frame-options"]).toBe("DENY");
    expect(headers["x-content-type-options"]).toBe("nosniff");

    const authStatusRes = await page.request.get(`${baseURL}/api/v1/auth/status`);
    expect(authStatusRes.ok()).toBe(true);
    const authStatusJson = (await authStatusRes.json()) as { allow_mic_recording?: boolean };
    expect(authStatusJson.allow_mic_recording).toBe(false);

    // 2. Verify /setup form renders with Setup Code field and EN <-> VI toggle works.
    await expect(page.getByRole("heading", { name: "Set up Vazy" })).toBeVisible();
    await expect(page.getByLabel("Setup code")).toBeVisible();

    await page.getByRole("button", { name: /Switch language/i }).click();
    await expect(page.getByRole("heading", { name: "Thiết lập Vazy" })).toBeVisible();
    await page.getByRole("button", { name: /Chuyển ngôn ngữ/i }).click();
    await expect(page.getByRole("heading", { name: "Set up Vazy" })).toBeVisible();

    // 3. Complete real /setup using the printed one-time Setup Code.
    await page.getByLabel("Username").fill("owner");
    await page.getByLabel("Display name").fill("Vazy Owner");
    await page.getByLabel("Password").fill("VeryStrongPassword123!");
    await page.getByLabel("Setup code").fill(setupCode);
    await page.getByRole("button", { name: "Create account" }).click();

    // 4. Lands in Inbox with live WebSocket badge.
    await expect(page.getByRole("heading", { name: "Inbox" })).toBeVisible();
    await expect(page.getByText("Live", { exact: true })).toBeVisible();

    // 5. Switch EN <-> VI inside authenticated shell and back to EN.
    await page.getByRole("button", { name: /Switch language/i }).click();
    await expect(page.getByRole("heading", { name: "Hộp thư" })).toBeVisible();
    await page.getByRole("button", { name: /Chuyển ngôn ngữ/i }).click();
    await expect(page.getByRole("heading", { name: "Inbox" })).toBeVisible();

    // 6. Verify Hidden Chat PIN modal & zero browser storage persistence on Inbox.
    const mobileConvBtn = page.getByRole("button", { name: "Conversations", exact: true }).first();
    if (await mobileConvBtn.isVisible()) {
      await mobileConvBtn.click();
    }
    await page.getByRole("button", { name: "Hidden", exact: true }).click();
    await expect(page.getByRole("heading", { name: "Hidden chats PIN" })).toBeVisible();
    await page.getByPlaceholder("4-digit PIN").fill("4321");
    const persistedPinFound = await page.evaluate(() => {
      const checkStorage = (st: Storage) => {
        for (let i = 0; i < st.length; i += 1) {
          const k = st.key(i) ?? "";
          const v = st.getItem(k) ?? "";
          if (k.toLowerCase().includes("pin") || v.includes("4321")) return true;
        }
        return false;
      };
      return checkStorage(window.localStorage) || checkStorage(window.sessionStorage);
    });
    expect(persistedPinFound).toBe(false);
    await page.getByRole("button", { name: "Cancel", exact: true }).click();
    await expect(page.getByRole("heading", { name: "Hidden chats PIN" })).toBeHidden();
    const mobileRailClose = page.locator('[data-slot="sheet-close"]').first();
    if (await mobileRailClose.isVisible()) {
      await mobileRailClose.click();
    }

    // 7. WCAG 2.2 AA Axe scan on authenticated Inbox.
    const axeInbox = await new AxeBuilder({ page })
      .withTags(["wcag2a", "wcag2aa", "wcag22aa"])
      .analyze();
    expect(axeInbox.violations).toEqual([]);

    // 8. Navigate across all 9 workspace routes against the real Go backend.
    const navigateTo = async (label: string, expectedHeading: string) => {
      const trigger = page.locator('[data-sidebar="trigger"]');
      const mobileSheet = page.locator('[data-mobile="true"]');
      const navBtn = page.getByRole("button", { name: label, exact: true }).first();
      if (await mobileSheet.isVisible()) {
        await expect(mobileSheet).toBeHidden();
      }
      if (!(await navBtn.isVisible())) {
        await trigger.click();
        await expect(navBtn).toBeVisible();
      }
      await navBtn.click();
      await expect(page.getByRole("heading", { name: expectedHeading })).toBeVisible();
    };

    await navigateTo("Contacts", "Contacts & Groups");
    await navigateTo("Approvals", "Approvals");
    await expect(page.getByText("All caught up")).toBeVisible();

    await navigateTo("Tasks", "Tasks");
    await navigateTo("Scopes", "Scopes & Personas");
    await navigateTo("Connections", "Connections");
    await navigateTo("Assistant", "Assistant & Knowledge");
    await navigateTo("System status", "System status");

    await navigateTo("Settings", "Settings");
    if (!testInfo.project.name.includes("mobile")) {
      const mainBox = await page.locator("main#main-content").boundingBox();
      expect(mainBox).not.toBeNull();
      expect(mainBox?.width ?? 0).toBeGreaterThanOrEqual(1100);
    }
    await expect(page.getByRole("table")).toBeVisible();
    await expect(page.getByText("Google Gemini")).toBeVisible();
    await expect(page.getByText("OpenAI", { exact: true }).first()).toBeVisible();

    // Create & delete a real custom OpenAI-compatible provider against the real Go + SQLite backend.
    await page.getByRole("button", { name: "Add custom endpoint" }).click();
    await expect(page.getByRole("heading", { name: "Add OpenAI-compatible provider" })).toBeVisible();
    await page.getByRole("button", { name: "DeepSeek" }).click();
    await page.getByRole("button", { name: "Create" }).click();
    await expect(page.getByText("https://api.deepseek.com/v1")).toBeVisible();

    await page.getByRole("button", { name: "Actions for DeepSeek" }).click();
    await page.getByRole("menuitem", { name: "Delete provider" }).click();
    await expect(page.getByRole("heading", { name: "Delete DeepSeek?" })).toBeVisible();
    await page.getByRole("button", { name: "Delete", exact: true }).click();
    await expect(page.locator('[data-slot="alert-dialog-content"]')).toHaveCount(0);
    await expect(page.getByText("https://api.deepseek.com/v1")).toBeHidden();

    // Check Activity Log tab shows the real bootstrap/setup and AI provider audit entries.
    await page.getByRole("tab", { name: "Activity Log" }).click();
    await expect(page.getByText("admin.setup")).toBeVisible();
    await expect(page.getByText("settings.ai_created")).toBeVisible();
    await expect(page.getByRole("button", { name: "Refresh" })).toBeEnabled();

    const axeSettings = await new AxeBuilder({ page })
      .withTags(["wcag2a", "wcag2aa", "wcag22aa"])
      .analyze();
    expect(axeSettings.violations).toEqual([]);

    expect(consoleErrors).toEqual([]);
    expect(pageErrors).toEqual([]);
    expect(failedRequests).toEqual([]);
  });

  test("enables Permissions-Policy microphone=(self) when VAZY_ALLOW_MIC_RECORDING=true", async ({
    page,
  }) => {
    const micDataDir = fs.mkdtempSync(path.join(os.tmpdir(), "vazy-e2e-mic-"));
    const port = await findFreePort();
    const micBaseURL = `http://127.0.0.1:${port}`;
    const proc = spawn(binPath, ["serve"], {
      cwd: REPO_ROOT,
      env: {
        ...process.env,
        VAZY_LISTEN_ADDR: `127.0.0.1:${port}`,
        VAZY_DATA_DIR: micDataDir,
        VAZY_MASTER_KEY: crypto.randomBytes(32).toString("hex"),
        VAZY_REQUIRE_SETUP_CODE: "false",
        VAZY_ALLOW_MIC_RECORDING: "true",
        VAZY_ALLOWED_ORIGINS: micBaseURL,
        VAZY_TZ: "Asia/Ho_Chi_Minh",
      },
      stdio: ["pipe", "pipe", "pipe"],
    });

    try {
      await waitForHealthz(micBaseURL, proc);
      const res = await page.goto(micBaseURL, { waitUntil: "networkidle" });
      expect(res?.status()).toBe(200);
      expect(res?.headers()["permissions-policy"]).toBe(
        "camera=(), geolocation=(), microphone=(self)",
      );

      const statusRes = await page.request.get(`${micBaseURL}/api/v1/auth/status`);
      expect(statusRes.ok()).toBe(true);
      const statusJson = (await statusRes.json()) as { allow_mic_recording?: boolean };
      expect(statusJson.allow_mic_recording).toBe(true);
    } finally {
      if (proc.exitCode === null) {
        proc.kill("SIGTERM");
        await new Promise<void>((resolve) => {
          const timer = setTimeout(() => {
            proc.kill("SIGKILL");
            resolve();
          }, 5_000);
          proc.once("exit", () => {
            clearTimeout(timer);
            resolve();
          });
        });
      }
      fs.rmSync(micDataDir, { recursive: true, force: true });
    }
  });
});
