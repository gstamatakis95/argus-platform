/**
 * Incremental Server-Sent Events parser: the subset EventStreams uses (`event`, `id`, `data`, comments). A port of
 * argus crates/argus-wiki/src/sse.rs. Tolerates \n, \r\n and \r line endings and chunk boundaries anywhere, also
 * inside a multi-byte character (the TextDecoder is used in streaming mode).
 */

export interface SseFrame {
	event: string;
	/** The last event id seen so far (persists across messages, per the SSE spec). */
	id: string | null;
	data: string;
}

const MAX_LINE_CHARS = 8 * 1024 * 1024;

export class SseParser {
	private readonly decoder = new TextDecoder("utf-8");
	private buf = "";
	private event = "";
	private data: string[] = [];
	private pendingCr = false;
	lastId: string | null = null;
	/** `retry:` value sent by the server, in ms. */
	retryMs: number | null = null;

	feed(chunk: Uint8Array): SseFrame[] {
		return this.feedText(this.decoder.decode(chunk, { stream: true }));
	}

	feedText(text: string): SseFrame[] {
		const out: SseFrame[] = [];
		let start = 0;
		for (let i = 0; i < text.length; i++) {
			const c = text.charCodeAt(i);
			if (this.pendingCr) {
				this.pendingCr = false;
				if (c === 10) {
					start = i + 1;
					continue;
				}
			}
			if (c === 10 || c === 13) {
				this.append(text.slice(start, i));
				this.line(out);
				this.pendingCr = c === 13;
				start = i + 1;
			}
		}
		this.append(text.slice(start));
		return out;
	}

	private append(s: string): void {
		if (this.buf.length < MAX_LINE_CHARS) this.buf += s;
	}

	private line(out: SseFrame[]): void {
		const line = this.buf;
		this.buf = "";
		if (line === "") {
			if (this.data.length > 0)
				out.push({ event: this.event || "message", id: this.lastId, data: this.data.join("\n") });
			this.event = "";
			this.data = [];
			return;
		}
		if (line.length >= MAX_LINE_CHARS || line.startsWith(":")) return;
		const colon = line.indexOf(":");
		const field = colon === -1 ? line : line.slice(0, colon);
		let value = colon === -1 ? "" : line.slice(colon + 1);
		if (value.startsWith(" ")) value = value.slice(1);
		switch (field) {
			case "data":
				this.data.push(value);
				break;
			case "event":
				this.event = value;
				break;
			case "id":
				if (!value.includes("\0")) this.lastId = value;
				break;
			case "retry":
				if (/^\d+$/.test(value)) this.retryMs = Number(value);
				break;
		}
	}
}
