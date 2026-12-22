// The signed-in person's invites: accept to join, reject to decline. Nothing is e-mailed. This is where invites land.
import { html, useState, useAsync, Avatar, Time, Loading, Failure, Empty, Icon, act, abs, plural } from "./components.js";
import { call, stateName } from "./api.js";
import { go } from "./main.js";

function InviteCard({ inv, onDone }) {
  const [busy, setBusy] = useState(null);
  const [asking, setAsking] = useState(false);
  const pending = inv.state === "INVITE_STATE_PENDING";
  const decide = async (method, label) => {
    setBusy(method);
    const r = await act(() => call(method, { tenant: inv.tenant, id: inv.id }), label);
    setBusy(null);
    if (r) onDone(method, inv);
  };
  const days = inv.expiresAt ? Math.ceil((new Date(inv.expiresAt) - Date.now()) / 86400000) : null;
  return html`<article class=${"invite-card" + (pending ? "" : " decided")} data-testid="invite-card" data-workspace=${inv.workspaceName} data-state=${stateName(inv.state)}>
    <div class="ic-top">
      <span class="ws-mark lg">${(inv.workspaceName || inv.tenant || "?")[0]}</span>
      <div class="grow">
        <h2>${inv.workspaceName || inv.tenant}</h2>
        <p class="dim"><${Avatar} user=${inv.invitedBy} size=${18}/> <b>${inv.invitedBy?.name || inv.invitedBy?.email || "Someone"}</b> invited you as <span class="role-tag">${inv.role}</span>${inv.teamNames?.length ? html` to ${inv.teamNames.map((t, i) => html`${i ? ", " : ""}<b>${t}</b>`)}` : null}</p>
      </div>
      ${pending ? null : html`<span class=${"state st-" + stateName(inv.state)}>${stateName(inv.state)}</span>`}
    </div>
    ${inv.message ? html`<blockquote class="msg">${inv.message}</blockquote>` : null}
    ${inv.grants?.length ? html`<p class="small dim">Also gives ${inv.grants.map((g, i) => html`${i ? ", " : ""}<span class="tag">${g.role} on ${g.namespace}</span>`)}</p>` : null}
    <div class="ic-foot">
      <span class="small faint">${Icon.clock} Sent <${Time} ts=${inv.createdAt}/>${pending && days !== null ? html` · <span class=${days <= 2 ? "warn" : ""} title=${abs(inv.expiresAt)}>expires in ${plural(Math.max(days, 0), "day")}</span>` : inv.decidedAt ? html` · decided <${Time} ts=${inv.decidedAt}/>` : null}</span>
      <span class="grow"></span>
      ${pending ? (asking ? html`<span class="confirm"><span class="small dim">Decline this invite?</span>
          <button class="btn sm bad" data-testid="reject-confirm" disabled=${!!busy} onClick=${() => decide("RejectInvite", "Invite declined")}>Decline</button>
          <button class="btn sm quiet" onClick=${() => setAsking(false)}>Keep it</button></span>`
        : html`<button class="btn" data-testid="reject-invite" disabled=${!!busy} onClick=${() => setAsking(true)}>Reject</button>
          <button class="btn primary" data-testid="accept-invite" disabled=${!!busy} onClick=${() => decide("AcceptInvite", "Welcome to " + (inv.workspaceName || inv.tenant))}>${busy === "AcceptInvite" ? "Joining…" : "Accept and join"}</button>`) : null}
    </div>
  </article>`;
}

export function InboxView({ me, refreshMe }) {
  const [showDecided, setShowDecided] = useState(false);
  const q = useAsync(() => call("ListMyInvites", showDecided ? { includeDecided: true } : {}), [showDecided]);
  const invites = q.data?.invites || [];
  const pending = invites.filter(i => i.state === "INVITE_STATE_PENDING");
  const onDone = async (method, inv) => {
    q.reload();
    const m = await refreshMe();
    if (method === "AcceptInvite" && m?.workspaces?.some(w => w.id === inv.tenant)) go("#/w/" + encodeURIComponent(inv.tenant) + "/members");
  };
  const none = !q.loading && !q.error && invites.length === 0;
  return html`<div class="page" data-testid="inbox">
    <div class="page-head"><div class="grow"><h1>Invites</h1>
      <p class="lede">Workspaces that want you in. They are addressed to <b>${me.user?.email}</b>; accept one to join with the role it offers.</p></div>
      <label class="toggle small"><input type="checkbox" checked=${showDecided} onChange=${e => setShowDecided(e.currentTarget.checked)}/> Show past invites</label>
    </div>
    ${q.loading ? html`<${Loading}/>` : q.error ? html`<${Failure} error=${q.error} retry=${q.reload}/>` : null}
    ${!q.loading && pending.length === 0 && invites.length > 0 ? html`<p class="dim">No invites waiting. Past ones are below.</p>` : null}
    <div class="invite-list">${invites.map(inv => html`<${InviteCard} key=${inv.id} inv=${inv} onDone=${onDone}/>`)}</div>
    ${none && (me.workspaces?.length || 0) === 0 ? html`<div class="first-run" data-testid="first-run">
        <div class="fr-art">${Icon.sparkle}</div>
        <h2>You're not in a workspace yet</h2>
        <p class="dim">Ask a colleague to invite <b>${me.user?.email}</b>, and the invite shows up right here, or start your own workspace and invite your team.</p>
        ${me.canCreateWorkspace !== false ? html`<button class="btn primary" data-testid="first-run-create" onClick=${() => go("#/new")}>${Icon.plus} Create a workspace</button>` : null}
      </div>` : none ? html`<${Empty} title="No invites waiting" icon=${Icon.inbox} testid="inbox-empty">When someone invites <b>${me.user?.email}</b> to a workspace, it shows up here. Nothing is sent by e-mail.</${Empty}>` : null}
  </div>`;
}
