// Namespace access: the grants of one member or team, adding and revoking them, and the effective permissions matrix.
import { html, useState, useAsync, RoleSelect, RoleTag, Confirm, Loading, Failure, Icon, act } from "./components.js"
import { call } from "./api.js"

export function GrantList({ tenant, ws, subject, canManage, testid = "grants" }) {
  const q = useAsync(() => call("ListGrants", { tenant, subject }, tenant), [tenant, subject.kind, subject.id])
  const [ns, setNs] = useState("")
  const [role, setRole] = useState("editor")
  const [cedar, setCedar] = useState(false)
  const roles = ws.roles || []
  const grants = (q.data?.grants || []).filter(g => g.namespace)
  const add = async () => {
    if (!ns) return
    if (await act(() => call("Grant", { tenant, subject, role, namespace: ns }, tenant), "Access granted")) {
      setNs("")
      q.reload()
    }
  }
  return html`<section class="grants" data-testid=${testid}>
    <div class="row"><h3 class="grow">Namespace access</h3>
      <label class="toggle small"><input type="checkbox" checked=${cedar} onChange=${e => setCedar(e.currentTarget.checked)}/> Show Cedar</label></div>
    <p class="small faint">Roles here apply to one namespace, on top of the workspace role.</p>
    ${q.loading ? html`<${Loading}/>` : q.error ? html`<${Failure} error=${q.error}/>` : grants.length ? html`<ul class="grant-list">${grants.map(g => html`<li key=${g.id}>
        <div class="row"><span class="ns">${Icon.ns} ${g.namespace}</span><${RoleTag} roles=${roles} id=${g.role}/><span class="grow"></span>
          ${canManage ? html`<${Confirm} label="Revoke" question="Revoke?" confirm="Revoke" testid="revoke-grant" onConfirm=${async () => { if (await act(() => call("Revoke", { tenant, id: g.id }, tenant), "Access revoked")) q.reload() }}/>` : null}</div>
        ${cedar && g.cedar ? html`<pre class="cedar">${g.cedar}</pre>` : null}</li>`)}</ul>` : html`<p class="small dim">No namespace-specific roles.</p>`}
    ${canManage ? html`<div class="row add-grant">
      <select class="field" aria-label="Namespace" data-testid="grant-namespace" value=${ns} onChange=${e => setNs(e.currentTarget.value)}><option value="">Namespace…</option>${(ws.namespaces || []).map(n => html`<option value=${n.name}>${n.name}</option>`)}</select>
      <${RoleSelect} roles=${roles.filter(r => r.id !== "owner")} value=${role} onChange=${setRole} testid="grant-role"/>
      <button class="btn" data-testid="grant-add" disabled=${!ns} onClick=${add}>${Icon.plus} Grant</button></div>` : null}
  </section>`
}

export function EffectiveMatrix({ tenant, ws, userId }) {
  const q = useAsync(() => call("Effective", { tenant, userId }, tenant), [tenant, userId])
  if (q.loading) return html`<${Loading} label="Working out what they can do"/>`
  if (q.error) return html`<${Failure} error=${q.error}/>`
  const cells = q.data?.cells || []
  const nss = [...new Set(cells.map(c => c.namespace || ""))]
  const actions = (ws.actions || []).filter(a => cells.some(c => c.action === a.id))
  const at = (ns, a) => cells.find(c => (c.namespace || "") === ns && c.action === a)
  const groups = [...new Set(actions.map(a => a.group))]
  return html`<section data-testid="effective"><h3>What they can do</h3>
    <p class="small faint">Every action on the workspace and each namespace, decided by the same Cedar policies the service enforces.</p>
    <div class="matrix-wrap"><table class="matrix">
      <thead><tr><th></th>${nss.map(n => html`<th class="col">${n ? html`${Icon.ns} ${n}` : html`<b>Workspace</b>`}</th>`)}</tr></thead>
      <tbody>${groups.map(gr => html`<tr class="grp"><th colspan=${nss.length + 1}>${gr}</th></tr>${actions.filter(a => a.group === gr).map(a => html`<tr><th class="act" title=${a.description}>${a.label}</th>
        ${nss.map(n => {
          const c = at(n, a.id)
          return html`<td class=${c?.allowed ? "yes" : c ? "no" : "na"} title=${c ? (c.allowed ? "Allowed" : "Not allowed") : "Workspace only"}>${c?.allowed ? Icon.check : c ? html`<span class="dash"></span>` : ""}</td>`
        })}</tr>`)}`)}</tbody>
    </table></div></section>`
}
