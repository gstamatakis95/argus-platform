import type { Env } from "./env.ts";
import { EDGE_AUTH_HEADER, originTarget } from "./gateway/proxy.ts";
import type { SourceEvent } from "./source-event.ts";

/** Queued events are stored as jsonb in the jobs table; past this the raw payload is replaced by a stub. */
export const MAX_EVENT_BYTES = 120_000;

/**
 * Files one SourceEvent as a ready job: POST /internal/jobs on the origin, with the shared secret. The origin
 * inserts it into the Postgres jobs table (deduplicated by event_id), so a retried send adds nothing. There is no
 * queue service between the edge and the origin (docs/28-jobs-queue.md). Throws when the origin does not take it, so
 * the caller's alarm retries.
 */
export async function fileJob(env: Env, event: SourceEvent): Promise<void> {
	if (!env.ORIGIN_URL) throw new Error("ORIGIN_URL is not set");
	let body = JSON.stringify(event);
	if (new TextEncoder().encode(body).byteLength > MAX_EVENT_BYTES) {
		body = JSON.stringify({ ...event, raw: { truncated: true, event_id: event.event_id } });
	}
	const target = originTarget(new URL("https://edge.internal/internal/jobs"), env.ORIGIN_URL).toString();
	const headers = new Headers({ "content-type": "application/json" });
	if (env.ORIGIN_SHARED_SECRET) headers.set(EDGE_AUTH_HEADER, env.ORIGIN_SHARED_SECRET);
	const init: RequestInit = { method: "POST", headers, body };
	const res = env.ORIGIN !== undefined ? await env.ORIGIN.fetch(target, init) : await fetch(target, init);
	if (res.status !== 200 && res.status !== 202) {
		throw new Error(`the origin did not take the job: HTTP ${res.status}`);
	}
}
