// Roles: what each role can do, as one matrix. Custom roles are made by ticking actions.
import { html, useState, Drawer, Confirm, Loading, Failure, Icon, act, plural } from "./components.js"
import { call } from "./api.js"

function RoleEditor({ role, tenant, ws, onClose }) {
  const isNew = !role
  const [name, setName] = useState(role?.name || "")
  const [desc, setDesc] = useState(role?.description || "")
  const [acts, setActs] = useState(role?.actions || ["workspace.read", "ontology.read"])
  const [busy, setBusy] = useState(false)
  const actions = ws.actions || []
  const groups = [...new Set(actions.map(a => a.group))]
  const toggle = id => setActs(x => x.includes(id) ? x.filter(y => y !== id) : [...x, id])
  const startFrom = id => setActs([...(ws.roles.find(r => r.id === id)?.actions || [])])
  const save = async e => {
    e.preventDefault()
    setBusy(true)
    const body = { tenant, name: name.trim(), description: desc.trim(), actions: acts }
    const ok = await act(() => isNew ? call("CreateRole", body, tenant) : call("UpdateRole", { ...body, id: role.id }, tenant), isNew ? `Role ${name.trim()} created` : "Role saved")
    setBusy(false)
    if (ok) {
      ws.reload(["roles"])
      onClose()
    }
  }
  return html`<${Drawer} title=${isNew ? "New custom role" : "Edit " + role.name} sub="Tick what the role may do. On a namespace grant, only the actions that make sense on a namespace apply." onClose=${onClose} testid="role-editor">
    <form class="stack form" onSubmit=${save}>
      <label>Name<input class="field" data-testid="role-name" required maxlength="40" value=${name} placeholder="Analyst" onInput=${e => setName(e.currentTarget.value)}/></label>
      <label>Description<input class="field" maxlength="200" value=${desc} placeholder="Reads and asks, can upload sources" onInput=${e => setDesc(e.currentTarget.value)}/></label>
      ${isNew ? html`<div class="row small"><span class="dim">Start from</span>${ws.roles.filter(r => r.builtin && r.id !== "owner").map(r => html`<button type="button" class="btn sm" onClick=${() => startFrom(r.id)}>${r.name}</button>`)}</div>` : null}
      ${groups.map(g => html`<fieldset><legend>${g}</legend>${actions.filter(a => a.group === g).map(a => html`<label class="check-row">
        <input type="checkbox" data-testid=${"role-action-" + a.id} checked=${acts.includes(a.id)} onChange=${() => toggle(a.id)}/>
        <span><b>${a.label}</b> ${a.workspaceOnly ? html`<span class="tag">workspace only</span>` : null}<small>${a.description}</small></span></label>`)}</fieldset>`)}
      <div class="row sticky-foot"><button class="btn primary" type="submit" data-testid="role-save" disabled=${busy || !name.trim() || !acts.length}>${isNew ? "Create role" : "Save"}</button>
        <span class="small faint">${plural(acts.length, "action")}</span><span class="grow"></span>
        ${!isNew ? html`<${Confirm} label="Delete role" question=${role.usage ? "In use" : "Delete?"} confirm="Delete" disabled=${role.usage > 0} testid="role-delete" onConfirm=${async () => {
          if (await act(() => call("DeleteRole", { tenant, id: role.id }, tenant), "Role deleted")) {
            ws.reload(["roles"])
            onClose()
          }
        }}/>` : null}</div>
      ${!isNew && role.usage > 0 ? html`<p class="small faint">Used by ${plural(role.usage, "grant or invite", "grants and invites")}. Move them to another role before deleting it.</p>` : null}
    </form>
  </${Drawer}>`
}

export function RolesView({ tenant, ws, caps }) {
  const [edit, setEdit] = useState(null)
  const canManage = caps.has("roles.manage")
  if (ws.loading) return html`<div class="page"><${Loading}/></div>`
  if (ws.rolesError) return html`<div class="page"><${Failure} error=${ws.rolesError} retry=${() => ws.reload(["roles"])}/></div>`
  const roles = ws.roles || []
  const ordered = [...roles.filter(r => r.builtin).sort((a, b) => (b.rank || 0) - (a.rank || 0)), ...roles.filter(r => !r.builtin)]
  const actions = ws.actions || []
  const groups = [...new Set(actions.map(a => a.group))]
  return html`<div class="page" data-testid="roles">
    <div class="page-head"><div class="grow"><h1>Roles</h1><p class="lede">A role is a set of actions. Give one to a person for the whole workspace, or to a person or team on one namespace. Behind the scenes each grant becomes a Cedar policy, checked on every request.</p></div>
      ${canManage ? html`<button class="btn primary" data-testid="role-new" onClick=${() => setEdit("new")}>${Icon.plus} New custom role</button>` : null}</div>
    <div class="panel matrix-wrap"><table class="matrix roles-matrix">
      <thead><tr><th class="act-h">Action</th>${ordered.map(r => html`<th class=${"col" + (r.builtin ? "" : " custom")} data-testid=${"role-col-" + r.id}>
        ${!r.builtin && canManage ? html`<button class="link-h" onClick=${() => setEdit(r)} title="Edit role">${r.name}</button>` : html`<span>${r.name}</span>`}
        <small>${r.builtin ? "built-in" : "custom"} · ${plural(r.usage || 0, "use")}</small></th>`)}</tr></thead>
      <tbody>${groups.map(g => html`<tr class="grp"><th colspan=${ordered.length + 1}>${g}</th></tr>
        ${actions.filter(a => a.group === g).map(a => html`<tr><th class="act"><b>${a.label}</b>${a.workspaceOnly ? html` <span class="tag" title="Only on the whole workspace">workspace</span>` : null}<small>${a.description}</small></th>
          ${ordered.map(r => html`<td class=${r.actions?.includes(a.id) ? "yes" : "no"}>${r.actions?.includes(a.id) ? Icon.check : html`<span class="dash"></span>`}</td>`)}</tr>`)}`)}</tbody>
      <tfoot><tr><th></th>${ordered.map(r => html`<td class="desc small dim">${r.description}</td>`)}</tr></tfoot>
    </table></div>
    ${edit ? html`<${RoleEditor} role=${edit === "new" ? null : edit} tenant=${tenant} ws=${ws} onClose=${() => setEdit(null)}/>` : null}
  </div>`
}
