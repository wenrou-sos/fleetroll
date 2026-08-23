import { access, readFile } from "node:fs/promises";

const required = ["index.html", "styles.css", "app.js", "web.go"];
await Promise.all(required.map((file) => access(new URL(file, import.meta.url))));

const html = await readFile(new URL("index.html", import.meta.url), "utf8");
for (const asset of ["/styles.css", "/app.js"]) {
  if (!html.includes(asset)) throw new Error(`index.html does not reference ${asset}`);
}

await import("./app.js");
console.log("FleetRoll frontend verified");

