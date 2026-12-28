package updater

import (
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"
)

// Constantes configuráveis em build time via -ldflags "-X ...".
// A chave privada Ed25519 NUNCA entra no binário nem no repositório.
var (
	CurrentVersion = "0.1.2"
	// URL ativa desde a v0.1.2: signed.json da release mais recente
	// no GitHub. Cada release anexa o seu signed.json assinado;
	// builds 0.1.0/0.1.1 não têm URL e atualizam manualmente.
	// Assinatura verificada antes de decodificar; download só com
	// aprovação explícita e o instalador nunca é auto-executado.
	DefaultManifestURL = "https://github.com/surf4cedeep/deskdoor/releases/latest/download/signed.json"
	// Chave publica Ed25519 do mantenedor (gerada em 2026-12-27; a
	// privada fica offline, fora do repositorio, e nunca entra no build).
	DefaultPublicKeyHex = "c2f5b9c8a866fb905a06365fdc7074768f0e929929ec7fcd693196f8fc5da8b8"
)

const (
	maxManifestBytes = 256 * 1024
	maxArtifactBytes = 150 * 1024 * 1024 // 150 MB
)

type Artifact struct {
	URL    string `json:"url"`
	SHA256 string `json:"sha256"`
	Size   int64  `json:"size"`
}

type Manifest struct {
	Version     string              `json:"version"`
	PublishedAt string              `json:"published_at"`
	Notes       string              `json:"notes,omitempty"`
	Artifacts   map[string]Artifact `json:"artifacts"`
}

// SignedEnvelope carrega os bytes exatos do manifesto + assinatura Ed25519 em base64.
type SignedEnvelope struct {
	ManifestJSON    string `json:"manifest_json"`
	SignatureBase64 string `json:"signature_base64"`
}

type CheckResult struct {
	CurrentVersion    string `json:"current_version"`
	LatestVersion     string `json:"latest_version,omitempty"`
	Available         bool   `json:"available"`
	SignatureVerified bool   `json:"signature_verified"`
	PublishedAt       string `json:"published_at,omitempty"`
	Notes             string `json:"notes,omitempty"`
	Platform          string `json:"platform"`
	ArtifactURL       string `json:"artifact_url,omitempty"`
	ArtifactSHA256    string `json:"artifact_sha256,omitempty"`
	ArtifactSize      int64  `json:"artifact_size,omitempty"`
}

type DownloadResult struct {
	Version  string `json:"version"`
	Path     string `json:"path"`
	SHA256   string `json:"sha256"`
	Size     int64  `json:"size"`
	Verified bool   `json:"verified"`
}

type Config struct {
	CurrentVersion string
	ManifestURL    string
	PublicKeyHex   string
	Platform       string
	HTTPClient     *http.Client
}

func platformKey() string {
	return runtime.GOOS + "-" + runtime.GOARCH
}

// ValidateUpdateURL exige HTTPS para servidores remotos; permite HTTP apenas em loopback local.
func ValidateUpdateURL(raw string) (string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", errors.New("URL de atualização não configurada")
	}
	u, err := url.Parse(trimmed)
	if err != nil || u.Host == "" {
		return "", errors.New("URL de atualização inválida")
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme == "https" {
		return trimmed, nil
	}
	if scheme == "http" {
		host := strings.ToLower(u.Hostname())
		if host == "localhost" {
			return trimmed, nil
		}
		if ip := net.ParseIP(host); ip != nil && ip.IsLoopback() {
			return trimmed, nil
		}
		return "", errors.New("atualização remota exige HTTPS (HTTP permitido apenas em 127.0.0.1/localhost)")
	}
	return "", errors.New("esquema de URL inválido para atualização (use https://)")
}

func ParsePublicKeyHex(hexKey string) (ed25519.PublicKey, error) {
	raw, err := hex.DecodeString(strings.TrimSpace(hexKey))
	if err != nil || len(raw) != ed25519.PublicKeySize {
		return nil, errors.New("chave pública Ed25519 ausente ou inválida (esperados 64 caracteres hex)")
	}
	return ed25519.PublicKey(raw), nil
}

// SignEnvelope assina um Manifest com uma chave privada Ed25519 (usado em CI/release/testes).
func SignEnvelope(m Manifest, priv ed25519.PrivateKey) (SignedEnvelope, error) {
	raw, err := json.Marshal(m)
	if err != nil {
		return SignedEnvelope{}, err
	}
	sig := ed25519.Sign(priv, raw)
	return SignedEnvelope{
		ManifestJSON:    string(raw),
		SignatureBase64: base64.StdEncoding.EncodeToString(sig),
	}, nil
}

