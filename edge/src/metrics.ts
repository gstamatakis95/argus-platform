import type { Env } from "./env.ts";
import { errorFields, type Logger } from "./log.ts";

/**
 * The Worker's own numbers for Datadog: refused requests and the age of the last Wikipedia event. They are the edge
 * entries of the metric catalogue (argus-core ports/telemetry), sent straight to the metrics API because a Worker has
 * no Agent. Without DD_API_KEY nothing is sent, and a failed send never reaches the caller.
 *
 * Counts are gathered per isolate and sent at most every FLUSH_MS, so a flood of refused requests costs one
 * subrequest per window, not one each. The first request held back in a window sends the rest when the window ends.
 * What an isolate holds when it is evicted is lost.
 */
const FLUSH_MS = 10_000;

interface Series {
	metric: string;
	type: 1 | 3;
	interval?: number;
	points: { timestamp: number; value: number }[];
	tags: string[];
}

let limited = new Map<string, number>();
let lastFlush = 0;
let waiting = false;

/** Test hook: forget what was gathered. */
export function resetMetrics(): void {
	limited = new Map();
	lastFlush = 0;
	waiting = false;
}

/** The tags every series carries, the env and the service, as on the Go services. */
function baseTags(env: Env): string[] {
	return [`env:${env.EDGE_ENV ?? "local"}`, "service:argus-edge"];
}

async function send(env: Env, series: Series[], log: Logger): Promise<void> {
	if (!env.DD_API_KEY || series.length === 0) return;
	try {
		const res = await fetch(`https://api.${env.DD_SITE ?? "datadoghq.eu"}/api/v2/series`, {
			method: "POST",
			headers: { "content-type": "application/json", "dd-api-key": env.DD_API_KEY },
			body: JSON.stringify({ series }),
		});
		await res.body?.cancel();
		if (!res.ok) log.warn("metrics.refused", { status: res.status });
	} catch (error) {
		log.warn("metrics.failed", errorFields(error));
	}
}

/**
 * Counts one refused request by route kind (`mcp`, `access`, `proxy`, `write`), never by path. What it returns must be
 * kept alive with waitUntil. A timer whose window a later request has already sent does nothing.
 */
export function countRateLimited(env: Env, route: string, log: Logger, now = Date.now()): Promise<void> | null {
	if (!env.DD_API_KEY) return null;
	limited.set(route, (limited.get(route) ?? 0) + 1);
	const left = FLUSH_MS - (now - lastFlush);
	if (left <= 0) return flush(env, log, now);
	if (waiting) return null;
	waiting = true;
	const window = lastFlush;
	return new Promise<void>((resolve) => setTimeout(resolve, left)).then(() =>
		window === lastFlush ? flush(env, log, now + left) : undefined,
	);
}

/** Sends what was gathered since the last time. */
function flush(env: Env, log: Logger, now: number): Promise<void> {
	waiting = false;
	const interval = lastFlush === 0 ? FLUSH_MS : now - lastFlush;
	const gathered = limited;
	limited = new Map();
	if (gathered.size > 0) lastFlush = now;
	const series = [...gathered].map(
		([kind, value]): Series => ({
			metric: "argus.edge.rate_limited",
			type: 1,
			interval: Math.max(1, Math.round(interval / 1000)),
			points: [{ timestamp: Math.floor(now / 1000), value }],
			tags: [...baseTags(env), `route:${kind}`],
		}),
	);
	return send(env, series, log);
}

/** Sends how long ago the tap received its last event; a tap that never received one reports nothing. */
export async function gaugeTapAge(env: Env, seconds: number | null, log: Logger, now = Date.now()): Promise<void> {
	if (seconds === null) return;
	await send(
		env,
		[
			{
				metric: "argus.tap.last_event_age_seconds",
				type: 3,
				points: [{ timestamp: Math.floor(now / 1000), value: seconds }],
				tags: baseTags(env),
			},
		],
		log,
	);
}
