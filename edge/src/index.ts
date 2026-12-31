import { carriesSignIn, requireApiToken } from "./auth.ts"
import { type Env, isLocal } from "./env.ts"
import { EdgeError, toEdgeError } from "./errors.ts"
import { passThrough } from "./gateway/proxy.ts"
import { asksForFile, clientIp, jsonResponse, onlyReads, pageHeaders } from "./http.ts"
import { enforceRateLimit } from "./limits.ts"
import { createLogger, errorFields } from "./log.ts"
import { type Caller, personMayWrite, requireLogin } from "./login.ts"
import { countRateLimited, gaugeOrigin } from "./metrics.ts"
import { requestIdOf, startOrContinueTrace } from "./trace.ts"

/**
 * The edge Worker. Routes, in order (static files under ./public are served by the assets layer before this runs):
 *
 *   GET  /healthz                         edge liveness, no origin call
 *   *    /mcp, /mcp/*                     pass-through to origin, streaming API token, or a sign-in of the app
 *   GET  everything else                  proxied                           none at the edge
 *   POST a call that only reads           proxied                           none at the edge (reads.json names them)
 *   *    everything else (writes)         proxied                           API token, a sign-in of the app, or a person
 *                                                                           from the app's pages
 *
 * Outside env local everything but /healthz also needs a valid Cloudflare Access login (login.ts).
 */

/** The kind of route a request is for, as metrics name it: a closed set, never the path. */
function routeKind(request: Request, path: string): string {
	if (path === "/mcp" || path.startsWith("/mcp/")) return "mcp"
	return onlyReads(request) ? "proxy" : "write"
}

/** Whether a write goes on to the origin without the API token. Locally the stand-in for the sign-in page is open. */
function mayWrite(caller: Caller, request: Request, env: Env, path: string): boolean {
	if (isLocal(env) && path.startsWith("/stub-idp/")) return true
	return carriesSignIn(request) || personMayWrite(caller, request)
}

/**
 * A file of the workbench UI, or null when there is none at this path and the request belongs to the origin. It has the
 * security headers that the app gives the same file, also when the browser has it already (304). A page may be profiled:
 * without the header the browser refuses Datadog's profiler (internal/datadog/rum).
 */
async function staticPage(request: Request, env: Env): Promise<Response | null> {
	if (!env.ASSETS || !asksForFile(request)) return null
	const response = await env.ASSETS.fetch(request)
	if (response.status === 404) return null
	const file = new Response(response.body, response)
	for (const [name, value] of Object.entries(pageHeaders(env.PAGE_SCRIPTS))) file.headers.set(name, value)
	if (file.headers.get("content-type")?.startsWith("text/html")) file.headers.set("document-policy", "js-profiling")
	return file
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
			} else if (onlyReads(request)) {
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

	/** Cron: report whether the origin answers. */
	async scheduled(_controller: ScheduledController, env: Env, ctx: ExecutionContext): Promise<void> {
		ctx.waitUntil(gaugeOrigin(env, createLogger({ component: "metrics" })))
	},
} satisfies ExportedHandler<Env>
