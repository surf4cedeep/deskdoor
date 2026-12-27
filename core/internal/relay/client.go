package relay

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"time"

	"deskdoor/core/internal/ipc"
)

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

func (c *Client) dispatchOne(ctx context.Context, relayURL, id, secret string, handler http.Handler, fReq ForwardedRequest) {
	target := fReq.Path
	if fReq.Query != "" {
		target += "?" + fReq.Query
	}
	localReq := httptest.NewRequest(fReq.Method, target, bytes.NewReader(fReq.Body)).WithContext(ctx)
	for k, vals := range fReq.Headers {
		for _, v := range vals {
			localReq.Header.Add(k, v)
		}
	}

	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, localReq)
	localResp := rec.Result()
	respBody, _ := io.ReadAll(io.LimitReader(localResp.Body, MaxRelayBodyBytes))
	_ = localResp.Body.Close()

	fResp := ForwardedResponse{
		StatusCode: localResp.StatusCode,
		Headers:    localResp.Header,
		Body:       respBody,
	}
	raw, err := json.Marshal(fResp)
	if err != nil {
		return
	}

	respURL := fmt.Sprintf("%s/v1/tunnels/%s/respond/%s", relayURL, id, fReq.ID)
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
