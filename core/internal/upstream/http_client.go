package upstream

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"deskdoor/core/internal/vault"
)

const (
	httpDeleteTimeout   = 2 * time.Second
	maxHTTPErrorBodyLen = 4096
	maxSameOriginRedir  = 3
)

// HTTPClient implementa MCP Streamable HTTP (spec 2025-03-26) somente para tools,
// com autenticação v1 em par único header/prefixo/segredo mantido em RAM e redigido em logs/erros.
type HTTPClient struct {
	alias           string
	endpointURL     string
	parsedOrigin    *url.URL
	auth            HTTPAuthConfig
	authMu          sync.RWMutex
	authSecret      []byte // mantido apenas em RAM durante a sessão e zerado no Close()
	redactor        *vault.Redactor
	maxCallBytes    int
	onSecurityAlert func(summary, detail string)

	transport *http.Transport
	client    *http.Client
	nextID    atomic.Int64

	sessionMu sync.RWMutex
	sessionID string

	closed    atomic.Bool
	closeOnce sync.Once
}

func newHTTPClient(
	_ context.Context,
	u *Upstream,
	authSecret []byte,
	redactor *vault.Redactor,
	maxCallBytes int,
	onSecurityAlert func(summary, detail string),
) (Client, error) {
	if u == nil || u.HTTP == nil {
		return nil, errors.New("configuração HTTP obrigatória")
	}
	if err := ValidateHTTPConfig(u.HTTP); err != nil {
		return nil, err
	}
	parsed, err := url.Parse(strings.TrimSpace(u.HTTP.URL))
	if err != nil {
		return nil, err
	}
	if u.HTTP.Auth.Enabled && len(authSecret) == 0 {
		return nil, errors.New("autenticação HTTP habilitada mas segredo não encontrado no cofre")
	}

	if maxCallBytes <= 0 {
		maxCallBytes = MaxCallPayloadBytes
	}
	if redactor == nil {
		redactor = vault.NewRedactor()
	}
	var secretCopy []byte
	if len(authSecret) > 0 {
		secretCopy = make([]byte, len(authSecret))
		copy(secretCopy, authSecret)
		redactor.Add(secretCopy)
	}

	tr := &http.Transport{
		Proxy: http.ProxyFromEnvironment,
		DialContext: (&net.Dialer{
			Timeout:   10 * time.Second,
			KeepAlive: 30 * time.Second,
		}).DialContext,
		TLSHandshakeTimeout:   10 * time.Second,
		ResponseHeaderTimeout: DefaultCallTimeout,
		IdleConnTimeout:       60 * time.Second,
		MaxIdleConnsPerHost:   MaxConcurrentPerUpstream,
	}

	c := &HTTPClient{
		alias:           u.Alias,
		endpointURL:     strings.TrimSpace(u.HTTP.URL),
		parsedOrigin:    parsed,
		auth:            u.HTTP.Auth,
		authSecret:      secretCopy,
		redactor:        redactor,
		maxCallBytes:    maxCallBytes,
		onSecurityAlert: onSecurityAlert,
		transport:       tr,
	}

	c.client = &http.Client{
		Transport: tr,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= maxSameOriginRedir {
				return errors.New("excesso de redirecionamentos HTTP")
			}
			// Bloqueia redirecionamento cross-origin ou downgrade HTTPS->HTTP para impedir vazamento do segredo.
			if !strings.EqualFold(req.URL.Scheme, c.parsedOrigin.Scheme) ||
				!strings.EqualFold(req.URL.Host, c.parsedOrigin.Host) {
				return fmt.Errorf("redirecionamento cross-origin bloqueado por segurança (%s -> %s)", c.parsedOrigin.Host, req.URL.Host)
			}
			return nil
		},
	}

	return c, nil
}

func (c *HTTPClient) PID() int { return 0 }

