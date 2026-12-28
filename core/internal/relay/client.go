package relay

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"

	"deskdoor/core/internal/ipc"
)

// fallbackRemoteAddr é o endereço usado quando o relay não informa o
// IP real (relay antigo ou RemoteAddr inválido no protocolo). É um
// fallback consciente (DD-05): nesse caso os buckets de rate limit
// por IP do core colapsam num só, como antes — nunca um header
// forjável decide isso.
const fallbackRemoteAddr = "192.0.2.1:1234"

// maxConcurrentDispatch limita chamadas simultâneas despachadas ao
// core, mesmo contra um relay sem teto de pendentes (DD-03/DD-15).
const maxConcurrentDispatch = 32

// Client conecta o deskdoor-core a um servidor Relay zero-config sob demanda (só quando há sessão).
type Client struct {
	mu        sync.Mutex
	relayURL  string
	onStatus  func(ipc.IngressStatusPayload)
	httpCli   *http.Client
	status    ipc.IngressState
	publicURL string
	tunnelID  string
	secret    string
	cancel    context.CancelFunc
	wg        sync.WaitGroup
	sem       chan struct{}
}

func NewClient(relayURL string, onStatus func(ipc.IngressStatusPayload)) (*Client, error) {
	validURL, err := ValidateRelayURL(relayURL)
	if err != nil {
		return nil, err
	}
	return &Client{
		relayURL: validURL,
		onStatus: onStatus,
		httpCli:  &http.Client{Timeout: 35 * time.Second},
		status:   ipc.IngressOffline,
		sem:      make(chan struct{}, maxConcurrentDispatch),
	}, nil
}

func (c *Client) RelayURL() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.relayURL
}

func (c *Client) Status() ipc.IngressState {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.status
}

func (c *Client) PublicURL() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.publicURL
}

func (c *Client) emitStatus(st ipc.IngressStatusPayload) {
	if c.onStatus != nil {
		c.onStatus(st)
	}
}

// Start cria um túnel efêmero no relay e inicia o loop de despacho para handler (mcp.Server).
func (c *Client) Start(ctx context.Context, handler http.Handler) (string, error) {
	c.mu.Lock()
	if c.status == ipc.IngressOnline && c.publicURL != "" {
		u := c.publicURL
		c.mu.Unlock()
		return u, nil
	}
	c.status = ipc.IngressConnecting
	relayURL := c.relayURL
	c.mu.Unlock()

	c.emitStatus(ipc.IngressStatusPayload{Status: ipc.IngressConnecting})

	createCtx, cancelCreate := context.WithTimeout(ctx, 15*time.Second)
	defer cancelCreate()
	req, err := http.NewRequestWithContext(createCtx, http.MethodPost, relayURL+"/v1/tunnels", nil)
	if err != nil {
		c.setError("FUNNEL_ERROR", err.Error())
		return "", err
	}
	resp, err := c.httpCli.Do(req)
	if err != nil {
		msg := fmt.Sprintf("Falha conectando ao Relay (%v). Próximo passo: verifique a URL do relay e sua conexão com a internet.", err)
		c.setError("FUNNEL_ERROR", msg)
		return "", fmt.Errorf("%s", msg)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		msg := fmt.Sprintf("Relay retornou HTTP %d (%s). Próximo passo: verifique se o servidor relay está saudável.", resp.StatusCode, strings.TrimSpace(string(body)))
		c.setError("FUNNEL_ERROR", msg)
		return "", fmt.Errorf("%s", msg)
	}

	var created CreateTunnelResponse
	if err := json.NewDecoder(resp.Body).Decode(&created); err != nil || created.TunnelID == "" || created.TunnelSecret == "" || created.PublicBaseURL == "" {
		msg := "Resposta inválida do servidor Relay ao criar túnel."
		c.setError("FUNNEL_ERROR", msg)
		return "", fmt.Errorf("%s", msg)
	}

	loopCtx, cancelLoop := context.WithCancel(ctx)
	c.mu.Lock()
	c.tunnelID = created.TunnelID
	c.secret = created.TunnelSecret
	c.publicURL = strings.TrimRight(created.PublicBaseURL, "/")
	c.status = ipc.IngressOnline
	c.cancel = cancelLoop
	pub := c.publicURL
	c.mu.Unlock()

	c.emitStatus(ipc.IngressStatusPayload{
		Status:    ipc.IngressOnline,
		PublicURL: pub,
	})

	c.wg.Add(1)
	go c.pollLoop(loopCtx, relayURL, created.TunnelID, created.TunnelSecret, handler)
	return pub, nil
}

