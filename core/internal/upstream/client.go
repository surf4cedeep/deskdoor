package upstream

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"deskdoor/core/internal/vault"
)

const (
	MCPProtocolVersion       = "2025-03-26"
	MaxCallPayloadBytes      = 128 * 1024 // Teto rígido de 128 KB por chamada (args e retorno)
	MaxWireMessageBytes      = 2 * 1024 * 1024
	DefaultCallTimeout       = 60 * time.Second
	DefaultConnectTimeout    = 15 * time.Second
	MaxConcurrentPerUpstream = 4
	MaxConcurrentPerSession  = 8

	truncationNotice = "\n[truncado: limite de 128 KB por chamada do DeskDoor]"
)

var (
	ErrStdioBlockedUnderElevation = errors.New("MCP local (stdio) bloqueado sob UAC/root até haver spawn des-elevado comprovado")
	ErrPayloadTooLarge            = errors.New("payload da chamada excede o teto de 128 KB do DeskDoor")
	ErrServerRequestRejected      = errors.New("sampling e requisições server-to-client são rejeitadas pelo DeskDoor")
	ErrTransportNotImplemented    = errors.New("transporte remoto Streamable HTTP ainda não ativado nesta fase")
)

type ToolContent struct {
	Type     string `json:"type"`
	Text     string `json:"text,omitempty"`
	MimeType string `json:"mimeType,omitempty"`
	Data     string `json:"data,omitempty"`
}

type CallResult struct {
	Content   []ToolContent `json:"content"`
	IsError   bool          `json:"isError,omitempty"`
	Truncated bool          `json:"-"`
}

type ServerInfo struct {
	Name    string `json:"name,omitempty"`
	Version string `json:"version,omitempty"`
}

// Client é o contrato comum entre transporte stdio (Fase 2) e Streamable HTTP (Fase 4).
type Client interface {
	Initialize(ctx context.Context) (ServerInfo, error)
	ListTools(ctx context.Context) ([]LiveTool, error)
	CallTool(ctx context.Context, name string, args json.RawMessage) (CallResult, error)
	Close() error
	PID() int
}

type rpcRequest struct {
	JSONRPC string `json:"jsonrpc"`
	ID      int64  `json:"id,omitempty"`
	Method  string `json:"method"`
	Params  any    `json:"params,omitempty"`
}

type rpcErrorObj struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

type rpcEnvelope struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method,omitempty"`
	Params  json.RawMessage `json:"params,omitempty"`
	Result  json.RawMessage `json:"result,omitempty"`
	Error   *rpcErrorObj    `json:"error,omitempty"`
}

type rpcErrorReply struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Error   rpcErrorObj     `json:"error"`
}

// ValidateCallArgsSize impede chamadas com argumentos maiores que o teto (128 KB).
func ValidateCallArgsSize(args json.RawMessage, maxBytes int) error {
	if maxBytes <= 0 {
		maxBytes = MaxCallPayloadBytes
	}
	if len(args) > maxBytes {
		return fmt.Errorf("%w (%d > %d bytes)", ErrPayloadTooLarge, len(args), maxBytes)
	}
	return nil
}

// CapCallResult redige segredos ativos e aplica o teto de 128 KB ao conteúdo devolvido.
func CapCallResult(res CallResult, maxBytes int, redactor *vault.Redactor) CallResult {
	if maxBytes <= 0 {
		maxBytes = MaxCallPayloadBytes
	}
	if len(res.Content) == 0 {
		return res
	}

	out := CallResult{
		IsError:   res.IsError,
		Truncated: res.Truncated,
		Content:   make([]ToolContent, 0, len(res.Content)),
	}

	remaining := maxBytes
	for _, item := range res.Content {
		c := item
		if redactor != nil {
			c.Text = redactor.Scrub(c.Text)
			c.Data = redactor.Scrub(c.Data)
		}

		// Converte blocos não-texto sem texto para descrição segura ou mede ambos.
		itemBytes := len(c.Text) + len(c.Data)
		if itemBytes <= remaining {
			out.Content = append(out.Content, c)
			remaining -= itemBytes
			continue
		}

		out.Truncated = true
		if remaining <= 0 {
			break
		}

		budget := remaining
		if c.Text != "" {
			if budget > len(truncationNotice) {
				c.Text = truncateUTF8(c.Text, budget-len(truncationNotice)) + truncationNotice
			} else {
				c.Text = truncateUTF8(truncationNotice, budget)
			}
			c.Data = ""
			out.Content = append(out.Content, c)
		} else if c.Data != "" {
			c.Type = "text"
			c.Data = ""
			c.Text = strings.TrimPrefix(truncationNotice, "\n")
			out.Content = append(out.Content, c)
		}
		remaining = 0
		break
	}

	if out.Truncated && len(out.Content) == 0 {
		out.Content = []ToolContent{{
			Type: "text",
			Text: strings.TrimPrefix(truncationNotice, "\n"),
		}}
	}
	return out
}

// ResultPreviewText gera um resumo textual curto para o Stream Cronológico.
func ResultPreviewText(res CallResult, maxBytes int) string {
	if maxBytes <= 0 {
		maxBytes = 8192
	}
	var parts []string
	for _, c := range res.Content {
		if c.Text != "" {
			parts = append(parts, c.Text)
		} else if c.Type != "" {
			parts = append(parts, fmt.Sprintf("[%s]", c.Type))
		}
	}
	joined := strings.Join(parts, "\n")
	if len(joined) > maxBytes {
		return truncateUTF8(joined, maxBytes) + "\n…"
	}
	return joined
}

func truncateUTF8(s string, maxBytes int) string {
	if maxBytes <= 0 {
		return ""
	}
	if len(s) <= maxBytes {
		return s
	}
	n := maxBytes
	for n > 0 && !utf8.ValidString(s[:n]) {
		n--
	}
	return s[:n]
}

func parseRPCIntID(raw json.RawMessage) (int64, bool) {
	if len(raw) == 0 {
		return 0, false
	}
	var id int64
	if err := json.Unmarshal(raw, &id); err != nil {
		return 0, false
	}
	return id, true
}

func hasNonNullID(raw json.RawMessage) bool {
	s := strings.TrimSpace(string(raw))
	return s != "" && s != "null"
}
