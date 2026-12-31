/**
 * Everything the Worker reads from its environment. Vars are strings (wrangler.jsonc `vars`). Secrets come from
 * `wrangler secret put` or .dev.vars. Bindings are declared per environment in wrangler.jsonc.
 */
export interface Env {
	/** `local` (wrangler dev --local, tests) or `dev` (cloud demo). Auth and secrets fail closed outside `local`. */
	EDGE_ENV?: string
	/** Base URL of the origin. With an ORIGIN binding it only gives the path base and Host. */
	ORIGIN_URL?: string
	/** Cloudflare Access: the team's address (https://<team>.cloudflareaccess.com), which signs the login tokens. */
	ACCESS_TEAM_DOMAIN?: string
	/** Cloudflare Access: the audience tag of the application in front of this Worker. */
	ACCESS_AUD?: string
	/** What the page may run beside its own files, for its Content-Security-Policy (scripts/deploy-config.mjs). */
	PAGE_SCRIPTS?: string
	/** In-memory fallback limit per IP and minute when there is no RL binding. Default 600. */
	RATE_LIMIT_PER_MINUTE?: string

	/** Secret: bearer token for writes and /mcp. */
	EDGE_API_TOKEN?: string
	/** Secret: sent as `x-argus-edge-auth` to the origin. */
	ORIGIN_SHARED_SECRET?: string
	/** Secret: Datadog API key for the Worker's own metrics (src/metrics.ts). Unset: none are sent. */
	DD_API_KEY?: string
	/** Datadog site. Default datadoghq.eu. */
	DD_SITE?: string

	ASSETS?: Fetcher | undefined
	/** Workers VPC service (or any service binding) in front of the origin, absent locally. */
	ORIGIN?: Fetcher | undefined
	RL?: RateLimit | undefined
}

export function isLocal(env: Env): boolean {
	return (env.EDGE_ENV ?? "local") === "local"
}

export function intVar(value: string | undefined, fallback: number, min = 0, max = Number.MAX_SAFE_INTEGER): number {
	const n = value === undefined || value.trim() === "" ? Number.NaN : Number(value)
	if (!Number.isFinite(n)) return fallback
	return Math.min(max, Math.max(min, Math.trunc(n)))
}
