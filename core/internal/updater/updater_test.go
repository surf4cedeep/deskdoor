package updater

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
)

func TestSignedManifestCheckDownloadTamperAndApproval(t *testing.T) {
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	pubHex := hex.EncodeToString(pub)

	payload := []byte("deskdoor-signed-installer-payload-v0.2.0")
	sum := sha256.Sum256(payload)
	sumHex := hex.EncodeToString(sum[:])

	var serveTamperedArtifact bool
	var serveTamperedManifest bool
	var srvURL string

	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/manifest.json":
			m := Manifest{
				Version:     "0.2.0",
				PublishedAt: "2026-12-27T17:00:00Z",
				Notes:       "Release de teste assinado",
				Artifacts: map[string]Artifact{
					platformKey(): {
						URL:    srvURL + "/DeskDoor-Setup.exe",
						SHA256: sumHex,
						Size:   int64(len(payload)),
					},
				},
			}
			env, _ := SignEnvelope(m, priv)
			if serveTamperedManifest {
				env.ManifestJSON = strings.Replace(env.ManifestJSON, "0.2.0", "0.2.1", 1)
			}
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(env)

		case "/DeskDoor-Setup.exe":
			if serveTamperedArtifact {
				_, _ = w.Write([]byte("deskdoor-TAMPERED-installer-payload-020"))
				return
			}
			_, _ = w.Write(payload)
		default:
			http.NotFound(w, r)
		}
	}))
	defer ts.Close()
	srvURL = ts.URL

	cfg := Config{
		CurrentVersion: "0.1.0",
		ManifestURL:    srvURL + "/manifest.json",
		PublicKeyHex:   pubHex,
	}

	// 1. Check válido com assinatura Ed25519 íntegra
	chk, err := Check(context.Background(), cfg)
	if err != nil {
		t.Fatalf("Check falhou: %v", err)
	}
	if !chk.Available || !chk.SignatureVerified || chk.LatestVersion != "0.2.0" {
		t.Fatalf("Check inesperado: %+v", chk)
	}

	// 2. Download sem aprovação explícita DEVE falhar
	if _, err := DownloadAndVerify(context.Background(), cfg, false); err == nil {
		t.Fatal("esperava erro quando approved=false")
	}

	// 3. Download aprovado com artefato íntegro DEVE passar e verificar SHA-256
	dl, err := DownloadAndVerify(context.Background(), cfg, true)
	if err != nil {
		t.Fatalf("DownloadAndVerify falhou: %v", err)
	}
	defer os.RemoveAll(dl.Path)
	if !dl.Verified || dl.SHA256 != sumHex || dl.Size != int64(len(payload)) {
		t.Fatalf("DownloadResult inesperado: %+v", dl)
	}

	// 4. Artefato adulterado (SHA-256 divergente) DEVE falhar fechado
	serveTamperedArtifact = true
	if _, err := DownloadAndVerify(context.Background(), cfg, true); err == nil {
		t.Fatal("esperava rejeição de artefato com SHA-256 adulterado")
	}
	serveTamperedArtifact = false

	// 5. Manifesto adulterado (assinatura Ed25519 inválida) DEVE falhar fechado
	serveTamperedManifest = true
	if _, err := Check(context.Background(), cfg); err == nil {
		t.Fatal("esperava rejeição de manifesto com assinatura adulterada")
	}
	serveTamperedManifest = false

	// 6. Downgrade (versão atual >= manifesto) não reporta atualização disponível
	cfgSame := cfg
	cfgSame.CurrentVersion = "0.2.0"
	chkSame, err := Check(context.Background(), cfgSame)
	if err != nil || chkSame.Available {
		t.Fatalf("não deveria reportar update disponível na mesma versão: err=%v chk=%+v", err, chkSame)
	}
}

// DD-04: variáveis DESKDOOR_UPDATE_* no ambiente são ignoradas — com
// Config vazia, o check segue fail-closed nos defaults embutidos, mesmo
// com env apontando para manifesto/chave do atacante.
func TestCheckIgnoresEnvOverrides(t *testing.T) {
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	hit := false
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hit = true
		env, _ := SignEnvelope(Manifest{Version: "9.9.9"}, priv)
		_ = json.NewEncoder(w).Encode(env)
	}))
	defer ts.Close()

	t.Setenv("DESKDOOR_UPDATE_MANIFEST_URL", ts.URL+"/manifest.json")
	t.Setenv("DESKDOOR_UPDATE_PUBKEY_HEX", hex.EncodeToString(pub))

	// DefaultManifestURL é vazio (placeholder): fail-closed, sem fetch.
	if _, err := Check(context.Background(), Config{}); err == nil {
		t.Fatal("Check com env de atacante devia falhar fechado nos defaults")
	}
	if hit {
		t.Fatal("manifesto do env foi consultado: override de ambiente ainda ativo")
	}

	// Config explícita (testes) continua funcionando.
	chk, err := Check(context.Background(), Config{
		ManifestURL:  ts.URL + "/manifest.json",
		PublicKeyHex: hex.EncodeToString(pub),
	})
	if err != nil || !chk.SignatureVerified || chk.LatestVersion != "9.9.9" {
		t.Fatalf("Check com Config explícita falhou: chk=%+v err=%v", chk, err)
	}
}
