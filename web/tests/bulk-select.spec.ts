import AxeBuilder from "@axe-core/playwright";
import { expect, test } from "@playwright/test";

const STRICT_CSP = [
  "default-src 'self'",
  "script-src 'self' https://challenges.cloudflare.com",
  "script-src-elem 'self' https://challenges.cloudflare.com",
  "style-src 'self'",
  "style-src-elem 'self'",
  "img-src 'self' data: blob:",
  "media-src 'self' blob:",
  "font-src 'self'",
  "connect-src 'self' ws://127.0.0.1:4173 https://challenges.cloudflare.com",
  "frame-src https://challenges.cloudflare.com",
  "object-src 'none'",
  "base-uri 'none'",
  "frame-ancestors 'none'",
  "require-trusted-types-for 'script'",
  "trusted-types vazy-turnstile",
].join("; ");

test.describe("Approvals & Tasks Multi-Select Bulk Workflows (EN/VI + WCAG 2.2 AA)", () => {
  test("select multiple approvals to reject/delete and select multiple tasks in board & table views", async ({
    page,
  }) => {
    test.setTimeout(90_000);
    const consoleErrors: string[] = [];
    const pageErrors: string[] = [];
    page.on("console", (msg) => {
      if (msg.type() === "error") consoleErrors.push(msg.text());
    });
    page.on("pageerror", (err) => {
      pageErrors.push(err.message);
    });

    const nowSec = Math.floor(Date.now() / 1000);
    let approvalsState = [
      {
        id: "app-1",
        short_code: "AA11",
        account_id: "acc-1",
        account_label: "Công việc",
        thread_id: "t-1",
        thread_name: "Lan Khách hàng",
        action_type: "create_task",
        payload: { title: "Gửi báo giá quý 4", description: "Khách yêu cầu trong hôm nay", priority: "high" },
        confidence: 0.91,
        source_quote: "Em gửi báo giá quý 4 giúp chị nhé",
        status: "pending",
        expires_at: nowSec + 3600,
        created_at: nowSec - 120,
      },
      {
        id: "app-2",
        short_code: "BB22",
        account_id: "acc-1",
        account_label: "Công việc",
        thread_id: "t-2",
        thread_name: "Minh Đối tác",
        action_type: "send_reply",
        payload: { text: "Dạ em đã nhận thông tin ạ." },
        confidence: 0.88,
        source_quote: "Check giúp anh file mới gửi",
        status: "pending",
        expires_at: nowSec + 3600,
        created_at: nowSec - 90,
      },
      {
        id: "app-3",
        short_code: "CC33",
        account_id: "acc-1",
        account_label: "Công việc",
        thread_id: "t-3",
        thread_name: "Huy Kỹ thuật",
        action_type: "send_reply",
        payload: { text: "Ok lát anh xem ngay." },
        confidence: 0.85,
        source_quote: "Xem giúp em PR deploy",
        status: "pending",
        expires_at: nowSec + 3600,
        created_at: nowSec - 60,
      },
    ];

    let tasksState = [
      {
        id: "task-1",
        account_id: "acc-1",
        account_label: "Công việc",
        title: "Gửi báo giá dự án A",
        description: "Báo giá bản cập nhật",
        status: "new",
        progress_pct: 0,
        priority: "high",
        requester_uid: "u-1",
        assignee_uid: "",
        source_thread_id: "t-1",
        source_thread_name: "Lan Khách hàng",
        visibility: "private",
        due_at: nowSec + 86400,
        updated_at: nowSec - 60,
        updates: [],
      },
      {
        id: "task-2",
        account_id: "acc-1",
        account_label: "Công việc",
        title: "Kiểm tra hợp đồng B",
        description: "Rà soát điều khoản",
        status: "new",
        progress_pct: 20,
        priority: "medium",
        requester_uid: "u-2",
        assignee_uid: "",
        source_thread_id: "t-2",
        source_thread_name: "Minh Đối tác",
        visibility: "private",
        due_at: nowSec + 172800,
        updated_at: nowSec - 30,
        updates: [],
      },
      {
        id: "task-3",
        account_id: "acc-1",
        account_label: "Công việc",
        title: "Chốt lịch họp tuần",
        description: "",
        status: "in_progress",
        progress_pct: 50,
        priority: "low",
        requester_uid: "u-3",
        assignee_uid: "",
        source_thread_id: "t-3",
        source_thread_name: "Huy Kỹ thuật",
        visibility: "shared",
        due_at: 0,
        updated_at: nowSec - 10,
        updates: [],
      },
    ];

    const bulkCalls: Array<{ endpoint: string; body: Record<string, unknown> }> = [];

    await page.route("http://127.0.0.1:4173/**", async (route) => {
      const url = new URL(route.request().url());
      if (url.pathname === "/" || url.pathname === "/approvals" || url.pathname === "/tasks") {
        const response = await route.fetch();
        await route.fulfill({
          response,
          headers: {
            ...response.headers(),
            "content-security-policy": STRICT_CSP,
            "permissions-policy": "camera=(), geolocation=(), microphone=()",
          },
        });
        return;
      }
      await route.continue();
    });

    await page.routeWebSocket(/\/api\/v1\/events(?:\?.*)?$/, (ws) => {
      ws.onMessage(() => {});
    });

    await page.route("**/api/v1/**", async (route) => {
      const req = route.request();
      const url = new URL(req.url());
      const path = url.pathname;

      if (path === "/api/v1/events/stream") {
        await route.fulfill({
          status: 200,
          contentType: "text/event-stream; charset=utf-8",
          body: 'event: ready\ndata: {"epoch":"e-bulk-1","latest_seq":0}\n\n',
        });
        return;
      }
      if (path === "/api/v1/auth/status") {
        await route.fulfill({
          status: 200,
          contentType: "application/json",
          body: JSON.stringify({
            initialized: true,
            authenticated: true,
            requires_setup_code: false,
            allow_mic_recording: false,
            turnstile_site_key: "",
            admin: { username: "admin", display_name: "Owner", preferred_locale: "vi" },
          }),
        });
        return;
      }
      if (path === "/api/v1/zalo/accounts") {
        await route.fulfill({
          status: 200,
          contentType: "application/json",
          body: JSON.stringify({
            accounts: [
              {
                id: "acc-1",
                zalo_uid: "1001",
                label: "Công việc",
                color_tag: "blue",
                display_name: "Minh",
                avatar_url: "",
                has_proxy: false,
                has_session: true,
                status: "connected",
                last_error: "",
                enabled: true,
                last_connected_at: nowSec - 60,
              },
            ],
          }),
        });
        return;
      }
      if (path === "/api/v1/approvals" && req.method() === "GET") {
        await route.fulfill({
          status: 200,
          contentType: "application/json",
          body: JSON.stringify({ approvals: approvalsState }),
        });
        return;
      }
      if (path === "/api/v1/approvals/bulk" && req.method() === "POST") {
        const body = req.postDataJSON() as { action: string; ids: string[] };
        bulkCalls.push({ endpoint: path, body });
        const idSet = new Set(body.ids);
        approvalsState = approvalsState.filter((item) => !idSet.has(item.id));
        await route.fulfill({
          status: 200,
          contentType: "application/json",
          body: JSON.stringify({ succeeded: body.ids, failed: [] }),
        });
        return;
      }
      if (path === "/api/v1/tasks" && req.method() === "GET") {
        await route.fulfill({
          status: 200,
          contentType: "application/json",
          body: JSON.stringify({ tasks: tasksState }),
        });
        return;
      }
      if (path === "/api/v1/tasks/bulk" && req.method() === "POST") {
        const body = req.postDataJSON() as {
          action: string;
          ids: string[];
          status?: string;
          priority?: string;
        };
        bulkCalls.push({ endpoint: path, body });
        const idSet = new Set(body.ids);
        if (body.action === "delete") {
          tasksState = tasksState.filter((item) => !idSet.has(item.id));
        } else if (body.action === "update_status" && body.status) {
          tasksState = tasksState.map((item) =>
            idSet.has(item.id)
              ? {
                  ...item,
                  status: body.status as string,
                  progress_pct: body.status === "done" ? 100 : item.progress_pct,
                }
              : item,
          );
        } else if (body.action === "update_priority" && body.priority) {
          tasksState = tasksState.map((item) =>
            idSet.has(item.id) ? { ...item, priority: body.priority as string } : item,
          );
        }
        await route.fulfill({
          status: 200,
          contentType: "application/json",
          body: JSON.stringify({ succeeded: body.ids, failed: [] }),
        });
        return;
      }
      await route.fulfill({
        status: 200,
        contentType: "application/json",
        body: JSON.stringify({}),
      });
    });

    // 1. Approvals View: toggle Select mode, select 2 items, bulk reject, then select remaining & bulk delete.
    await page.goto("http://127.0.0.1:4173/approvals");
    await expect(page.getByRole("heading", { level: 1, name: "Chờ duyệt" })).toBeVisible();
    await expect(page.getByText("Gửi báo giá quý 4", { exact: true })).toBeVisible();

    await page.getByRole("button", { name: "Chọn nhiều" }).click();
    const approvalBar = page.getByRole("region", {
      name: "Thao tác hàng loạt cho danh sách chờ duyệt",
    });
    await expect(approvalBar).toBeVisible();

    await page.getByRole("checkbox", { name: "Chọn mục #AA11" }).click();
    await page.getByRole("checkbox", { name: "Chọn mục #BB22" }).click();
    await expect(approvalBar.getByText("Đã chọn 2")).toBeVisible();

    // Run axe WCAG 2.2 AA check with select mode toolbar open
    const approvalAxe = await new AxeBuilder({ page })
      .withTags(["wcag2a", "wcag2aa", "wcag22aa"])
      .analyze();
    expect(approvalAxe.violations).toEqual([]);

    // Bulk reject selected 2 items
    await approvalBar.getByRole("button", { name: "Từ chối" }).click();
    await expect(page.getByRole("alertdialog")).toBeVisible();
    await page.getByRole("alertdialog").getByRole("button", { name: "Từ chối" }).click();
    await expect(page.getByText("#AA11")).toHaveCount(0);
    await expect(page.getByText("#BB22")).toHaveCount(0);
    await expect(page.getByText("#CC33")).toBeVisible();

    // Select remaining item & bulk delete
    await page.getByRole("checkbox", { name: "Chọn mục #CC33" }).click();
    await approvalBar.getByRole("button", { name: "Xóa" }).click();
    await page.getByRole("alertdialog").getByRole("button", { name: "Xóa" }).click();
    await expect(page.getByText("Không có mục chờ duyệt")).toBeVisible();

    expect(bulkCalls[0]).toEqual({
      endpoint: "/api/v1/approvals/bulk",
      body: { action: "reject", ids: ["app-1", "app-2"] },
    });
    expect(bulkCalls[1]).toEqual({
      endpoint: "/api/v1/approvals/bulk",
      body: { action: "delete", ids: ["app-3"] },
    });

    // 2. Tasks View: Board column select -> bulk mark done; Table view -> select & bulk delete.
    await page.goto("http://127.0.0.1:4173/tasks");
    await expect(page.getByRole("heading", { level: 1, name: "Công việc" })).toBeVisible();
    await expect(page.getByText("Gửi báo giá dự án A")).toBeVisible();

    await page.getByRole("button", { name: "Chọn nhiều" }).click();
    const taskBar = page.getByRole("region", { name: "Thao tác hàng loạt cho công việc" });
    await expect(taskBar).toBeVisible();

    // Select entire "Mới" column (2 tasks) in one click and mark done
    await page.getByRole("checkbox", { name: "Chọn tất cả công việc ở cột Mới" }).click();
    await expect(taskBar.getByText("Đã chọn 2")).toBeVisible();

    const taskBoardAxe = await new AxeBuilder({ page })
      .withTags(["wcag2a", "wcag2aa", "wcag22aa"])
      .analyze();
    expect(taskBoardAxe.violations).toEqual([]);

    await taskBar.getByRole("button", { name: "Hoàn thành" }).click();
    await expect(taskBar.getByText("Đã chọn 0")).toBeVisible();

    // Switch to Table view, select all visible tasks, and bulk delete
    await page.getByRole("tab", { name: "Danh sách" }).click();
    await taskBar.getByRole("checkbox", { name: "Chọn tất cả công việc đang hiển thị" }).click();
    await expect(taskBar.getByText("Đã chọn 3")).toBeVisible();

    const taskTableAxe = await new AxeBuilder({ page })
      .withTags(["wcag2a", "wcag2aa", "wcag22aa"])
      .analyze();
    expect(taskTableAxe.violations).toEqual([]);

    await taskBar.getByRole("button", { name: "Xóa" }).click();
    await expect(page.getByRole("alertdialog")).toBeVisible();
    await page.getByRole("alertdialog").getByRole("button", { name: "Xóa" }).click();
    await expect(page.getByText("Chưa có công việc")).toBeVisible();

    expect(bulkCalls[2]).toEqual({
      endpoint: "/api/v1/tasks/bulk",
      body: { action: "update_status", ids: ["task-1", "task-2"], status: "done" },
    });
    expect(bulkCalls[3]).toEqual({
      endpoint: "/api/v1/tasks/bulk",
      body: { action: "delete", ids: ["task-1", "task-2", "task-3"] },
    });

    expect(consoleErrors).toEqual([]);
    expect(pageErrors).toEqual([]);
  });
});
