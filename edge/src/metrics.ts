import type { Env } from "./env.ts"
import { errorFields, type Logger } from "./log.ts"

/**
 * The Worker's own numbers for Datadog: refused requests, the age of the last Wikipedia event, and whether the services
 * behind the tunnel answer. They are the edge entries of the metric catalogue (argus-core ports/telemetry and
 * internal/app/metrics), sent straight to the metrics API because a Worker has
 * no Agent. Without DD_API_KEY nothing is sent, and a failed send never reaches the caller.
 *
 * Counts are gathered per isolate and sent at most every FLUSH_MS, so a flood of refused requests costs one
 * subrequest per window, not one each. The first request held back in a window sends the rest when the window ends.
 * What an isolate holds when it is evicted is lost.
 */
const FLUSH_MS = 10_000

interface Series {
	metric: string
	type: 1 | 3
	interval?: number
	points: {
		timestamp: number
		value: number
	}[]
	tags: string[]
}

let limited = new Map<string, number>()
let lastFlush = 0
let waiting = false

/** Test hook: forget what was gathered. */
export function resetMetrics(): void {
	limited = new Map()
	lastFlush = 0
	waiting = false
}

/** The tags every series carries, the env and the service, as on the Go services. */
function baseTags(env: Env): string[] {
	return [`env:${env.EDGE_ENV ?? "local"}`, "service:argus-edge"]
}

async function send(env: Env, series: Series[], log: Logger): Promise<void> {
	if (!env.DD_API_KEY || series.length === 0) return
	try {
		const res = await fetch(`https://api.${env.DD_SITE ?? "datadoghq.eu"}/api/v2/series`, {
			method: "POST",
			headers: { "content-type": "application/json", "dd-api-key": env.DD_API_KEY },
			body: JSON.stringify({ series }),
		})
		await res.body?.cancel()
		if (!res.ok) log.warn("metrics.refused", { status: res.status })
	} catch (error) {
		log.warn("metrics.failed", errorFields(error))
	}
}

/**
 * Counts one refused request by route kind (`mcp`, `access`, `proxy`, `write`), never by path. What it returns must be
 * kept alive with waitUntil. A timer whose window a later request has already sent does nothing.
 */
export function countRateLimited(env: Env, route: string, log: Logger, now = Date.now()): Promise<void> | null {
	if (!env.DD_API_KEY) return null
	limited.set(route, (limited.get(route) ?? 0) + 1)
	const left = FLUSH_MS - (now - lastFlush)
	if (left <= 0) return flush(env, log, now)
	if (waiting) return null
	waiting = true
	const window = lastFlush
	return new Promise<void>((resolve) => setTimeout(resolve, left)).then(() =>
		window === lastFlush ? flush(env, log, now + left) : undefined,
	)
}

/** Sends what was gathered since the last time. */
function flush(env: Env, log: Logger, now: number): Promise<void> {
	waiting = false
	const interval = lastFlush === 0 ? FLUSH_MS : now - lastFlush
	const gathered = limited
	limited = new Map()
	if (gathered.size > 0) lastFlush = now
	const series = [...gathered].map(
		([kind, value]): Series => ({
			metric: "argus.edge.rate_limited",
			type: 1,
			interval: Math.max(1, Math.round(interval / 1000)),
			points: [{ timestamp: Math.floor(now / 1000), value }],
			tags: [...baseTags(env), `route:${kind}`],
		}),
	)
	return send(env, series, log)
}

/** One value of a gauge, now. */
function gauge(env: Env, metric: string, value: number, tags: string[], now: number): Series {
	return { metric, type: 3, points: [{ timestamp: Math.floor(now / 1000), value }], tags: [...baseTags(env), ...tags] }
}

/** How long a service behind the tunnel may take to answer the check. */
const PROBE_TIMEOUT_MS = 20_000

/**
 * Asks the app and the access service through the tunnel whether they are well, and sends the answers. The app says yes
 * only when Postgres and the search index answer too. The uptime test of Datadog cannot see this: the login lets
 * nobody but /healthz through, and the Worker answers that itself.
 */
export async function gaugeOrigin(env: Env, log: Logger, now = Date.now()): Promise<void> {
	if (!env.DD_API_KEY) return
	const targets: [string, string | undefined, Fetcher | undefined, string][] = [
		["app", env.ORIGIN_URL, env.ORIGIN, "/readyz"],
		["access", env.ACCESS_URL, env.ACCESS, "/access/config.json"],
	]
	const series = await Promise.all(
		targets.map(async ([target, base, binding, path]): Promise<Series[]> => {
			if (!base) return []
			const started = Date.now()
			let up = 0
			try {
				const url = `${base.replace(/\/+$/, "")}${path}`
				const init = { signal: AbortSignal.timeout(PROBE_TIMEOUT_MS) }
				const res = await (binding ? binding.fetch(url, init) : fetch(url, init))
				await res.body?.cancel()
				up = res.ok ? 1 : 0
				if (!res.ok) log.error("origin.unwell", { target, status: res.status })
			} catch (error) {
				log.error("origin.unreachable", { target, ...errorFields(error) })
			}
			const took = (Date.now() - started) / 1000
			const tags = [`target:${target}`]
			return [
				gauge(env, "argus.edge.origin_up", up, tags, now),
				gauge(env, "argus.edge.origin_seconds", took, tags, now),
			]
		}),
	)
	await send(env, series.flat(), log)
}

/** Sends how long ago the tap received its last event. A tap that never received one reports nothing. */
export async function gaugeTapAge(env: Env, seconds: number | null, log: Logger, now = Date.now()): Promise<void> {
	if (seconds === null) return
	await send(env, [gauge(env, "argus.tap.last_event_age_seconds", seconds, [], now)], log)
}
