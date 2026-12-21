import pageChangeText from "./fixtures/page_change.jsonl?raw";
import recentChangeText from "./fixtures/recentchange.jsonl?raw";
import tracked from "./fixtures/tracked.json";

export function jsonl(text: string): Record<string, unknown>[] {
	return text
		.split("\n")
		.filter((l) => l.trim() !== "")
		.map((l) => JSON.parse(l) as Record<string, unknown>);
}

export const recentChanges = jsonl(recentChangeText);
export const pageChanges = jsonl(pageChangeText);
export const trackedPages: unknown[] = tracked;

/** A fake ORIGIN binding that records every request and answers with `respond`. */
export function fakeOrigin(respond: (req: Request) => Response | Promise<Response> = () => new Response("ok")) {
	const seen: Request[] = [];
	const fetcher = {
		fetch: async (input: RequestInfo | URL, init?: RequestInit) => {
			const req = new Request(input, init);
			seen.push(req.clone());
			return respond(req);
		},
		connect: () => {
			throw new Error("not supported");
		},
	} as unknown as Fetcher;
	return { fetcher, seen };
}
