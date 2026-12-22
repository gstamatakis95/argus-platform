import { type Env, isLocal } from "./env.ts";
import { EdgeError } from "./errors.ts";
import { isReadMethod } from "./http.ts";

/**
 * The login in front of the whole address (docs/hosting.md). Cloudflare Access asks a visitor for a one-time code
 * before the Worker runs and adds a signed token, `cf-access-jwt-assertion`. The edge checks that token itself, so
 * a mistake in the Access settings does not open the data.
 *
 *  - Outside env local every route except /healthz needs a valid token. Without ACCESS_TEAM_DOMAIN and ACCESS_AUD
 *    those routes answer 503 (fail closed).
 *  - A token with an e-mail address stands for a person, who may also write from the app's own pages.
 *  - A token without one stands for a machine (an Access service token). It may read, and still needs
 *    EDGE_API_TOKEN to write.
 */
export type Caller = { kind: "local" } | { kind: "person" } | { kind: "machine" };

export const LOGIN_HEADER = "cf-access-jwt-assertion";
const KEYS_TTL_MS = 60 * 60 * 1000;
/** How soon the keys may be fetched again because a token names a key we do not know. */
const KEYS_RETRY_MS = 60 * 1000;
/** Clock difference tolerated between Cloudflare's signer and the Worker, in seconds. */
const LEEWAY_S = 30;

interface Jwk extends JsonWebKey {
	kid?: string;
}
interface Keys {
	team: string;
	fetchedAt: number;
	byId: Map<string, CryptoKey>;
}
interface Claims {
	iss?: unknown;
	aud?: unknown;
	exp?: unknown;
	nbf?: unknown;
	email?: unknown;
}

let cached: Keys | null = null;

/** Forgets the signing keys (tests). */
export function resetLoginKeys(): void {
	cached = null;
}

const RSA = { name: "RSASSA-PKCS1-v1_5", hash: "SHA-256" } as const;

async function fetchKeys(team: string, now: number): Promise<Keys> {
	const response = await fetch(`${team}/cdn-cgi/access/certs`);
	if (!response.ok) throw new Error(`Access keys answered ${response.status}`);
	const body = (await response.json()) as { keys?: Jwk[] };
	const byId = new Map<string, CryptoKey>();
	for (const jwk of body.keys ?? []) {
		if (jwk.kid && jwk.kty === "RSA") {
			byId.set(jwk.kid, await crypto.subtle.importKey("jwk", jwk, RSA, false, ["verify"]));
		}
	}
	return { team, fetchedAt: now, byId };
}

async function signingKey(team: string, kid: string, now: number): Promise<CryptoKey | undefined> {
	const age = cached?.team === team ? now - cached.fetchedAt : Number.POSITIVE_INFINITY;
	const known = cached?.team === team && cached.byId.has(kid);
	if (cached === null || age > KEYS_TTL_MS || (!known && age > KEYS_RETRY_MS)) {
		try {
			cached = await fetchKeys(team, now);
		} catch {
			throw new EdgeError(503, "login_unavailable", "the login's signing keys cannot be read");
		}
	}
	return cached.byId.get(kid);
}

function decode(part: string): Uint8Array {
	const text = atob(part.replace(/-/g, "+").replace(/_/g, "/"));
	return Uint8Array.from(text, (c) => c.charCodeAt(0));
}

function decodeJson<T>(part: string): T {
	return JSON.parse(new TextDecoder().decode(decode(part))) as T;
}

/** The claims of a token signed by this team for this application and valid now, or null. */
async function verified(token: string, team: string, aud: string, now: number): Promise<Claims | null> {
	const [head, body, signature, ...rest] = token.split(".");
	if (!head || !body || !signature || rest.length > 0) return null;
	let header: { alg?: unknown; kid?: unknown } | null;
	let claims: Claims | null;
	let bytes: Uint8Array;
	try {
		header = decodeJson(head);
		claims = decodeJson(body);
		bytes = decode(signature);
	} catch {
		return null;
	}
	if (!header || !claims || header.alg !== "RS256" || typeof header.kid !== "string") return null;
	const key = await signingKey(team, header.kid, now);
	if (!key) return null;
	const signed = new TextEncoder().encode(`${head}.${body}`);
	if (!(await crypto.subtle.verify(RSA.name, key, bytes, signed))) return null;
	const seconds = now / 1000;
	const audiences = Array.isArray(claims.aud) ? claims.aud : [claims.aud];
	if (claims.iss !== team || !audiences.includes(aud)) return null;
	if (typeof claims.exp !== "number" || claims.exp < seconds - LEEWAY_S) return null;
	if (typeof claims.nbf === "number" && claims.nbf > seconds + LEEWAY_S) return null;
	return claims;
}

/** Who is calling. Throws 401 without a valid login and 503 when the login is not configured. */
export async function requireLogin(request: Request, env: Env): Promise<Caller> {
	const team = env.ACCESS_TEAM_DOMAIN?.replace(/\/+$/, "");
	const aud = env.ACCESS_AUD;
	if (!team || !aud) {
		if (isLocal(env)) return { kind: "local" };
		throw new EdgeError(503, "misconfigured", "closed: ACCESS_TEAM_DOMAIN and ACCESS_AUD are not set");
	}
	const token = request.headers.get(LOGIN_HEADER);
	const claims = token === null ? null : await verified(token, team, aud, Date.now());
	if (claims === null) throw new EdgeError(401, "login_required", "sign in first");
	return typeof claims.email === "string" && claims.email !== "" ? { kind: "person" } : { kind: "machine" };
}

/**
 * Whether a signed-in person may make this request without the API token: any read, and a write only from the app's
 * own pages. The browser sends the login cookie along with requests other sites start, so a write from another
 * origin, or from an unknown one, does not count.
 */
export function personMayWrite(caller: Caller, request: Request): boolean {
	if (caller.kind !== "person") return false;
	return isReadMethod(request.method) || request.headers.get("origin") === new URL(request.url).origin;
}
