import { bearerToken, safeEqual } from "../auth.ts";
import { type Env, intVar } from "../env.ts";
import { EdgeError } from "../errors.ts";
import { errorFields, type Logger } from "../log.ts";
import { type TraceContext, traceHeaders } from "../trace.ts";
import { IMMUTABLE_CACHE_CONTROL, isCacheableResponse, pastReadCacheKey, sha256Hex } from "./cache.ts";

/** Hop-by-hop headers (RFC 9110 section 7.6.1) never forwarded. */
const HOP_BY_HOP = ["connection", "keep-alive", "proxy-connection", "transfer-encoding", "te", "trailer", "upgrade"];
export const EDGE_AUTH_HEADER = "x-argus-edge-auth";
/** Tells the app that the caller is a machine: `machine` when the request carries EDGE_API_TOKEN, else absent. */
export const EDGE_CALLER_HEADER = "x-argus-edge-caller";

export interface ProxyContext {
	requestId: string;
	trace: TraceContext;
	log: Logger;
	waitUntil(promise: Promise<unknown>): void;
}

/** The origin URL of a request: ORIGIN_URL's base path joined with the request path, query kept. */
export function originTarget(requestUrl: URL, originUrl: string): URL {
	const base = new URL(originUrl);
	const prefix = base.pathname.replace(/\/+$/, "");
	const target = new URL(base.origin);
	target.pathname = `${prefix}${requestUrl.pathname}`;
	target.search = requestUrl.search;
	return target;
}

/** The headers sent to the origin: the caller's minus hop-by-hop, plus request id, trace, edge signature. */
export function originHeaders(request: Request, env: Env, pc: Pick<ProxyContext, "requestId" | "trace">): Headers {
	const headers = new Headers(request.headers);
	for (const h of HOP_BY_HOP) headers.delete(h);
	headers.delete(EDGE_AUTH_HEADER);
	headers.delete(EDGE_CALLER_HEADER);
	headers.delete("host");
	if (env.ORIGIN_SHARED_SECRET) headers.set(EDGE_AUTH_HEADER, env.ORIGIN_SHARED_SECRET);
	headers.set("x-request-id", pc.requestId);
	for (const [k, v] of Object.entries(traceHeaders(pc.trace))) headers.set(k, v);
	const url = new URL(request.url);
	headers.set("x-forwarded-host", url.host);
	headers.set("x-forwarded-proto", url.protocol.replace(":", ""));
	const ip = request.headers.get("cf-connecting-ip");
	if (ip) headers.set("x-forwarded-for", ip);
	return headers;
}

/** One origin request, through the ORIGIN binding when bound, else a plain fetch to ORIGIN_URL. */
async function sendToOrigin(request: Request, env: Env, pc: ProxyContext): Promise<Response> {
	if (!env.ORIGIN_URL) throw new EdgeError(503, "misconfigured", "ORIGIN_URL is not set");
	return sendTo(request, env, pc, env.ORIGIN_URL, env.ORIGIN);
}

/** One upstream request to baseUrl (through binding when given), with the origin headers. */
export async function sendTo(
	request: Request,
	env: Env,
	pc: ProxyContext,
	baseUrl: string,
	binding: Fetcher | undefined,
): Promise<Response> {
	const target = originTarget(new URL(request.url), baseUrl);
	const hasBody = request.method !== "GET" && request.method !== "HEAD";
	const headers = originHeaders(request, env, pc);
	const token = bearerToken(request);
	if (token !== null && env.EDGE_API_TOKEN && (await safeEqual(token, env.EDGE_API_TOKEN))) {
		headers.set(EDGE_CALLER_HEADER, "machine");
	}
	const init: RequestInit = {
		method: request.method,
		headers,
		redirect: "manual",
		...(hasBody ? { body: request.body } : {}),
	};
	try {
		return binding !== undefined ? await binding.fetch(target.toString(), init) : await fetch(target.toString(), init);
	} catch (error) {
		pc.log.error("origin.unreachable", errorFields(error));
		throw new EdgeError(502, "origin_unreachable", "the origin did not answer");
	}
}

export function withEdgeHeaders(response: Response, pc: ProxyContext, cache?: "HIT" | "MISS"): Response {
	const out = new Response(response.body, response);
	out.headers.set("x-request-id", pc.requestId);
	out.headers.set("x-trace-id", pc.trace.traceId);
	if (cache) out.headers.set("x-edge-cache", cache);
	return out;
}

/** Proxies a request unchanged (streaming both ways): /mcp and writes. */
export async function passThrough(request: Request, env: Env, pc: ProxyContext): Promise<Response> {
	return withEdgeHeaders(await sendToOrigin(request, env, pc), pc);
}

/** Proxies a read, serving and filling the edge cache when it is an immutable past read. */
export async function proxyRead(request: Request, env: Env, pc: ProxyContext, cache: Cache | null): Promise<Response> {
	const auth = request.headers.get("authorization");
	const key =
		cache === null
			? null
			: pastReadCacheKey(
					request.method,
					new URL(request.url),
					Date.now(),
					intVar(env.PAST_READ_MARGIN_SECONDS, 60, 0),
					auth ? await sha256Hex(auth) : null,
					request.headers.has("range"),
				);
	if (key === null || cache === null) return passThrough(request, env, pc);
	const hit = await cache.match(key);
	if (hit) return withEdgeHeaders(hit, pc, "HIT");
	const response = await sendToOrigin(request, env, pc);
	if (!isCacheableResponse(response)) return withEdgeHeaders(response, pc, "MISS");
	const stored = new Response(response.body, response);
	stored.headers.set("cache-control", IMMUTABLE_CACHE_CONTROL);
	pc.waitUntil(cache.put(key, stored.clone()));
	return withEdgeHeaders(stored, pc, "MISS");
}
