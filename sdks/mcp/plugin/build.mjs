// Builds plugins/claude/server.mjs from the same tools as the npm package.
import { fileURLToPath } from "node:url";
import { build } from "esbuild";

const path = (relative) => fileURLToPath(new URL(relative, import.meta.url));

await build({
  entryPoints: [path("../src/index.ts")],
  outfile: process.argv[2] ?? path("../../../plugins/claude/server.mjs"),
  absWorkingDir: path(".."),
  bundle: true,
  platform: "node",
  format: "esm",
  target: "node20",
  banner: { js: "// Generated from sdks/mcp by `npm run build:plugin`. Do not edit." },
  alias: {
    "@modelcontextprotocol/sdk/server/mcp.js": path("./sdk.ts"),
    "@modelcontextprotocol/sdk/server/stdio.js": path("./sdk.ts"),
    zod: path("./zod.ts"),
  },
  logLevel: "warning",
});