// VerifyEnvelope valida criptograficamente a assinatura Ed25519 antes de decodificar o manifesto.
func VerifyEnvelope(env SignedEnvelope, pub ed25519.PublicKey) (Manifest, error) {
	if len(pub) != ed25519.PublicKeySize {
		return Manifest{}, errors.New("chave pública Ed25519 inválida")
	}
	if strings.TrimSpace(env.ManifestJSON) == "" || strings.TrimSpace(env.SignatureBase64) == "" {
		return Manifest{}, errors.New("manifesto assinado incompleto (manifest_json ou signature_base64 ausente)")
	}
	sig, err := base64.StdEncoding.DecodeString(strings.TrimSpace(env.SignatureBase64))
	if err != nil || len(sig) != ed25519.SignatureSize {
		return Manifest{}, errors.New("assinatura Ed25519 malformada")
	}
	if !ed25519.Verify(pub, []byte(env.ManifestJSON), sig) {
		return Manifest{}, errors.New("assinatura Ed25519 inválida: manifesto rejeitado")
	}
	var m Manifest
	if err := json.Unmarshal([]byte(env.ManifestJSON), &m); err != nil {
		return Manifest{}, fmt.Errorf("manifesto JSON inválido: %w", err)
	}
	if strings.TrimSpace(m.Version) == "" {
		return Manifest{}, errors.New("manifesto sem campo version")
	}
	return m, nil
}

// CompareSemver retorna >0 se a > b, 0 se iguais, <0 se a < b.
func CompareSemver(a, b string) (int, error) {
	pa, err := parseSemver(a)
	if err != nil {
		return 0, err
	}
	pb, err := parseSemver(b)
	if err != nil {
		return 0, err
	}
	for i := 0; i < 3; i++ {
		if pa[i] != pb[i] {
			if pa[i] > pb[i] {
				return 1, nil
			}
			return -1, nil
		}
	}
	return 0, nil
}

func parseSemver(v string) ([3]int, error) {
	var out [3]int
	clean := strings.TrimPrefix(strings.TrimSpace(v), "v")
	if idx := strings.IndexAny(clean, "-+"); idx >= 0 {
		clean = clean[:idx]
	}
	parts := strings.Split(clean, ".")
	if len(parts) != 3 {
		return out, fmt.Errorf("versão semver inválida: %q", v)
	}
	for i := 0; i < 3; i++ {
		n, err := strconv.Atoi(parts[i])
		if err != nil || n < 0 {
			return out, fmt.Errorf("versão semver inválida: %q", v)
		}
		out[i] = n
	}
	return out, nil
}

// Check baixa e verifica a assinatura Ed25519 do manifesto sem baixar nenhum binário.
func Check(ctx context.Context, cfg Config) (CheckResult, error) {
	curVer := strings.TrimSpace(cfg.CurrentVersion)
	if curVer == "" {
		curVer = CurrentVersion
	}
	// Sem overrides por variável de ambiente: DESKDOOR_UPDATE_* no
	// ambiente do processo permitia apontar o manifesto e a chave de
	// verificação para um par auto-assinado, com endosso falso na UI
	// (DD-04). URL e chave vêm só de Config (testes) ou dos defaults
	// embutidos no build.
	manifestURL := strings.TrimSpace(cfg.ManifestURL)
	if manifestURL == "" {
		manifestURL = DefaultManifestURL
	}
	pubHex := strings.TrimSpace(cfg.PublicKeyHex)
	if pubHex == "" {
		pubHex = DefaultPublicKeyHex
	}
	plat := cfg.Platform
	if plat == "" {
		plat = platformKey()
	}

	validURL, err := ValidateUpdateURL(manifestURL)
	if err != nil {
		return CheckResult{CurrentVersion: curVer, Platform: plat}, err
	}
	pub, err := ParsePublicKeyHex(pubHex)
	if err != nil {
		return CheckResult{CurrentVersion: curVer, Platform: plat}, err
	}

	cli := cfg.HTTPClient
	if cli == nil {
		cli = &http.Client{Timeout: 20 * time.Second}
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, validURL, nil)
	if err != nil {
		return CheckResult{CurrentVersion: curVer, Platform: plat}, err
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Cache-Control", "no-cache")

	resp, err := cli.Do(req)
	if err != nil {
		return CheckResult{CurrentVersion: curVer, Platform: plat}, fmt.Errorf("falha consultando manifesto de atualização: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return CheckResult{CurrentVersion: curVer, Platform: plat}, fmt.Errorf("servidor de atualização retornou HTTP %d", resp.StatusCode)
	}

	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxManifestBytes+1))
	if err != nil {
		return CheckResult{CurrentVersion: curVer, Platform: plat}, err
	}
	if len(raw) > maxManifestBytes {
		return CheckResult{CurrentVersion: curVer, Platform: plat}, errors.New("manifesto excede tamanho máximo permitido")
	}

	var env SignedEnvelope
	if err := json.Unmarshal(raw, &env); err != nil {
		return CheckResult{CurrentVersion: curVer, Platform: plat}, fmt.Errorf("envelope de manifesto inválido: %w", err)
	}
	manifest, err := VerifyEnvelope(env, pub)
	if err != nil {
		return CheckResult{CurrentVersion: curVer, Platform: plat}, err
	}

	cmp, err := CompareSemver(manifest.Version, curVer)
	if err != nil {
		return CheckResult{CurrentVersion: curVer, Platform: plat}, err
	}

	res := CheckResult{
		CurrentVersion:    curVer,
		LatestVersion:     manifest.Version,
		Available:         cmp > 0,
		SignatureVerified: true,
		PublishedAt:       manifest.PublishedAt,
		Notes:             manifest.Notes,
		Platform:          plat,
	}

	if art, ok := manifest.Artifacts[plat]; ok {
		artURL, err := ValidateUpdateURL(art.URL)
		if err != nil {
			return CheckResult{CurrentVersion: curVer, Platform: plat}, fmt.Errorf("URL de artefato inválida no manifesto: %w", err)
		}
		shaHex := strings.ToLower(strings.TrimSpace(art.SHA256))
		if len(shaHex) != 64 {
			return CheckResult{CurrentVersion: curVer, Platform: plat}, errors.New("SHA-256 inválido no manifesto")
		}
		if _, err := hex.DecodeString(shaHex); err != nil {
			return CheckResult{CurrentVersion: curVer, Platform: plat}, errors.New("SHA-256 não-hexadecimal no manifesto")
		}
		if art.Size <= 0 || art.Size > maxArtifactBytes {
			return CheckResult{CurrentVersion: curVer, Platform: plat}, errors.New("tamanho de artefato inválido no manifesto")
		}
		res.ArtifactURL = artURL
		res.ArtifactSHA256 = shaHex
		res.ArtifactSize = art.Size
	} else if res.Available {
		res.Available = false
	}

	return res, nil
}

