import { requireApiToken, requireInternal } from "./auth.ts";
import { type Env, isLocal } from "./env.ts";
import { EdgeError, toEdgeError } from "./errors.ts";
import { passThrough, proxyRead } from "./gateway/proxy.ts";
import { clientIp, isReadMethod, jsonResponse, readJsonBody } from "./http.ts";
import { enforceRateLimit } from "./limits.ts";
import { createLogger, errorFields } from "./log.ts";
import { requestIdOf, startOrContinueTrace } from "./trace.ts";

export { QueueBuffer } from "./queue/buffer.ts";
export { PageDebouncer } from "./tap/page.ts";
export { WikiTap } from "./tap/tap.ts";

/**
 * The edge Worker. Routes, in order (static files under ./public are served by the assets layer before this runs):
 *
 *   GET  /healthz                         edge liveness, no origin call
 *   GET  /internal/tap/status             tap state                         shared secret or API token
 *   GET  /internal/tap/pages              tracked set                       shared secret or API token
 *   PUT  /internal/tap/pages              replace tracked set (JSON list)   shared secret or API token
 *   POST /internal/tap/start|stop         run or stop the tap               shared secret or API token
 *   POST /internal/queue/messages/pull    local queue (env local)           shared secret
 *   POST /internal/queue/messages/ack     local queue (env local)           shared secret
 *   *    /mcp, /mcp/*                     pass-through to origin, streaming API token
 *   GET  everything else                  proxied; immutable past reads cached
 *   *    everything else (writes)         proxied                           API token
 */

const TAP_NAME = "tap";
const BUFFER_NAME = "changes";

export function tapStub(env: Env): DurableObjectStub<import("./tap/tap.ts").WikiTap> {
	return env.TAP.get(env.TAP.idFromName(TAP_NAME));
}

export function bufferStub(env: Env): DurableObjectStub<import("./queue/buffer.ts").QueueBuffer> | null {
	return env.BUFFER === undefined ? null : env.BUFFER.get(env.BUFFER.idFromName(BUFFER_NAME));
}

function methodNotAllowed(allow: string): EdgeError {
	return new EdgeError(405, "method_not_allowed", `use ${allow}`, { allow });
}

async function internal(request: Request, env: Env, path: string): Promise<Response> {
	if (path.startsWith("/internal/queue/")) {
		await requireInternal(request, env);
		const buffer = bufferStub(env);
		if (buffer === null) throw new EdgeError(404, "not_found", "no local queue here; use the Cloudflare Queues API");
		if (request.method !== "POST") throw methodNotAllowed("POST");
		const body = (await readJsonBody(request)) ?? {};
		let result: { success: boolean };
		if (path === "/internal/queue/messages/pull") result = await buffer.pull(body);
		else if (path === "/internal/queue/messages/ack") result = await buffer.ack(body);
		else throw new EdgeError(404, "not_found", "no such route");
		return jsonResponse(result, result.success ? 200 : 400);
	}
	if (path.startsWith("/internal/tap/")) {
		await requireInternal(request, env, true);
		const tap = tapStub(env);
		const route = path.slice("/internal/tap/".length);
		if (route === "status") {
			if (request.method !== "GET") throw methodNotAllowed("GET");
			return jsonResponse(await tap.status());
		}
		if (route === "pages") {
			if (request.method === "GET") return jsonResponse({ pages: await tap.pages() });
			if (request.method !== "PUT") throw methodNotAllowed("GET, PUT");
			const result = await tap.setPages(await readJsonBody(request));
			if (!result.ok) throw new EdgeError(400, "bad_request", result.error);
			return jsonResponse(result);
		}
		if (route === "start" || route === "stop") {
			if (request.method !== "POST") throw methodNotAllowed("POST");
			return jsonResponse(route === "start" ? await tap.start() : await tap.stop());
		}
	}
	throw new EdgeError(404, "not_found", "no such route");
}

export async function handle(request: Request, env: Env, ctx: ExecutionContext): Promise<Response> {
	const started = Date.now();
	const url = new URL(request.url);
	const path = url.pathname;
	const requestId = requestIdOf(request.headers);
	const trace = startOrContinueTrace(request.headers);
	const log = createLogger({ request_id: requestId, trace_id: trace.traceId, env: env.EDGE_ENV ?? "local" });
	let response: Response;
	let route = "proxy";
	try {
		if (path === "/healthz") {
			route = "healthz";
			response = jsonResponse({ status: "ok", service: "argus-edge", env: env.EDGE_ENV ?? "local" });
		} else if (path.startsWith("/internal/")) {
			route = "internal";
			response = await internal(request, env, path);
		} else {
			await enforceRateLimit(env, clientIp(request), log);
			const pc = { requestId, trace, log, waitUntil: (p: Promise<unknown>) => ctx.waitUntil(p) };
			if (path === "/mcp" || path.startsWith("/mcp/")) {
				route = "mcp";
				await requireApiToken(request, env);
				response = await passThrough(request, env, pc);
			} else if (isReadMethod(request.method)) {
				response = await proxyRead(request, env, pc, typeof caches === "undefined" ? null : caches.default);
			} else {
				route = "write";
				await requireApiToken(request, env);
				response = await passThrough(request, env, pc);
			}
		}
	} catch (error) {
		const e = toEdgeError(error);
		if (e.status >= 500 && !(error instanceof EdgeError)) log.error("request.failed", errorFields(error));
		response = e.toResponse({ "x-request-id": requestId });
	}
	log.info("request", {
		method: request.method,
		path,
		route,
		status: response.status,
		duration_ms: Date.now() - started,
		cache: response.headers.get("x-edge-cache"),
	});
	return response;
}

export default {
	fetch: handle,

	/** env local only: the push consumer of CHANGES, which keeps every message in the QueueBuffer. */
	async queue(batch: MessageBatch<string>, env: Env): Promise<void> {
		const buffer = bufferStub(env);
		if (buffer === null) {
			createLogger({ component: "queue" }).error("queue.no_buffer", { messages: batch.messages.length });
			batch.retryAll();
			return;
		}
		await buffer.enqueue(
			batch.messages.map((m) => ({
				id: m.id,
				body: typeof m.body === "string" ? m.body : JSON.stringify(m.body),
				timestamp_ms: m.timestamp.getTime(),
			})),
		);
		batch.ackAll();
	},

	/** Cron: make sure the tap's alarm chain is alive. */
	async scheduled(_controller: ScheduledController, env: Env, ctx: ExecutionContext): Promise<void> {
		ctx.waitUntil(tapStub(env).ensureRunning());
		if (!isLocal(env) && !env.WIKI_CONTACT) {
			createLogger({ component: "tap" }).error("tap.misconfigured", { missing: "WIKI_CONTACT" });
		}
	},
} satisfies ExportedHandler<Env, string>;
