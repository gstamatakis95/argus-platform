import { createExecutionContext, waitOnExecutionContext } from "cloudflare:test";
import { env } from "cloudflare:workers";
import { describe, expect, it } from "vitest";
import type { Env } from "../src/env.ts";
import { CACHE_HOST, parseTxInstant, pastReadCacheKey } from "../src/gateway/cache.ts";
import { handle } from "../src/index.ts";
import { fakeOrigin } from "./helpers.ts";

const NOW = Date.parse("2026-12-21T12:00:00Z");
const key = (url: string, opts: { method?: string; auth?: string | null; range?: boolean; now?: number } = {}) =>
	pastReadCacheKey(opts.method ?? "GET", new URL(url), opts.now ?? NOW, 60, opts.auth ?? null, opts.range ?? false);

describe("past-read cache key", () => {
	it("caches only a GET whose tx_at (or as_of) is safely in the past", () => {
		expect(key("https://e/ui/entity/1")).toBeNull();
		expect(key("https://e/ui/entity/1?valid_at=2020-01-01")).toBeNull();
		expect(key("https://e/ui/entity/1?tx_at=2026-12-22T00:00:00Z")).toBeNull();
		expect(key("https://e/ui/entity/1?tx_at=2026-12-21T11:59:30Z")).toBeNull(); // inside the 60 s margin
		expect(key("https://e/ui/entity/1?tx_at=2026-12-21T11:58:00Z")).not.toBeNull();
		expect(key("https://e/ui/entity/1?as_of=2025-06-01")).not.toBeNull();
		expect(key("https://e/ui/entity/1?tx_at=2025-06-01", { method: "POST" })).toBeNull();
		expect(key("https://e/ui/entity/1?tx_at=2025-06-01", { range: true })).toBeNull();
	});

	it("refuses unparseable, repeated or partly future times", () => {
		expect(key("https://e/x?tx_at=yesterday")).toBeNull();
		expect(key("https://e/x?tx_at=2025-01-01&tx_at=2025-01-02")).toBeNull();
		expect(key("https://e/x?tx_at=2025-01-01&as_of=2027-01-01")).toBeNull();
		expect(key("https://e/x?tx_at=2025-13-45")).toBeNull();
	});

	it("never caches per-caller routes", () => {
		expect(key("https://e/ui/team/me?tx_at=2025-01-01")).toBeNull();
		expect(key("https://e/mcp?tx_at=2025-01-01")).toBeNull();
		expect(key("https://e/health?tx_at=2025-01-01")).toBeNull();
	});

	it("sorts parameters, so equivalent URLs share one entry, and keys on the caller's credential", () => {
		const a = key("https://e/ui/search?tx_at=2025-01-01&q=apple&valid_at=2024-01-01");
		const b = key("https://e/ui/search?valid_at=2024-01-01&q=apple&tx_at=2025-01-01");
		expect(a).toBe(b);
		expect(a).toBe(`${CACHE_HOST}/ui/search?q=apple&tx_at=2025-01-01&valid_at=2024-01-01`);
		expect(key("https://e/ui/search?tx_at=2025-01-01", { auth: "ab".repeat(32) })).toBe(
			`${CACHE_HOST}/ui/search?tx_at=2025-01-01&__auth=${"ab".repeat(16)}`,
		);
	});

	it("parses dates, instants and offsets as the core does", () => {
		expect(parseTxInstant("2025-01-01")).toBe(Date.parse("2025-01-01T00:00:00Z"));
		expect(parseTxInstant("2025-01-01T10:00:00")).toBe(Date.parse("2025-01-01T10:00:00Z"));
		expect(parseTxInstant("2025-01-01T10:00:00+02:00")).toBe(Date.parse("2025-01-01T08:00:00Z"));
		expect(parseTxInstant("2025-01-01T10:00:00.123456Z")).not.toBeNull();
		expect(parseTxInstant("now")).toBeNull();
	});
});

describe("edge cache", () => {
	async function get(url: string, origin: ReturnType<typeof fakeOrigin>): Promise<Response> {
		const ctx = createExecutionContext();
		const res = await handle(new Request(url), { ...env, RL: undefined, ORIGIN: origin.fetcher } satisfies Env, ctx);
		await waitOnExecutionContext(ctx);
		return res;
	}

	it("serves a past read from the cache the second time", async () => {
		let n = 0;
		const origin = fakeOrigin(
			() => new Response(JSON.stringify({ n: ++n }), { headers: { "content-type": "application/json" } }),
		);
		const url = `https://edge.test/ui/entity/42?tx_at=2025-03-01T00:00:00Z&r=${crypto.randomUUID()}`;
		const first = await get(url, origin);
		expect(first.headers.get("x-edge-cache")).toBe("MISS");
		expect(first.headers.get("cache-control")).toContain("immutable");
		expect(await first.json()).toEqual({ n: 1 });
		const second = await get(url, origin);
		expect(second.headers.get("x-edge-cache")).toBe("HIT");
		expect(await second.json()).toEqual({ n: 1 });
		expect(origin.seen).toHaveLength(1);
	});

	it("does not cache present reads, errors or responses that set cookies", async () => {
		const origin = fakeOrigin((req) =>
			new URL(req.url).pathname === "/err"
				? new Response("no", { status: 500 })
				: new Response("x", { headers: { "set-cookie": "a=b" } }),
		);
		const id = crypto.randomUUID();
		await get(`https://edge.test/ui/now?r=${id}`, origin);
		await get(`https://edge.test/ui/now?r=${id}`, origin);
		await get(`https://edge.test/err?tx_at=2025-01-01&r=${id}`, origin);
		await get(`https://edge.test/err?tx_at=2025-01-01&r=${id}`, origin);
		await get(`https://edge.test/cookie?tx_at=2025-01-01&r=${id}`, origin);
		await get(`https://edge.test/cookie?tx_at=2025-01-01&r=${id}`, origin);
		expect(origin.seen).toHaveLength(6);
	});
});
