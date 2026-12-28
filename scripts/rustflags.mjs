// Shared RUSTFLAGS for release builds: remap local filesystem paths out
// of the binaries (panic locations, debug info) so a build never leaks
// the builder's home directory or checkout path. Computed from the
// current machine, so nothing personal is committed to the repo.
import { homedir } from "node:os";
import { join } from "node:path";
import { resolve } from "node:path";

export function remapRustflags(root, pdbName) {
  const flags = [];
  const seen = new Set();
  const remap = (from, to) => {
    if (!from) return;
    const key = from.toLowerCase();
    if (seen.has(key)) return;
    seen.add(key);
    flags.push(`--remap-path-prefix=${from}=${to}`);
  };
  // General first, most specific last: rustc applies the last
  // matching remap, so the checkout/cargo/rustup prefixes must come
  // after the home directory they live under.
  remap(homedir(), "/home");
  remap(process.env.CARGO_HOME || join(homedir(), ".cargo"), "/cargo");
  remap(process.env.RUSTUP_HOME || join(homedir(), ".rustup"), "/rustup");
  remap(resolve(root), "/deskdoor");
  if (process.platform === "win32" && pdbName) {
    // The PDB path embedded in the PE debug directory is not covered
    // by --remap-path-prefix; pin it to a bare file name.
    flags.push(`-C link-arg=/PDBALTPATH:${pdbName}`);
  }
  const existing = process.env.RUSTFLAGS?.trim();
  return existing ? `${existing} ${flags.join(" ")}` : flags.join(" ");
}