// DownloadAndVerify baixa o artefato SOMENTE após aprovação explícita do usuário,
// revalida o manifesto assinado e confere SHA-256 + tamanho em tempo constante.
func DownloadAndVerify(ctx context.Context, cfg Config, approved bool) (DownloadResult, error) {
	if !approved {
		return DownloadResult{}, errors.New("aprovação explícita do usuário é obrigatória para baixar atualização")
	}

	chk, err := Check(ctx, cfg)
	if err != nil {
		return DownloadResult{}, err
	}
	if !chk.Available || chk.ArtifactURL == "" {
		return DownloadResult{}, errors.New("nenhuma atualização compatível disponível para esta plataforma")
	}

	cli := cfg.HTTPClient
	if cli == nil {
		cli = &http.Client{Timeout: 5 * time.Minute}
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, chk.ArtifactURL, nil)
	if err != nil {
		return DownloadResult{}, err
	}
	resp, err := cli.Do(req)
	if err != nil {
		return DownloadResult{}, fmt.Errorf("falha baixando artefato de atualização: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return DownloadResult{}, fmt.Errorf("download da atualização retornou HTTP %d", resp.StatusCode)
	}

	dir, err := os.MkdirTemp("", "deskdoor-update-*")
	if err != nil {
		return DownloadResult{}, err
	}
	fileName := "DeskDoor-Setup.exe"
	if runtime.GOOS != "windows" {
		fileName = "deskdoor-update.bin"
	}
	destPath := filepath.Join(dir, fileName)
	f, err := os.OpenFile(destPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o700)
	if err != nil {
		_ = os.RemoveAll(dir)
		return DownloadResult{}, err
	}

	hasher := sha256.New()
	limited := io.LimitReader(resp.Body, chk.ArtifactSize+1)
	written, copyErr := io.Copy(io.MultiWriter(f, hasher), limited)
	closeErr := f.Close()
	if copyErr != nil || closeErr != nil {
		_ = os.RemoveAll(dir)
		if copyErr != nil {
			return DownloadResult{}, copyErr
		}
		return DownloadResult{}, closeErr
	}

	if written != chk.ArtifactSize {
		_ = os.RemoveAll(dir)
		return DownloadResult{}, fmt.Errorf("tamanho do arquivo baixado (%d) diverge do manifesto assinado (%d)", written, chk.ArtifactSize)
	}

	gotHex := strings.ToLower(hex.EncodeToString(hasher.Sum(nil)))
	if subtle.ConstantTimeCompare([]byte(gotHex), []byte(chk.ArtifactSHA256)) != 1 {
		_ = os.RemoveAll(dir)
		return DownloadResult{}, errors.New("SHA-256 do arquivo baixado diverge do manifesto assinado (arquivo descartado)")
	}

	return DownloadResult{
		Version:  chk.LatestVersion,
		Path:     destPath,
		SHA256:   gotHex,
		Size:     written,
		Verified: true,
	}, nil
}
