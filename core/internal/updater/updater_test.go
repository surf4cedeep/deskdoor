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
// Config vazia, o check usa só os defaults embutidos (URL + chave),
// mesmo com env apontando para manifesto/chave do atacante.
func TestCheckIgnoresEnvOverrides(t *testing.T) {
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	attackerPub, attackerPriv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}

	legitHit := false
	legit := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		legitHit = true
		env, _ := SignEnvelope(Manifest{Version: "9.9.9"}, priv)
		_ = json.NewEncoder(w).Encode(env)
	}))
	defer legit.Close()

	attackerHit := false
	attacker := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		attackerHit = true
		env, _ := SignEnvelope(Manifest{Version: "9.9.9"}, attackerPriv)
		_ = json.NewEncoder(w).Encode(env)
	}))
	defer attacker.Close()

	// Defaults embutidos apontados para o servidor legítimo do teste;
	// o env tenta desviar para o do atacante e deve ser ignorado.
	oldURL, oldKey := DefaultManifestURL, DefaultPublicKeyHex
	DefaultManifestURL = legit.URL + "/signed.json"
	DefaultPublicKeyHex = hex.EncodeToString(pub)
	t.Cleanup(func() { DefaultManifestURL, DefaultPublicKeyHex = oldURL, oldKey })

	t.Setenv("DESKDOOR_UPDATE_MANIFEST_URL", attacker.URL+"/signed.json")
	t.Setenv("DESKDOOR_UPDATE_PUBKEY_HEX", hex.EncodeToString(attackerPub))

	chk, err := Check(context.Background(), Config{})
	if err != nil || !chk.SignatureVerified || chk.LatestVersion != "9.9.9" {
		t.Fatalf("Check nos defaults embutidos falhou: chk=%+v err=%v", chk, err)
	}
	if !legitHit {
		t.Fatal("manifesto dos defaults embutidos não foi consultado")
	}
	if attackerHit {
		t.Fatal("manifesto do env foi consultado: override de ambiente ainda ativo")
	}
}

// URL ativa desde a v0.1.2: signed.json da release mais recente no
// GitHub. Builds 0.1.0/0.1.1 não têm URL e atualizam manualmente.
func TestDefaultManifestURL(t *testing.T) {
	const want = "https://github.com/surf4cedeep/deskdoor/releases/latest/download/signed.json"
	if DefaultManifestURL != want {
		t.Fatalf("DefaultManifestURL = %q, esperado %q", DefaultManifestURL, want)
	}
	if _, err := ValidateUpdateURL(DefaultManifestURL); err != nil {
		t.Fatalf("DefaultManifestURL rejeitada pela validação: %v", err)
	}
	if CurrentVersion != "0.1.3" {
		t.Fatalf("CurrentVersion = %q, esperado 0.1.3", CurrentVersion)
	}
	if _, err := ParsePublicKeyHex(DefaultPublicKeyHex); err != nil {
		t.Fatalf("DefaultPublicKeyHex inválida: %v", err)
	}
}

// Assinatura válida verifica; qualquer adulteração falha fechado.
func TestVerifyEnvelopeTamperFailClosed(t *testing.T) {
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	env, err := SignEnvelope(Manifest{Version: "0.1.2"}, priv)
	if err != nil {
		t.Fatal(err)
	}
	m, err := VerifyEnvelope(env, pub)
	if err != nil || m.Version != "0.1.2" {
		t.Fatalf("envelope íntegro rejeitado: m=%+v err=%v", m, err)
	}

	tamperedManifest := env
	tamperedManifest.ManifestJSON = strings.Replace(env.ManifestJSON, "0.1.2", "9.9.9", 1)
	if _, err := VerifyEnvelope(tamperedManifest, pub); err == nil {
		t.Fatal("manifesto adulterado aceito")
	}

	tamperedSig := env
	sig := []byte(env.SignatureBase64)
	if sig[0] == 'A' {
		sig[0] = 'B'
	} else {
		sig[0] = 'A'
	}
	tamperedSig.SignatureBase64 = string(sig)
	if _, err := VerifyEnvelope(tamperedSig, pub); err == nil {
		t.Fatal("assinatura adulterada aceita")
	}

	otherPub, _, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := VerifyEnvelope(env, otherPub); err == nil {
		t.Fatal("envelope aceito com chave pública errada")
	}

	if _, err := VerifyEnvelope(SignedEnvelope{}, pub); err == nil {
		t.Fatal("envelope vazio aceito")
	}
}
