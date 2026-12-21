import { createExecutionContext, createMessageBatch, getQueueResult } from "cloudflare:test";
import { env, exports } from "cloudflare:workers";
import { describe, expect, it } from "vitest";
import worker from "../src/index.ts";
import type { QueueBuffer } from "../src/queue/buffer.ts";

function buffer(): DurableObjectStub<QueueBuffer> {
	const ns = env.BUFFER;
	if (ns === undefined) throw new Error("BUFFER is bound in env local");
	return ns.get(ns.idFromName(`test:${crypto.randomUUID()}`));
}

async function seeded(n: number, t0 = 1_000_000): Promise<DurableObjectStub<QueueBuffer>> {
	const b = buffer();
	await b.enqueue(Array.from({ length: n }, (_, i) => ({ id: `m${i}`, body: `{"n":${i}}`, timestamp_ms: t0 + i })));
	return b;
}

describe("local queue buffer (Cloudflare pull/ack semantics)", () => {
	it("leases a batch, hides it for the visibility timeout, and counts attempts", async () => {
		const b = await seeded(3);
		const now = 2_000_000;
		const first = await b.pull({ batch_size: 2, visibility_timeout_ms: 1000 }, now);
		expect(first.success).toBe(true);
		expect(first.result?.message_backlog_count).toBe(3);
		expect(first.result?.messages.map((m) => [m.id, m.body, m.attempts, m.timestamp_ms])).toEqual([
			["m0", '{"n":0}', 1, 1_000_000],
			["m1", '{"n":1}', 1, 1_000_001],
		]);
		expect(first.result?.messages[0]?.metadata).toEqual({
			"CF-sourceMessageSource": "worker",
			"CF-Content-Type": "text",
		});
		const second = await b.pull({ batch_size: 5, visibility_timeout_ms: 1000 }, now + 10);
		expect(second.result?.messages.map((m) => m.id)).toEqual(["m2"]);
		expect((await b.pull({}, now + 20)).result?.messages).toEqual([]);
	});

	it("ack removes; an unacked message comes back after its lease, and the old lease stops working", async () => {
		const b = await seeded(2);
		const now = 2_000_000;
		const [m0, m1] = (await b.pull({ batch_size: 2, visibility_timeout_ms: 1000 }, now)).result?.messages ?? [];
		if (!m0 || !m1) throw new Error("expected two messages");
		const ack = await b.ack({ acks: [{ lease_id: m0.lease_id }] }, now + 500);
		expect(ack).toEqual({
			success: true,
			errors: [],
			messages: [],
			result: { ackCount: 1, retryCount: 0, warnings: {} },
		});

		const again = await b.pull({ visibility_timeout_ms: 1000 }, now + 1500);
		expect(again.result?.messages.map((m) => [m.id, m.attempts])).toEqual([["m1", 2]]);
		const stale = await b.ack({ acks: [{ lease_id: m1.lease_id }] }, now + 1600);
		expect(stale.result).toEqual({
			ackCount: 0,
			retryCount: 0,
			warnings: { [m1.lease_id]: "lease expired or unknown" },
		});
		const fresh = again.result?.messages[0]?.lease_id ?? "";
		expect((await b.ack({ acks: [{ lease_id: fresh }], retries: [] }, now + 1700)).result?.ackCount).toBe(1);
		expect(await b.size()).toBe(0);
	});

	it("retry re-delivers, after delay_seconds when given", async () => {
		const b = await seeded(2);
		const now = 2_000_000;
		const [m0, m1] = (await b.pull({ batch_size: 2, visibility_timeout_ms: 60_000 }, now)).result?.messages ?? [];
		if (!m0 || !m1) throw new Error("expected two messages");
		const r = await b.ack(
			{ retries: [{ lease_id: m0.lease_id }, { lease_id: m1.lease_id, delay_seconds: 600 }] },
			now + 1,
		);
		expect(r.result?.retryCount).toBe(2);
		const redelivered = (await b.pull({ batch_size: 10 }, now + 2)).result?.messages ?? [];
		expect(redelivered.map((m) => [m.id, m.attempts])).toEqual([["m0", 2]]);
		await b.ack({ acks: redelivered.map((m) => ({ lease_id: m.lease_id })) }, now + 3);
		expect((await b.pull({ batch_size: 10 }, now + 600_002)).result?.messages.map((m) => [m.id, m.attempts])).toEqual([
			["m1", 2],
		]);
	});

	it("drops a message after QUEUE_MAX_RETRIES deliveries", async () => {
		const b = await seeded(1);
		let now = 2_000_000;
		for (let attempt = 1; attempt <= 3; attempt++) {
			const got = (await b.pull({ visibility_timeout_ms: 10 }, now)).result?.messages ?? [];
			expect(got.map((m) => m.attempts)).toEqual([attempt]);
			now += 100;
		}
		expect((await b.pull({}, now)).result?.messages).toEqual([]);
		expect(await b.size()).toBe(0);
	});

	it("enqueue is idempotent by message id, and bad requests get the Cloudflare error envelope", async () => {
		const b = await seeded(1);
		await b.enqueue([{ id: "m0", body: "dup", timestamp_ms: 1 }]);
		expect(await b.size()).toBe(1);
		expect(await b.pull({ batch_size: 0 })).toMatchObject({ success: false, result: null, errors: [{ code: 10000 }] });
		expect(await b.pull({ batch_size: 101 })).toMatchObject({ success: false });
		expect(await b.pull({ visibility_timeout_ms: 43_200_001 })).toMatchObject({ success: false });
		expect(await b.ack({ acks: [{}] })).toMatchObject({ success: false });
		expect(await b.ack({ retries: [{ lease_id: "x", delay_seconds: -1 }] })).toMatchObject({ success: false });
	});

	it("the push consumer stores a batch and acks it", async () => {
		const batch = createMessageBatch<string>("argus-changes-local", [
			{ id: `q-${crypto.randomUUID()}`, timestamp: new Date(1_500_000), attempts: 1, body: '{"hello":1}' },
		]);
		const ctx = createExecutionContext();
		await worker.queue(batch, env);
		const result = await getQueueResult(batch, ctx);
		expect(result.ackAll).toBe(true);
	});

	it("serves the pull and ack routes over HTTP with the Cloudflare JSON shapes", async () => {
		const self = (exports as unknown as { default: Fetcher }).default;
		const post = (path: string, body: unknown) =>
			self.fetch(`https://edge.test/internal/queue/messages/${path}`, {
				method: "POST",
				headers: { "content-type": "application/json" },
				body: JSON.stringify(body),
			});
		const pulled = (await (await post("pull", { batch_size: 100, visibility_timeout_ms: 30_000 })).json()) as {
			success: boolean;
			result: { message_backlog_count: number; messages: { lease_id: string; body: string }[] };
		};
		expect(pulled.success).toBe(true);
		expect(typeof pulled.result.message_backlog_count).toBe("number");
		const acks = pulled.result.messages.map((m) => ({ lease_id: m.lease_id }));
		const acked = (await (await post("ack", { acks, retries: [] })).json()) as { result: { ackCount: number } };
		expect(acked.result.ackCount).toBe(acks.length);
		expect((await post("pull", { batch_size: 0 })).status).toBe(400);
		expect((await self.fetch("https://edge.test/internal/queue/messages/pull")).status).toBe(405);
	});
});
