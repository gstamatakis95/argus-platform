import { DurableObject } from "cloudflare:workers";
import { type Env, intVar } from "../env.ts";

/**
 * QueueBuffer: a local stand-in for a Cloudflare Queue with an HTTP pull consumer (env local only).
 *
 * Under `wrangler dev --local` there is no Queues REST API, so the Worker is the push consumer of CHANGES and
 * stores each message here; /internal/queue/messages/{pull,ack} answer with exactly the JSON of
 *   POST https://api.cloudflare.com/client/v4/accounts/{account_id}/queues/{queue_id}/messages/pull
 *   POST https://api.cloudflare.com/client/v4/accounts/{account_id}/queues/{queue_id}/messages/ack
 * so the Python consumer is one client with a different base URL and token.
 *
 * Semantics, as documented for pull consumers: a pull leases up to `batch_size` visible messages (default 5, max
 * 100) for `visibility_timeout_ms` (default 30 s, max 12 h) and counts an attempt; a message neither acked nor
 * retried becomes visible again when its lease expires, and its lease_id stops working; `retries` makes it visible
 * again after `delay_seconds` (default 0); a message is dropped once it has been delivered QUEUE_MAX_RETRIES times
 * (default 3) and is not acked.
 */

export interface PulledMessage {
	body: string;
	id: string;
	timestamp_ms: number;
	attempts: number;
	metadata: Record<string, string>;
	lease_id: string;
}

export interface CfEnvelope<T> {
	success: boolean;
	errors: { code: number; message: string }[];
	messages: string[];
	result: T | null;
}

export type PullResult = CfEnvelope<{ message_backlog_count: number; messages: PulledMessage[] }>;
export type AckResult = CfEnvelope<{ ackCount: number; retryCount: number; warnings: Record<string, string> }>;

const MAX_BATCH = 100;
const DEFAULT_BATCH = 5;
const DEFAULT_VISIBILITY_MS = 30_000;
const MAX_VISIBILITY_MS = 12 * 3600 * 1000;
const MAX_DELAY_S = 12 * 3600;

function fail<T>(message: string): CfEnvelope<T> {
	return { success: false, errors: [{ code: 10_000, message }], messages: [], result: null };
}

