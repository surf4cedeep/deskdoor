package main

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"flag"
	"fmt"
	"log"
	"os"

	"deskdoor/core/internal/updater"
)

func main() {
	genKey := flag.Bool("genkey", false, "gera um novo par de chaves Ed25519 (hex) em stdout")
	inManifest := flag.String("in", "", "caminho do manifest JSON sem assinatura")
	privHex := flag.String("priv-hex", "", "chave privada Ed25519 em hex (128 chars)")
	outFile := flag.String("out", "", "arquivo de saída para o envelope assinado")
	flag.Parse()

	if *genKey {
		pub, priv, err := ed25519.GenerateKey(rand.Reader)
		if err != nil {
			log.Fatal(err)
		}
		fmt.Printf("PUBLIC_KEY_HEX=%s\nPRIVATE_KEY_HEX=%s\n", hex.EncodeToString(pub), hex.EncodeToString(priv))
		return
	}

	if *inManifest == "" || *privHex == "" {
		log.Fatal("uso: deskdoor-sign -genkey  OU  deskdoor-sign -in manifest.json -priv-hex <hex> [-out signed.json]")
	}
	privBytes, err := hex.DecodeString(*privHex)
	if err != nil || len(privBytes) != ed25519.PrivateKeySize {
		log.Fatal("priv-hex inválido (esperados 128 caracteres hex)")
	}
	raw, err := os.ReadFile(*inManifest)
	if err != nil {
		log.Fatal(err)
	}
	var m updater.Manifest
	if err := json.Unmarshal(raw, &m); err != nil {
		log.Fatalf("manifest JSON inválido: %v", err)
	}
	env, err := updater.SignEnvelope(m, ed25519.PrivateKey(privBytes))
	if err != nil {
		log.Fatal(err)
	}
	out, err := json.MarshalIndent(env, "", "  ")
	if err != nil {
		log.Fatal(err)
	}
	if *outFile != "" {
		if err := os.WriteFile(*outFile, append(out, '\n'), 0o600); err != nil {
			log.Fatal(err)
		}
		return
	}
	fmt.Println(string(out))
}
