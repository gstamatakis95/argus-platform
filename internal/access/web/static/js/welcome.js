// Creating a workspace: the caller becomes its owner, with a "default" namespace.
import { html, useState, Icon, act } from "./components.js"
import { call } from "./api.js"
import { go } from "./main.js"

export function slug(s) { return (s || "").toLowerCase().normalize("NFKD").replace(/[^a-z0-9]+/g, "-").replace(/^-+|-+$/g, "").slice(0, 63) }

export function NewWorkspace({ refreshMe }) {
  const [name, setName] = useState("")
  const [id, setId] = useState("")
  const [touched, setTouched] = useState(false)
  const [busy, setBusy] = useState(false)
  const key = touched ? id : slug(name)
  const ok = name.trim().length > 0 && /^[a-z0-9][a-z0-9_-]{0,62}$/.test(key)
  const submit = async e => {
    e.preventDefault()
    if (!ok) return
    setBusy(true)
    const w = await act(() => call("CreateWorkspace", { name: name.trim(), id: key }), "Workspace created")
    setBusy(false)
    if (w && w.id) {
      await refreshMe()
      go("#/w/" + encodeURIComponent(w.id) + "/members")
    }
  }
  return html`<div class="page narrow" data-testid="new-workspace-page">
    <div class="page-head"><div><h1>New workspace</h1><p class="lede">A workspace holds your knowledge graphs and the people who work on them. You will be its owner.</p></div></div>
    <form class="panel form-panel" onSubmit=${submit}>
      <label>Name<input class="field" data-testid="workspace-name" required maxlength="80" placeholder="Acme Support" value=${name} onInput=${e => setName(e.currentTarget.value)}/></label>
      <label><span class="lbl">Workspace key <span class="faint small">used in URLs and on every row, can't be changed later</span></span>
        <input class="field mono" data-testid="workspace-id" value=${key} onInput=${e => {
          setTouched(true)
          setId(e.currentTarget.value)
        }}/></label>
      ${key && !ok ? html`<p class="err small">Use 1 to 63 lowercase letters, digits, dashes or underscores, starting with a letter or digit.</p>` : null}
      <div class="row"><button class="btn primary" type="submit" data-testid="create-workspace" disabled=${!ok || busy}>${Icon.plus} Create workspace</button>
        <a class="btn quiet" href="#/invites">Cancel</a></div>
    </form>
  </div>`
}