func (c *HTTPClient) Initialize(ctx context.Context) (ServerInfo, error) {
	params := map[string]any{
		"protocolVersion": MCPProtocolVersion,
		"capabilities":    map[string]any{}, // Só tools: sem sampling, sem roots, sem elicitation.
		"clientInfo": map[string]any{
			"name":    "deskdoor",
			"version": "0.2.0",
		},
	}
	env, err := c.doJSONRPC(ctx, "initialize", params, true)
	if err != nil {
		return ServerInfo{}, err
	}
	if env.Error != nil {
		return ServerInfo{}, fmt.Errorf("initialize erro (%d): %s", env.Error.Code, c.redactor.Scrub(env.Error.Message))
	}

	var initRes struct {
		ServerInfo ServerInfo `json:"serverInfo"`
	}
	_ = json.Unmarshal(env.Result, &initRes)

	// Notification notifications/initialized (best-effort conforme Streamable HTTP).
	_, _ = c.doJSONRPC(ctx, "notifications/initialized", nil, false)
	return initRes.ServerInfo, nil
}

func (c *HTTPClient) ListTools(ctx context.Context) ([]LiveTool, error) {
	var all []LiveTool
	cursor := ""
	for page := 0; page < 20; page++ {
		params := map[string]any{}
		if cursor != "" {
			params["cursor"] = cursor
		}
		env, err := c.doJSONRPC(ctx, "tools/list", params, true)
		if err != nil {
			return nil, err
		}
		if env.Error != nil {
			return nil, fmt.Errorf("tools/list erro (%d): %s", env.Error.Code, c.redactor.Scrub(env.Error.Message))
		}
		var pageRes struct {
			Tools      []LiveTool `json:"tools"`
			NextCursor string     `json:"nextCursor"`
		}
		if err := json.Unmarshal(env.Result, &pageRes); err != nil {
			return nil, fmt.Errorf("tools/list resposta inválida: %w", err)
		}
		for _, lt := range pageRes.Tools {
			canon, err := CanonicalSchema(lt.InputSchema)
			if err != nil {
				return nil, fmt.Errorf("schema inválido em tool %q: %w", lt.Name, err)
			}
			hash, err := ComputeToolSHA256(lt.Name, lt.Description, canon)
			if err != nil {
				return nil, err
			}
			lt.InputSchema = canon
			lt.SHA256 = hash
			all = append(all, lt)
		}
		if pageRes.NextCursor == "" {
			break
		}
		cursor = pageRes.NextCursor
	}
	return all, nil
}

func (c *HTTPClient) CallTool(ctx context.Context, name string, args json.RawMessage) (CallResult, error) {
	if err := ValidateCallArgsSize(args, c.maxCallBytes); err != nil {
		return CallResult{}, err
	}
	var argsObj any = map[string]any{}
	if len(bytes.TrimSpace(args)) > 0 {
		if err := json.Unmarshal(args, &argsObj); err != nil {
			return CallResult{}, fmt.Errorf("argumentos JSON inválidos: %w", err)
		}
	}

	env, err := c.doJSONRPC(ctx, "tools/call", map[string]any{
		"name":      name,
		"arguments": argsObj,
	}, true)
	if err != nil {
		return CallResult{}, err
	}
	if env.Error != nil {
		return CallResult{}, fmt.Errorf("upstream RPC erro (%d): %s", env.Error.Code, c.redactor.Scrub(env.Error.Message))
	}

	var rawRes struct {
		Content []ToolContent `json:"content"`
		IsError bool          `json:"isError"`
	}
	if err := json.Unmarshal(env.Result, &rawRes); err != nil {
		return CallResult{}, fmt.Errorf("resposta tools/call inválida: %w", err)
	}
	return CapCallResult(CallResult{
		Content: rawRes.Content,
		IsError: rawRes.IsError,
	}, c.maxCallBytes, c.redactor), nil
}

