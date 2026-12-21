/** An error that becomes a JSON response `{ "error": { "code", "message" } }` with its HTTP status. */
export class EdgeError extends Error {
	readonly status: number;
	readonly code: string;
	readonly headers: Record<string, string>;

	constructor(status: number, code: string, message: string, headers: Record<string, string> = {}) {
		super(message);
		this.name = "EdgeError";
		this.status = status;
		this.code = code;
		this.headers = headers;
	}

	toResponse(extra: Record<string, string> = {}): Response {
		return new Response(JSON.stringify({ error: { code: this.code, message: this.message } }), {
			status: this.status,
			headers: {
				"content-type": "application/json; charset=utf-8",
				"cache-control": "no-store",
				...this.headers,
				...extra,
			},
		});
	}
}

/** Anything thrown becomes an EdgeError; unknown failures never leak their message. */
export function toEdgeError(error: unknown): EdgeError {
	if (error instanceof EdgeError) return error;
	return new EdgeError(500, "internal", "internal error");
}
