// deskdoor-sign assina o manifesto de atualização (signed.json) offline,
// na máquina do mantenedor. A chave privada nunca entra no repositório,
// no build nem em CI.
//
// Uso recomendado: -priv-file lê o arquivo rotulado da chave (ex.:
// linhas PUBLIC_KEY_HEX=/PRIVATE_KEY_HEX=), extrai o único token de
// 128 caracteres hex e recusa assinar se a metade pública não bater
// com a chave embutida no core. A chave nunca vai para argv nem para
// logs/erros. -priv-hex continua aceito por compatibilidade, mas argv
// é visível para outros processos: prefira -priv-file.
package main

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"os"
	"regexp"
	"strings"

	"deskdoor/core/internal/updater"
)

// Teto de leitura do arquivo da chave: rotulado e pequeno por desenho.
const maxPrivFileBytes = 64 * 1024

// Sequências hex maximais; só a de exatamente 128 chars é a chave
// privada (a pública rotulada tem 64 e é ignorada). Uma sequência
// maior que 128 não produz token: falha fechado.
var hexRunRE = regexp.MustCompile(`[0-9a-fA-F]+`)

func main() {
	if err := run(os.Args[1:], os.Stdout); err != nil {
		log.Fatal(err)
	}
}

func run(args []string, stdout io.Writer) error {
	fs := flag.NewFlagSet("deskdoor-sign", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	genKey := fs.Bool("genkey", false, "gera um novo par de chaves Ed25519 (hex) em stdout")
	inManifest := fs.String("in", "", "caminho do manifest JSON sem assinatura")
	privFile := fs.String("priv-file", "", "arquivo rotulado com a chave privada Ed25519 (recomendado)")
	privHex := fs.String("priv-hex", "", "chave privada Ed25519 em hex (128 chars; legado, visível em argv)")
	outFile := fs.String("out", "", "arquivo de saída para o envelope assinado")
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			fmt.Fprintln(stdout, "uso: deskdoor-sign -genkey  OU  deskdoor-sign -in manifest.json -priv-file <arquivo> [-out signed.json]")
			return nil
		}
		return fmt.Errorf("argumentos inválidos: %w", err)
	}

	if *genKey {
		pub, priv, err := ed25519.GenerateKey(rand.Reader)
		if err != nil {
			return err
		}
		fmt.Fprintf(stdout, "PUBLIC_KEY_HEX=%s\nPRIVATE_KEY_HEX=%s\n", hex.EncodeToString(pub), hex.EncodeToString(priv))
		return nil
	}

	if *inManifest == "" || (*privFile == "" && *privHex == "") || (*privFile != "" && *privHex != "") {
		return errors.New("uso: deskdoor-sign -genkey  OU  deskdoor-sign -in manifest.json -priv-file <arquivo> [-out signed.json]  (legado: -priv-hex <hex>; use um só)")
	}

	var priv ed25519.PrivateKey
	var err error
	if *privFile != "" {
		// Caminho seguro: a metade pública precisa bater com a chave
		// embutida, senão nenhum build aceitaria a assinatura.
		priv, err = loadPrivateKeyFile(*privFile, updater.DefaultPublicKeyHex)
	} else {
		priv, err = parsePrivateKeyHex(*privHex)
	}
	if err != nil {
		return err
	}

	raw, err := os.ReadFile(*inManifest)
	if err != nil {
		return err
	}
	var m updater.Manifest
	if err := json.Unmarshal(raw, &m); err != nil {
		return fmt.Errorf("manifest JSON inválido: %w", err)
	}
	env, err := updater.SignEnvelope(m, priv)
	if err != nil {
		return err
	}
	out, err := json.MarshalIndent(env, "", "  ")
	if err != nil {
		return err
	}
	if *outFile != "" {
		return os.WriteFile(*outFile, append(out, '\n'), 0o600)
	}
	fmt.Fprintln(stdout, string(out))
	return nil
}

// loadPrivateKeyFile lê o arquivo rotulado da chave privada, extrai o
// único token de 128 caracteres hex e valida a chave contra a metade
// pública esperada. Erros nunca contêm o conteúdo do arquivo, o token
// nem o caminho.
func loadPrivateKeyFile(path, expectedPubHex string) (ed25519.PrivateKey, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, errors.New("não foi possível ler o arquivo da chave privada (-priv-file)")
	}
	defer f.Close()
	content, err := io.ReadAll(io.LimitReader(f, maxPrivFileBytes+1))
	if err != nil {
		return nil, errors.New("não foi possível ler o arquivo da chave privada (-priv-file)")
	}
	defer clear(content)
	if len(content) > maxPrivFileBytes {
		return nil, errors.New("arquivo da chave privada excede o tamanho máximo permitido")
	}
	token, err := extractPrivateKeyToken(content)
	if err != nil {
		return nil, err
	}
	priv, err := parsePrivateKeyHex(token)
	if err != nil {
		return nil, err
	}
	if err := validatePrivateKey(priv, expectedPubHex); err != nil {
		return nil, err
	}
	return priv, nil
}

// extractPrivateKeyToken devolve o único token de exatamente 128
// caracteres hex do arquivo rotulado; zero ou mais de um falha fechado.
func extractPrivateKeyToken(content []byte) (string, error) {
	var found []string
	for _, tok := range hexRunRE.FindAllString(string(content), -1) {
		if len(tok) == 2*ed25519.PrivateKeySize {
			found = append(found, tok)
		}
	}
	switch len(found) {
	case 1:
		return found[0], nil
	case 0:
		return "", errors.New("arquivo da chave privada sem token de 128 caracteres hex")
	default:
		return "", errors.New("arquivo da chave privada com mais de um token de 128 caracteres hex; esperado exatamente um")
	}
}

// parsePrivateKeyHex decodifica a chave privada hex (128 chars) e exige
// consistência interna seed/metade pública. Nunca ecoa o valor.
func parsePrivateKeyHex(s string) (ed25519.PrivateKey, error) {
	raw, err := hex.DecodeString(strings.TrimSpace(s))
	if err != nil || len(raw) != ed25519.PrivateKeySize {
		return nil, errors.New("chave privada inválida (esperados 128 caracteres hex)")
	}
	priv := ed25519.PrivateKey(raw)
	if err := validatePrivateKey(priv, ""); err != nil {
		return nil, err
	}
	return priv, nil
}

// validatePrivateKey confere que a seed deriva a metade pública da
// chave e, se expectedPubHex for dado, que ela é a chave esperada
// (a embutida no core). Erros nunca contêm material da chave.
func validatePrivateKey(priv ed25519.PrivateKey, expectedPubHex string) error {
	if len(priv) != ed25519.PrivateKeySize {
		return errors.New("chave privada inválida (esperados 128 caracteres hex)")
	}
	derived := ed25519.NewKeyFromSeed(priv.Seed())
	if subtle.ConstantTimeCompare(derived, priv) != 1 {
		return errors.New("chave privada inconsistente (seed não corresponde à metade pública); assinatura recusada")
	}
	if strings.TrimSpace(expectedPubHex) == "" {
		return nil
	}
	expected, err := updater.ParsePublicKeyHex(expectedPubHex)
	if err != nil {
		return errors.New("chave pública esperada inválida; assinatura recusada")
	}
	pub, ok := priv.Public().(ed25519.PublicKey)
	if !ok || subtle.ConstantTimeCompare(pub, expected) != 1 {
		return errors.New("chave privada não corresponde à chave pública embutida; assinatura recusada")
	}
	return nil
}