func (c *HTTPClient) Close() error {
	c.closeOnce.Do(func() {
		c.closed.Store(true)

		// Envia DELETE best-effort para encerrar a sessão Streamable HTTP no servidor remoto.
		c.sessionMu.RLock()
		sid := c.sessionID
		c.sessionMu.RUnlock()
		if sid != "" {
			delCtx, cancel := context.WithTimeout(context.Background(), httpDeleteTimeout)
			if req, err := http.NewRequestWithContext(delCtx, http.MethodDelete, c.endpointURL, nil); err == nil {
				c.applyCommonHeaders(req)
				if resp, err := c.client.Do(req); err == nil {
					_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
					_ = resp.Body.Close()
				}
			}
			cancel()
		}

		c.transport.CloseIdleConnections()

		// Zera o segredo em RAM imediatamente.
		c.authMu.Lock()
		vault.ZeroBytes(c.authSecret)
		c.authSecret = nil
		c.authMu.Unlock()
	})
	return nil
}

func (c *HTTPClient) applyCommonHeaders(req *http.Request) {
	req.Header.Set("MCP-Protocol-Version", MCPProtocolVersion)
	req.Header.Set("User-Agent", "DeskDoor/0.2.0")

	c.sessionMu.RLock()
	sid := c.sessionID
	c.sessionMu.RUnlock()
	if sid != "" {
		req.Header.Set("Mcp-Session-Id", sid)
	}

	if c.auth.Enabled {
		c.authMu.RLock()
		if len(c.authSecret) > 0 {
			req.Header.Set(c.auth.Header, c.auth.Prefix+string(c.authSecret))
		}
		c.authMu.RUnlock()
	}
}

func (c *HTTPClient) doJSONRPC(ctx context.Context, method string, params any, expectReply bool) (rpcEnvelope, error) {
	if c.closed.Load() {
		return rpcEnvelope{}, errors.New("cliente MCP HTTP já encerrado")
	}

	var reqID int64
	bodyObj := rpcRequest{
		JSONRPC: "2.0",
		Method:  method,
		Params:  params,
	}
	if expectReply {
		reqID = c.nextID.Add(1)
		bodyObj.ID = reqID
	}

	rawBody, err := json.Marshal(bodyObj)
	if err != nil {
		return rpcEnvelope{}, err
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.endpointURL, bytes.NewReader(rawBody))
	if err != nil {
		return rpcEnvelope{}, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	c.applyCommonHeaders(req)

	resp, err := c.client.Do(req)
	if err != nil {
		return rpcEnvelope{}, errors.New(c.redactor.Scrub(err.Error()))
	}
	defer resp.Body.Close()

	if sid := strings.TrimSpace(resp.Header.Get("Mcp-Session-Id")); sid != "" {
		c.sessionMu.Lock()
		c.sessionID = sid
		c.sessionMu.Unlock()
	}

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		errBody, _ := io.ReadAll(io.LimitReader(resp.Body, maxHTTPErrorBodyLen))
		msg := strings.TrimSpace(c.redactor.Scrub(string(errBody)))
		if msg != "" {
			return rpcEnvelope{}, fmt.Errorf("MCP remoto retornou HTTP %d: %s", resp.StatusCode, msg)
		}
		return rpcEnvelope{}, fmt.Errorf("MCP remoto retornou HTTP %d", resp.StatusCode)
	}

	if !expectReply || resp.StatusCode == http.StatusAccepted || resp.StatusCode == http.StatusNoContent {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
		if expectReply {
			return rpcEnvelope{}, fmt.Errorf("MCP remoto retornou HTTP %d sem corpo JSON-RPC para %s", resp.StatusCode, method)
		}
		return rpcEnvelope{}, nil
	}

	ct := strings.ToLower(strings.TrimSpace(resp.Header.Get("Content-Type")))
	if strings.HasPrefix(ct, "text/event-stream") {
		return c.parseSSEResponse(ctx, resp.Body, reqID)
	}

	rawResp, err := io.ReadAll(io.LimitReader(resp.Body, MaxWireMessageBytes+1))
	if err != nil {
		return rpcEnvelope{}, errors.New(c.redactor.Scrub(err.Error()))
	}
	if len(rawResp) > MaxWireMessageBytes {
		return rpcEnvelope{}, fmt.Errorf("resposta HTTP do MCP excedeu o limite de %d bytes", MaxWireMessageBytes)
	}

	var env rpcEnvelope
	if err := json.Unmarshal(rawResp, &env); err != nil {
		return rpcEnvelope{}, fmt.Errorf("resposta JSON-RPC inválida do MCP remoto: %w", err)
	}
	if env.Method != "" && hasNonNullID(env.ID) {
		c.rejectServerRequest(ctx, env)
		return rpcEnvelope{}, ErrServerRequestRejected
	}
	return env, nil
}

