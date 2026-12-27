import { execSync } from "node:child_process";
import { mkdirSync } from "node:fs";
import { dirname, resolve } from "node:path";
import { fileURLToPath } from "node:url";

const root = resolve(dirname(fileURLToPath(import.meta.url)), "..");
const coreDir = resolve(root, "core");
const outDir = resolve(root, "desktop/src-tauri/binaries");

mkdirSync(outDir, { recursive: true });

const MATRIX = [
  {
    triple: "x86_64-pc-windows-msvc",
    goos: "windows",
    goarch: "amd64",
    ext: ".exe",
  },
  {
    triple: "x86_64-unknown-linux-gnu",
    goos: "linux",
    goarch: "amd64",
    ext: "",
  },
];

// Garante também o target host atual caso seja diferente (ex.: aarch64).
try {
  const rustcInfo = execSync("rustc -vV", { encoding: "utf8" });
  const match = rustcInfo.match(/^host:\s+(.+)$/m);
  if (match) {
    const hostTriple = match[1].trim();
    if (!MATRIX.some((m) => m.triple === hostTriple)) {
      const goos = hostTriple.includes("windows") ? "windows" : "linux";
      const goarch = hostTriple.includes("aarch64") ? "arm64" : "amd64";
      const ext = goos === "windows" ? ".exe" : "";
      MATRIX.push({ triple: hostTriple, goos, goarch, ext });
    }
  }
} catch {
  // segue com a matriz padrão Windows + Linux
}

for (const target of MATRIX) {
  const outBin = resolve(outDir, `deskdoor-core-${target.triple}${target.ext}`);
  console.log(
    `[build-core] compilando Go (${target.goos}/${target.goarch}) -> ${outBin}`
  );
  execSync(`go build -trimpath -ldflags="-s -w" -o "${outBin}" ./cmd/deskdoor-core`, {
    cwd: coreDir,
    env: {
      ...process.env,
      CGO_ENABLED: "0",
      GOOS: target.goos,
      GOARCH: target.goarch,
    },
    stdio: "inherit",
  });
}
