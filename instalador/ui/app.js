const invoke = window.__TAURI__?.core?.invoke;
const listen = window.__TAURI__?.event?.listen;
const $ = (id) => document.getElementById(id);
const params = new URLSearchParams(location.search);

document.querySelectorAll("[data-icone]").forEach((el) => {
  const img = document.createElement("img");
  img.src = "assets/deskdoor.png";
  img.width = 44;
  img.height = 44;
  img.alt = "";
  img.className = "icone-img";
  el.replaceChildren(img);
});

function mostrar(id) {
  for (const s of [
    "estado-instalar",
    "estado-instalando",
    "estado-pronto",
    "estado-desinstalar",
  ]) {
    $(s).classList.toggle("oculto", s !== id);
  }
}

function progresso(pct, etapa) {
  $("barra").style.width = pct + "%";
  $("pct").textContent = pct + "%";
  if (etapa) $("etapa").textContent = etapa;
}

async function iniciar() {
  if (invoke) {
    try {
      const v = await invoke("versao");
      if (v) $("versao-texto").textContent = "Versão " + v;
    } catch (_) {}
  }

  const previa = params.get("estado");
  if (previa === "instalar") return mostrar("estado-instalar");
  if (previa === "desinstalar") return mostrar("estado-desinstalar");
  if (previa === "pronto") return mostrar("estado-pronto");
  if (previa === "instalando") {
    mostrar("estado-instalando");
    return progresso(64, "Instalando");
  }
  if (previa === "termos") {
    $("modal-termos").classList.remove("oculto");
    return;
  }

  if (!invoke) return;
  try {
    if ((await invoke("modo")) === "desinstalar") {
      mostrar("estado-desinstalar");
    }
  } catch (_) {}
}

$("btn-instalar").addEventListener("click", async () => {
  $("erro").classList.add("oculto");
  mostrar("estado-instalando");
  progresso(2, "Preparando");
  try {
    await invoke("comecar_instalacao");
    progresso(100, "Tudo pronto.");
    mostrar("estado-pronto");
  } catch (erro) {
    $("erro").textContent = "Não foi possível instalar: " + erro;
    $("erro").classList.remove("oculto");
    setTimeout(() => mostrar("estado-instalar"), 3200);
  }
});

$("btn-abrir").addEventListener("click", () => invoke?.("abrir_app"));
$("btn-desinstalar").addEventListener("click", () => {
  $("btn-desinstalar").disabled = true;
  invoke?.("comecar_desinstalacao", {
    apagarDados: $("apagar-dados").checked,
  });
});
$("btn-cancelar").addEventListener("click", () => invoke?.("fechar"));
$("btn-cancelar-desinstalar").addEventListener("click", () => invoke?.("fechar"));
$("btn-fechar").addEventListener("click", () => invoke?.("fechar"));
$("link-termos").addEventListener("click", () =>
  $("modal-termos").classList.remove("oculto")
);
$("btn-fechar-termos").addEventListener("click", () =>
  $("modal-termos").classList.add("oculto")
);
$("modal-termos").addEventListener("click", (e) => {
  if (e.target === $("modal-termos")) {
    $("modal-termos").classList.add("oculto");
  }
});

listen?.("progresso", (e) => progresso(e.payload.pct, e.payload.etapa));
iniciar();
