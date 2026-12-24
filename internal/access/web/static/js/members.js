// Members: who is in the workspace, their role and teams. Invite, change roles, remove, see what each can do.
import { html, useState, Person, RoleSelect, RoleTag, Confirm, Time, Loading, Failure, Drawer, Icon, act, plural } from "./components.js"
import { call } from "./api.js"
import { InvitePanel } from "./invite.js"
import { GrantList, EffectiveMatrix } from "./grants.js"

function MemberDrawer({ m, tenant, ws, canManage, onClose }) {
  const teams = (ws.teams || []).filter(t => m.teamIds?.includes(t.id))
  return html`<${Drawer} title=${m.user?.name || m.user?.email} sub=${m.user?.email} onClose=${onClose} wide testid="member-drawer">
    <div class="kv"><span>Workspace role</span><${RoleTag} roles=${ws.roles || []} id=${m.role}/>
      <span>Teams</span><span>${teams.length ? teams.map(t => html`<span class="chip team">${t.name}</span> `) : html`<span class="faint">None</span>`}</span>
      <span>Joined</span><${Time} ts=${m.joinedAt}/><span>Last seen</span><${Time} ts=${m.lastSeenAt}/></div>
    <${GrantList} tenant=${tenant} ws=${ws} subject=${{ kind: "user", id: m.user?.id }} canManage=${canManage}/>
    <${EffectiveMatrix} tenant=${tenant} ws=${ws} userId=${m.user?.id}/>
  </${Drawer}>`
}

export function MembersView({ me, tenant, ws, caps, refreshMe }) {
  const [q, setQ] = useState("")
  const [inviting, setInviting] = useState(false)
  const [open, setOpen] = useState(null)
  const canManage = caps.has("members.manage")
  if (ws.loading) return html`<div class="page"><${Loading}/></div>`
  if (ws.membersError) return html`<div class="page"><${Failure} error=${ws.membersError} retry=${() => ws.reload(["members"])}/></div>`
  const members = ws.members || []
  const roles = ws.roles || []
  const teamName = id => ws.teams?.find(t => t.id === id)?.name || id
  const shown = members.filter(m => !q || [m.user?.name, m.user?.email, m.role, ...(m.teamIds || []).map(teamName)].join(" ").toLowerCase().includes(q.toLowerCase()))
  const owners = members.filter(m => m.role === "owner").length
  const setRole = async (m, role) => {
    if (await act(() => call("SetMemberRole", { tenant, userId: m.user.id, role }, tenant), `${m.user.name || m.user.email} is now ${roles.find(r => r.id === role)?.name || role}`)) {
      ws.reload(["members", "roles"])
      refreshMe()
    }
  }
  const remove = async m => {
    if (await act(() => call("RemoveMember", { tenant, userId: m.user.id }, tenant), `${m.user.name || m.user.email} removed`)) {
      ws.reload(["members", "teams"])
      refreshMe()
    }
  }
  const counts = roles.filter(r => members.some(m => m.role === r.id)).map(r => [r, members.filter(m => m.role === r.id).length])
  return html`<div class="page" data-testid="members">
    <div class="page-head"><div class="grow"><h1>Members</h1>
      <p class="lede">${plural(members.length, "person", "people")} in this workspace${counts.length ? ": " : "."}${counts.map(([r, n], i) => html`${i ? ", " : ""}${n} ${r.name.toLowerCase()}${n === 1 || r.name.endsWith("s") ? "" : "s"}`)}</p></div>
      ${canManage ? html`<button class="btn primary" data-testid="invite-open" onClick=${() => setInviting(true)}>${Icon.plus} Invite people</button>` : html`<span class="tag" title="Ask an admin to change who is here">${Icon.lock} Read only</span>`}
    </div>
    <div class="toolbar"><div class="search sm">${Icon.search}<input type="search" aria-label="Filter members" placeholder="Filter by name, e-mail, role or team" value=${q} onInput=${e => setQ(e.currentTarget.value)} data-testid="members-filter"/></div></div>
    <div class="panel"><table class="list members-table">
      <thead><tr><th>Person</th><th>Role</th><th>Teams</th><th>Joined</th><th>Last seen</th><th class="r"></th></tr></thead>
      <tbody>${shown.map(m => {
        const self = m.user?.id === me.user?.id
        const lastOwner = m.role === "owner" && owners <= 1
        return html`<tr key=${m.user?.id} data-testid="member-row" data-email=${m.user?.email} data-role=${m.role} class="clickable" onClick=${() => setOpen(m)}>
          <td><${Person} user=${m.user} sub=${self ? m.user?.email + " · you" : m.user?.email}/></td>
          <td onClick=${e => e.stopPropagation()}>${canManage && !lastOwner ? html`<${RoleSelect} roles=${roles} value=${m.role} label=${"Role of " + (m.user?.name || m.user?.email)} testid="member-role" onChange=${v => setRole(m, v)}/>` : html`<span title=${lastOwner ? "A workspace always keeps one owner" : ""}><${RoleTag} roles=${roles} id=${m.role}/></span>`}</td>
          <td>${(m.teamIds || []).map(id => html`<span class="chip team">${teamName(id)}</span> `)}</td>
          <td class="small dim"><${Time} ts=${m.joinedAt}/></td>
          <td class="small dim"><${Time} ts=${m.lastSeenAt}/></td>
          <td class="r" onClick=${e => e.stopPropagation()}>${canManage && !lastOwner ? html`<${Confirm} label=${self ? "Leave" : "Remove"} question=${self ? "Leave the workspace?" : "Remove from workspace?"} confirm=${self ? "Leave" : "Remove"} testid="member-remove" onConfirm=${() => remove(m)}/>` : null}</td>
        </tr>` })}</tbody></table>
      ${shown.length === 0 ? html`<p class="empty">No one matches “${q}”.</p>` : null}
    </div>
    ${inviting ? html`<${InvitePanel} tenant=${tenant} ws=${ws} members=${members} onClose=${() => setInviting(false)}/>` : null}
    ${open ? html`<${MemberDrawer} m=${open} tenant=${tenant} ws=${ws} canManage=${canManage} onClose=${() => setOpen(null)}/>` : null}
  </div>`
}
