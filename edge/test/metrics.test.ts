import { afterEach, beforeEach, describe, expect, it, vi } from "vitest"
import type { Env } from "../src/env.ts"
import { createLogger } from "../src/log.ts"
import { countRateLimited, gaugeOrigin, gaugeTapAge, resetMetrics } from "../src/metrics.ts"
import { fakeOrigin } from "./helpers.ts"

const log = createLogger()
const env = { EDGE_ENV: "dev", DD_API_KEY: "test-only" } as Env
let bodies: {
	series: {
		metric: string
		points: { value: number }[]
		tags: string[]
	}[]
}[] = []
let urls: string[] = []

beforeEach(() => {
	resetMetrics()
	bodies = []
	urls = []
	vi.stubGlobal("fetch", async (url: string, init: RequestInit) => {
		urls.push(url)
		bodies.push(JSON.parse(init.body as string))
		return new Response("{}", { status: 202 })
	})
})
afterEach(() => {
	vi.useRealTimers()
	vi.unstubAllGlobals()
})

describe("edge metrics", () => {
	it("sends nothing without a key", async () => {
		expect(countRateLimited({ EDGE_ENV: "dev" } as Env, "proxy", log)).toBeNull()
		await gaugeTapAge({ EDGE_ENV: "dev" } as Env, 5, log)
		await gaugeOrigin({ EDGE_ENV: "dev", ORIGIN_URL: "http://origin" } as Env, log)
		expect(bodies).toHaveLength(0)
	})

	it("gathers refused requests and sends them when the window ends, without another request", async () => {
		vi.useFakeTimers()
		await countRateLimited(env, "proxy", log, 100_000)
		const held = countRateLimited(env, "mcp", log, 101_000)
		for (let i = 0; i < 50; i++) expect(countRateLimited(env, "mcp", log, 102_000)).toBeNull()
		expect(bodies).toHaveLength(1)
		await vi.advanceTimersByTimeAsync(9_000)
		await held
		expect(bodies).toHaveLength(2)
		expect(urls[0]).toBe("https://api.datadoghq.eu/api/v2/series")
		expect(bodies[1]?.series[0]).toMatchObject({
			metric: "argus.edge.rate_limited",
			points: [{ value: 51 }],
			tags: ["env:dev", "service:argus-edge", "route:mcp"],
		})
	})

	it("leaves a new window alone when a request was faster than the timer", async () => {
		vi.useFakeTimers()
		await countRateLimited(env, "mcp", log, 100_000)
		const late = countRateLimited(env, "mcp", log, 109_000)
		await countRateLimited(env, "mcp", log, 110_000)
		const next = countRateLimited(env, "mcp", log, 110_100)
		await vi.advanceTimersByTimeAsync(1_000)
		await late
		expect(bodies).toHaveLength(2)
		await vi.advanceTimersByTimeAsync(9_000)
		await next
		expect(bodies.map((b) => b.series[0]?.points[0]?.value)).toEqual([1, 2, 1])
	})

	it("reports the tap's age, and nothing before the first event", async () => {
		await gaugeTapAge(env, null, log)
		await gaugeTapAge(env, 42, log)
		expect(bodies).toHaveLength(1)
		expect(bodies[0]?.series[0]).toMatchObject({ metric: "argus.tap.last_event_age_seconds", points: [{ value: 42 }] })
	})

	it("reports which services behind the tunnel answer", async () => {
		const app = fakeOrigin(() => new Response("{}", { status: 503 }))
		const access = fakeOrigin()
		const urls = { ORIGIN_URL: "http://argus.internal", ACCESS_URL: "http://argus.internal/" }
		await gaugeOrigin({ ...env, ...urls, ORIGIN: app.fetcher, ACCESS: access.fetcher }, log)
		expect(app.seen.map((r) => r.url)).toEqual(["http://argus.internal/readyz"])
		expect(access.seen.map((r) => r.url)).toEqual(["http://argus.internal/access/config.json"])
		const up = bodies[0]?.series.filter((s) => s.metric === "argus.edge.origin_up")
		expect(up?.map((s) => [s.tags.at(-1), s.points[0]?.value])).toEqual([
			["target:app", 0],
			["target:access", 1],
		])
		expect(bodies[0]?.series.filter((s) => s.metric === "argus.edge.origin_seconds")).toHaveLength(2)
	})

	it("reports a tunnel that is gone, and leaves out a service that is not set up", async () => {
		const gone = fakeOrigin(() => Promise.reject(new Error("no tunnel")))
		await gaugeOrigin({ ...env, ORIGIN_URL: "http://argus.internal", ORIGIN: gone.fetcher }, log)
		expect(bodies[0]?.series.map((s) => s.metric)).toEqual(["argus.edge.origin_up", "argus.edge.origin_seconds"])
		expect(bodies[0]?.series[0]?.points[0]?.value).toBe(0)
	})

	it("survives a failing send", async () => {
		vi.stubGlobal("fetch", async () => {
			throw new Error("offline")
		})
		await expect(gaugeTapAge(env, 1, log)).resolves.toBeUndefined()
	})
})
