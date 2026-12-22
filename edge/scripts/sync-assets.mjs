#!/usr/bin/env node
/**
 * Copies the workbench UI into ./public (git-ignored), which wrangler.jsonc serves as static assets.
 *
 * The UI belongs to argus-core . Source, first that exists:
 *   $ARGUS_CORE_STATIC      a folder with the UI, set by the edge image
 *   the pinned argus-core    written out with `go run ./tools/workbench` (go.mod names the commit)
 * The files land under public/app/ (the URLs the UI uses: /app/app.css, /app/js/main.js) and the UI's
 * index.html also becomes public/index.html, so `/` serves the workbench as the lab server does.
 * With no source it writes a placeholder index.html and exits 0.
 */
import { execFileSync } from "node:child_process";
import { cpSync, existsSync, mkdirSync, mkdtempSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { dirname, join, resolve } from "node:path";
import { fileURLToPath } from "node:url";

const edge = resolve(dirname(fileURLToPath(import.meta.url)), "..");

const pinned = mkdtempSync(join(tmpdir(), "workbench-"));

/** Writes the UI of the pinned argus-core into a temporary folder; undefined without Go. */
function fromGo() {
	try {
		execFileSync("go", ["run", "./tools/workbench", pinned], {
			cwd: resolve(edge, ".."),
			stdio: ["ignore", "ignore", "pipe"],
		});
		return pinned;
	} catch {
		return undefined;
	}
}

const given = process.env.ARGUS_CORE_STATIC;
const found = given && existsSync(join(given, "index.html")) ? given : fromGo();
const source = found && existsSync(join(found, "index.html")) ? found : undefined;
const publicDir = join(edge, "public");

rmSync(publicDir, { recursive: true, force: true });
mkdirSync(publicDir, { recursive: true });
if (source === undefined) {
	writeFileSync(
		join(publicDir, "index.html"),
		"<!doctype html><title>Argus</title><p>Workbench UI not synced: there is no Go to read argus-core with.</p>\n",
	);
	console.warn("sync-assets: no argus-core UI found (set ARGUS_CORE_STATIC or install Go); wrote a placeholder");
} else {
	cpSync(source, join(publicDir, "app"), { recursive: true });
	cpSync(join(source, "index.html"), join(publicDir, "index.html"));
	console.log(`sync-assets: copied ${source} to ${publicDir}`);
}
rmSync(pinned, { recursive: true, force: true });
