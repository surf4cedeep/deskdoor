package main

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"deskdoor/core/internal/updater"
)

func writeKeyFile(t *testing.T, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "chave.txt")
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func assertNoLeak(t *testing.T, err error, secrets ...string) {
	t.Helper()
	if err == nil {
		t.Fatal("esperava erro")
	}
	for _, s := range secrets {
		if s != "" && strings.Contains(err.Error(), s) {
			t.Fatalf("erro vazou material da chave: %v", err)
		}
	}
}

// Arquivo rotulado (pública de 64 + privada de 128) carrega, valida
// contra a metade pública esperada e assina envelope verificável.
func TestLoadPrivateKeyFileLabeled(t *testing.T) {
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	content := "DeskDoor - chave de atualização (não compartilhar)\n" +
		"PUBLIC_KEY_HEX=" + hex.EncodeToString(pub) + "\n" +
		"PRIVATE_KEY_HEX=" + hex.EncodeToString(priv) + "\n"
	loaded, err := loadPrivateKeyFile(writeKeyFile(t, content), hex.EncodeToString(pub))
	if err != nil {
		t.Fatalf("loadPrivateKeyFile falhou: %v", err)
	}
	if !bytes.Equal(loaded, priv) {
		t.Fatal("chave carregada difere da original")
	}
	env, err := updater.SignEnvelope(updater.Manifest{Version: "0.1.2"}, loaded)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := updater.VerifyEnvelope(env, pub); err != nil {
		t.Fatalf("assinatura do -priv-file não verifica: %v", err)
	}
}

// Metade pública diferente da embutida: recusa sem vazar a chave.
func TestLoadPrivateKeyFileRejectsWrongPublicHalf(t *testing.T) {
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	otherPub, _, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	privHex := hex.EncodeToString(priv)
	content := "PUBLIC_KEY_HEX=" + hex.EncodeToString(pub) + "\nPRIVATE_KEY_HEX=" + privHex + "\n"
	_, err = loadPrivateKeyFile(writeKeyFile(t, content), hex.EncodeToString(otherPub))
	assertNoLeak(t, err, privHex, strings.ToUpper(privHex), hex.EncodeToString(priv.Seed()))
}

// Zero token, dois tokens ou sequência hex longa demais: falha fechado
// e o erro não contém nenhum token.
func TestLoadPrivateKeyFileRejectsAmbiguousOrMissing(t *testing.T) {
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	_, priv2, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	pubHex := hex.EncodeToString(pub)
	privHex := hex.EncodeToString(priv)
	priv2Hex := hex.EncodeToString(priv2)

	_, err = loadPrivateKeyFile(writeKeyFile(t, "PUBLIC_KEY_HEX="+pubHex+"\n"), pubHex)
	assertNoLeak(t, err, privHex)

	_, err = loadPrivateKeyFile(writeKeyFile(t, "A="+privHex+"\nB="+priv2Hex+"\n"), pubHex)
	assertNoLeak(t, err, privHex, priv2Hex)

	long := privHex + "ab"
	_, err = loadPrivateKeyFile(writeKeyFile(t, "PRIVATE_KEY_HEX="+long+"\n"), pubHex)
	assertNoLeak(t, err, privHex, long)

	_, err = loadPrivateKeyFile(filepath.Join(t.TempDir(), "nao-existe.txt"), pubHex)
	assertNoLeak(t, err, privHex)
}

// Compatibilidade: -priv-hex continua parseando (maiúsculas também) e
// erros nunca ecoam o valor; halves inconsistentes são recusadas.
func TestParsePrivateKeyHexCompat(t *testing.T) {
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	privHex := hex.EncodeToString(priv)
	for _, s := range []string{privHex, strings.ToUpper(privHex), "  " + privHex + "  "} {
		loaded, err := parsePrivateKeyHex(s)
		if err != nil || !bytes.Equal(loaded, priv) {
			t.Fatalf("parsePrivateKeyHex(%q...) falhou: %v", s[:8], err)
		}
	}
	_, err = parsePrivateKeyHex("xyz")
	assertNoLeak(t, err, privHex)

	broken := append(ed25519.PrivateKey{}, priv...)
	broken[len(broken)-1] ^= 0xff
	brokenHex := hex.EncodeToString(broken)
	_, err = parsePrivateKeyHex(brokenHex)
	assertNoLeak(t, err, brokenHex, hex.EncodeToString(broken.Seed()))
}

// Fluxo completo -priv-file: assina sem imprimir a chave em stdout e o
// envelope verifica com a chave pública embutida (apontada ao teste).
func TestRunSignsWithPrivFile(t *testing.T) {
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	old := updater.DefaultPublicKeyHex
	updater.DefaultPublicKeyHex = hex.EncodeToString(pub)
	t.Cleanup(func() { updater.DefaultPublicKeyHex = old })

	dir := t.TempDir()
	manifestPath := filepath.Join(dir, "manifest.json")
	if err := os.WriteFile(manifestPath, []byte(`{"version":"0.1.2","published_at":"2026-12-28T00:00:00Z","artifacts":{}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	privHex := hex.EncodeToString(priv)
	keyPath := writeKeyFile(t, "PUBLIC_KEY_HEX="+hex.EncodeToString(pub)+"\nPRIVATE_KEY_HEX="+privHex+"\n")
	outPath := filepath.Join(dir, "signed.json")

	var stdout bytes.Buffer
	if err := run([]string{"-in", manifestPath, "-priv-file", keyPath, "-out", outPath}, &stdout); err != nil {
		t.Fatalf("run -priv-file falhou: %v", err)
	}
	if strings.Contains(stdout.String(), privHex) {
		t.Fatal("stdout vazou a chave privada")
	}
	raw, err := os.ReadFile(outPath)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), privHex) {
		t.Fatal("signed.json vazou a chave privada")
	}
	var env updater.SignedEnvelope
	if err := json.Unmarshal(raw, &env); err != nil {
		t.Fatal(err)
	}
	m, err := updater.VerifyEnvelope(env, pub)
	if err != nil || m.Version != "0.1.2" {
		t.Fatalf("envelope assinado não verifica: m=%+v err=%v", m, err)
	}
}

// -priv-file e -priv-hex juntos (ou nenhum) é erro de uso, sem ecoar a
// chave passada em argv.
func TestRunRejectsAmbiguousKeySource(t *testing.T) {
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	privHex := hex.EncodeToString(priv)
	var stdout bytes.Buffer
	err = run([]string{"-in", "manifest.json", "-priv-file", "chave.txt", "-priv-hex", privHex}, &stdout)
	assertNoLeak(t, err, privHex)
	err = run([]string{"-in", "manifest.json"}, &stdout)
	assertNoLeak(t, err, privHex)
}
