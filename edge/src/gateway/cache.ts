/**
 * Edge cache for immutable past reads.
 *
 * A read that names a transaction time (`tx_at`, or its alias `as_of`) in the past can never change: the store is
 * bitemporal and the past is read-only (core temporal_api.py refuses writes that name a point in time). Such GETs
 * are cached with the Cache API for a year. `valid_at` alone is not enough, because new knowledge about a past day
 * can still arrive; it is part of the key when present.
 *
 * Not cached: any other method, `Range` requests, paths whose answer depends on the caller (team pages, health),
 * a `tx_at` within PAST_READ_MARGIN_SECONDS of now (writes may still be committing), unparseable times, and
 * responses that are not 200 or that set a cookie or `no-store`/`private`.
 *
 * The key is the URL with its query parameters sorted, plus a SHA-256 prefix of the Authorization header when one
 * is sent, so an answer the origin gave to one token is never served to another caller.
 *
 * Note: the Cache API is a no-op on *.workers.dev hostnames; it caches only on a custom domain.
 */

const TX_PARAMS = ["tx_at", "as_of"] as const;
/** Mirrors core's `NO_VIEW` plus per-caller routes. */
const UNCACHEABLE_PREFIXES = ["/ui/team/", "/health", "/healthz", "/app/", "/mcp", "/internal/", "/temporal/diff"];
const DATE_ONLY = /^\d{4}-\d{2}-\d{2}$/;
const INSTANT = /^\d{4}-\d{2}-\d{2}[T ]\d{2}:\d{2}(:\d{2}(\.\d{1,9})?)?(Z|[+-]\d{2}:?\d{2})?$/i;

export const CACHE_HOST = "https://edge-cache.argus.internal";
export const IMMUTABLE_CACHE_CONTROL = "public, max-age=31536000, immutable";

/** Milliseconds since the epoch for a `tx_at` value, or null when it is not an ISO-8601 date or instant. */
export function parseTxInstant(value: string): number | null {
	const v = value.trim();
	if (DATE_ONLY.test(v)) {
		const t = Date.parse(`${v}T00:00:00Z`);
		return Number.isNaN(t) ? null : t;
	}
	if (!INSTANT.test(v)) return null;
	// An instant without an offset is read as UTC, as the core does.
	const normalized = /(Z|[+-]\d{2}:?\d{2})$/i.test(v) ? v.replace(" ", "T") : `${v.replace(" ", "T")}Z`;
	const t = Date.parse(normalized);
	return Number.isNaN(t) ? null : t;
}

/**
 * The canonical cache key URL for a past read, or null when the request must not be cached. `authHash` is the
 * hex SHA-256 of the Authorization header, if any.
 */
export function pastReadCacheKey(
	method: string,
	url: URL,
	now: number,
	marginSeconds: number,
	authHash: string | null = null,
	hasRange = false,
): string | null {
	if (method !== "GET" || hasRange) return null;
	if (UNCACHEABLE_PREFIXES.some((p) => url.pathname.startsWith(p))) return null;
	const present = TX_PARAMS.filter((p) => url.searchParams.has(p));
	if (present.length === 0) return null;
	for (const name of present) {
		const values = url.searchParams.getAll(name);
		if (values.length !== 1) return null;
		const t = parseTxInstant(values[0] ?? "");
		if (t === null || t > now - marginSeconds * 1000) return null;
	}
	const params = [...url.searchParams.entries()].sort(([a, av], [b, bv]) =>
		a === b ? (av < bv ? -1 : av > bv ? 1 : 0) : a < b ? -1 : 1,
	);
	const query = new URLSearchParams(params);
	if (authHash !== null) query.set("__auth", authHash.slice(0, 32));
	return `${CACHE_HOST}${url.pathname}?${query.toString()}`;
}

export function isCacheableResponse(response: Response): boolean {
	if (response.status !== 200) return false;
	if (response.headers.has("set-cookie")) return false;
	const cc = response.headers.get("cache-control") ?? "";
	return !/(no-store|private)/i.test(cc);
}

export async function sha256Hex(value: string): Promise<string> {
	const digest = new Uint8Array(await crypto.subtle.digest("SHA-256", new TextEncoder().encode(value)));
	let out = "";
	for (const b of digest) out += b.toString(16).padStart(2, "0");
	return out;
}
