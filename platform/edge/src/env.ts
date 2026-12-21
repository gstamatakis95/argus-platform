import type { QueueBuffer } from "./queue/buffer.ts";
import type { PageDebouncer } from "./tap/page.ts";
import type { WikiTap } from "./tap/tap.ts";

/**
 * Everything the Worker reads from its environment. Vars are strings (wrangler.jsonc `vars`); secrets come from
 * `wrangler secret put` or .dev.vars; bindings are declared per environment in wrangler.jsonc.
 */
export interface Env {
	/** `local` (wrangler dev --local, tests) or `dev` (cloud demo). Auth and secrets fail closed outside `local`. */
	EDGE_ENV?: string;
	/** Base URL of the Python origin. With an ORIGIN binding it only gives the path base and Host. */
	ORIGIN_URL?: string;
	WIKI_STREAM_URL?: string;
	WIKI_USER_AGENT?: string;
	/** Seconds from the first event of a burst to the page's emit alarm. Default 900. */
	DEBOUNCE_SECONDS?: string;
	/** `true` to keep bot edits. Default false. */
	TAP_INCLUDE_BOTS?: string;
	/** `false` to keep the tap stopped until POST /internal/tap/start. Default true. */
	TAP_AUTOSTART?: string;
	/** Longest single stream connection; the next alarm reconnects. Default 840 (under the 15 min limit). */
	TAP_SESSION_SECONDS?: string;
	/** In-memory fallback limit per IP and minute when there is no RL binding. Default 600. */
	RATE_LIMIT_PER_MINUTE?: string;
	/** A `tx_at` must be at least this far in the past for the read to be cached. Default 60. */
	PAST_READ_MARGIN_SECONDS?: string;
	/** Local buffer: deliveries before a message is dropped (Cloudflare's max_retries). Default 3. */
	QUEUE_MAX_RETRIES?: string;

	/** Secret: bearer token for writes and /mcp. */
	EDGE_API_TOKEN?: string;
	/** Secret: sent as `x-argus-edge-auth` to the origin; guards /internal/*. */
	ORIGIN_SHARED_SECRET?: string;
	/** Secret: contact (email or URL) appended to WIKI_USER_AGENT. */
	WIKI_CONTACT?: string;

	ASSETS?: Fetcher | undefined;
	/** Workers VPC service (or any service binding) in front of the origin; absent locally. */
	ORIGIN?: Fetcher | undefined;
	RL?: RateLimit | undefined;
	TAP: DurableObjectNamespace<WikiTap>;
	PAGE: DurableObjectNamespace<PageDebouncer>;
	/** Local queue buffer (env local only). */
	BUFFER?: DurableObjectNamespace<QueueBuffer> | undefined;
	RAW: R2Bucket;
	CHANGES: Queue<string>;
}

export function isLocal(env: Env): boolean {
	return (env.EDGE_ENV ?? "local") === "local";
}

export function intVar(value: string | undefined, fallback: number, min = 0, max = Number.MAX_SAFE_INTEGER): number {
	const n = value === undefined || value.trim() === "" ? Number.NaN : Number(value);
	if (!Number.isFinite(n)) return fallback;
	return Math.min(max, Math.max(min, Math.trunc(n)));
}

export function boolVar(value: string | undefined, fallback: boolean): boolean {
	if (value === undefined || value.trim() === "") return fallback;
	return /^(1|true|yes|on)$/i.test(value.trim());
}
