// Shared pieces: avatars, role pickers, drawers, inline confirmations, toasts, time, data hooks.
import { html, useState, useEffect, useRef, useCallback } from "../vendor/htm-preact.js"
import { ApiError } from "./api.js"

export { html, useState, useEffect, useRef, useCallback }

const PALETTE = ["--c0", "--c1", "--c2", "--c3", "--c4", "--c5", "--c6", "--c7"]
function hue(s) {
  let h = 0
  for (const ch of s || "") h = (h * 31 + ch.charCodeAt(0)) >>> 0
  return PALETTE[h % PALETTE.length]
}
export function initials(name, email) {
  const src = (name || email || "?").replace(/@.*/, "").trim()
  const parts = src.split(/[\s._-]+/).filter(Boolean)
  return ((parts[0]?.[0] || "?") + (parts.length > 1 ? parts[parts.length - 1][0] : "")).toUpperCase()
}

export function Avatar({ user, size = 28, title }) {
  const u = user || {}
  const [broken, setBroken] = useState(false)
  const style = `width:${size}px;height:${size}px;font-size:${Math.round(size * 0.38)}px;background:var(${hue(u.id || u.email)})`
  if (u.picture && !broken) {
    return html`<img class="avatar" src=${u.picture} alt="" style=${style} title=${title || u.name || u.email} referrerpolicy="no-referrer" onError=${() => setBroken(true)}/>`
  }
  return html`<span class="avatar" aria-hidden="true" style=${style} title=${title || u.name || u.email}>${initials(u.name, u.email)}</span>`
}

export function AvatarStack({ users, max = 5 }) {
  const shown = users.slice(0, max)
  return html`<span class="stack-av">${shown.map(u => html`<${Avatar} key=${u.id} user=${u} size=${26}/>`)}${users.length > max ? html`<span class="avatar more">+${users.length - max}</span>` : null}</span>`
}

export function Person({ user, sub }) {
  const u = user || {}
  return html`<span class="person"><${Avatar} user=${u}/><span class="who"><b>${u.name || u.email || "Unknown"}</b>${sub !== false ? html`<span class="faint small">${sub || u.email}</span>` : null}</span></span>`
}

export function roleName(roles, id) { return roles.find(r => r.id === id)?.name || (id ? id[0].toUpperCase() + id.slice(1) : "No role") }

export function RoleTag({ roles, id }) {
  const r = roles.find(x => x.id === id)
  return html`<span class=${"role-tag " + (r?.builtin ? "r-" + id : "r-custom")}>${roleName(roles, id)}</span>`
}

export function RoleSelect({ roles, value, onChange, disabled, label = "Role", testid, exclude = [] }) {
  return html`<select class="field" aria-label=${label} data-testid=${testid} value=${value} disabled=${disabled} onChange=${e => onChange(e.currentTarget.value)}>
    <optgroup label="Built-in">${roles.filter(r => r.builtin && !exclude.includes(r.id)).map(r => html`<option value=${r.id}>${r.name}</option>`)}</optgroup>
    ${roles.some(r => !r.builtin) ? html`<optgroup label="Custom">${roles.filter(r => !r.builtin).map(r => html`<option value=${r.id}>${r.name}</option>`)}</optgroup>` : null}
  </select>`
}

export function Drawer({ title, sub, onClose, children, wide, testid, foot }) {
  const ref = useRef()
  useEffect(() => {
    const prev = document.activeElement
    const f = ref.current?.querySelector("input, select, textarea, button:not(.x)")
    f?.focus({ preventScroll: true })
    const key = e => { if (e.key === "Escape") onClose() }
    addEventListener("keydown", key)
    return () => {
      removeEventListener("keydown", key)
      prev?.focus?.()
    }
  }, [])
  return html`<div class="drawer-back" onClick=${onClose}></div>
    <aside class=${"drawer" + (wide ? " wide" : "")} role="dialog" aria-modal="true" aria-label=${title} ref=${ref} data-testid=${testid}>
      <header><div class="grow"><h2>${title}</h2>${sub ? html`<p class="dim small">${sub}</p>` : null}</div>
        <button class="btn quiet x" onClick=${onClose} aria-label="Close">${Icon.x}</button></header>
      <div class="body">${children}</div>
      ${foot ? html`<footer>${foot}</footer>` : null}
    </aside>`
}

