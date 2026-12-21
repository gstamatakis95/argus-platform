// Sign-in: OAuth 2.0 authorization code with PKCE (S256) against Cognito's managed login, or the stub issuer locally.
import { loadConfig, setToken, ApiError } from "./api.js";

const PENDING = "argus.access.pkce";

function b64url(bytes) {
  let s = "";
  bytes.forEach(b => { s += String.fromCharCode(b); });
  return btoa(s).replace(/\+/g, "-").replace(/\//g, "_").replace(/=+$/, "");
}
function random(n) { const a = new Uint8Array(n); crypto.getRandomValues(a); return b64url(a); }

export async function signIn(after) {
  const c = await loadConfig();
  const verifier = random(48);
  const state = random(18);
  const digest = new Uint8Array(await crypto.subtle.digest("SHA-256", new TextEncoder().encode(verifier)));
  sessionStorage.setItem(PENDING, JSON.stringify({ verifier, state, after: after || location.hash }));
  const u = new URL(c.authorizeUrl, location.href);
  const redirect = c.redirectUri || location.origin + "/access/";
  Object.entries({ response_type: "code", client_id: c.clientId, redirect_uri: redirect, scope: c.scope || "openid email profile",
    state, code_challenge: b64url(digest), code_challenge_method: "S256", identity_provider: "Google" })
    .forEach(([k, v]) => u.searchParams.set(k, v));
  location.assign(u.toString());
}

/** Finishes a sign-in when the page was opened with ?code=&state=. Returns the hash to go to, or null. */
export async function finishSignIn() {
  const q = new URLSearchParams(location.search);
  if (!q.has("code") && !q.has("error")) return null;
  const pending = JSON.parse(sessionStorage.getItem(PENDING) || "null");
  sessionStorage.removeItem(PENDING);
  history.replaceState(null, "", location.pathname + (pending?.after || ""));
  if (q.has("error")) throw new ApiError("sign_in", q.get("error_description") || q.get("error"));
  if (!pending || pending.state !== q.get("state")) throw new ApiError("sign_in", "The sign-in answer did not match this tab. Please try again.");
  const c = await loadConfig();
  const body = new URLSearchParams({ grant_type: "authorization_code", code: q.get("code"),
    redirect_uri: c.redirectUri || location.origin + "/access/", client_id: c.clientId, code_verifier: pending.verifier });
  const r = await fetch(c.tokenUrl, { method: "POST", headers: { "content-type": "application/x-www-form-urlencoded" }, body });
  const data = await r.json().catch(() => ({}));
  if (!r.ok || !data.id_token) throw new ApiError("sign_in", data.error_description || data.error || "The sign-in could not be completed.");
  setToken(data.id_token);
  return pending.after || "";
}

export async function signOut() {
  const c = await loadConfig();
  setToken(null);
  if (c.logoutUrl) {
    const u = new URL(c.logoutUrl, location.href);
    u.searchParams.set("client_id", c.clientId);
    u.searchParams.set("logout_uri", location.origin + "/access/");
    location.assign(u.toString());
  } else {
    location.hash = "";
  }
}
