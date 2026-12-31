import { createExecutionContext, waitOnExecutionContext } from "cloudflare:test"
import { env } from "cloudflare:workers"
import { afterEach, beforeAll, beforeEach, describe, expect, it, vi } from "vitest"
import type { Env } from "../src/env.ts"
import { handle } from "../src/index.ts"
import { resetMemoryLimits } from "../src/limits.ts"
import { LOGIN_HEADER, resetLoginKeys } from "../src/login.ts"
import { fakeOrigin } from "./helpers.ts"

const TEAM = "https://team.cloudflareaccess.com"
const AUD = "aud-of-dev"
const RSA = { name: "RSASSA-PKCS1-v1_5", hash: "SHA-256" }
const EDGE = "https://edge.test"

let ours: CryptoKeyPair
let theirs: CryptoKeyPair

async function pair(): Promise<CryptoKeyPair> {
	const options = { ...RSA, modulusLength: 2048, publicExponent: new Uint8Array([1, 0, 1]) }
	return (await crypto.subtle.generateKey(options, true, ["sign", "verify"])) as CryptoKeyPair
}

function base64url(bytes: Uint8Array): string {
	return btoa(String.fromCharCode(...bytes))
		.replace(/\+/g, "-")
		.replace(/\//g, "_")
		.replace(/=+$/, "")
}

async function token(claims: Record<string, unknown> = {}, key = ours, header: Record<string, unknown> = {}) {
	const now = Math.floor(Date.now() / 1000)
	const part = (v: unknown) => base64url(new TextEncoder().encode(JSON.stringify(v)))
	const signed = `${part({ alg: "RS256", kid: "k1", ...header })}.${part({
		iss: TEAM,
		aud: [AUD],
		exp: now + 600,
		nbf: now - 5,
		email: "someone@example.org",
		...claims,
	})}`
	const signature = await crypto.subtle.sign(RSA.name, key.privateKey, new TextEncoder().encode(signed))
	return `${signed}.${base64url(new Uint8Array(signature))}`
}

async function call(path: string, init: RequestInit = {}, overrides: Partial<Env> = {}) {
	const origin = fakeOrigin()
	const ctx = createExecutionContext()
	const dev = {
		...env,
		RL: undefined,
		EDGE_ENV: "dev",
		EDGE_API_TOKEN: "api",
		ORIGIN_SHARED_SECRET: "edge-secret",
		ACCESS_TEAM_DOMAIN: TEAM,
		ACCESS_AUD: AUD,
		ORIGIN: origin.fetcher,
		...overrides,
	} as Env
	const response = await handle(new Request(`${EDGE}${path}`, init), dev, ctx)
	await waitOnExecutionContext(ctx)
	return { status: response.status, reached: origin.seen.length }
}

beforeAll(async () => {
	ours = await pair()
	theirs = await pair()
})
beforeEach(() => {
	resetMemoryLimits()
	resetLoginKeys()
	vi.spyOn(globalThis, "fetch").mockImplementation(async (input) => {
		expect(String(input)).toBe(`${TEAM}/cdn-cgi/access/certs`)
		const jwk = (await crypto.subtle.exportKey("jwk", ours.publicKey)) as JsonWebKey
		return Response.json({ keys: [{ ...jwk, kid: "k1" }] })
	})
})
afterEach(() => vi.restoreAllMocks())

describe("login", () => {
	const paths = [
		"/argus.knowledge.v1.KnowledgeService/ListEntities",
		"/health",
		"/mcp",
		"/sign-in",
		"/internal/tap/status",
	]

	it("refuses a stranger on every route but /healthz", async () => {
		for (const path of paths) expect(await call(path)).toEqual({ status: 401, reached: 0 })
		expect((await call("/healthz")).status).toBe(200)
	})

	it("lets a page be profiled, and nothing else", async () => {
		const ASSETS = {
			fetch: async (r: Request) =>
				new Response("x", {
					headers: { "content-type": r.url.endsWith(".css") ? "text/css" : "text/html; charset=utf-8" },
				}),
		} as unknown as Fetcher
		const dev = { ...env, EDGE_ENV: "dev", ACCESS_TEAM_DOMAIN: TEAM, ACCESS_AUD: AUD, ASSETS } as Env
		const headers = { [LOGIN_HEADER]: await token() }
		const policy = async (path: string) => {
			const page = await handle(new Request(`${EDGE}${path}`, { headers }), dev, createExecutionContext())
			return page.headers.get("document-policy")
		}
		expect(await policy("/")).toBe("js-profiling")
		expect(await policy("/app/app.css")).toBeNull()
	})

	it("covers the pages of the workbench too", async () => {
		const ASSETS = {
			fetch: async (r: Request) => new Response("page", { status: new URL(r.url).pathname === "/" ? 200 : 404 }),
		} as unknown as Fetcher
		const headers = { [LOGIN_HEADER]: await token() }
		expect(await call("/", {}, { ASSETS })).toEqual({ status: 401, reached: 0 })
		expect(await call("/", { headers }, { ASSETS })).toEqual({ status: 200, reached: 0 })
		expect(await call("/argus.knowledge.v1.KnowledgeService/ListEntities", { headers }, { ASSETS })).toEqual({
			status: 200,
			reached: 1,
		})
	})

	it("refuses a machine's write while EDGE_API_TOKEN is empty", async () => {
		const headers = { [LOGIN_HEADER]: await token({ email: undefined }) }
		const init = { method: "POST", body: "{}", headers }
		expect(await call("/ingest", init, { EDGE_API_TOKEN: "" })).toEqual({ status: 503, reached: 0 })
	})

	it("refuses a token whose parts are not objects", async () => {
		for (const bad of ["bnVsbA.bnVsbA.AA", "e30.e30.e30", "x.y.z", "a.b"]) {
			expect(await call("/health", { headers: { [LOGIN_HEADER]: bad } })).toEqual({ status: 401, reached: 0 })
		}
	})

	it("is closed while it is not configured, whatever the caller sends", async () => {
		const headers = { [LOGIN_HEADER]: await token(), authorization: "Bearer api" }
		for (const missing of [{ ACCESS_AUD: "" }, { ACCESS_TEAM_DOMAIN: "" }]) {
			for (const path of paths) expect(await call(path, { headers }, missing)).toEqual({ status: 503, reached: 0 })
		}
	})

	it("lets a signed-in person read, and write from the app's own pages only", async () => {
		const login = { [LOGIN_HEADER]: await token() }
		expect(await call("/argus.knowledge.v1.KnowledgeService/ListEntities", { headers: login })).toEqual({
			status: 200,
			reached: 1,
		})
		const write = (extra: Record<string, string>) =>
			call("/ingest", { method: "POST", body: "{}", headers: { ...login, ...extra } })
		expect((await write({ origin: EDGE })).status).toBe(200)
		expect(await write({ origin: "https://evil.test" })).toEqual({ status: 401, reached: 0 })
		expect((await write({})).status).toBe(401)
		expect((await write({ authorization: "Bearer api" })).status).toBe(200)
	})

	it("lets a machine read, and write only with the API token", async () => {
		const login = { [LOGIN_HEADER]: await token({ email: undefined, common_name: "id.access" }), origin: EDGE }
		expect((await call("/health", { headers: login })).status).toBe(200)
		const search = "/argus.search.v1.SearchService/Search"
		expect(await call(search, { method: "POST", body: "{}", headers: login })).toEqual({ status: 200, reached: 1 })
		expect((await call("/ingest", { method: "POST", body: "{}", headers: login })).status).toBe(401)
		const both = { ...login, authorization: "Bearer api" }
		expect((await call("/ingest", { method: "POST", body: "{}", headers: both })).status).toBe(200)
	})

	it("refuses tokens that are not ours, not for this app, expired or not signed", async () => {
		const now = Math.floor(Date.now() / 1000)
		const good = await token()
		const bad = [
			await token({}, theirs),
			await token({ aud: ["another"] }),
			await token({ iss: "https://other.cloudflareaccess.com" }),
			await token({ exp: now - 120 }),
			await token({ exp: undefined }),
			await token({ nbf: now + 600 }),
			await token({}, ours, { alg: "none" }),
			await token({}, ours, { kid: "k2" }),
			`${good.split(".").slice(0, 2).join(".")}.`,
			"not-a-token",
			"%.%.%",
		]
		for (const t of bad) {
			expect(
				await call("/argus.knowledge.v1.KnowledgeService/ListEntities", { headers: { [LOGIN_HEADER]: t } }),
			).toEqual({ status: 401, reached: 0 })
		}
	})

	it("answers 503 when the keys cannot be read, and fetches them once for many requests", async () => {
		const headers = { [LOGIN_HEADER]: await token() }
		await call("/argus.knowledge.v1.KnowledgeService/ListEntities", { headers })
		await call("/argus.knowledge.v1.KnowledgeService/ListEntities", { headers })
		expect(globalThis.fetch).toHaveBeenCalledTimes(1)
		resetLoginKeys()
		vi.mocked(globalThis.fetch).mockResolvedValue(new Response("no", { status: 500 }))
		expect((await call("/argus.knowledge.v1.KnowledgeService/ListEntities", { headers })).status).toBe(503)
	})
})
