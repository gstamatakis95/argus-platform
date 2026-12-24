// Shell: sign-in, the workspace rail, routing between the access screens.
import { render } from "../vendor/htm-preact.js"
import { html, useState, useEffect, useCallback, Avatar, Icon, BRAND, Toasts, Loading, Failure, explain, toast } from "./components.js"
import { call, loadConfig, getConfig, token, onToken, tokenExpired, setToken } from "./api.js"
import { signIn, signOut, finishSignIn } from "./auth.js"
import { InboxView } from "./inbox.js"
import { MembersView } from "./members.js"
import { TeamsView } from "./teams.js"
import { SentView } from "./sent.js"
import { RolesView } from "./roles.js"
import { AuditView } from "./audit.js"
import { NewWorkspace } from "./welcome.js"

const NAV = [
  ["members", "Members", Icon.people, null],
  ["teams", "Teams", Icon.team, null],
  ["invites", "Sent invites", Icon.send, "members.manage"],
  ["roles", "Roles", Icon.shield, null],
  ["audit", "Audit log", Icon.log, "audit.read"],
]
const BUILTIN_CAPS = {
  owner: ["members.manage", "roles.manage", "audit.read", "workspace.delete", "settings.manage"],
  admin: ["members.manage", "roles.manage", "audit.read", "settings.manage"],
}

const cap = r => r ? r[0].toUpperCase() + r.slice(1) : "Member"

