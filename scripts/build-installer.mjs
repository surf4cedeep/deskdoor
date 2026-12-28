import { execSync } from "node:child_process";
import { copyFileSync, existsSync } from "node:fs";
import { dirname, resolve } from "node:path";
import { remapRustflags } from "./rustflags.mjs";
import { fileURLToPath } from "node:url";

const root = resolve(dirname(fileURLToPath(import.meta.url)), "..");
const instaladorDir = resolve(root, "instalador");
const appBin = resolve(root, "desktop/src-tauri/target/release/deskdoor-desktop.exe");
const coreBin = resolve(root, "desktop/src-tauri/target/release/deskdoor-core.exe");

if (!existsSync(appBin) || !existsSync(coreBin)) {
  throw new Error(
    `Binários release ausentes (${appBin} ou ${coreBin}). Rode 'npm run build:desktop' primeiro.`
  );
}

console.log("[build-installer] compilando DeskDoor-Setup.exe (release)...");
execSync("cargo build --release --manifest-path Cargo.toml", {
  cwd: instaladorDir,
  env: { ...process.env, RUSTFLAGS: remapRustflags(root, "dd-setup.pdb") },
  stdio: "inherit",
});

const built = resolve(instaladorDir, "target/release/deskdoor-instalador.exe");
const dest = resolve(root, "DeskDoor-Setup.exe");
copyFileSync(built, dest);
console.log(`[build-installer] gerado: ${dest}`);
