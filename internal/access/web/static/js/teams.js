// Teams: named groups of members. A team's namespace roles reach everyone in it.
import { html, useState, Avatar, AvatarStack, Confirm, Drawer, Loading, Failure, Empty, Icon, act, plural, Time } from "./components.js"
import { call } from "./api.js"
import { GrantList } from "./grants.js"

function TeamEditor({ team, tenant, ws, canManage, onClose }) {
  const isNew = !team
  const [name, setName] = useState(team?.name || "")
  const [desc, setDesc] = useState(team?.description || "")
  const [ids, setIds] = useState(team?.memberIds || [])
  const [q, setQ] = useState("")
  const [busy, setBusy] = useState(false)
  const members = ws.members || []
  const toggle = id => setIds(x => x.includes(id) ? x.filter(y => y !== id) : [...x, id])
  const save = async e => {
    e.preventDefault()
    setBusy(true)
    let ok
    if (isNew) ok = await act(() => call("CreateTeam", { tenant, name: name.trim(), description: desc.trim(), memberIds: ids }, tenant), `Team ${name.trim()} created`)
    else {
      ok = await act(async () => {
        if (name !== team.name || desc !== (team.description || "")) await call("UpdateTeam", { tenant, id: team.id, name: name.trim(), description: desc.trim() }, tenant)
        const before = team.memberIds || []
        const add = ids.filter(x => !before.includes(x)), remove = before.filter(x => !ids.includes(x))
        if (add.length || remove.length) await call("SetTeamMembers", { tenant, id: team.id, add, remove }, tenant)
      }, "Team saved")
    }
    setBusy(false)
    if (ok) {
      ws.reload(["teams", "members"])
      onClose()
    }
  }
  const shown = members.filter(m => !q || (m.user?.name + " " + m.user?.email).toLowerCase().includes(q.toLowerCase()))
  return html`<${Drawer} title=${isNew ? "New team" : team.name} sub=${isNew ? "Group people so you can give them namespace access together." : plural(ids.length, "member")} onClose=${onClose} wide testid="team-editor">
    <form class="stack form" onSubmit=${save}>
      <label>Name<input class="field" data-testid="team-name" required maxlength="60" disabled=${!canManage} value=${name} placeholder="Sales" onInput=${e => setName(e.currentTarget.value)}/></label>
      <label><span class="lbl">Description <span class="faint small">optional</span></span><input class="field" maxlength="200" disabled=${!canManage} value=${desc} placeholder="Reviews the sales call transcripts" onInput=${e => setDesc(e.currentTarget.value)}/></label>
      <fieldset><legend>Members <span class="faint small">${plural(ids.length, "selected", "selected")}</span></legend>
        <div class="search sm">${Icon.search}<input type="search" aria-label="Filter people" placeholder="Filter people" value=${q} onInput=${e => setQ(e.currentTarget.value)}/></div>
        <div class="people-pick">${shown.map(m => html`<label class=${"pick person-pick" + (ids.includes(m.user.id) ? " on" : "")}>
          <input type="checkbox" disabled=${!canManage} checked=${ids.includes(m.user.id)} data-testid=${"team-member-" + m.user.email} onChange=${() => toggle(m.user.id)}/>
          <${Avatar} user=${m.user} size=${24}/><span><b>${m.user.name || m.user.email}</b><small>${m.user.email}</small></span></label>`)}</div>
      </fieldset>
      ${canManage ? html`<div class="row"><button class="btn primary" type="submit" data-testid="team-save" disabled=${busy || !name.trim()}>${isNew ? "Create team" : "Save"}</button><button type="button" class="btn quiet" onClick=${onClose}>Cancel</button></div>` : null}
    </form>
    ${!isNew ? html`<${GrantList} tenant=${tenant} ws=${ws} subject=${{ kind: "team", id: team.id }} canManage=${canManage} testid="team-grants"/>` : null}
  </${Drawer}>`
}

export function TeamsView({ tenant, ws, caps }) {
  const [edit, setEdit] = useState(null)
  const canManage = caps.has("members.manage")
  if (ws.loading) return html`<div class="page"><${Loading}/></div>`
  if (ws.teamsError) return html`<div class="page"><${Failure} error=${ws.teamsError} retry=${() => ws.reload(["teams"])}/></div>`
  const teams = ws.teams || []
  const byId = Object.fromEntries((ws.members || []).map(m => [m.user.id, m.user]))
  const del = async t => { if (await act(() => call("DeleteTeam", { tenant, id: t.id }, tenant), `Team ${t.name} deleted`)) ws.reload(["teams", "members"]) }
  return html`<div class="page" data-testid="teams">
    <div class="page-head"><div class="grow"><h1>Teams</h1><p class="lede">Group people, then give the whole group a role on a namespace. Everyone in a team gets its access, and people keep their own workspace role too.</p></div>
      ${canManage ? html`<button class="btn primary" data-testid="team-new" onClick=${() => setEdit("new")}>${Icon.plus} New team</button>` : null}</div>
    ${teams.length === 0 ? html`<${Empty} title="No teams yet" icon=${Icon.team} testid="teams-empty">Teams let you give a group the same access in one step, say "Sales" editing the <i>calls</i> namespace.${canManage ? html` <button class="link" onClick=${() => setEdit("new")}>Create the first team</button>.` : null}</${Empty}>` : null}
    <div class="cards">${teams.map(t => {
      const users = (t.memberIds || []).map(id => byId[id]).filter(Boolean)
      return html`<article class="card team-card" key=${t.id} data-testid="team-card" data-name=${t.name}>
          <button class="card-hit" onClick=${() => setEdit(t)} aria-label=${"Open team " + t.name}></button>
          <header><span class="team-mark">${t.name[0]}</span><div class="grow"><h2>${t.name}</h2><p class="small dim">${t.description || html`<span class="faint">No description</span>`}</p></div></header>
          <div class="row"><${AvatarStack} users=${users}/><span class="small dim">${plural(users.length, "member")}</span></div>
          <footer class="row small faint"><span>Created <${Time} ts=${t.createdAt}/></span><span class="grow"></span>
            ${canManage ? html`<span class="lift"><${Confirm} label="Delete" question="Delete team and its access?" confirm="Delete" testid="team-delete" onConfirm=${() => del(t)}/></span>` : null}</footer>
        </article>`
    })}</div>
    ${edit ? html`<${TeamEditor} team=${edit === "new" ? null : edit} tenant=${tenant} ws=${ws} canManage=${canManage} onClose=${() => setEdit(null)}/>` : null}
  </div>`
}
