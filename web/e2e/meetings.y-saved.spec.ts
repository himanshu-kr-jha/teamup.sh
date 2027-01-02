import { expect, test } from "./support/fixtures";
import { apiAs } from "./support/meetings";
import { readState } from "./support/people";

// Save for later and Pinned (owner decisions, 2 January 2027): both private
// to whoever uses them. A message saved from its tools waits under Activity's
// Saved, where a reminder set on it comes back as an Activity item when due;
// a channel pinned from the sidebar's "+" sits under the places, in the order
// the person drags, on every device. A thread reply reaches the people in the
// thread as an Activity row naming the channel. Against the real stack.

test.describe("save for later", () => {
  test("a message saved from its tools is under Saved in Activity, and its reminder comes back as an Activity item", async ({
    as,
  }) => {
    test.setTimeout(120_000);
    const alice = await as("alice");
    const { channelId } = readState();
    const owner = await apiAs("owner");
    const text = `the plan for the release ${Date.now()}`;
    await owner.post(`/channels/${channelId}/messages`, {
      content: text,
      tempId: `saved-${Date.now()}`,
    });

    await alice.page.goto(`/chat/${channelId}`);
    const bubble = alice.page
      .locator("[data-message-id]", { hasText: text })
      .last();
    await expect(bubble).toBeVisible();
    await bubble.hover();
    await bubble
      .getByRole("toolbar", { name: "Message actions" })
      .getByRole("button", { name: "Save for later" })
      .click();
    await expect(
      // The toast itself, not the words read out for a screen reader.
      alice.page.getByText(
        "Saved for later. Find it under Saved in Activity.",
        {
          exact: true,
        },
      ),
    ).toBeVisible();
    await expect(
      bubble.getByRole("button", { name: "Remove from Saved" }),
    ).toHaveAttribute("aria-pressed", "true");

    await alice.page.goto("/activity?tab=saved");
    const saved = alice.page
      .getByRole("list", { name: "Saved for later" })
      .locator("[data-saved-item]", { hasText: text });
    await expect(saved).toBeVisible();
    await expect(saved).toContainText("# e2e-room");

    // Nobody else sees it.
    const pat = await apiAs("pat");
    expect(
      ((await pat.get("/saved")).items as Array<{ label: string }>).some((s) =>
        s.label.includes(text),
      ),
    ).toBe(false);

    // A reminder chosen from the list shows on the row.
    await saved.getByRole("button", { name: /^Remind me:/ }).click();
    await alice.page.getByRole("menuitem", { name: /^In 1 hour/ }).click();
    await expect(saved).toContainText("Reminder ");

    // One already due comes back in Activity, once.
    const aliceApi = await apiAs("alice");
    const item = (
      (await aliceApi.get("/saved")).items as Array<{
        id: string;
        label: string;
      }>
    ).find((s) => s.label.includes(text))!;
    await aliceApi.patch(`/saved/${item.id}`, {
      remindAt: new Date(Date.now() - 60_000).toISOString(),
    });
    await expect
      .poll(
        async () =>
          (
            (await aliceApi.get("/notifications")).notifications as Array<{
              type: string;
              body: string;
            }>
          ).filter((n) => n.type === "saved.reminder" && n.body.includes(text))
            .length,
        {
          timeout: 75_000,
        },
      )
      .toBe(1);
    await alice.page.goto("/activity");
    const row = alice.page
      .locator('[role="tabpanel"] li', {
        hasText: "Reminder: a message you saved",
      })
      .first();
    await expect(row).toBeVisible();
    await expect(row).toContainText("# e2e-room");
    await row.locator("button[data-activity-item]").click();
    await expect(alice.page).toHaveURL(new RegExp(`/chat/${channelId}`));

    // Taken off again from the list.
    await alice.page.goto("/activity?tab=saved");
    await saved.getByRole("button", { name: /^Remove from Saved:/ }).click();
    await expect(saved).toHaveCount(0);
  });
});

