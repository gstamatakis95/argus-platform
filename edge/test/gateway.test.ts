import { createExecutionContext, waitOnExecutionContext } from "cloudflare:test"
import { env } from "cloudflare:workers"
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest"
import type { Env } from "../src/env.ts"
import { originTarget } from "../src/gateway/proxy.ts"
import { scriptSources } from "../src/http.ts"
import { handle } from "../src/index.ts"
import { resetMemoryLimits } from "../src/limits.ts"
import { fakeOrigin } from "./helpers.ts"

/** The files of the workbench: a page, a script, and nothing else. One that the browser has already is a 304. */
const files = {
	fetch: async (request: Request) => {
		await request.text()
		const type = { "/": "text/html; charset=utf-8", "/app/js/ui.js": "text/javascript" }[new URL(request.url).pathname]
		if (type === undefined) return new Response(null, { status: 404 })
		if (request.headers.has("if-none-match")) return new Response(null, { status: 304 })
		return new Response("file", { headers: { "content-type": type } })
	},
} as unknown as Fetcher

const TRACE = "4bf92f3577b34da6a3ce929d0e0e4736"
const SPAN = "00f067aa0ba902b7"

async function call(request: Request, overrides: Partial<Env> = {}): Promise<Response> {
	const ctx = createExecutionContext()
	const response = await handle(request, { ...env, RL: undefined, ...overrides } as Env, ctx)
	await waitOnExecutionContext(ctx)
	return response
}

beforeEach(() => resetMemoryLimits())
afterEach(() => vi.restoreAllMocks())

describe("edge routes", () => {
	it("answers /healthz at the edge without the origin", async () => {
		const origin = fakeOrigin()
		const res = await call(new Request("https://edge.test/healthz"), { ORIGIN: origin.fetcher })
		expect(res.status).toBe(200)
		expect(await res.json()).toMatchObject({ status: "ok", service: "argus-edge", env: "local" })
		expect(origin.seen).toHaveLength(0)
	})

	it("joins ORIGIN_URL's base path with the request path and query", () => {
		expect(originTarget(new URL("https://e/ui/things?x=1"), "http://o:8000/base/").toString()).toBe(
			"http://o:8000/base/ui/things?x=1",
		)
		expect(originTarget(new URL("https://e/"), "http://o:8000").toString()).toBe("http://o:8000/")
	})
})

