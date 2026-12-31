import reads from "./reads.json" with { type: "json" }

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

/** The calls of the app that change nothing, from core's own table (`UPDATE=1 go test ./tools/workbench` writes them). */
const READS: ReadonlySet<string> = new Set(reads)

/** Whether a request asks for a page or a file, which has no body. */
export function asksForFile(request: Request): boolean {
	return request.method === "GET" || request.method === "HEAD"
}

/** Whether a request changes nothing. Every call of the app is a POST, so its name says so and not its method. */
export function onlyReads(request: Request): boolean {
	if (asksForFile(request) || request.method === "OPTIONS") return true
	return request.method === "POST" && READS.has(new URL(request.url).pathname.slice(1))
}

/** What the app says about every page of its own (rest.PagePolicy in core). A test of cmd/argus-platform compares them. */
const PAGE_POLICY = "base-uri 'self'; frame-ancestors 'self'; object-src 'none'"

/**
 * The headers that core gives its page and its files. `scripts` is what else the page may run beside its own files, as
 * scriptSources writes it: Datadog's monitoring, which also starts a worker that it makes itself.
 */
export function pageHeaders(scripts = ""): Record<string, string> {
	const more = scripts === "" ? "" : ` ${scripts}; worker-src 'self' blob:`
	return {
		"content-security-policy": `${PAGE_POLICY}; script-src 'self'${more}`,
		"referrer-policy": "same-origin",
		"x-content-type-options": "nosniff",
	}
}

/** The scripts in a page that are not files of the app, as a Content-Security-Policy names them. */
export async function scriptSources(page: string): Promise<string> {
	const found: string[] = []
	for (const [, attributes = "", code = ""] of page.matchAll(/<script\b([^>]*)>(.*?)<\/script>/gs)) {
		const from = /\bsrc="(https:[^"]+)"/.exec(attributes)?.[1]
		if (from !== undefined) found.push(new URL(from).origin)
		if (code === "") continue
		const sum = new Uint8Array(await crypto.subtle.digest("SHA-256", new TextEncoder().encode(code)))
		found.push(`'sha256-${btoa(String.fromCharCode(...sum))}'`)
	}
	return found.join(" ")
}
