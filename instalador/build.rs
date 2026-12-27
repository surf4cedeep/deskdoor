use std::io::Write;
use std::path::{Path, PathBuf};

fn comprimir_arquivo(origem: &Path, destino: &Path) -> u64 {
    let bruto = std::fs::read(origem)
        .unwrap_or_else(|e| panic!("payload nao encontrado em {}: {e}", origem.display()));
    let mut enc = flate2::write::ZlibEncoder::new(Vec::new(), flate2::Compression::best());
    enc.write_all(&bruto).expect("erro comprimindo payload");
    let comprimido = enc.finish().expect("erro finalizando compressao");
    std::fs::write(destino, &comprimido).expect("erro gravando payload comprimido");
    bruto.len() as u64
}

fn main() {
    let manifest_dir = PathBuf::from(env!("CARGO_MANIFEST_DIR"));
    let out_dir = PathBuf::from(std::env::var("OUT_DIR").expect("OUT_DIR ausente"));

    println!("cargo:rerun-if-changed=icons/icon.ico");
    println!("cargo:rerun-if-changed=tauri.conf.json");
    println!("cargo:rerun-if-changed=ui/index.html");
    println!("cargo:rerun-if-changed=ui/estilo.css");
    println!("cargo:rerun-if-changed=ui/app.js");
    println!("cargo:rerun-if-changed=ui/assets/deskdoor.png");

    let app_bin = manifest_dir.join("../desktop/src-tauri/target/release/deskdoor-desktop.exe");
    let core_bin = manifest_dir.join("../desktop/src-tauri/target/release/deskdoor-core.exe");

    println!("cargo:rerun-if-changed={}", app_bin.display());
    println!("cargo:rerun-if-changed={}", core_bin.display());

    let app_bytes = comprimir_arquivo(&app_bin, &out_dir.join("payload_app.zlib"));
    let core_bytes = comprimir_arquivo(&core_bin, &out_dir.join("payload_core.zlib"));

    let meta = format!(
        "const PAYLOAD_APP_BYTES: u64 = {app_bytes};\n\
         const PAYLOAD_CORE_BYTES: u64 = {core_bytes};\n\
         const PAYLOAD_TOTAL_BYTES: u64 = {};\n",
        app_bytes + core_bytes
    );
    std::fs::write(out_dir.join("payload_meta.rs"), meta).expect("erro gravando payload_meta.rs");

    tauri_build::build()
}