describe("auth", () => {
	it("is off in env local when EDGE_API_TOKEN is unset", async () => {
		const origin = fakeOrigin()
		const res = await call(new Request("https://edge.test/ingest", { method: "POST", body: "{}" }), {
			ORIGIN: origin.fetcher,
		})
		expect(res.status).toBe(200)
		expect(origin.seen).toHaveLength(1)
	})

	it("requires the bearer token for writes and /mcp when set, but not for reads", async () => {
		const origin = fakeOrigin()
		const o = { ORIGIN: origin.fetcher, EDGE_API_TOKEN: "s3cret" }
		const post = (headers: Record<string, string> = {}) =>
			new Request("https://edge.test/ingest", { method: "POST", body: "{}", headers })
		expect((await call(post(), o)).status).toBe(401)
		const wrong = await call(post({ authorization: "Bearer nope" }), o)
		expect(wrong.status).toBe(401)
		expect(wrong.headers.get("www-authenticate")).toContain("invalid_token")
		expect((await call(post({ authorization: "Bearer s3cret" }), o)).status).toBe(200)
		expect((await call(new Request("https://edge.test/mcp", { method: "POST", body: "{}" }), o)).status).toBe(401)
		expect(
			(await call(new Request("https://edge.test/argus.knowledge.v1.KnowledgeService/ListEntities"), o)).status,
		).toBe(200)
		expect(origin.seen.map((r) => new URL(r.url).pathname)).toEqual([
			"/ingest",
			"/argus.knowledge.v1.KnowledgeService/ListEntities",
		])
	})

	it("tells a call that only reads from one that writes by its name, since both are a POST", async () => {
		const origin = fakeOrigin()
		const o = { ORIGIN: origin.fetcher, EDGE_API_TOKEN: "s3cret" }
		const status = async (path: string, method = "POST") =>
			(await call(new Request(`https://edge.test/${path}`, { method, body: "{}" }), o)).status
		expect(await status("argus.search.v1.SearchService/Search")).toBe(200)
		expect(await status("argus.access.v1.AccessService/Me")).toBe(200)
		expect(await origin.seen[0]?.text()).toBe("{}")
		for (const write of [
			"argus.ingest.v1.IngestService/PutDocument",
			"argus.knowledge.v1.KnowledgeService/AddFact",
			"argus.search.v1.SearchService/Search/",
			"argus.search.v1.SearchService/NoSuchCall",
			"ui/uploads",
			"platform/uploads",
		]) {
			expect(await status(write)).toBe(401)
		}
		expect(await status("argus.search.v1.SearchService/Search", "PUT")).toBe(401)
		expect(origin.seen).toHaveLength(2)
	})

	it("leaves a sign-in of the app to the origin", async () => {
		const origin = fakeOrigin()
		const o = { ORIGIN: origin.fetcher, EDGE_API_TOKEN: "s3cret" }
		const status = async (path: string, headers: Record<string, string>) =>
			(await call(new Request(`https://edge.test${path}`, { method: "POST", body: "{}", headers }), o)).status
		const cookie = "theme=dark; argus_session=abc"
		for (const path of ["/ingest", "/mcp", "/argus.access.v1.AccessService/CreateTeam", "/sign-out"]) {
			expect(await status(path, { authorization: "Bearer argus_1_s" })).toBe(200)
			expect(await status(path, { authorization: "Bearer aa.bb.cc" })).toBe(200)
			expect(await status(path, { cookie, origin: "https://edge.test" })).toBe(200)
			expect(await status(path, { cookie, origin: "https://evil.test" })).toBe(401)
			expect(await status(path, { cookie })).toBe(401)
			expect(await status(path, { cookie: "argus_session=", origin: "https://edge.test" })).toBe(401)
			expect(await status(path, { cookie, origin: "https://edge.test", authorization: "Bearer no" })).toBe(401)
		}
		expect(origin.seen).toHaveLength(12)
	})

	it("opens the stand-in for the sign-in page in env local only", async () => {
		const origin = fakeOrigin()
		const page = () => new Request("https://edge.test/stub-idp/oauth2/authorize", { method: "POST", body: "email=a" })
		expect((await call(page(), { ORIGIN: origin.fetcher, EDGE_API_TOKEN: "s3cret" })).status).toBe(200)
		expect((await call(page(), { ORIGIN: origin.fetcher, EDGE_API_TOKEN: "s3cret", EDGE_ENV: "dev" })).status).not.toBe(
			200,
		)
	})

	it("tells the origin which caller showed the API token, whatever the caller says", async () => {
		const origin = fakeOrigin()
		const o = { ORIGIN: origin.fetcher, EDGE_API_TOKEN: "s3cret", ORIGIN_SHARED_SECRET: "edge-secret" }
		for (const authorization of ["Bearer s3cret", "Bearer nope", ""]) {
			const headers = { "x-argus-edge-caller": "machine", ...(authorization ? { authorization } : {}) }
			await call(new Request("https://edge.test/argus.alerts.v1.AlertsService/ListAlerts", { headers }), o)
		}
		expect(origin.seen.map((r) => r.headers.get("x-argus-edge-caller"))).toEqual(["machine", null, null])
	})
})

describe("files", () => {
	it("gives a page and its files the security headers of the app", async () => {
		const get = async (path: string, more: Partial<Env> = {}, headers: Record<string, string> = {}) => {
			const res = await call(new Request(`https://edge.test${path}`, { headers }), { ASSETS: files, ...more })
			return { status: res.status, headers: res.headers, policy: res.headers.get("content-security-policy") }
		}
		const known = { "if-none-match": '"x"' }
		for (const got of [await get("/"), await get("/app/js/ui.js"), await get("/", {}, known)]) {
			expect(got.policy).toBe("base-uri 'self'; frame-ancestors 'self'; object-src 'none'; script-src 'self'")
			expect(got.headers.get("x-content-type-options")).toBe("nosniff")
			expect(got.headers.get("referrer-policy")).toBe("same-origin")
		}
		expect((await get("/", {}, known)).status).toBe(304)
		expect((await get("/")).headers.get("document-policy")).toBe("js-profiling")
		expect((await get("/app/js/ui.js")).headers.get("document-policy")).toBeNull()
		const watched = await get("/", { PAGE_SCRIPTS: "https://scripts.test 'sha256-x'" })
		expect(watched.policy).toContain("; script-src 'self' https://scripts.test 'sha256-x'; worker-src 'self' blob:")
	})

	it("finds what a page runs beside the files of the app", async () => {
		const own = '<script type="module" src="/app/js/main.js"></script>'
		expect(await scriptSources(own)).toBe("")
		const added = '<script src="https://scripts.test/a/b.js" crossorigin></script><script>alert(1)</script>'
		expect(await scriptSources(own + added)).toBe(
			"https://scripts.test 'sha256-bhHHL3z2vDgxUt0W3dWQOrprscmda2Y5pLsLg4GF+pI='",
		)
	})
})

