package relay

import (
	"errors"
	"net"
	"net/url"
	"strings"
)

const (
	MaxRelayBodyBytes = 4 * 1024 * 1024
)

type CreateTunnelResponse struct {
	TunnelID      string `json:"tunnel_id"`
	TunnelSecret  string `json:"tunnel_secret"`
	PublicBaseURL string `json:"public_base_url"`
}

type ForwardedRequest struct {
	ID      string              `json:"id"`
	Method  string              `json:"method"`
	Path    string              `json:"path"`
	Query   string              `json:"query,omitempty"`
	Headers map[string][]string `json:"headers,omitempty"`
	Body    []byte              `json:"body,omitempty"`
}

type ForwardedResponse struct {
	StatusCode int                 `json:"status_code"`
	Headers    map[string][]string `json:"headers,omitempty"`
	Body       []byte              `json:"body,omitempty"`
}

// ValidateRelayURL exige HTTPS para servidores remotos; permite HTTP apenas em loopback local.
func ValidateRelayURL(raw string) (string, error) {
	trimmed := strings.TrimRight(strings.TrimSpace(raw), "/")
	if trimmed == "" {
		return "", errors.New("URL do relay é obrigatória")
	}
	u, err := url.Parse(trimmed)
	if err != nil || u.Host == "" {
		return "", errors.New("URL do relay inválida")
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
		return "", errors.New("relay remoto exige HTTPS (HTTP é permitido apenas em 127.0.0.1/localhost)")
	}
	return "", errors.New("esquema de URL inválido para relay (use https://)")
}
