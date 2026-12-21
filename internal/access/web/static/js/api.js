// Talking to the access service: Connect JSON over POST, the sign-in token, the current workspace header.
const TOKEN = "argus.access.token";
const SERVICE = "/argus.access.v1.AccessService/";

let config = null;
const listeners = new Set();

export class ApiError extends Error {
  constructor(code, message, status) { super(message || code); this.code = code; this.status = status; }
}

export async function loadConfig() {
  if (config) return config;
  const r = await fetch("/access/config.json", { headers: { accept: "application/json" } });
  if (!r.ok) throw new ApiError("unavailable", "The access service did not answer (" + r.status + ").", r.status);
  config = await r.json();
  return config;
}
export const getConfig = () => config;

export function token() { return sessionStorage.getItem(TOKEN); }
export function setToken(t) {
  if (t) sessionStorage.setItem(TOKEN, t); else sessionStorage.removeItem(TOKEN);
  listeners.forEach(f => f(t));
}
export function onToken(f) { listeners.add(f); return () => listeners.delete(f); }

export function claims() {
  const t = token();
  if (!t) return null;
  try {
    const p = t.split(".")[1].replace(/-/g, "+").replace(/_/g, "/");
    return JSON.parse(decodeURIComponent(escape(atob(p + "===".slice((p.length + 3) % 4)))));
  } catch { return null; }
}

export function tokenExpired() {
  const c = claims();
  return !c || (c.exp && c.exp * 1000 < Date.now() + 10_000);
}

export async function call(method, body = {}, tenant) {
  const headers = { "content-type": "application/json", accept: "application/json" };
  const t = token();
  if (t) headers.authorization = "Bearer " + t;
  if (tenant) headers["argus-tenant"] = tenant;
  let r;
  try {
    r = await fetch(SERVICE + method, { method: "POST", headers, body: JSON.stringify(body) });
  } catch (e) {
    throw new ApiError("unavailable", "Could not reach the access service. Check your connection.", 0);
  }
  const text = await r.text();
  let data = {};
  try { data = text ? JSON.parse(text) : {}; } catch { data = { message: text }; }
  if (!r.ok) {
    const err = new ApiError(data.code || "unknown", data.message || r.statusText, r.status);
    if (err.code === "unauthenticated") setToken(null);
    throw err;
  }
  return data;
}

export const STATES = ["INVITE_STATE_PENDING", "INVITE_STATE_ACCEPTED", "INVITE_STATE_REJECTED", "INVITE_STATE_REVOKED", "INVITE_STATE_EXPIRED"];
export const stateName = s => (s || "INVITE_STATE_UNSPECIFIED").replace("INVITE_STATE_", "").toLowerCase();
