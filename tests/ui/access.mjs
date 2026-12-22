// End-to-end check of the access screens against a running argus-access with the stub issuer (docs/access.md):
// owner creates a workspace and a team, invites three people. One accepts, one rejects, the third is revoked,
// the owner then sees the new member and the audit trail. Exits non-zero on the first failure.
//
//   ACCESS_URL=http://localhost:8790 node tests/ui/access.mjs        (NODE_PATH must reach playwright)
import { createRequire } from "node:module";

const require = createRequire(import.meta.url);
const { chromium } = require("playwright");
const BASE = (process.env.ACCESS_URL || "http://localhost:8790").replace(/\/$/, "");
const T = 20_000;
const tid = id => `[data-testid="${id}"]`;
let n = 0;
const step = msg => console.log(`${String(++n).padStart(2)}. ${msg}`);

async function signIn(page, email, name) {
  await page.goto(BASE + "/access/");
  await page.click(tid("sign-in-google"), { timeout: T });
  await page.waitForSelector('input[name="email"]', { timeout: T });
  await page.fill('input[name="email"]', email);
  await page.fill('input[name="name"]', name);
  await page.click('button:has-text("Sign in")');
  await page.waitForSelector(tid("me"), { timeout: T });
}

async function me(page) {
  return page.evaluate(async () => {
    const r = await fetch("/argus.access.v1.AccessService/Me", { method: "POST", body: "{}",
      headers: { "content-type": "application/json", authorization: "Bearer " + sessionStorage.getItem("argus.access.token") } });
    return r.json();
  });
}

async function invite(page, email) {
  await page.click(tid("nav-members"));
  await page.click(tid("invite-open"), { timeout: T });
  await page.fill(tid("invite-emails"), email);
  await page.selectOption(tid("invite-role"), "reviewer");
  await page.check(tid("invite-team-Sales"));
  await page.fill(tid("invite-message"), "Come and review the call transcripts with us.");
  if (await page.isDisabled(tid("invite-send"))) {
    console.log(`    (${email} is already a member: kept from an earlier run)`);
    await page.keyboard.press("Escape");
    return;
  }
  await page.click(tid("invite-send"));
  const done = await Promise.race([
    page.waitForSelector(tid("invite-panel"), { state: "detached", timeout: T }).then(() => "sent"),
    page.waitForSelector(".banner.bad", { timeout: T }).then(() => "refused"),
  ]);
  if (done === "refused") {
    console.log(`    (${email}: ${(await page.textContent(".banner.bad")).trim()}; kept from an earlier run)`);
    await page.keyboard.press("Escape");
  }
}

