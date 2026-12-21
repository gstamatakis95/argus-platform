// The "Invite people" panel: Google account addresses, a workspace role, teams and optional namespace roles.
import { html, useState, Drawer, RoleSelect, Icon, toast, explain, EMAIL_RE, splitEmails, plural } from "./components.js";
import { call } from "./api.js";

export function InvitePanel({ tenant, ws, onClose, onSent, members = [] }) {
  const roles = ws.roles || [];
  const [text, setText] = useState("");
  const [role, setRole] = useState("viewer");
  const [teamIds, setTeamIds] = useState([]);
  const [grants, setGrants] = useState([]);
  const [message, setMessage] = useState("");
  const [days, setDays] = useState(14);
  const [busy, setBusy] = useState(false);
  const [result, setResult] = useState(null);
  const emails = splitEmails(text);
  const bad = emails.filter(e => !EMAIL_RE.test(e));
  const already = emails.filter(e => members.some(m => m.user?.email?.toLowerCase() === e));
  const good = emails.filter(e => EMAIL_RE.test(e) && !already.includes(e));
  const namespaces = ws.namespaces || [];
  const toggleTeam = id => setTeamIds(t => t.includes(id) ? t.filter(x => x !== id) : [...t, id]);

  const send = async e => {
    e.preventDefault();
    if (!good.length) return;
    setBusy(true);
    const out = { ok: [], failed: [] };
    for (const email of good) {
      try {
        await call("CreateInvite", { tenant, email, role, teamIds, grants: grants.filter(g => g.namespace && g.role), message: message.trim(), expiresInDays: Number(days) }, tenant);
        out.ok.push(email);
      } catch (err) { out.failed.push([email, explain(err)]); }
    }
    setBusy(false);
    setResult(out);
    if (out.ok.length) { toast(plural(out.ok.length, "invite") + " ready. They'll see it after signing in."); onSent?.(); }
    if (!out.failed.length) onClose();
  };

  return html`<${Drawer} title="Invite people" sub="No e-mail is sent: each person sees the invite under Invites after signing in with Google." onClose=${onClose} testid="invite-panel">
    <form class="stack form" onSubmit=${send} id="invite-form">
      <label>Google account addresses
        <textarea class="field" data-testid="invite-emails" rows="3" placeholder="ana@company.com, li@company.com" value=${text} onInput=${e => setText(e.currentTarget.value)}></textarea>
        <span class="small faint">Separate several with commas or spaces. One invite each.</span></label>
      ${emails.length ? html`<div class="email-chips">${emails.map(e => html`<span class=${"chip " + (bad.includes(e) ? "bad" : already.includes(e) ? "warn" : "ok")} title=${bad.includes(e) ? "Not an e-mail address" : already.includes(e) ? "Already a member" : ""}>${e}</span>`)}</div>` : null}
      ${bad.length ? html`<p class="err small">${plural(bad.length, "address")} ${bad.length === 1 ? "doesn't" : "don't"} look right.</p>` : null}
      ${already.length ? html`<p class="small warn">${already.join(", ")} ${already.length === 1 ? "is" : "are"} already in this workspace and will be skipped.</p>` : null}
      <label>Workspace role <${RoleSelect} roles=${roles} value=${role} onChange=${setRole} testid="invite-role"/>
        <span class="small faint">${roles.find(r => r.id === role)?.description || ""}</span></label>
      <fieldset><legend>Teams <span class="faint small">optional</span></legend>
        ${(ws.teams || []).length ? html`<div class="pick-list">${ws.teams.map(t => html`<label class=${"pick" + (teamIds.includes(t.id) ? " on" : "")}><input type="checkbox" data-testid=${"invite-team-" + t.name} checked=${teamIds.includes(t.id)} onChange=${() => toggleTeam(t.id)}/>${t.name}<small>${plural(t.memberIds?.length || 0, "member")}</small></label>`)}</div>` : html`<p class="small faint">No teams yet.</p>`}
      </fieldset>
      <fieldset><legend>Namespace roles <span class="faint small">optional, on top of the workspace role</span></legend>
        ${grants.map((g, i) => html`<div class="row grant-row">
          <select class="field" aria-label="Namespace" value=${g.namespace} onChange=${e => setGrants(gs => gs.map((x, j) => j === i ? { ...x, namespace: e.currentTarget.value } : x))}>
            <option value="">Namespace…</option>${namespaces.map(n => html`<option value=${n.name}>${n.name}</option>`)}</select>
          <${RoleSelect} roles=${roles.filter(r => r.id !== "owner")} value=${g.role} onChange=${v => setGrants(gs => gs.map((x, j) => j === i ? { ...x, role: v } : x))}/>
          <button type="button" class="btn quiet sm" aria-label="Remove" onClick=${() => setGrants(gs => gs.filter((_, j) => j !== i))}>${Icon.x}</button></div>`)}
        <button type="button" class="btn sm" data-testid="invite-add-grant" disabled=${!namespaces.length} onClick=${() => setGrants(gs => [...gs, { namespace: namespaces[0]?.name || "", role: "editor" }])}>${Icon.plus} Add a namespace role</button>
      </fieldset>
      <label><span class="lbl">Message <span class="faint small">optional, shown on the invite</span></span>
        <textarea class="field" data-testid="invite-message" rows="2" maxlength="500" placeholder="Join us to review the support calls ontology." value=${message} onInput=${e => setMessage(e.currentTarget.value)}></textarea></label>
      <label class="inline">Expires after <input class="field num" type="number" min="1" max="30" value=${days} data-testid="invite-days" onInput=${e => setDays(e.currentTarget.value)}/> days</label>
      ${result?.failed?.length ? html`<div class="banner bad">${result.failed.map(([e, m]) => html`<div><b>${e}</b>: ${m}</div>`)}</div>` : null}
      <div class="row sticky-foot"><button class="btn primary" type="submit" data-testid="invite-send" disabled=${busy || !good.length}>${Icon.send} ${good.length > 1 ? `Invite ${good.length} people` : "Send invite"}</button>
        <button type="button" class="btn quiet" onClick=${onClose}>Cancel</button></div>
    </form>
  </${Drawer}>`;
}
