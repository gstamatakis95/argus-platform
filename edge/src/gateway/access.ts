import { type Env, isLocal } from "../env.ts";
import { EdgeError } from "../errors.ts";
import { type ProxyContext, sendTo, withEdgeHeaders } from "./proxy.ts";

/**
 * The access service (argus-access, docs/access.md): its screens under /access/, its Connect/gRPC API under
 * /argus.access.v1.AccessService/, and locally the stub sign-in issuer under /stub-idp/. Passed through unchanged
 * (method, body, query, Authorization) to ACCESS_URL, or the ACCESS binding when bound. No EDGE_API_TOKEN: the
 * access service authenticates people itself from their sign-in token. The stub issuer is reachable only in env local.
 */
const PREFIXES = ["/access/", "/argus.access.v1.AccessService/", "/stub-idp/"];

export function isAccessPath(path: string): boolean {
	return path === "/access" || PREFIXES.some((p) => path.startsWith(p));
}

export async function proxyAccess(request: Request, env: Env, pc: ProxyContext): Promise<Response> {
	const path = new URL(request.url).pathname;
	if (path.startsWith("/stub-idp/") && !isLocal(env)) {
		throw new EdgeError(404, "not_found", "no such route");
	}
	if (!env.ACCESS_URL) throw new EdgeError(404, "not_found", "the access service is not configured (ACCESS_URL)");
	if (path === "/access") {
		return withEdgeHeaders(Response.redirect(new URL("/access/", request.url).toString(), 308), pc);
	}
	return withEdgeHeaders(await sendTo(request, env, pc, env.ACCESS_URL, env.ACCESS), pc);
}