async function main() {
  const browser = await chromium.launch();
  const errors = [];
  const newPage = async () => {
    const ctx = await browser.newContext({ viewport: { width: 1360, height: 860 } });
    const p = await ctx.newPage();
    p.on("pageerror", e => errors.push(String(e)));
    return p;
  };
  try {
    const owner = await newPage();
    step("owner@example.org signs in through the stub issuer");
    await signIn(owner, "owner@example.org", "Olivia Owner");
    let m = await me(owner);
    let acme = (m.workspaces || []).find(w => w.name === "Acme");
    if (!acme) {
      step("creates the workspace Acme");
      await owner.goto(BASE + "/access/#/new");
      await owner.fill(tid("workspace-name"), "Acme");
      await owner.click(tid("create-workspace"));
      await owner.waitForSelector(tid("members"), { timeout: T });
      m = await me(owner);
      acme = m.workspaces.find(w => w.name === "Acme");
    } else step("Acme exists already");
    if (!acme) throw new Error("Acme was not created");
    const ws = "#/w/" + encodeURIComponent(acme.id);
    await owner.goto(BASE + "/access/" + ws + "/teams");
    await owner.waitForSelector(tid("teams"), { timeout: T });
    if (!(await owner.$(`${tid("team-card")}[data-name="Sales"]`))) {
      step("creates the team Sales");
      await owner.click(tid("team-new"));
      await owner.fill(tid("team-name"), "Sales");
      await owner.click(tid("team-save"));
      await owner.waitForSelector(`${tid("team-card")}[data-name="Sales"]`, { timeout: T });
    } else step("team Sales exists already");
    for (const email of ["invitee@example.org", "reject@example.org", "revoke@example.org"]) {
      step(`invites ${email} as Reviewer in Sales`);
      await invite(owner, email);
    }
    step("owner signs out");
    await owner.click(tid("sign-out"));
    await owner.waitForSelector(tid("sign-in"), { timeout: T });

    const invitee = await newPage();
    step("invitee@example.org signs in and opens Invites");
    await signIn(invitee, "invitee@example.org", "Ivy Invitee");
    await invitee.click(tid("nav-inbox"));
    await invitee.waitForSelector(tid("inbox"), { timeout: T });
    const card = `${tid("invite-card")}[data-workspace="Acme"][data-state="pending"]`;
    if (await invitee.waitForSelector(card, { timeout: 5000 }).catch(() => null)) {
      step("accepts the Acme invite");
      await invitee.click(`${card} ${tid("accept-invite")}`);
      await invitee.waitForSelector(tid("members"), { timeout: T });
    } else step("no pending Acme invite (accepted in an earlier run)");
    m = await me(invitee);
    if (!(m.workspaces || []).some(w => w.id === acme.id)) throw new Error("invitee is not in Acme after accepting");
    step("invitee now sees Acme");
    await invitee.click(tid("workspace-picker"));
    await invitee.waitForSelector(tid("workspace-" + acme.id), { timeout: T });
    await invitee.click(tid("workspace-" + acme.id));
    await invitee.waitForSelector(tid("members"), { timeout: T });

    const rejecter = await newPage();
    step("reject@example.org signs in and rejects");
    await signIn(rejecter, "reject@example.org", "Rex Rejecter");
    await rejecter.click(tid("nav-inbox"));
    await rejecter.waitForSelector(tid("inbox"), { timeout: T });
    let rejected = 0;
    while (await rejecter.waitForSelector(card, { timeout: 5000 }).catch(() => null)) {
      const before = (await rejecter.$$(card)).length;
      await rejecter.click(`${card} >> nth=0 >> ${tid("reject-invite")}`);
      await rejecter.click(`${card} >> nth=0 >> ${tid("reject-confirm")}`);
      await rejecter.waitForFunction(([sel, k]) => document.querySelectorAll(sel).length < k, [card, before], { timeout: T });
      rejected++;
    }
    if (!rejected) step("no pending invite (rejected in an earlier run)");
    if ((await me(rejecter)).workspaces?.some(w => w.id === acme.id)) throw new Error("rejecter joined Acme");

    const back = await newPage();
    step("owner signs back in");
    await signIn(back, "owner@example.org", "Olivia Owner");
    await back.goto(BASE + "/access/" + ws + "/members");
    await back.waitForSelector(`${tid("member-row")}[data-email="invitee@example.org"][data-role="reviewer"]`, { timeout: T });
    step("Members shows invitee@example.org as Reviewer");

    await back.click(tid("nav-invites"));
    await back.waitForSelector(tid("sent"), { timeout: T });
    const revokeRow = `${tid("sent-row")}[data-email="revoke@example.org"][data-state="pending"]`;
    while (await back.waitForSelector(revokeRow, { timeout: 5000 }).catch(() => null)) {
      step("revokes the invite to revoke@example.org");
      const before = (await back.$$(revokeRow)).length;
      await back.click(`${revokeRow} >> nth=0 >> ${tid("revoke-invite")}`);
      await back.click(`${revokeRow} >> nth=0 >> ${tid("revoke-invite-yes")}`);
      await back.waitForFunction(([sel, k]) => document.querySelectorAll(sel).length < k, [revokeRow, before], { timeout: T });
    }
    await back.click(tid("sent-tab-all"));
    await back.waitForSelector(`${tid("sent-row")}[data-email="revoke@example.org"][data-state="revoked"] >> nth=0`, { timeout: T });
    await back.waitForSelector(`${tid("sent-row")}[data-email="reject@example.org"][data-state="rejected"] >> nth=0`, { timeout: T });
    step("Sent invites show rejected and revoked");

    await back.click(tid("nav-audit"));
    await back.waitForSelector(tid("audit-event"), { timeout: T });
    for (const action of ["invite.created", "invite.accepted", "invite.rejected", "invite.revoked"]) {
      await back.waitForSelector(`${tid("audit-event")}[data-action="${action}"]`, { timeout: T });
    }
    step("audit log shows invite.created, invite.accepted, invite.rejected and invite.revoked");
    if (errors.length) throw new Error("page errors: " + errors.join("; "));
    console.log("access e2e: ok");
  } finally {
    await browser.close();
  }
}

main().catch(e => { console.error("access e2e FAILED at step " + n + ": " + (e.stack || e)); process.exit(1); });