function parseRoute() {
  const parts = location.hash.replace(/^#\/?/, "").split("/").filter(Boolean).map(decodeURIComponent)
  if (parts[0] === "w" && parts[1]) return { tenant: parts[1], view: parts[2] || "members", arg: parts[3] }
  return { view: parts[0] || "", arg: parts[1] }
}
export const go = h => { location.hash = h }

function useRoute() {
  const [r, set] = useState(parseRoute())
  useEffect(() => {
    const f = () => set(parseRoute())
    addEventListener("hashchange", f)
    return () => removeEventListener("hashchange", f)
  }, [])
  return r
}

/** Everything a workspace screen needs, loaded once per workspace and reloadable piece by piece. */
function useWorkspace(tenant) {
  const [ws, set] = useState({ loading: true })
  const load = useCallback(async (parts = ["members", "teams", "roles", "namespaces"]) => {
    if (!tenant) return
    const out = {}
    await Promise.all(parts.map(async p => {
      try {
        if (p === "members") out.members = (await call("ListMembers", { tenant }, tenant)).members || []
        if (p === "teams") out.teams = (await call("ListTeams", { tenant }, tenant)).teams || []
        if (p === "roles") {
          const r = await call("ListRoles", { tenant }, tenant)
          out.roles = r.roles || []
          out.actions = r.actions || []
        }
        if (p === "namespaces") out.namespaces = (await call("ListNamespaces", { tenant }, tenant)).namespaces || []
      } catch (e) { out[p + "Error"] = e }
    }))
    set(s => ({ ...s, ...out, loading: false }))
  }, [tenant])
  useEffect(() => {
    set({ loading: true })
    load()
  }, [tenant])
  return { ...ws, reload: load }
}

function SignIn({ error }) {
  const c = getConfig() || {}
  const [busy, setBusy] = useState(false)
  return html`<main class="signin" data-testid="sign-in">
    <div class="signin-card">
      <div class="brand-lg">${BRAND}<span>Argus</span></div>
      <h1>Sign in to your workspace</h1>
      <p class="dim">Teams, roles and invites live here. Invites wait for you after you sign in: nothing is sent by e-mail.</p>
      ${error ? html`<div class="banner bad" role="alert">${explain(error)}</div>` : null}
      <button class="btn google" data-testid="sign-in-google" disabled=${busy} onClick=${() => {
        setBusy(true)
        signIn().catch(e => {
          setBusy(false)
          toast(explain(e), true)
        })
      }}>
        <svg width="18" height="18" viewBox="0 0 48 48" aria-hidden="true"><path fill="#EA4335" d="M24 9.5c3.5 0 6.6 1.2 9.1 3.6l6.8-6.8C35.8 2.4 30.3 0 24 0 14.6 0 6.6 5.4 2.7 13.3l7.9 6.2C12.5 13.6 17.8 9.5 24 9.5z"/><path fill="#4285F4" d="M46.1 24.5c0-1.6-.1-3.1-.4-4.5H24v9h12.4c-.5 2.9-2.2 5.3-4.6 6.9l7.4 5.8c4.3-4 6.9-9.9 6.9-17.2z"/><path fill="#FBBC05" d="M10.6 28.5c-.5-1.4-.8-2.9-.8-4.5s.3-3.1.8-4.5l-7.9-6.2C1 16.6 0 20.2 0 24s1 7.4 2.7 10.7l7.9-6.2z"/><path fill="#34A853" d="M24 48c6.5 0 11.9-2.1 15.9-5.8l-7.4-5.8c-2.1 1.4-4.8 2.3-8.5 2.3-6.2 0-11.5-4.1-13.4-9.7l-7.9 6.2C6.6 42.6 14.6 48 24 48z"/></svg>
        Continue with Google</button>
      ${c.stub ? html`<p class="stub-note" data-testid="stub-note">${Icon.key}<span>Local sign-in through the stub issuer: pick any Google address, no password.${c.env ? html` <span class="tag">${c.env}</span>` : null}</span></p>` : null}
    </div>
  </main>`
}

function WorkspacePicker({ me, tenant }) {
  const [open, setOpen] = useState(false)
  const cur = me.workspaces?.find(w => w.id === tenant)
  useEffect(() => {
    if (!open) return
    const f = () => setOpen(false)
    setTimeout(() => addEventListener("click", f), 0)
    return () => removeEventListener("click", f)
  }, [open])
  return html`<div class="ws-pick">
    <button class="ws-btn" aria-haspopup="listbox" aria-expanded=${open} data-testid="workspace-picker" onClick=${() => setOpen(!open)}>
      <span class="ws-mark">${(cur?.name || "?")[0]}</span>
      <span class="ws-txt"><b>${cur?.name || (me.workspaces?.length ? "Choose a workspace" : "No workspace yet")}</b><small>${cur ? cap(cur.myRole) + " · " + (cur.memberCount || 1) + ((cur.memberCount || 1) === 1 ? " person" : " people") : me.workspaces?.length ? me.workspaces.length + (me.workspaces.length === 1 ? " workspace" : " workspaces") : "Create one or accept an invite"}</small></span>${Icon.chev}</button>
    ${open ? html`<div class="menu ws-menu" role="listbox">
      ${(me.workspaces || []).map(w => html`<button role="option" aria-selected=${w.id === tenant} data-testid=${"workspace-" + w.id} onClick=${() => go("#/w/" + encodeURIComponent(w.id) + "/members")}>
        <span class="ws-mark sm">${w.name[0]}</span><span>${w.name}<small>${cap(w.myRole)} · ${w.memberCount || 1} ${(w.memberCount || 1) === 1 ? "person" : "people"}</small></span></button>`)}
      ${me.canCreateWorkspace !== false ? html`<button class="plain new" data-testid="new-workspace" onClick=${() => go("#/new")}>${Icon.plus} New workspace</button>` : null}
    </div>` : null}
  </div>`
}

function Rail({ me, route, caps }) {
  const t = route.tenant
  const ws = me.workspaces?.find(w => w.id === t)
  return html`<aside class="rail">
    <a class="brand" href="#/">${BRAND}<span>Argus</span><span class="brand-sub">Access</span></a>
    <nav aria-label="You">
      <a href="#/invites" data-testid="nav-inbox" aria-current=${route.view === "invites" && !t ? "page" : null}>${Icon.inbox}<span>Invites</span>${me.pendingInvites > 0 ? html`<span class="count pill" data-testid="invites-badge">${me.pendingInvites}</span>` : null}</a>
    </nav>
    <${WorkspacePicker} me=${me} tenant=${t}/>
    ${ws ? html`<nav aria-label="Workspace">${NAV.filter(n => !n[3] || caps.has(n[3])).map(([id, label, ic]) => html`<a href=${"#/w/" + encodeURIComponent(t) + "/" + id} data-testid=${"nav-" + id} aria-current=${route.view === id ? "page" : null}>${ic}<span>${label}</span></a>`)}</nav>` : null}
    <div class="foot">
      <div class="me" data-testid="me"><${Avatar} user=${me.user} size=${30}/><span class="who"><b>${me.user?.name || me.user?.email}</b><small>${me.user?.email}</small></span></div>
      <button class="btn quiet out" data-testid="sign-out" onClick=${() => signOut()}>${Icon.out} Sign out</button>
    </div>
  </aside>`
}

function App() {
  const route = useRoute()
  const [authed, setAuthed] = useState(!!token() && !tokenExpired())
  const [boot, setBoot] = useState({ loading: true })
  const [me, setMe] = useState(null)
  const [meErr, setMeErr] = useState(null)

  useEffect(() => onToken(t => setAuthed(!!t)), [])
  useEffect(() => {
    (async () => {
      try {
        await loadConfig()
        const after = await finishSignIn()
        if (after !== null) {
          setAuthed(true)
          if (after) location.hash = after
        }
        if (token() && tokenExpired()) setToken(null)
        setBoot({})
      } catch (e) { setBoot({ error: e }) }
    })()
  }, [])

  const refreshMe = useCallback(async () => {
    try {
      const m = await call("Me")
      setMe(m)
      setMeErr(null)
      return m
    } catch (e) {
      setMeErr(e)
      return null
    }
  }, [])
  useEffect(() => { if (authed && !boot.loading) refreshMe() }, [authed, boot.loading])

  useEffect(() => {
    if (!me || route.tenant || ["invites", "new"].includes(route.view)) return
    const first = me.workspaces?.[0]
    if (me.pendingInvites > 0 || !first) go("#/invites")
    else go("#/w/" + encodeURIComponent(first.id) + "/members")
  }, [me, route.view, route.tenant])

  const ws = useWorkspace(me && route.tenant && me.workspaces?.some(w => w.id === route.tenant) ? route.tenant : null)
  if (boot.loading) return html`<${Loading} label="Starting"/>`
  if (!authed) return html`<${SignIn} error=${boot.error}/><${Toasts}/>`
  if (meErr) return html`<div class="page"><${Failure} error=${meErr} retry=${refreshMe}/></div>`
  if (!me) return html`<${Loading} label="Signing you in"/>`

  const cur = me.workspaces?.find(w => w.id === route.tenant)
  const myRole = cur?.myRole
  const roleActions = ws.roles?.find(r => r.id === myRole)?.actions || BUILTIN_CAPS[myRole] || []
  const caps = new Set(roleActions)
  const props = { me, tenant: route.tenant, ws, caps, refreshMe, route }
  let view
  if (route.view === "new") view = html`<${NewWorkspace} ...${props}/>`
  else if (!route.tenant) view = html`<${InboxView} ...${props}/>`
  else if (!cur) view = html`<div class="page"><${Failure} error=${{ code: "not_found", message: "You are not a member of this workspace." }}/></div>`
  else if (route.view === "members") view = html`<${MembersView} ...${props}/>`
  else if (route.view === "teams") view = html`<${TeamsView} ...${props}/>`
  else if (route.view === "invites") view = html`<${SentView} ...${props}/>`
  else if (route.view === "roles") view = html`<${RolesView} ...${props}/>`
  else if (route.view === "audit") view = html`<${AuditView} ...${props}/>`
  else view = html`<${MembersView} ...${props}/>`
  return html`<div class="shell"><${Rail} me=${me} route=${route} caps=${caps}/><main class="main">${view}</main></div><${Toasts}/>`
}

render(html`<${App}/>`, document.getElementById("root"))