describe("proxying", () => {
	it("asks the origin what a path allows (OPTIONS), and never reads the question twice", async () => {
		const origin = fakeOrigin(() => new Response(null, { status: 405, headers: { allow: "POST" } }))
		for (const path of ["/", "/argus.access.v1.AccessService/Me"]) {
			const question = new Request(`https://edge.test${path}`, { method: "OPTIONS", body: "{}" })
			const res = await call(question, { ORIGIN: origin.fetcher, ASSETS: files, EDGE_API_TOKEN: "s3cret" })
			expect(res.status).toBe(405)
			expect(res.headers.get("allow")).toBe("POST")
		}
		expect(origin.seen).toHaveLength(2)
	})

	it("adds request id, trace, Datadog and edge-auth headers, and passes Access and auth through", async () => {
		const origin = fakeOrigin(() => new Response('{"ok":true}', { headers: { "content-type": "application/json" } }))
		const res = await call(
			new Request("https://edge.test/ui/team/export/glossary?q=apple", {
				headers: {
					"x-request-id": "req-123",
					traceparent: `00-${TRACE}-${SPAN}-01`,
					"cf-access-jwt-assertion": "jwt.value.here",
					authorization: "Bearer origin-token",
					"x-argus-edge-auth": "spoofed",
					connection: "keep-alive",
					"cf-connecting-ip": "198.51.100.4",
				},
			}),
			{ ORIGIN: origin.fetcher, ORIGIN_SHARED_SECRET: "edge-secret", ORIGIN_URL: "http://127.0.0.1:8000" },
		)
		expect(res.status).toBe(200)
		expect(res.headers.get("x-request-id")).toBe("req-123")
		expect(res.headers.get("x-trace-id")).toBe(TRACE)
		const sent = origin.seen[0]
		expect(sent).toBeDefined()
		if (!sent) return
		expect(sent.url).toBe("http://127.0.0.1:8000/ui/team/export/glossary?q=apple")
		expect(sent.headers.get("x-argus-edge-auth")).toBe("edge-secret")
		expect(sent.headers.get("x-request-id")).toBe("req-123")
		expect(sent.headers.get("traceparent")).toBe(`00-${TRACE}-${SPAN}-01`)
		expect(sent.headers.get("x-datadog-trace-id")).toBe(BigInt(`0x${TRACE.slice(16)}`).toString())
		expect(sent.headers.get("x-datadog-parent-id")).toBe(BigInt(`0x${SPAN}`).toString())
		expect(sent.headers.get("x-datadog-tags")).toBe(`_dd.p.tid=${TRACE.slice(0, 16)}`)
		expect(sent.headers.get("x-datadog-sampling-priority")).toBe("1")
		expect(sent.headers.get("cf-access-jwt-assertion")).toBe("jwt.value.here")
		expect(sent.headers.get("authorization")).toBe("Bearer origin-token")
		expect(sent.headers.get("x-forwarded-for")).toBe("198.51.100.4")
		expect(sent.headers.get("connection")).toBeNull()
	})

	it("starts a trace and a request id when the caller sent none", async () => {
		const origin = fakeOrigin()
		await call(new Request("https://edge.test/ui/x"), { ORIGIN: origin.fetcher })
		const sent = origin.seen[0]
		expect(sent?.headers.get("traceparent")).toMatch(/^00-[0-9a-f]{32}-[0-9a-f]{16}-01$/)
		expect(sent?.headers.get("x-request-id")).toMatch(/^[0-9a-f-]{36}$/)
		expect(sent?.headers.get("x-argus-edge-auth")).toBeNull()
	})

	it("uses fetch to ORIGIN_URL when there is no ORIGIN binding, and maps a dead origin to 502", async () => {
		const spy = vi.spyOn(globalThis, "fetch").mockResolvedValueOnce(new Response("from origin"))
		const res = await call(new Request("https://edge.test/ui/x"), { ORIGIN: undefined })
		expect(await res.text()).toBe("from origin")
		expect(String(spy.mock.calls[0]?.[0])).toBe("http://127.0.0.1:8000/ui/x")
		spy.mockRejectedValueOnce(new TypeError("connect ECONNREFUSED"))
		expect((await call(new Request("https://edge.test/ui/y"), { ORIGIN: undefined })).status).toBe(502)
	})

	it("passes /mcp through unchanged, streaming the response", async () => {
		const origin = fakeOrigin(async (req) => {
			const body = await req.text()
			const stream = new ReadableStream<Uint8Array>({
				start(controller) {
					const enc = new TextEncoder()
					controller.enqueue(enc.encode(`event: message\ndata: ${body}\n\n`))
					controller.enqueue(enc.encode("event: message\ndata: done\n\n"))
					controller.close()
				},
			})
			return new Response(stream, { headers: { "content-type": "text/event-stream", "mcp-session-id": "abc" } })
		})
		const rpc = '{"jsonrpc":"2.0","id":1,"method":"tools/list"}'
		const res = await call(
			new Request("https://edge.test/mcp", {
				method: "POST",
				body: rpc,
				headers: { "content-type": "application/json", accept: "application/json, text/event-stream" },
			}),
			{ ORIGIN: origin.fetcher },
		)
		expect(res.headers.get("content-type")).toBe("text/event-stream")
		expect(res.headers.get("mcp-session-id")).toBe("abc")
		expect(await res.text()).toBe(`event: message\ndata: ${rpc}\n\nevent: message\ndata: done\n\n`)
		expect(origin.seen[0]?.headers.get("accept")).toBe("application/json, text/event-stream")
	})

	it("asks the origin for every read, also one about the past", async () => {
		let n = 0
		const origin = fakeOrigin(() => new Response(String(++n), { headers: { "cache-control": "no-store" } }))
		const past = "https://edge.test/temporal/export?tx_at=2025-03-01T00:00:00Z"
		for (const namespace of ["calls", "calls", "contracts"]) {
			const res = await call(new Request(past, { headers: { "x-argus-namespace": namespace } }), {
				ORIGIN: origin.fetcher,
			})
			expect(await res.text()).toBe(String(n))
			expect(res.headers.get("cache-control")).toBe("no-store")
		}
		expect(n).toBe(3)
	})
})

