#!/usr/bin/env node
/**
 * Mock Wikimedia EventStreams server for tests and local runs.
 *
 *   node scripts/mock-stream.mjs [--port 8099] [--interval-ms 200] [--hold] [--loop]
 *
 * Serves `GET /v2/stream/recentchange` from test/fixtures/recentchange.jsonl and
 * `GET /v2/stream/mediawiki.page_change.v1` from test/fixtures/page_change.jsonl as Server-Sent Events. Like the real
 * service, each event's SSE `id` is a JSON array of per-partition positions
 * (`[{"topic":"eqiad.…","partition":0,"offset":N},{"topic":"codfw.…","partition":0,"offset":-1}]`), and
 * `Last-Event-ID` (header) resumes after the event with that offset. A malformed `Last-Event-ID` is answered 400.
 * `?since=<ISO time>` starts at the first event at or after that time.
 *
 * Per-connection behaviour (query parameters, so a test can put them in WIKI_STREAM_URL):
 *   drop_after=N   close the connection after N events (to test reconnect and resume)
 *   hold=1         keep the connection open after the last event, sending `:` heartbeats (default for the CLI)
 *   interval_ms=M  pause between events (default 0 for tests; --interval-ms for the CLI)
 *
 * Control: GET /_mock/requests lists the requests seen (path, Last-Event-ID, User-Agent); POST /_mock/reset clears it.
 */
import { readFileSync } from "node:fs";
import { createServer } from "node:http";
import { dirname, join } from "node:path";
import { fileURLToPath } from "node:url";

const here = dirname(fileURLToPath(import.meta.url));
const FIXTURES = {
	"/v2/stream/recentchange": join(here, "..", "test", "fixtures", "recentchange.jsonl"),
	"/v2/stream/mediawiki.page_change.v1": join(here, "..", "test", "fixtures", "page_change.jsonl"),
};

function loadEvents(file) {
	return readFileSync(file, "utf8")
		.split("\n")
		.filter((l) => l.trim() !== "")
		.map((l) => JSON.parse(l));
}

function eventId(event) {
	const topic = event.meta.topic;
	const other = topic.startsWith("eqiad.") ? topic.replace(/^eqiad\./, "codfw.") : topic.replace(/^codfw\./, "eqiad.");
	return JSON.stringify([
		{ topic, partition: event.meta.partition, offset: event.meta.offset },
		{ topic: other, partition: 0, offset: -1 },
	]);
}

/** Index of the first event to send for a Last-Event-ID, or null when the id is malformed. */
export function resumeIndex(events, lastEventId) {
	let parsed;
	try {
		parsed = JSON.parse(lastEventId);
	} catch {
		return null;
	}
	if (!Array.isArray(parsed)) return null;
	const offsets = new Map();
	for (const part of parsed) {
		if (typeof part !== "object" || part === null || typeof part.topic !== "string") return null;
		if (typeof part.offset === "number" && part.offset >= 0) offsets.set(part.topic, part.offset);
	}
	for (let i = 0; i < events.length; i++) {
		const m = events[i].meta;
		const seen = offsets.get(m.topic);
		if (seen === undefined || m.offset > seen) return i;
	}
	return events.length;
}

const sleep = (ms) => new Promise((r) => setTimeout(r, ms));

export function startMockStream({ port = 8099, host = "127.0.0.1", intervalMs = 0, hold = false, loop = false } = {}) {
	const streams = Object.fromEntries(Object.entries(FIXTURES).map(([path, file]) => [path, loadEvents(file)]));
	const requests = [];
	const server = createServer(async (req, res) => {
		const url = new URL(req.url ?? "/", `http://${host}`);
		if (url.pathname === "/_mock/requests") {
			res.writeHead(200, { "content-type": "application/json" });
			res.end(JSON.stringify(requests));
			return;
		}
		if (url.pathname === "/_mock/reset" && req.method === "POST") {
			requests.length = 0;
			res.writeHead(204).end();
			return;
		}
		const events = streams[url.pathname];
		if (events === undefined) {
			res.writeHead(404, { "content-type": "text/plain" }).end("no such stream");
			return;
		}
		const lastEventId = req.headers["last-event-id"] ?? null;
		requests.push({
			path: url.pathname,
			query: url.search,
			last_event_id: lastEventId,
			user_agent: req.headers["user-agent"] ?? null,
		});
		let start = 0;
		if (lastEventId !== null) {
			const idx = resumeIndex(events, String(lastEventId));
			if (idx === null) {
				res.writeHead(400, { "content-type": "application/json" }).end('{"error":"invalid Last-Event-ID"}');
				return;
			}
			start = idx;
		} else if (url.searchParams.has("since")) {
			const since = Date.parse(url.searchParams.get("since") ?? "");
			const idx = events.findIndex((e) => Date.parse(e.meta.dt) >= since);
			start = idx === -1 ? events.length : idx;
		}
		const dropAfter = Number(url.searchParams.get("drop_after") ?? "0");
		const keepOpen = url.searchParams.has("hold") ? url.searchParams.get("hold") === "1" : hold;
		const pause = Number(url.searchParams.get("interval_ms") ?? intervalMs);
		res.writeHead(200, { "content-type": "text/event-stream; charset=utf-8", "cache-control": "no-cache" });
		res.write(":ok\n\n");
		let closed = false;
		req.on("close", () => {
			closed = true;
		});
		let sent = 0;
		do {
			for (let i = start; i < events.length && !closed; i++) {
				const e = events[i];
				res.write(`event: message\nid: ${eventId(e)}\ndata: ${JSON.stringify(e)}\n\n`);
				sent += 1;
				if (dropAfter > 0 && sent >= dropAfter) {
					// The server ends the response, as EventStreams does on a deploy or a timeout.
					res.end();
					return;
				}
				if (pause > 0) await sleep(pause);
			}
			start = 0;
		} while (loop && !closed);
		while (keepOpen && !closed) {
			await sleep(15_000);
			if (!closed) res.write(":\n\n");
		}
		res.end();
	});
	return new Promise((resolve) => {
		server.listen(port, host, () => {
			const address = server.address();
			resolve({ server, port: typeof address === "object" && address ? address.port : port, requests });
		});
	});
}

if (process.argv[1] && fileURLToPath(import.meta.url) === process.argv[1]) {
	const args = process.argv.slice(2);
	const opt = (name, fallback) => {
		const i = args.indexOf(name);
		return i === -1 ? fallback : args[i + 1];
	};
	const { port } = await startMockStream({
		port: Number(opt("--port", "8099")),
		intervalMs: Number(opt("--interval-ms", "200")),
		hold: !args.includes("--no-hold"),
		loop: args.includes("--loop"),
	});
	console.log(
		`mock EventStreams on http://127.0.0.1:${port}/v2/stream/recentchange (and /v2/stream/mediawiki.page_change.v1)`,
	);
}