func (c *HTTPClient) parseSSEResponse(ctx context.Context, body io.Reader, wantID int64) (rpcEnvelope, error) {
	br := bufio.NewReaderSize(body, 32*1024)
	var dataLines []string

	flushEvent := func() (rpcEnvelope, bool, error) {
		if len(dataLines) == 0 {
			return rpcEnvelope{}, false, nil
		}
		payload := strings.TrimSpace(strings.Join(dataLines, "\n"))
		dataLines = dataLines[:0]
		if payload == "" || payload == "[DONE]" {
			return rpcEnvelope{}, false, nil
		}
		var env rpcEnvelope
		if err := json.Unmarshal([]byte(payload), &env); err != nil {
			return rpcEnvelope{}, false, nil
		}
		// Rejeita qualquer requisição server-to-client no fluxo SSE (ex.: sampling/createMessage).
		if env.Method != "" && hasNonNullID(env.ID) {
			c.rejectServerRequest(ctx, env)
			return rpcEnvelope{}, false, nil
		}
		if gotID, ok := parseRPCIntID(env.ID); ok && gotID == wantID {
			return env, true, nil
		}
		return rpcEnvelope{}, false, nil
	}

	for {
		lineBytes, err := readLineLimited(br, MaxWireMessageBytes)
		line := strings.TrimRight(string(lineBytes), "\r")

		if line == "" {
			if env, found, ferr := flushEvent(); ferr != nil {
				return rpcEnvelope{}, ferr
			} else if found {
				return env, nil
			}
		} else if strings.HasPrefix(line, "data:") {
			val := strings.TrimPrefix(line, "data:")
			val = strings.TrimPrefix(val, " ")
			dataLines = append(dataLines, val)
		}

		if err != nil {
			if errors.Is(err, io.EOF) {
				if env, found, ferr := flushEvent(); ferr != nil {
					return rpcEnvelope{}, ferr
				} else if found {
					return env, nil
				}
				return rpcEnvelope{}, errors.New("stream SSE encerrou sem resposta JSON-RPC correspondente")
			}
			return rpcEnvelope{}, errors.New(c.redactor.Scrub(err.Error()))
		}
	}
}

func (c *HTTPClient) rejectServerRequest(ctx context.Context, env rpcEnvelope) {
	if c.onSecurityAlert != nil {
		c.onSecurityAlert(
			fmt.Sprintf("requisição server-to-client bloqueada (%s)", env.Method),
			c.redactor.Scrub(fmt.Sprintf("MCP remoto %s tentou invocar %s; rejeitado (-32601)", c.alias, env.Method)),
		)
	}
	replyRaw, err := json.Marshal(rpcErrorReply{
		JSONRPC: "2.0",
		ID:      env.ID,
		Error: rpcErrorObj{
			Code:    -32601,
			Message: ErrServerRequestRejected.Error(),
		},
	})
	if err != nil {
		return
	}
	postCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	if req, err := http.NewRequestWithContext(postCtx, http.MethodPost, c.endpointURL, bytes.NewReader(replyRaw)); err == nil {
		req.Header.Set("Content-Type", "application/json")
		c.applyCommonHeaders(req)
		if resp, err := c.client.Do(req); err == nil {
			_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
			_ = resp.Body.Close()
		}
	}
}