describe("rate limit", () => {
	it("falls back to an in-memory per-IP window without the RL binding", async () => {
		const o = { ORIGIN: fakeOrigin().fetcher, RATE_LIMIT_PER_MINUTE: "2" }
		const req = () => new Request("https://edge.test/ui/x", { headers: { "cf-connecting-ip": "192.0.2.9" } })
		expect((await call(req(), o)).status).toBe(200)
		expect((await call(req(), o)).status).toBe(200)
		const third = await call(req(), o)
		expect(third.status).toBe(429)
		expect(third.headers.get("retry-after")).toBe("60")
		const other = new Request("https://edge.test/ui/x", { headers: { "cf-connecting-ip": "192.0.2.10" } })
		expect((await call(other, o)).status).toBe(200)
	})

	it("uses the RL binding when bound, and fails open when it throws", async () => {
		const refuse = { limit: async () => ({ success: false }) } as unknown as RateLimit
		expect(
			(await call(new Request("https://edge.test/ui/x"), { ORIGIN: fakeOrigin().fetcher, RL: refuse })).status,
		).toBe(429)
		const broken = {
			limit: async () => {
				throw new Error("down")
			},
		} as unknown as RateLimit
		expect(
			(await call(new Request("https://edge.test/ui/x"), { ORIGIN: fakeOrigin().fetcher, RL: broken })).status,
		).toBe(200)
	})
})
