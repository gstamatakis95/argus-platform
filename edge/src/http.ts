export function jsonResponse(body: unknown, status = 200, headers: Record<string, string> = {}): Response {
	return new Response(JSON.stringify(body), {
		status,
		headers: { "content-type": "application/json; charset=utf-8", "cache-control": "no-store", ...headers },
	})
}

/** Client address as seen by Cloudflare, a constant when unknown (local dev, tests). Never logged. */
export function clientIp(request: Request): string {
	return request.headers.get("cf-connecting-ip") ?? "unknown"
}

export function isReadMethod(method: string): boolean {
	return method === "GET" || method === "HEAD" || method === "OPTIONS"
}
