import { EdgeError } from "./errors.ts";

/** Largest JSON body the edge itself reads (internal routes only; proxied bodies stream through untouched). */
export const MAX_BODY_BYTES = 1024 * 1024;

export function jsonResponse(body: unknown, status = 200, headers: Record<string, string> = {}): Response {
	return new Response(JSON.stringify(body), {
		status,
		headers: { "content-type": "application/json; charset=utf-8", "cache-control": "no-store", ...headers },
	});
}

/** Reads a size-capped JSON body. The cap is enforced on the bytes read, not on Content-Length. */
export async function readJsonBody(request: Request, maxBytes = MAX_BODY_BYTES): Promise<unknown> {
	const declared = Number(request.headers.get("content-length") ?? "0");
	if (declared > maxBytes) throw tooLarge(maxBytes);
	if (!request.body) return undefined;
	const reader = request.body.getReader();
	const chunks: Uint8Array[] = [];
	let total = 0;
	for (;;) {
		const { done, value } = await reader.read();
		if (done) break;
		total += value.byteLength;
		if (total > maxBytes) {
			await reader.cancel();
			throw tooLarge(maxBytes);
		}
		chunks.push(value);
	}
	if (total === 0) return undefined;
	const bytes = new Uint8Array(total);
	let offset = 0;
	for (const chunk of chunks) {
		bytes.set(chunk, offset);
		offset += chunk.byteLength;
	}
	try {
		return JSON.parse(new TextDecoder("utf-8", { fatal: true }).decode(bytes)) as unknown;
	} catch {
		throw new EdgeError(400, "bad_request", "request body is not valid UTF-8 JSON");
	}
}

function tooLarge(maxBytes: number): EdgeError {
	return new EdgeError(413, "bad_request", `request body exceeds ${maxBytes} bytes`);
}

/** Client address as seen by Cloudflare; a constant when unknown (local dev, tests). Never logged. */
export function clientIp(request: Request): string {
	return request.headers.get("cf-connecting-ip") ?? "unknown";
}

export function isReadMethod(method: string): boolean {
	return method === "GET" || method === "HEAD" || method === "OPTIONS";
}