func (c *Client) pollLoop(ctx context.Context, relayURL, id, secret string, handler http.Handler) {
	defer c.wg.Done()
	nextURL := fmt.Sprintf("%s/v1/tunnels/%s/next", relayURL, id)

	for {
		if ctx.Err() != nil {
			return
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, nextURL, nil)
		if err != nil {
			return
		}
		req.Header.Set("Authorization", "Bearer "+secret)

		resp, err := c.httpCli.Do(req)
		if err != nil {
			if ctx.Err() != nil {
				return
			}
			time.Sleep(500 * time.Millisecond)
			continue
		}

		if resp.StatusCode == http.StatusNoContent {
			_ = resp.Body.Close()
			continue
		}
		if resp.StatusCode == http.StatusGone || resp.StatusCode == http.StatusUnauthorized {
			_ = resp.Body.Close()
			return
		}
		if resp.StatusCode != http.StatusOK {
			_ = resp.Body.Close()
			time.Sleep(500 * time.Millisecond)
			continue
		}

		var fReq ForwardedRequest
		decErr := json.NewDecoder(io.LimitReader(resp.Body, MaxRelayBodyBytes+64*1024)).Decode(&fReq)
		_ = resp.Body.Close()
		if decErr != nil {
			continue
		}

		go c.dispatchOne(ctx, relayURL, id, secret, handler, fReq)
	}
}

// captureWriter é o ResponseWriter em memória do dispatch. Substitui
// httptest.Recorder em produção (DD-05) e capa o corpo no limite do
// relay em vez de crescer sem teto.
type captureWriter struct {
	header http.Header
	status int
	body   bytes.Buffer
}

func (w *captureWriter) Header() http.Header {
	if w.header == nil {
		w.header = http.Header{}
	}
	return w.header
}

func (w *captureWriter) WriteHeader(status int) {
	if w.status == 0 {
		w.status = status
	}
}

func (w *captureWriter) Write(p []byte) (int, error) {
	if w.status == 0 {
		w.status = http.StatusOK
	}
	if rem := MaxRelayBodyBytes - w.body.Len(); rem > 0 {
		if len(p) > rem {
			w.body.Write(p[:rem])
		} else {
			w.body.Write(p)
		}
	}
	return len(p), nil
}

// Flush é no-op: o relay é request/response, progresso SSE do core
// vai bufferizado no corpo final (e o deadline cancela a espera).
func (w *captureWriter) Flush() {}

// callDeadline resolve o prazo da chamada (DD-15): o deadline do
// servidor, clampado a no máximo MaxCallTimeout a partir de agora;
// sem deadline no protocolo (relay antigo), MaxCallTimeout.
func callDeadline(fReq ForwardedRequest, now time.Time) time.Time {
	if fReq.DeadlineUnixMilli > 0 {
		d := time.UnixMilli(fReq.DeadlineUnixMilli)
		if d.After(now.Add(MaxCallTimeout)) {
			return now.Add(MaxCallTimeout)
		}
		return d
	}
	return now.Add(MaxCallTimeout)
}

