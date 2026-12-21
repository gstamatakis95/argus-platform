/**
 * W3C Trace Context and Datadog propagation headers. Adapted from argus apps/gateway/src/trace.ts.
 *
 * Workers' built-in tracing neither adopts an inbound `traceparent` nor propagates one on outbound fetches, so the
 * edge does it: an inbound `traceparent` is continued (forwarded unchanged, so the origin's root span is a child of
 * the caller's span); without one a new trace is started. The Datadog headers carry the same ids so that a
 * ddtrace origin that only reads `x-datadog-*` joins the same trace.
 */

export interface TraceContext {
	/** 32 lowercase hex. */
	traceId: string;
	/** 16 lowercase hex: the span the origin's root span is parented to. */
	parentSpanId: string;
	/** 2 lowercase hex trace-flags. */
	flags: string;
	tracestate: string | undefined;
	continued: boolean;
}

const TRACEPARENT_RE = /^([0-9a-f]{2})-([0-9a-f]{32})-([0-9a-f]{16})-([0-9a-f]{2})(-.*)?$/;
const ZERO_TRACE = "0".repeat(32);
const ZERO_SPAN = "0".repeat(16);

export function parseTraceparent(
	header: string | null | undefined,
): Omit<TraceContext, "tracestate" | "continued"> | null {
	if (!header) return null;
	const match = TRACEPARENT_RE.exec(header.trim());
	if (!match) return null;
	const [, version, traceId, parentSpanId, flags, rest] = match;
	if (version === undefined || traceId === undefined || parentSpanId === undefined || flags === undefined) return null;
	if (version === "ff") return null;
	if (version === "00" && rest !== undefined) return null;
	if (traceId === ZERO_TRACE || parentSpanId === ZERO_SPAN) return null;
	return { traceId, parentSpanId, flags };
}

export function formatTraceparent(trace: Pick<TraceContext, "traceId" | "parentSpanId" | "flags">): string {
	return `00-${trace.traceId}-${trace.parentSpanId}-${trace.flags}`;
}

/** Continues the inbound trace or starts a new, sampled one. */
export function startOrContinueTrace(headers: Headers): TraceContext {
	const inbound = parseTraceparent(headers.get("traceparent"));
	if (inbound) {
		const tracestate = headers.get("tracestate") ?? undefined;
		return { ...inbound, tracestate: tracestate && tracestate.length <= 512 ? tracestate : undefined, continued: true };
	}
	return { traceId: randomHex(16), parentSpanId: randomHex(8), flags: "01", tracestate: undefined, continued: false };
}

/**
 * Headers that carry the trace to the origin: `traceparent` (+ `tracestate`) and Datadog's
 * `x-datadog-trace-id` (low 64 bits, decimal), `x-datadog-parent-id` (decimal), `x-datadog-sampling-priority` and
 * `x-datadog-tags` with the high 64 bits (`_dd.p.tid`), which is how ddtrace carries 128-bit ids.
 */
export function traceHeaders(trace: TraceContext): Record<string, string> {
	const headers: Record<string, string> = {
		traceparent: formatTraceparent(trace),
		"x-datadog-trace-id": BigInt(`0x${trace.traceId.slice(16)}`).toString(10),
		"x-datadog-parent-id": BigInt(`0x${trace.parentSpanId}`).toString(10),
		"x-datadog-sampling-priority": (Number.parseInt(trace.flags, 16) & 1) === 1 ? "1" : "0",
		"x-datadog-tags": `_dd.p.tid=${trace.traceId.slice(0, 16)}`,
	};
	if (trace.tracestate) headers.tracestate = trace.tracestate;
	return headers;
}

export function randomHex(bytes: number): string {
	const buf = crypto.getRandomValues(new Uint8Array(bytes));
	let out = "";
	for (const b of buf) out += b.toString(16).padStart(2, "0");
	return /^0+$/.test(out) ? randomHex(bytes) : out;
}

const REQUEST_ID_RE = /^[A-Za-z0-9._:-]{1,128}$/;

/** The inbound `x-request-id` when it is well formed, else a new UUID. */
export function requestIdOf(headers: Headers): string {
	const inbound = headers.get("x-request-id");
	return inbound && REQUEST_ID_RE.test(inbound) ? inbound : crypto.randomUUID();
}