/** A button that asks "Sure?" in place instead of opening a dialog. */
export function Confirm({ label, confirm = "Confirm", question = "Sure?", onConfirm, danger = true, small = true, testid, disabled }) {
  const [ask, setAsk] = useState(false)
  const [busy, setBusy] = useState(false)
  if (!ask) return html`<button class=${"btn" + (small ? " sm" : "") + (danger ? " danger" : "")} disabled=${disabled} data-testid=${testid} onClick=${e => {
    e.stopPropagation()
    setAsk(true)
  }}>${label}</button>`
  return html`<span class="confirm" onClick=${e => e.stopPropagation()}>
    <span class="small dim">${question}</span>
    <button class=${"btn" + (small ? " sm" : "") + " " + (danger ? "bad" : "primary")} disabled=${busy} data-testid=${testid ? testid + "-yes" : null}
      onClick=${async () => {
        setBusy(true)
        try { await onConfirm() } finally {
          setBusy(false)
          setAsk(false)
        }
      }}>${confirm}</button>
    <button class=${"btn quiet" + (small ? " sm" : "")} onClick=${() => setAsk(false)}>Cancel</button></span>`
}

let pushToast = () => {}
export const toast = (msg, bad) => pushToast(msg, bad)
export function Toasts() {
  const [items, setItems] = useState([])
  useEffect(() => { pushToast = (msg, bad) => {
    const id = Math.random()
    setItems(x => [...x, { id, msg, bad }])
    setTimeout(() => setItems(x => x.filter(i => i.id !== id)), bad ? 6000 : 3200)
  } }, [])
  return html`<div class="toasts" role="status" aria-live="polite">${items.map(t => html`<div key=${t.id} class=${"toast" + (t.bad ? " bad" : "")}>${t.msg}</div>`)}</div>`
}
export function explain(e) {
  if (!(e instanceof ApiError)) return String(e?.message || e)
  if (e.code === "permission_denied") return "You don't have permission to do that here." + (e.message && e.message !== e.code ? " " + e.message : "")
  return e.message || e.code
}
/** Runs an action, toasts success or failure, returns whether it worked. */
export async function act(fn, ok) {
  try {
    const r = await fn()
    if (ok) toast(ok)
    return r ?? true
  } catch (e) {
    toast(explain(e), true)
    return false
  }
}

export function useAsync(fn, deps) {
  const [state, set] = useState({ loading: true })
  const [n, setN] = useState(0)
  useEffect(() => {
    let live = true
    set(s => ({ ...s, loading: true }))
    fn().then(data => live && set({ data }), error => live && set({ error }))
    return () => { live = false }
  }, [...deps, n])
  return { ...state, reload: useCallback(() => setN(x => x + 1), []) }
}

const RTF = new Intl.RelativeTimeFormat(undefined, { numeric: "auto" })
const DTF = new Intl.DateTimeFormat(undefined, { dateStyle: "medium", timeStyle: "short" })
export function rel(ts) {
  if (!ts) return ""
  const d = (new Date(ts) - Date.now()) / 1000
  const a = Math.abs(d)
  const [v, u] = a < 60 ? [d, "second"] : a < 3600 ? [d / 60, "minute"] : a < 86400 ? [d / 3600, "hour"] : a < 86400 * 30 ? [d / 86400, "day"] : a < 86400 * 365 ? [d / 86400 / 30, "month"] : [d / 86400 / 365, "year"]
  return RTF.format(Math.round(v), u)
}
export const abs = ts => ts ? DTF.format(new Date(ts)) : ""
export function Time({ ts, prefix }) {
  if (!ts) return html`<span class="faint">-</span>`
  return html`<time datetime=${ts} title=${abs(ts)}>${prefix || ""}${rel(ts)}</time>`
}

export function Loading({ label = "Loading" }) { return html`<div class="loading" aria-busy="true"><span class="spin"></span>${label}</div>` }
export function Empty({ title, children, icon, testid }) {
  return html`<div class="empty-state" data-testid=${testid}>${icon ? html`<div class="empty-ic">${icon}</div>` : null}<b>${title}</b>${children ? html`<div class="dim">${children}</div>` : null}</div>`
}
export function Denied({ what }) {
  return html`<${Empty} title="You can't see this" icon=${Icon.lock} testid="denied">${what || "Your role in this workspace doesn't include it."} Ask an owner or admin if you need it.</${Empty}>`
}
export function Failure({ error, retry }) {
  if (error?.code === "permission_denied") return html`<${Denied}/>`
  return html`<div class="banner bad" role="alert"><b>Something went wrong.</b> ${explain(error)} ${retry ? html`<button class="btn sm" onClick=${retry}>Try again</button>` : null}</div>`
}

