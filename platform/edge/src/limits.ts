import { type Env, intVar } from "./env.ts";
import { EdgeError } from "./errors.ts";
import { errorFields, type Logger } from "./log.ts";

/**
 * Per-IP rate limit. Uses the Workers rate-limiting binding RL when bound (approximate, per Cloudflare location);
 * otherwise an in-memory fixed window per isolate (RATE_LIMIT_PER_MINUTE, default 600), which is only a guard for
 * local runs and a missing binding. Fails open, as in argus: a limiter outage must not become an outage.
 */
const WINDOW_MS = 60_000;
const MAX_KEYS = 10_000;
const windows = new Map<string, { start: number; count: number }>();

export function memoryAllow(key: string, limit: number, now = Date.now()): boolean {
	const w = windows.get(key);
	if (w === undefined || now - w.start >= WINDOW_MS) {
		if (windows.size >= MAX_KEYS) {
			for (const [k, v] of windows) if (now - v.start >= WINDOW_MS) windows.delete(k);
			if (windows.size >= MAX_KEYS) windows.clear();
		}
		windows.set(key, { start: now, count: 1 });
		return true;
	}
	w.count += 1;
	return w.count <= limit;
}

/** Test hook: forget every in-memory window. */
export function resetMemoryLimits(): void {
	windows.clear();
}

export async function enforceRateLimit(env: Env, ip: string, log: Logger): Promise<void> {
	const key = `ip:${ip}`;
	let ok = true;
	if (env.RL !== undefined) {
		try {
			ok = (await env.RL.limit({ key })).success;
		} catch (error) {
			log.error("rate_limit.unavailable", errorFields(error));
		}
	} else {
		ok = memoryAllow(key, intVar(env.RATE_LIMIT_PER_MINUTE, 600, 1));
	}
	if (!ok) {
		log.warn("rate_limit.refused", { scope: "ip" });
		throw new EdgeError(429, "rate_limited", "rate limit exceeded; retry in a minute", { "retry-after": "60" });
	}
}