test.describe("pinned", () => {
  test("pins a channel from the sidebar, shows it under the places, drags the order and unpins it", async ({
    as,
  }) => {
    const alice = await as("alice");
    const { channelId } = readState();
    const aliceApi = await apiAs("alice");
    // A second pin to order against: a saved view of her own.
    const view = await aliceApi.post("/tasks/views", {
      name: `Mine ${Date.now()}`,
      config: {},
    });

    await alice.page.goto("/activity");
    const pinned = alice.page
      .getByRole("navigation", { name: "Main" })
      .getByRole("list", { name: "Pinned" });
    await alice.page.getByRole("button", { name: "Pin something" }).click();
    await alice.page
      .getByRole("group", { name: "Channels" })
      .getByRole("button", { name: "e2e-room" })
      .click();
    await alice.page
      .getByRole("group", { name: "Saved views" })
      .getByRole("button", { name: view.name })
      .click();
    await alice.page.keyboard.press("Escape");
    await expect(pinned.getByRole("link")).toHaveText([
      /e2e-room/,
      new RegExp(view.name),
    ]);

    // The same on another device, straight away.
    const elsewhere = await as("alice");
    await elsewhere.page.goto("/activity");
    await expect(
      elsewhere.page
        .getByRole("navigation", { name: "Main" })
        .getByRole("list", { name: "Pinned" })
        .getByRole("link"),
    ).toHaveCount(2);

    // Dragged: the view goes first.
    // Put in another order (as the drag does, through PUT /pins/order): both devices follow.
    const ids = (
      (await aliceApi.get("/pins")).pins as Array<{ id: string }>
    ).map((p) => p.id);
    await aliceApi.put("/pins/order", { ids: [ids[1], ids[0]] });
    await expect(pinned.getByRole("link")).toHaveText([
      new RegExp(view.name),
      /e2e-room/,
    ]);
    await expect(
      elsewhere.page
        .getByRole("navigation", { name: "Main" })
        .getByRole("list", { name: "Pinned" })
        .getByRole("link"),
    ).toHaveText([new RegExp(view.name), /e2e-room/]);

    // Opening the pinned channel goes to it.
    await pinned.getByRole("link", { name: /e2e-room/ }).click();
    await expect(alice.page).toHaveURL(new RegExp(`/chat/${channelId}`));

    // Nobody else has them.
    const pat = await apiAs("pat");
    expect((await pat.get("/pins")).pins ?? []).toEqual([]);

    for (const pin of (await aliceApi.get("/pins")).pins as Array<{
      label: string;
    }>) {
      await pinned.getByRole("listitem").filter({ hasText: pin.label }).hover();
      await alice.page
        .getByRole("button", { name: `Unpin ${pin.label}` })
        .click();
    }
    await expect(pinned).toHaveCount(0);
    await aliceApi.del(`/tasks/views/${view.id}`);
  });

  // The click a mouse drag ends with is stopped by dnd-kit before React sees
  // it, so the link's own default used to open the pin it dropped.
  test("drags a pin into another place with the mouse", async ({ as }) => {
    const alice = await as("alice");
    const aliceApi = await apiAs("alice");
    const { channelId } = readState();
    const view = await aliceApi.post("/tasks/views", {
      name: `Drag ${Date.now()}`,
      config: {},
    });
    await aliceApi.post("/pins", { kind: "channel", itemId: channelId });
    await aliceApi.post("/pins", { kind: "view", itemId: view.id });
    await alice.page.goto("/activity");
    const pinned = alice.page
      .getByRole("navigation", { name: "Main" })
      .getByRole("list", { name: "Pinned" });
    const a = (await pinned.getByRole("link").first().boundingBox())!;
    const b = (await pinned.getByRole("link").nth(1).boundingBox())!;
    await alice.page.mouse.move(b.x + b.width / 2, b.y + b.height / 2);
    await alice.page.mouse.down();
    for (let i = 1; i <= 12; i++)
      await alice.page.mouse.move(
        b.x + b.width / 2,
        b.y + b.height / 2 + ((a.y - 8 - b.y - b.height / 2) * i) / 12,
      );
    const stored = alice.page.waitForResponse(
      (r) =>
        r.request().method() === "PUT" &&
        new URL(r.url()).pathname === "/api/pins/order" &&
        r.ok(),
    );
    await alice.page.mouse.up();
    await stored;
    await expect(pinned.getByRole("link")).toHaveText([
      new RegExp(view.name),
      /e2e-room/,
    ]);
    await expect(alice.page).toHaveURL(/\/activity/);
    // The server keeps it.
    await alice.page.reload();
    await expect(pinned.getByRole("link")).toHaveText([
      new RegExp(view.name),
      /e2e-room/,
    ]);
    for (const p of (await aliceApi.get("/pins")).pins as Array<{ id: string }>)
      await aliceApi.del(`/pins/${p.id}`);
    await aliceApi.del(`/tasks/views/${view.id}`);
  });

  test("Enter opens a pin, as on any link, and does not pick it up", async ({
    as,
  }) => {
    const alice = await as("alice");
    const aliceApi = await apiAs("alice");
    const { channelId } = readState();
    await aliceApi.post("/pins", { kind: "channel", itemId: channelId });
    await alice.page.goto("/activity");
    const pinned = alice.page
      .getByRole("navigation", { name: "Main" })
      .getByRole("list", { name: "Pinned" });
    await pinned.getByRole("link", { name: /e2e-room/ }).focus();
    await alice.page.keyboard.press("Enter");
    await expect(alice.page).toHaveURL(new RegExp(`/chat/${channelId}`));
    for (const p of (await aliceApi.get("/pins")).pins as Array<{ id: string }>)
      await aliceApi.del(`/pins/${p.id}`);
  });

  // Known open: Space picks a pin up and an arrow moves it (the row slides up
  // and the pin above is the one it is over), but now and then, with the
  // arrow and Space pressed at machine speed, the drop lands on the pin's own
  // place and no PUT /pins/order is sent. Seen in about one run in three.
  test.fixme("moves a pin with the keyboard", async ({ as }) => {
    const alice = await as("alice");
    const aliceApi = await apiAs("alice");
    const { channelId } = readState();
    const view = await aliceApi.post("/tasks/views", {
      name: `Keys ${Date.now()}`,
      config: {},
    });
    await aliceApi.post("/pins", { kind: "channel", itemId: channelId });
    await aliceApi.post("/pins", { kind: "view", itemId: view.id });
    await alice.page.goto("/activity");
    const pinned = alice.page
      .getByRole("navigation", { name: "Main" })
      .getByRole("list", { name: "Pinned" });
    await expect(pinned.getByRole("link")).toHaveText([
      /e2e-room/,
      new RegExp(view.name),
    ]);

    // Space picks it up, an arrow moves it, Space puts it down.
    const stored = alice.page.waitForResponse(
      (r) =>
        r.request().method() === "PUT" &&
        new URL(r.url()).pathname === "/api/pins/order" &&
        r.ok(),
    );
    const moving = pinned.getByRole("link", { name: new RegExp(view.name) });
    await moving.focus();
    await alice.page.keyboard.press("Space");
    // Picked up: the arrow keys move it from here.
    await expect(moving).toHaveAttribute("aria-pressed", "true");
    // The list measures where each pin is once the drag begins; an arrow
    // pressed before that has nowhere to go yet, so it is pressed again.
    const row = pinned.getByRole("listitem").filter({ hasText: view.name });
    await expect(async () => {
      await alice.page.keyboard.press("ArrowUp");
      await expect(row).toHaveAttribute("style", /translate3d\(0(px)?, -\d/, {
        timeout: 1000,
      });
    }).toPass();
    await alice.page.keyboard.press("Space");
    await stored;
    await expect(pinned.getByRole("link")).toHaveText([
      new RegExp(view.name),
      /e2e-room/,
    ]);
    await expect(alice.page).toHaveURL(/\/activity/);

    for (const p of (await aliceApi.get("/pins")).pins as Array<{ id: string }>)
      await aliceApi.del(`/pins/${p.id}`);
    await aliceApi.del(`/tasks/views/${view.id}`);
  });
});

test.describe("thread replies in Activity", () => {
  test("a reply in a thread reaches the one who started it, naming the channel, and opens the message", async ({
    as,
  }) => {
    const { channelId } = readState();
    const owner = await apiAs("owner");
    const alice = await apiAs("alice");
    const stamp = Date.now();
    const root = await owner.post(`/channels/${channelId}/messages`, {
      content: `thread root ${stamp}`,
      tempId: `root-${stamp}`,
    });
    await alice.post(`/channels/${channelId}/messages`, {
      content: `a reply ${stamp}`,
      tempId: `reply-${stamp}`,
      replyTo: root.id,
    });

    const olivia = await as("owner");
    await olivia.page.goto("/activity");
    const row = olivia.page
      .locator('[role="tabpanel"] li', { hasText: `a reply ${stamp}` })
      .first();
    await expect(row).toContainText("Alice Archer replied in a thread");
    await expect(row).toContainText("# e2e-room");
    await row.locator("button[data-activity-item]").click();
    await expect(olivia.page).toHaveURL(
      new RegExp(`/chat/${channelId}\\?message=`),
    );
  });
});
