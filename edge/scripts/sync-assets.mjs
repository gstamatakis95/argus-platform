#!/usr/bin/env node
/**
 * Copies the workbench UI into ./public (git-ignored), which wrangler.jsonc serves as static assets.
 *
 * The UI belongs to argus-core (package ontosvc, src/ontosvc/static/app). Source, first that exists:
 *   $ARGUS_CORE_STATIC                       a static/app directory, set by the edge image and by CI
 *   the installed ontosvc package             found with `python3 -c "import ontosvc"` (pip install -e . here)
 * The files land under public/app/ (the URLs the UI uses: /app/app.css, /app/js/main.js) and the UI's
 * index.html also becomes public/index.html, so `/` serves the workbench as the lab server does.
 * With no source it writes a placeholder index.html and exits 0.
 */
import { execFileSync } from "node:child_process";
import { cpSync, existsSync, mkdirSync, rmSync, writeFileSync } from "node:fs";
import { dirname, join, resolve } from "node:path";
import { fileURLToPath } from "node:url";

const edge = resolve(dirname(fileURLToPath(import.meta.url)), "..");

function installed() {
	for (const python of [process.env.PYTHON, "python3", "python"].filter(Boolean)) {
		try {
			const out = execFileSync(python, ["-c", "import ontosvc, os; print(os.path.dirname(ontosvc.__file__))"], {
				encoding: "utf8",
				stdio: ["ignore", "pipe", "ignore"],
			});
			return join(out.trim(), "static", "app");
		} catch {
			// next interpreter
		}
	}
	return undefined;
}

const candidates = [process.env.ARGUS_CORE_STATIC, installed()].filter(Boolean);
const source = candidates.find((dir) => existsSync(join(dir, "index.html")));
const publicDir = join(edge, "public");

rmSync(publicDir, { recursive: true, force: true });
mkdirSync(publicDir, { recursive: true });
if (source === undefined) {
	writeFileSync(
		join(publicDir, "index.html"),
		"<!doctype html><title>Argus</title><p>Workbench UI not synced: argus-core is not installed.</p>\n",
	);
	console.warn("sync-assets: no argus-core UI found (set ARGUS_CORE_STATIC or pip install -e .); wrote a placeholder");
} else {
	cpSync(source, join(publicDir, "app"), { recursive: true });
	cpSync(join(source, "index.html"), join(publicDir, "index.html"));
	console.log(`sync-assets: copied ${source} to ${publicDir}`);
}