function leaseId(): string {
	const bytes = crypto.getRandomValues(new Uint8Array(24));
	return btoa(String.fromCharCode(...bytes))
		.replace(/\+/g, "-")
		.replace(/\//g, "_")
		.replace(/=+$/, "");
}

function intField(o: Record<string, unknown>, name: string, fallback: number, min: number, max: number): number | null {
	const v = o[name];
	if (v === undefined || v === null) return fallback;
	if (typeof v !== "number" || !Number.isInteger(v) || v < min || v > max) return null;
	return v;
}

export class QueueBuffer extends DurableObject<Env> {
	private readonly sql: SqlStorage;

	constructor(ctx: DurableObjectState, env: Env) {
		super(ctx, env);
		this.sql = ctx.storage.sql;
		this.sql.exec(`CREATE TABLE IF NOT EXISTS messages (
			id TEXT PRIMARY KEY, body TEXT NOT NULL, content_type TEXT NOT NULL, timestamp_ms INTEGER NOT NULL,
			attempts INTEGER NOT NULL DEFAULT 0, visible_at INTEGER NOT NULL, lease_id TEXT)`);
		this.sql.exec("CREATE INDEX IF NOT EXISTS messages_visible ON messages (visible_at, timestamp_ms)");
	}

	/** Stores messages delivered by the local push consumer; idempotent by message id. */
	async enqueue(
		messages: { id: string; body: string; timestamp_ms: number; content_type?: string }[],
	): Promise<number> {
		this.ctx.storage.transactionSync(() => {
			for (const m of messages) {
				this.sql.exec(
					"INSERT OR IGNORE INTO messages (id, body, content_type, timestamp_ms, visible_at) VALUES (?, ?, ?, ?, ?)",
					m.id,
					m.body,
					m.content_type ?? "text",
					m.timestamp_ms,
					m.timestamp_ms,
				);
			}
		});
		return this.backlog();
	}

	async pull(request: unknown, now = Date.now()): Promise<PullResult> {
		const o = (request ?? {}) as Record<string, unknown>;
		if (typeof o !== "object" || Array.isArray(o)) return fail("request body must be a JSON object");
		const batch = intField(o, "batch_size", DEFAULT_BATCH, 1, MAX_BATCH);
		const visibility = intField(o, "visibility_timeout_ms", DEFAULT_VISIBILITY_MS, 1, MAX_VISIBILITY_MS);
		if (batch === null) return fail(`batch_size must be an integer from 1 to ${MAX_BATCH}`);
		if (visibility === null) return fail(`visibility_timeout_ms must be an integer from 1 to ${MAX_VISIBILITY_MS}`);
		const maxAttempts = intVar(this.env.QUEUE_MAX_RETRIES, 3, 1, 100);
		const out: PulledMessage[] = [];
		this.ctx.storage.transactionSync(() => {
			// Messages that were delivered maxAttempts times and came back (lease expired or retried) are dropped.
			this.sql.exec("DELETE FROM messages WHERE visible_at <= ? AND attempts >= ?", now, maxAttempts);
			const rows = this.sql
				.exec<{ id: string; body: string; content_type: string; timestamp_ms: number; attempts: number }>(
					"SELECT id, body, content_type, timestamp_ms, attempts FROM messages WHERE visible_at <= ? ORDER BY timestamp_ms, rowid LIMIT ?",
					now,
					batch,
				)
				.toArray();
			for (const row of rows) {
				const lease = leaseId();
				this.sql.exec(
					"UPDATE messages SET attempts = attempts + 1, visible_at = ?, lease_id = ? WHERE id = ?",
					now + visibility,
					lease,
					row.id,
				);
				out.push({
					body: row.body,
					id: row.id,
					timestamp_ms: row.timestamp_ms,
					attempts: row.attempts + 1,
					metadata: { "CF-sourceMessageSource": "worker", "CF-Content-Type": row.content_type },
					lease_id: lease,
				});
			}
		});
		return {
			success: true,
			errors: [],
			messages: [],
			result: { message_backlog_count: this.backlog(), messages: out },
		};
	}

	async ack(request: unknown, now = Date.now()): Promise<AckResult> {
		const o = (request ?? {}) as Record<string, unknown>;
		if (typeof o !== "object" || Array.isArray(o)) return fail("request body must be a JSON object");
		const acks = o.acks ?? [];
		const retries = o.retries ?? [];
		if (!Array.isArray(acks) || !Array.isArray(retries)) return fail("acks and retries must be lists");
		const leaseOf = (e: unknown): string | null =>
			e !== null && typeof e === "object" && typeof (e as { lease_id?: unknown }).lease_id === "string"
				? (e as { lease_id: string }).lease_id
				: null;
		for (const e of [...acks, ...retries]) if (leaseOf(e) === null) return fail("every entry needs a lease_id string");
		for (const e of retries) {
			const d = (e as { delay_seconds?: unknown }).delay_seconds;
			if (d !== undefined && (typeof d !== "number" || d < 0 || d > MAX_DELAY_S)) {
				return fail(`delay_seconds must be a number from 0 to ${MAX_DELAY_S}`);
			}
		}
		const warnings: Record<string, string> = {};
		let ackCount = 0;
		let retryCount = 0;
		this.ctx.storage.transactionSync(() => {
			for (const e of acks) {
				const lease = leaseOf(e) as string;
				const n = this.sql.exec("DELETE FROM messages WHERE lease_id = ? AND visible_at > ?", lease, now).rowsWritten;
				if (n > 0) ackCount += 1;
				else warnings[lease] = "lease expired or unknown";
			}
			for (const e of retries) {
				const lease = leaseOf(e) as string;
				const delay = ((e as { delay_seconds?: number }).delay_seconds ?? 0) * 1000;
				const n = this.sql.exec(
					"UPDATE messages SET visible_at = ?, lease_id = NULL WHERE lease_id = ? AND visible_at > ?",
					now + delay,
					lease,
					now,
				).rowsWritten;
				if (n > 0) retryCount += 1;
				else warnings[lease] = "lease expired or unknown";
			}
		});
		return { success: true, errors: [], messages: [], result: { ackCount, retryCount, warnings } };
	}

	async size(): Promise<number> {
		return this.backlog();
	}

	private backlog(): number {
		return this.sql.exec<{ n: number }>("SELECT COUNT(*) AS n FROM messages").one().n;
	}
}
