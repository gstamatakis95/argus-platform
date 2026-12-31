/** A fake ORIGIN binding that records every request and answers with `respond`. */
export function fakeOrigin(respond: (req: Request) => Response | Promise<Response> = () => new Response("ok")) {
	const seen: Request[] = []
	const fetcher = {
		fetch: async (input: RequestInfo | URL, init?: RequestInit) => {
			const req = new Request(input, init)
			seen.push(req.clone())
			return respond(req)
		},
		connect: () => {
			throw new Error("not supported")
		},
	} as unknown as Fetcher
	return { fetcher, seen }
}
