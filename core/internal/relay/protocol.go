package relay

import (
	"errors"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

const (
	MaxRelayBodyBytes = 4 * 1024 * 1024
	// MaxCallTimeout é o teto de uma chamada pelo relay (DD-15): o
	// servidor corta em no máximo isso e o cliente propaga o mesmo
	// deadline ao core, então aprovação/execução tardia é cancelada
	// em vez de executar depois que o cliente já viu o timeout.
	MaxCallTimeout = 65 * time.Second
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
	// RemoteAddr é o endereço TCP real de quem chamou o relay,
	// preenchido pelo servidor (DD-05) — nunca de header. Vazio em
	// relay antigo: o cliente usa um fallback consciente.
	RemoteAddr string `json:"remote_addr,omitempty"`
	// DeadlineUnixMilli é quando o servidor desiste da chamada
	// (DD-15). O cliente clampa para no máximo MaxCallTimeout a
	// partir do recebimento e cancela aprovação/execução no core.
	DeadlineUnixMilli int64 `json:"deadline_unix_milli,omitempty"`
}

// ValidateRemoteAddr aceita só "ip:porta" com IP e porta válidos e
// devolve a forma canônica. Qualquer outra coisa é rejeitada: o
// RemoteAddr vira chave de rate limit e registro de auditoria no core.
func ValidateRemoteAddr(raw string) (string, bool) {
	host, port, err := net.SplitHostPort(strings.TrimSpace(raw))
	if err != nil {
		return "", false
	}
	ip := net.ParseIP(host)
	if ip == nil {
		return "", false
	}
	n, err := strconv.Atoi(port)
	if err != nil || n < 0 || n > 65535 {
		return "", false
	}
	return net.JoinHostPort(ip.String(), strconv.Itoa(n)), true
}

// forwardedHeaderNames são headers de proxy que quem chama pode
// forjar. O IP real viaja no campo RemoteAddr do protocolo, então
// estes são removidos nos dois lados (servidor e cliente).
var forwardedHeaderNames = []string{
	"X-Forwarded-For", "X-Forwarded-Host", "X-Forwarded-Proto",
	"X-Real-IP", "Forwarded",
}

// StripForwardedHeaders remove headers de proxy forjáveis de h.
func StripForwardedHeaders(h http.Header) {
	for _, name := range forwardedHeaderNames {
		h.Del(name)
	}
}

// IsSSEStreamRequest diz se é um GET pedindo stream SSE. O relay é
// request/response: stream não atravessa (405), o cliente MCP usa POST.
func IsSSEStreamRequest(method, accept string) bool {
	return method == http.MethodGet &&
		strings.Contains(strings.ToLower(accept), "text/event-stream")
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
