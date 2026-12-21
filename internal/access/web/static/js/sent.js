// Sent invites: every invite of the workspace by state, with revoke for pending ones.
import { html, useState, useAsync, Person, Avatar, Time, Confirm, Loading, Failure, Empty, Icon, act, abs } from "./components.js";
import { call, STATES, stateName } from "./api.js";
import { InvitePanel } from "./invite.js";

export function SentView({ tenant, ws, caps }) {
  const [state, setState] = useState("INVITE_STATE_PENDING");
  const [inviting, setInviting] = useState(false);
  const q = useAsync(() => call("ListSentInvites", { tenant }, tenant), [tenant]);
  const all = q.data?.invites || [];
  const shown = state ? all.filter(i => i.state === state) : all;
  const teamName = id => ws.teams?.find(t => t.id === id)?.name || id;
  const memberName = id => { const u = ws.members?.find(m => m.user.id === id)?.user; return u ? u.name || u.email : null; };
  const canManage = caps.has("members.manage");
  return html`<div class="page" data-testid="sent">
    <div class="page-head"><div class="grow"><h1>Sent invites</h1><p class="lede">Invites wait in each person's Invites tab until they accept, reject, or the invite expires. Revoke one to take it back.</p></div>
      ${canManage ? html`<button class="btn primary" data-testid="invite-open" onClick=${() => setInviting(true)}>${Icon.plus} Invite people</button>` : null}</div>
    <div class="toolbar"><div class="seg" role="tablist" aria-label="Invite state">${[...STATES, ""].map(s => html`<button role="tab" aria-pressed=${state === s} aria-selected=${state === s} data-testid=${"sent-tab-" + (s ? stateName(s) : "all")} onClick=${() => setState(s)}>
      ${s ? stateName(s)[0].toUpperCase() + stateName(s).slice(1) : "All"} <span class="n">${s ? all.filter(i => i.state === s).length : all.length}</span></button>`)}</div></div>
    ${q.loading ? html`<${Loading}/>` : q.error ? html`<${Failure} error=${q.error} retry=${q.reload}/>` : shown.length === 0 ? html`<${Empty} title=${state ? "No " + stateName(state) + " invites" : "No invites yet"} icon=${Icon.send} testid="sent-empty">${state === "INVITE_STATE_PENDING" ? "Everyone you invited has answered." : null}</${Empty}>` : html`<div class="panel"><table class="list">
      <thead><tr><th>Invitee</th><th>Role</th><th>Teams</th><th>Invited by</th><th>State</th><th class="r"></th></tr></thead>
      <tbody>${shown.map(i => html`<tr key=${i.id} data-testid="sent-row" data-email=${i.email} data-state=${stateName(i.state)}>
        <td><span class="person"><span class="avatar ghost">${Icon.mail}</span><span class="who"><b>${i.email}</b><span class="small faint">Sent <${Time} ts=${i.createdAt}/></span></span></span>
          ${i.message ? html`<div class="small msg-line" title=${i.message}>“${i.message}”</div>` : null}</td>
        <td><span class="role-tag">${ws.roles?.find(r => r.id === i.role)?.name || i.role}</span>${(i.grants || []).map(g => html` <span class="tag" title="Namespace role">${g.role} · ${g.namespace}</span>`)}</td>
        <td>${(i.teamIds || []).map(id => html`<span class="chip team">${teamName(id)}</span> `)}</td>
        <td><span class="row nowrap"><${Avatar} user=${i.invitedBy} size=${20}/><span class="small">${i.invitedBy?.name || i.invitedBy?.email}</span></span></td>
        <td><span class=${"state st-" + stateName(i.state)}>${stateName(i.state)}</span>
          <div class="small faint">${i.state === "INVITE_STATE_PENDING" ? html`expires <span title=${abs(i.expiresAt)}><${Time} ts=${i.expiresAt}/></span>` : i.state === "INVITE_STATE_EXPIRED" ? html`<${Time} ts=${i.expiresAt}/>` : html`${i.state === "INVITE_STATE_REVOKED" && i.decidedBy ? "by " + (memberName(i.decidedBy) || "an admin") + " " : ""}<${Time} ts=${i.decidedAt}/>`}</div></td>
        <td class="r">${i.state === "INVITE_STATE_PENDING" && canManage ? html`<${Confirm} label="Revoke" question="Revoke this invite?" confirm="Revoke" testid="revoke-invite" onConfirm=${async () => { if (await act(() => call("RevokeInvite", { tenant, id: i.id }, tenant), "Invite revoked")) q.reload(); }}/>` : null}</td>
      </tr>`)}</tbody></table></div>`}
    ${inviting ? html`<${InvitePanel} tenant=${tenant} ws=${ws} members=${ws.members || []} onClose=${() => setInviting(false)} onSent=${q.reload}/>` : null}
  </div>`;
}
