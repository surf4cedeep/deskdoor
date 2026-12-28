import { execSync } from "node:child_process";
import { dirname, resolve } from "node:path";
import { fileURLToPath } from "node:url";
import { remapRustflags } from "./rustflags.mjs";

const root = resolve(dirname(fileURLToPath(import.meta.url)), "..");

console.log("[build-desktop] tauri build --no-bundle (release, paths remapped)...");
execSync("npm --prefix desktop run tauri build -- --no-bundle", {
  cwd: root,
  env: { ...process.env, RUSTFLAGS: remapRustflags(root, "deskdoor.pdb") },
  stdio: "inherit",
});
