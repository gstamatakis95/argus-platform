// End-to-end check of signing in against a running argus-platform with the stand-in for Cognito (docs/pages/access.html): the
// first owner, somebody they invite, an access token that an agent works with, and signing out. What the screens can do
// beyond that is tested in argus-knowledge-base. tools/access-e2e.sh starts the server. Exits non-zero on the first failure.
//
//   node tests/ui/signin.mjs http://localhost:8791        (NODE_PATH must reach playwright)
import assert from "node:assert/strict"
import { createRequire } from "node:module"

const { chromium } = createRequire(import.meta.url)("playwright")
const base = process.argv[2] || "http://localhost:8791"

// call asks the access service. It runs in a page, with its session, and here, as an agent with a token.
const call = async ({ at = "", method, body = {}, token }) => {
  const headers = { "content-type": "application/json", ...(token && { authorization: `Bearer ${token}` }) }
  const url = `${at}/argus.access.v1.AccessService/${method}`
  const r = await fetch(url, { method: "POST", headers, body: JSON.stringify(body) })
  return { status: r.status, body: await r.json() }
}

// signIn opens a screen in a browser of its own and signs in on the page of the stand-in.
async function signIn(browser, email, screen) {
  const page = await (await browser.newContext({ viewport: { width: 1440, height: 900 } })).newPage()
  page.errors = []
  page.on("pageerror", e => page.errors.push(e.message))
  await page.goto(`${base}/#/${screen}`)
  await page.click("text=Sign in with Google")
  await page.fill("input[name=email]", email)
  await page.click("button:has-text('Sign in')")
  await page.waitForURL(u => u.href.startsWith(base) && !u.pathname.startsWith("/stub-idp"))
  return page
}

// openYou opens the list behind the picture in the bar, with who is in, their role and the way out.
const openYou = page => page.getByRole("button", { name: "You and this workspace", exact: true }).click()

// isA waits until that list says which role somebody has, and closes it.
async function isA(page, role) {
  await openYou(page)
  await page.locator(".topbar .who", { hasText: role }).waitFor()
  await page.keyboard.press("Escape")
  await page.locator(".topbar .who").waitFor({ state: "detached" })
}

async function main() {
  const browser = await chromium.launch()
  const owner = await signIn(browser, "owner@example.org", "people/invites")
  await isA(owner, "Owner")
  await owner.goto(`${base}/#/people/invites`)
  await owner.click(".page-head >> text=Invite")
  await owner.fill(".modal input[type=email]", "guest@example.org")
  await owner.selectOption(".modal select[aria-label=Role]", { label: "Viewer" })
  await owner.click(".modal .btn.primary")
  await owner.waitForSelector("[data-testid=invites] >> text=guest@example.org")
  console.log("ok   the owner invites somebody")

  const guest = await signIn(browser, "guest@example.org", "overview")
  await guest.waitForSelector("[data-testid=welcome]")
  await guest.click("text=Accept")
  await isA(guest, "Viewer")
  console.log("ok   the guest finds the invite, accepts it, and is a viewer")

  const made = await guest.evaluate(call, { method: "CreateToken", body: { tenant: "default", name: "agent" } })
  const agent = await call({ at: base, method: "WhoAmI", token: made.body.secret })
  assert.match(JSON.stringify(agent.body), /guest@example.org/)
  const refused = await call({ at: base, method: "CreateTeam", body: { tenant: "default", name: "Sales" }, token: made.body.secret })
  assert.equal(refused.status, 403)
  console.log("ok   an agent with a token of the guest is the guest, and may no more")

  await openYou(guest)
  await guest.click(".topbar .who >> text=Sign out")
  await guest.waitForSelector("[data-testid=sign-in]")
  assert.equal(await guest.evaluate(() => fetch("/ontology/export").then(r => r.status)), 401)
  console.log("ok   signed out, the graph is closed")
  assert.deepEqual([...owner.errors, ...guest.errors], [])
  await browser.close()
}

main().catch(e => {
  console.error(e)
  process.exit(1)
})
