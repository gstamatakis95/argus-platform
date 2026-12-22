import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import type { Env } from "../src/env.ts";
import { createLogger } from "../src/log.ts";
import { countRateLimited, gaugeTapAge, resetMetrics } from "../src/metrics.ts";

const log = createLogger();
const env = { EDGE_ENV: "dev", DD_API_KEY: "test-only" } as Env;
let bodies: { series: { metric: string; points: { value: number }[]; tags: string[] }[] }[] = [];
let urls: string[] = [];

beforeEach(() => {
	resetMetrics();
	bodies = [];
	urls = [];
	vi.stubGlobal("fetch", async (url: string, init: RequestInit) => {
		urls.push(url);
		bodies.push(JSON.parse(init.body as string));
		return new Response("{}", { status: 202 });
	});
});
afterEach(() => {
	vi.useRealTimers();
	vi.unstubAllGlobals();
});

describe("edge metrics", () => {
	it("sends nothing without a key", async () => {
		expect(countRateLimited({ EDGE_ENV: "dev" } as Env, "proxy", log)).toBeNull();
		await gaugeTapAge({ EDGE_ENV: "dev" } as Env, 5, log);
		expect(bodies).toHaveLength(0);
	});

	it("gathers refused requests and sends them when the window ends, without another request", async () => {
		vi.useFakeTimers();
		await countRateLimited(env, "proxy", log, 100_000);
		const held = countRateLimited(env, "mcp", log, 101_000);
		for (let i = 0; i < 50; i++) expect(countRateLimited(env, "mcp", log, 102_000)).toBeNull();
		expect(bodies).toHaveLength(1);
		await vi.advanceTimersByTimeAsync(9_000);
		await held;
		expect(bodies).toHaveLength(2);
		expect(urls[0]).toBe("https://api.datadoghq.eu/api/v2/series");
		expect(bodies[1]?.series[0]).toMatchObject({
			metric: "argus.edge.rate_limited",
			points: [{ value: 51 }],
			tags: ["env:dev", "service:argus-edge", "route:mcp"],
		});
	});

	it("leaves a new window alone when a request was faster than the timer", async () => {
		vi.useFakeTimers();
		await countRateLimited(env, "mcp", log, 100_000);
		const late = countRateLimited(env, "mcp", log, 109_000);
		await countRateLimited(env, "mcp", log, 110_000);
		const next = countRateLimited(env, "mcp", log, 110_100);
		await vi.advanceTimersByTimeAsync(1_000);
		await late;
		expect(bodies).toHaveLength(2);
		await vi.advanceTimersByTimeAsync(9_000);
		await next;
		expect(bodies.map((b) => b.series[0]?.points[0]?.value)).toEqual([1, 2, 1]);
	});

	it("reports the tap's age, and nothing before the first event", async () => {
		await gaugeTapAge(env, null, log);
		await gaugeTapAge(env, 42, log);
		expect(bodies).toHaveLength(1);
		expect(bodies[0]?.series[0]).toMatchObject({ metric: "argus.tap.last_event_age_seconds", points: [{ value: 42 }] });
	});

	it("survives a failing send", async () => {
		vi.stubGlobal("fetch", async () => {
			throw new Error("offline");
		});
		await expect(gaugeTapAge(env, 1, log)).resolves.toBeUndefined();
	});
});
