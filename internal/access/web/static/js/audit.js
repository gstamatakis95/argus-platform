// Audit log: every change to people, teams, roles, grants and invites, newest first.
import { html, useState, useEffect, Avatar, Time, Loading, Failure, Empty, Icon, explain } from "./components.js";
import { call } from "./api.js";

const FILTERS = [["", "Everything"], ["invite.", "Invites"], ["member.", "Members"], ["team.", "Teams"], ["role.", "Roles"], ["grant.", "Grants"], ["workspace.", "Workspace"]];
const TONE = { "invite.accepted": "good", "invite.rejected": "bad", "invite.revoked": "bad", "member.removed": "bad", "grant.revoked": "bad", "team.deleted": "bad", "role.deleted": "bad" };

export function AuditView({ tenant }) {
  const [prefix, setPrefix] = useState("");
  const [events, setEvents] = useState([]);
  const [next, setNext] = useState("0");
  const [state, setState] = useState({ loading: true });
  const [open, setOpen] = useState(null);
  const load = async (before, reset) => {
    setState({ loading: true });
    try {
      const r = await call("ListAudit", { tenant, limit: 40, actionPrefix: prefix || undefined, beforeId: before && before !== "0" ? before : undefined }, tenant);
      setEvents(e => reset ? (r.events || []) : [...e, ...(r.events || [])]);
      setNext(r.nextBeforeId || "0");
      setState({});
    } catch (error) { setState({ error }); }
  };
  useEffect(() => { setEvents([]); load(null, true); }, [tenant, prefix]);
  let day = "";
  return html`<div class="page" data-testid="audit">
    <div class="page-head"><div class="grow"><h1>Audit log</h1><p class="lede">Who changed people, teams, roles, grants and invites in this workspace, and when.</p></div></div>
    <div class="toolbar"><div class="seg" role="tablist" aria-label="Filter events">${FILTERS.map(([p, l]) => html`<button role="tab" aria-pressed=${prefix === p} data-testid=${"audit-filter-" + (p.replace(".", "") || "all")} onClick=${() => setPrefix(p)}>${l}</button>`)}</div></div>
    ${state.error && !events.length ? html`<${Failure} error=${state.error} retry=${() => load(null, true)}/>` : null}
    ${!state.loading && !state.error && events.length === 0 ? html`<${Empty} title="Nothing here yet" icon=${Icon.log} testid="audit-empty">Changes show up as soon as someone makes one.</${Empty}>` : null}
    <ol class="timeline">${events.map(ev => {
      const d = new Date(ev.at).toLocaleDateString(undefined, { weekday: "long", day: "numeric", month: "long" });
      const head = d !== day ? (day = d, html`<li class="day">${d}</li>`) : null;
      return html`${head}<li class=${"ev " + (TONE[ev.action] || "")} key=${ev.id} data-testid="audit-event" data-action=${ev.action}>
        <span class="dot"></span><${Avatar} user=${ev.actor} size=${26}/>
        <div class="grow"><div><b>${ev.actor?.name || ev.actor?.email || "System"}</b> ${ev.summary}</div>
          <div class="small faint"><code>${ev.action}</code> · <${Time} ts=${ev.at}/>${ev.detailsJson && ev.detailsJson !== "{}" ? html` · <button class="link small" onClick=${() => setOpen(open === ev.id ? null : ev.id)}>${open === ev.id ? "Hide details" : "Details"}</button>` : null}</div>
          ${open === ev.id ? html`<pre class="cedar">${pretty(ev.detailsJson)}</pre>` : null}</div></li>`;
    })}</ol>
    ${state.loading ? html`<${Loading}/>` : next !== "0" ? html`<div class="pager"><button class="btn" data-testid="audit-more" onClick=${() => load(next)}>Load older events</button></div>` : events.length ? html`<p class="small faint end">That's the beginning of this workspace.</p>` : null}
    ${state.error && events.length ? html`<p class="err small">${explain(state.error)}</p>` : null}
  </div>`;
}
function pretty(s) { try { return JSON.stringify(JSON.parse(s), null, 2); } catch { return s; } }