const svg = d => html`<svg width="16" height="16" viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="1.6" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">${d}</svg>`
export const Icon = {
  x: svg(html`<path d="M4 4l8 8M12 4l-8 8"/>`),
  plus: svg(html`<path d="M8 3v10M3 8h10"/>`),
  inbox: svg(html`<path d="M2 9l2-6h8l2 6v4H2z"/><path d="M2 9h3.5l1 1.5h3l1-1.5H14"/>`),
  people: svg(html`<circle cx="6" cy="5.5" r="2.5"/><path d="M1.5 13.5c.6-2.4 2.3-3.7 4.5-3.7s3.9 1.3 4.5 3.7"/><path d="M10.5 3.4a2.4 2.4 0 0 1 0 4.4M12 9.9c1.3.5 2.1 1.6 2.5 3.6"/>`),
  team: svg(html`<rect x="2" y="3" width="12" height="10" rx="2"/><circle cx="6" cy="7" r="1.4"/><circle cx="10" cy="7" r="1.4"/><path d="M4.5 11c.4-1 1-1.5 1.5-1.5S7.1 10 7.5 11M8.5 11c.4-1 1-1.5 1.5-1.5s1.1.5 1.5 1.5"/>`),
  send: svg(html`<path d="M14 2L7 9M14 2l-4.5 12-2.5-5-5-2.5z"/>`),
  shield: svg(html`<path d="M8 1.8l5 2v4c0 3-2.2 5.3-5 6.4-2.8-1.1-5-3.4-5-6.4v-4z"/><path d="M5.8 8l1.6 1.6 3-3.2"/>`),
  log: svg(html`<path d="M3 2.5h10v11H3z"/><path d="M5.5 5.5h5M5.5 8h5M5.5 10.5h3"/>`),
  lock: svg(html`<rect x="3" y="7" width="10" height="7" rx="1.5"/><path d="M5 7V5a3 3 0 0 1 6 0v2"/>`),
  check: svg(html`<path d="M3 8.5l3 3 7-7"/>`),
  chev: svg(html`<path d="M4 6l4 4 4-4"/>`),
  search: svg(html`<circle cx="7" cy="7" r="4.5"/><path d="M10.5 10.5L14 14"/>`),
  out: svg(html`<path d="M6 2.5H3v11h3M10 5l3 3-3 3M13 8H6"/>`),
  ns: svg(html`<circle cx="8" cy="8" r="5.5"/><path d="M2.5 8h11M8 2.5c1.6 1.6 2.3 3.4 2.3 5.5S9.6 11.9 8 13.5C6.4 11.9 5.7 10.1 5.7 8S6.4 4.1 8 2.5z"/>`),
  clock: svg(html`<circle cx="8" cy="8" r="5.8"/><path d="M8 4.8V8l2.2 1.4"/>`),
  mail: svg(html`<rect x="2" y="3.5" width="12" height="9" rx="1.5"/><path d="M2.5 4.5L8 9l5.5-4.5"/>`),
  key: svg(html`<circle cx="5.5" cy="10.5" r="2.8"/><path d="M7.5 8.5L13 3M11 5l1.5 1.5"/>`),
  sparkle: svg(html`<path d="M8 2v3M8 11v3M2 8h3M11 8h3M4 4l1.6 1.6M10.4 10.4L12 12M12 4l-1.6 1.6M5.6 10.4L4 12"/>`),
}

export const BRAND = html`<svg width="20" height="20" viewBox="0 0 20 20" aria-hidden="true"><circle cx="10" cy="10" r="8" fill="none" stroke="currentColor" stroke-width="2"/><path d="M10 2a8 8 0 0 1 0 16z" fill="currentColor"/></svg>`

export const EMAIL_RE = /^[^\s@,;<>]+@[^\s@,;<>]+\.[^\s@,;<>]{2,}$/
export function splitEmails(s) { return [...new Set((s || "").split(/[\s,;]+/).map(x => x.trim().toLowerCase()).filter(Boolean))] }
export const plural = (n, one, many) => `${n} ${n === 1 ? one : many || one + "s"}`
