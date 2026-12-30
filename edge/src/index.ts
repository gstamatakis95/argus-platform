import { carriesSignIn, requireApiToken, requireInternal } from "./auth.ts"
import { boolVar, type Env, isLocal } from "./env.ts"
import { EdgeError, toEdgeError } from "./errors.ts"
import { passThrough } from "./gateway/proxy.ts"
import { clientIp, isReadMethod, jsonResponse, readJsonBody } from "./http.ts"
import { enforceRateLimit } from "./limits.ts"
import { createLogger, errorFields } from "./log.ts"
import { type Caller, personMayWrite, requireLogin } from "./login.ts"
import { countRateLimited, gaugeOrigin, gaugeTapAge } from "./metrics.ts"
import { requestIdOf, startOrContinueTrace } from "./trace.ts"

export { PageDebouncer } from "./tap/page.ts"
export { WikiTap } from "./tap/tap.ts"

/**
 * The edge Worker. Routes, in order (static files under ./public are served by the assets layer before this runs):
 *
 *   GET  /healthz                         edge liveness, no origin call
 *   GET  /internal/tap/status             tap state                         shared secret or API token
 *   GET  /internal/tap/pages              tracked set                       shared secret or API token
 *   PUT  /internal/tap/pages              replace tracked set (JSON list)   shared secret or API token
 *   POST /internal/tap/start|stop         run or stop the tap               shared secret or API token
 *   *    /mcp, /mcp/*                     pass-through to origin, streaming API token, or a sign-in of the app
 *   GET  everything else                  proxied                           none at the edge
 *   *    everything else (writes)         proxied                           API token, a sign-in of the app, or a person
 *                                                                           from the app's pages
 *
 * Outside env local everything but /healthz also needs a valid Cloudflare Access login (login.ts).
 */

const TAP_NAME = "tap"

function tapStub(env: Env): DurableObjectStub<import("./tap/tap.ts").WikiTap> {
	return env.TAP.get(env.TAP.idFromName(TAP_NAME))
}

function methodNotAllowed(allow: string): EdgeError {
	return new EdgeError(405, "method_not_allowed", `use ${allow}`, { allow })
}

async function internal(request: Request, env: Env, path: string): Promise<Response> {
	if (path.startsWith("/internal/tap/")) {
		await requireInternal(request, env, true)
		const tap = tapStub(env)
		const route = path.slice("/internal/tap/".length)
		if (route === "status") {
			if (request.method !== "GET") throw methodNotAllowed("GET")
			return jsonResponse(await tap.status())
		}
		if (route === "pages") {
			if (request.method === "GET") return jsonResponse({ pages: await tap.pages() })
			if (request.method !== "PUT") throw methodNotAllowed("GET, PUT")
			const result = await tap.setPages(await readJsonBody(request))
			if (!result.ok) throw new EdgeError(400, "bad_request", result.error)
			return jsonResponse(result)
		}
		if (route === "start" || route === "stop") {
			if (request.method !== "POST") throw methodNotAllowed("POST")
			return jsonResponse(route === "start" ? await tap.start() : await tap.stop())
		}
	}
	throw new EdgeError(404, "not_found", "no such route")
}

/** The kind of route a request is for, as metrics name it: a closed set, never the path. */
function routeKind(request: Request, path: string): string {
	if (path === "/mcp" || path.startsWith("/mcp/")) return "mcp"
	return isReadMethod(request.method) ? "proxy" : "write"
}

/** Whether a write goes on to the origin without the API token. Locally the stand-in for the sign-in page is open. */
function mayWrite(caller: Caller, request: Request, env: Env, path: string): boolean {
	if (isLocal(env) && path.startsWith("/stub-idp/")) return true
	return carriesSignIn(request) || personMayWrite(caller, request)
}

/**
 * A file of the workbench UI, or null when there is none at this path and the request belongs to the origin. A page
 * may be profiled: without the header the browser refuses Datadog's profiler (internal/datadog/rum).
 */
async function staticPage(request: Request, env: Env): Promise<Response | null> {
	if (!env.ASSETS || !isReadMethod(request.method)) return null
	const response = await env.ASSETS.fetch(request)
	if (response.status === 404) return null
	if (!response.headers.get("content-type")?.startsWith("text/html")) return response
	const page = new Response(response.body, response)
	page.headers.set("document-policy", "js-profiling")
	return page
}

export async function handle(request: Request, env: Env, ctx: ExecutionContext): Promise<Response> {
	const started = Date.now()
	const url = new URL(request.url)
	const path = url.pathname
	const requestId = requestIdOf(request.headers)
	const trace = startOrContinueTrace(request.headers)
	const log = createLogger({ request_id: requestId, trace_id: trace.traceId, env: env.EDGE_ENV ?? "local" })
	let response: Response
	let route = "proxy"
	try {
		if (path === "/healthz") {
			route = "healthz"
			response = jsonResponse({ status: "ok", service: "argus-edge", env: env.EDGE_ENV ?? "local" })
		} else if (path.startsWith("/internal/")) {
			route = "internal"
			await requireLogin(request, env)
			response = await internal(request, env, path)
		} else {
			const caller = await requireLogin(request, env)
			const page = await staticPage(request, env)
			if (page !== null) return page
			try {
				await enforceRateLimit(env, clientIp(request), log)
			} catch (error) {
				const sent = countRateLimited(env, routeKind(request, path), log)
				if (sent !== null) ctx.waitUntil(sent)
				throw error
			}
			const pc = { requestId, trace, log }
			if (path === "/mcp" || path.startsWith("/mcp/")) {
				route = "mcp"
				if (!carriesSignIn(request)) await requireApiToken(request, env)
				response = await passThrough(request, env, pc)
			} else if (isReadMethod(request.method)) {
				response = await passThrough(request, env, pc)
			} else {
				route = "write"
				if (!mayWrite(caller, request, env, path)) await requireApiToken(request, env)
				response = await passThrough(request, env, pc)
			}
		}
	} catch (error) {
		const e = toEdgeError(error)
		if (e.status >= 500 && !(error instanceof EdgeError)) log.error("request.failed", errorFields(error))
		response = e.toResponse({ "x-request-id": requestId })
	}
	log.info("request", {
		method: request.method,
		path,
		route,
		status: response.status,
		duration_ms: Date.now() - started,
	})
	return response
}

export default {
	fetch: handle,

	/** Cron: make sure the tap's alarm chain is alive, and report how fresh the stream is and whether the origin answers. */
	async scheduled(_controller: ScheduledController, env: Env, ctx: ExecutionContext): Promise<void> {
		const tap = tapStub(env)
		ctx.waitUntil(tap.ensureRunning())
		if (env.DD_API_KEY) {
			const log = createLogger({ component: "metrics" })
			ctx.waitUntil(gaugeOrigin(env, log))
			ctx.waitUntil(tap.status().then((s) => gaugeTapAge(env, s.running ? s.seconds_since_last_event : null, log)))
		}
		if (!isLocal(env) && boolVar(env.TAP_AUTOSTART, true) && !env.WIKI_CONTACT) {
			createLogger({ component: "tap" }).error("tap.misconfigured", { missing: "WIKI_CONTACT" })
		}
	},
} satisfies ExportedHandler<Env>