func (c *Client) dispatchOne(ctx context.Context, relayURL, id, secret string, handler http.Handler, fReq ForwardedRequest) {
	respond := func(status int, body string) {
		fResp := ForwardedResponse{
			StatusCode: status,
			Headers:    map[string][]string{"Content-Type": {"text/plain; charset=utf-8"}},
			Body:       []byte(body),
		}
		c.postResponse(ctx, relayURL, id, secret, fReq.ID, fResp)
	}

	// DD-15: stream SSE não atravessa o relay; 405 faz o cliente
	// MCP cair para POST em vez de pendurar num buffer.
	if IsSSEStreamRequest(fReq.Method, headerValue(fReq.Headers, "Accept")) {
		respond(http.StatusMethodNotAllowed, "Method Not Allowed: relay does not carry SSE streams; use POST\n")
		return
	}

	deadline := callDeadline(fReq, time.Now())
	if !deadline.After(time.Now()) {
		// Já venceu no caminho: não despacha, zero efeito no core.
		respond(http.StatusGatewayTimeout, "relay timeout\n")
		return
	}

	select {
	case c.sem <- struct{}{}:
		defer func() { <-c.sem }()
	default:
		respond(http.StatusTooManyRequests, "relay pending limit reached\n")
		return
	}

	// DD-15: o contexto da chamada vence junto com o relay. É ele
	// que cancela a aprovação pendente e a execução no core —
	// aprovar depois do timeout não executa mais nada.
	callCtx, cancel := context.WithDeadline(ctx, deadline)
	defer cancel()

	target := fReq.Path
	if fReq.Query != "" {
		target += "?" + fReq.Query
	}
	localReq, err := http.NewRequestWithContext(callCtx, fReq.Method, target, bytes.NewReader(fReq.Body))
	if err != nil {
		respond(http.StatusBadRequest, "bad forwarded request\n")
		return
	}
	localReq.Host = "deskdoor-relay"
	// DD-05: IP real do protocolo, validado; header forjável nunca.
	if addr, ok := ValidateRemoteAddr(fReq.RemoteAddr); ok {
		localReq.RemoteAddr = addr
	} else {
		localReq.RemoteAddr = fallbackRemoteAddr
	}
	for k, vals := range fReq.Headers {
		for _, v := range vals {
			localReq.Header.Add(k, v)
		}
	}
	StripForwardedHeaders(localReq.Header)

	rec := &captureWriter{}
	handler.ServeHTTP(rec, localReq)
	status := rec.status
	if status == 0 {
		status = http.StatusOK
	}
	c.postResponse(ctx, relayURL, id, secret, fReq.ID, ForwardedResponse{
		StatusCode: status,
		Headers:    rec.Header(),
		Body:       rec.body.Bytes(),
	})
}

func headerValue(h map[string][]string, name string) string {
	for k, vals := range h {
		if strings.EqualFold(k, name) && len(vals) > 0 {
			return vals[0]
		}
	}
	return ""
}

func (c *Client) postResponse(ctx context.Context, relayURL, id, secret, reqID string, fResp ForwardedResponse) {
	raw, err := json.Marshal(fResp)
	if err != nil {
		return
	}
	respURL := fmt.Sprintf("%s/v1/tunnels/%s/respond/%s", relayURL, id, reqID)
	postCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	postReq, err := http.NewRequestWithContext(postCtx, http.MethodPost, respURL, bytes.NewReader(raw))
	if err != nil {
		return
	}
	postReq.Header.Set("Authorization", "Bearer "+secret)
	postReq.Header.Set("Content-Type", "application/json")
	if postResp, err := c.httpCli.Do(postReq); err == nil {
		_ = postResp.Body.Close()
	}
}

// Close derruba o túnel no servidor relay e encerra o loop local imediatamente.
func (c *Client) Close() error {
	c.mu.Lock()
	cancel := c.cancel
	c.cancel = nil
	id := c.tunnelID
	secret := c.secret
	relayURL := c.relayURL
	c.tunnelID = ""
	c.secret = ""
	c.publicURL = ""
	wasActive := c.status != ipc.IngressOffline
	c.status = ipc.IngressOffline
	c.mu.Unlock()

	if cancel != nil {
		cancel()
	}
	if id != "" && secret != "" {
		delCtx, cancelDel := context.WithTimeout(context.Background(), 5*time.Second)
		delReq, err := http.NewRequestWithContext(delCtx, http.MethodDelete, fmt.Sprintf("%s/v1/tunnels/%s", relayURL, id), nil)
		if err == nil {
			delReq.Header.Set("Authorization", "Bearer "+secret)
			if resp, err := c.httpCli.Do(delReq); err == nil {
				_ = resp.Body.Close()
			}
		}
		cancelDel()
	}
	c.wg.Wait()

	if wasActive {
		c.emitStatus(ipc.IngressStatusPayload{Status: ipc.IngressOffline})
	}
	return nil
}

func (c *Client) setError(code, msg string) {
	c.mu.Lock()
	c.status = ipc.IngressError
	c.publicURL = ""
	c.mu.Unlock()
	c.emitStatus(ipc.IngressStatusPayload{
		Status:       ipc.IngressError,
		ErrorCode:    code,
		ErrorMessage: msg,
	})
}
