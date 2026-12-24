import { type Env, isLocal } from "./env.ts"
import { EdgeError } from "./errors.ts"

/**
 * Edge authentication. Two secrets, two audiences:
 *
 *  - EDGE_API_TOKEN: the bearer token callers present for write routes (any method other than GET, HEAD, OPTIONS)
 *    and for /mcp. Unset in env local: auth is off. Unset elsewhere: those routes answer 503 (fail closed).
 *  - ORIGIN_SHARED_SECRET: what the edge adds to every origin request as `x-argus-edge-auth`, and what the Python
 *    side presents to /internal/* (as `x-argus-edge-auth` or `Authorization: Bearer`). Unset in env local: open.
 *
 * People do not use either: outside env local they sign in with Cloudflare Access, which login.ts checks. A request
 * with a sign-in of the app itself (carriesSignIn) needs neither: the app checks that, and what it may do.
 *
 * Comparisons hash both sides and use timingSafeEqual, so time does not reveal how close a guess was.
 */

export function bearerToken(request: Request): string | null {
	const header = request.headers.get("authorization")
	if (!header) return null
	const match = /^Bearer\s+([\x21-\x7e]+)\s*$/i.exec(header)
	return match?.[1] ?? null
}

/** An access token of the app (`argus_<id>_<secret>`), or an ID token of its issuer. */
const APP_TOKEN = /^(?:argus_.+|[\w-]+\.[\w-]+\.[\w-]+)$/
const SESSION = /(?:^|;\s*)argus_session=[^;\s]/

/**
 * Whether the app will find out by itself who makes a request: it carries a token of the app, or the session of a browser
 * on the app's own pages. A browser sends the cookie along with requests other sites start, so a write from another
 * origin does not count.
 */
export function carriesSignIn(request: Request): boolean {
	const token = bearerToken(request)
	if (token !== null) return APP_TOKEN.test(token)
	return (
		SESSION.test(request.headers.get("cookie") ?? "") && request.headers.get("origin") === new URL(request.url).origin
	)
}

export async function safeEqual(a: string, b: string): Promise<boolean> {
	const enc = new TextEncoder()
	const [da, db] = await Promise.all([
		crypto.subtle.digest("SHA-256", enc.encode(a)),
		crypto.subtle.digest("SHA-256", enc.encode(b)),
	])
	return crypto.subtle.timingSafeEqual(da, db)
}

/** Throws 401/503 unless the request may write (or use /mcp). */
export async function requireApiToken(request: Request, env: Env): Promise<void> {
	const expected = env.EDGE_API_TOKEN
	if (!expected) {
		if (isLocal(env)) return
		throw new EdgeError(503, "misconfigured", "write routes are disabled: EDGE_API_TOKEN is not set")
	}
	const token = bearerToken(request)
	if (token === null) {
		throw new EdgeError(401, "unauthorized", "bearer token required", { "www-authenticate": 'Bearer realm="argus"' })
	}
	if (!(await safeEqual(token, expected))) {
		throw new EdgeError(401, "unauthorized", "invalid bearer token", {
			"www-authenticate": 'Bearer realm="argus", error="invalid_token"',
		})
	}
}

/**
 * Throws unless the request carries the shared secret (or, when `allowApiToken`, the API token). Used by
 * /internal/*, which the Python side and operators call.
 */
export async function requireInternal(request: Request, env: Env, allowApiToken = false): Promise<void> {
	const secret = env.ORIGIN_SHARED_SECRET
	if (!secret) {
		if (isLocal(env)) return
		throw new EdgeError(503, "misconfigured", "internal routes are disabled: ORIGIN_SHARED_SECRET is not set")
	}
	const presented = request.headers.get("x-argus-edge-auth") ?? bearerToken(request)
	if (presented !== null) {
		if (await safeEqual(presented, secret)) return
		if (allowApiToken && env.EDGE_API_TOKEN && (await safeEqual(presented, env.EDGE_API_TOKEN))) return
	}
	throw new EdgeError(401, "unauthorized", "internal route: shared secret required")
}
