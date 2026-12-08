import { test } from "node:test";
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { Script } from "node:vm";

const root = new URL("..", import.meta.url).pathname;
const source = readFileSync(`${root}internal/onboard/page.go`, "utf8");

test("the onboarding page script compiles", () => {
  const html = source.match(/const pageHTML = `([\s\S]*?)`/)?.[1];
  assert.ok(html, "pageHTML not found in internal/onboard/page.go");
  const script = html.match(/<script nonce="\{\{NONCE\}\}">([\s\S]*?)<\/script>/)?.[1];
  assert.ok(script, "page script not found");
  for (const canPrompt of ["true", "false"]) {
    // Throws a SyntaxError if the page would not run in a browser.
    new Script(script.replaceAll("{{CAN_PROMPT}}", canPrompt), { filename: "onboard-page.js" });
  }
});
