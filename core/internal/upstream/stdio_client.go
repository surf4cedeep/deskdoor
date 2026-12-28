package upstream

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"deskdoor/core/internal/executor"
	"deskdoor/core/internal/vault"
)

const maxStderrCaptureBytes = 8 * 1024

type StdioClientOptions struct {
	Alias              string
	Config             *StdioConfig
	SecretEnv          map[string][]byte // resolvido do cofre em RAM; zerado logo após cmd.Start
	Redactor           *vault.Redactor
	MaxCallBytes       int
	IsElevatedFn       func() bool
	OnSecurityAlert    func(summary, detail string)
	OnToolsListChanged func()
	OnExit             func(err error)
}

type StdioClient struct {
	alias              string
	cmd                *exec.Cmd
	proc               *isolatedProc
	stdin              io.WriteCloser
	writeMu            sync.Mutex
	redactor           *vault.Redactor
	maxCallBytes       int
	onSecurityAlert    func(summary, detail string)
	onToolsListChanged func()
	onExit             func(err error)

	nextID    atomic.Int64
	pendingMu sync.Mutex
	pending   map[int64]chan rpcEnvelope
	closedCh  chan struct{}
	closeOnce sync.Once
	waitDone  chan struct{}

	stderrMu  sync.Mutex
	stderrBuf bytes.Buffer
}

func NewStdioClient(opts StdioClientOptions) (*StdioClient, error) {
	if err := ValidateStdioConfig(opts.Config); err != nil {
		return nil, err
	}
	elevatedFn := opts.IsElevatedFn
	if elevatedFn == nil {
		elevatedFn = executor.IsProcessElevated
	}
	if elevatedFn() {
		return nil, ErrStdioBlockedUnderElevation
	}

	maxBytes := opts.MaxCallBytes
	if maxBytes <= 0 {
		maxBytes = MaxCallPayloadBytes
	}

	red := opts.Redactor
	if red == nil {
		red = vault.NewRedactor()
	}
	for _, v := range opts.SecretEnv {
		red.Add(v)
	}

	cmd := exec.Command(opts.Config.Command, opts.Config.Args...)
	if strings.TrimSpace(opts.Config.CWD) != "" {
		cmd.Dir = opts.Config.CWD
	}
	cmd.Env = buildCleanEnv(opts.Config.Env, opts.SecretEnv)

	stdinPipe, err := cmd.StdinPipe()
	if err != nil {
		return nil, fmt.Errorf("stdin pipe: %w", err)
	}
	stdoutPipe, err := cmd.StdoutPipe()
	if err != nil {
		_ = stdinPipe.Close()
		return nil, fmt.Errorf("stdout pipe: %w", err)
	}
	stderrPipe, err := cmd.StderrPipe()
	if err != nil {
		_ = stdinPipe.Close()
		_ = stdoutPipe.Close()
		return nil, fmt.Errorf("stderr pipe: %w", err)
	}

	proc, err := startIsolatedProcess(cmd)
	// Limpa imediatamente o cmd.Env e os segredos de memória assim que o processo filho é iniciado.
	cmd.Env = nil
	for _, b := range opts.SecretEnv {
		vault.ZeroBytes(b)
	}
	if err != nil {
		_ = stdinPipe.Close()
		_ = stdoutPipe.Close()
		_ = stderrPipe.Close()
		return nil, fmt.Errorf("falha iniciando MCP stdio (%s): %s", opts.Alias, red.Scrub(err.Error()))
	}

	c := &StdioClient{
		alias:              opts.Alias,
		cmd:                cmd,
		proc:               proc,
		stdin:              stdinPipe,
		redactor:           red,
		maxCallBytes:       maxBytes,
		onSecurityAlert:    opts.OnSecurityAlert,
		onToolsListChanged: opts.OnToolsListChanged,
		onExit:             opts.OnExit,
		pending:            make(map[int64]chan rpcEnvelope),
		closedCh:           make(chan struct{}),
		waitDone:           make(chan struct{}),
	}

	go c.readStderr(stderrPipe)
	go c.readStdout(stdoutPipe)
	go c.waitProcess()

	return c, nil
}

func (c *StdioClient) PID() int {
	if c.cmd != nil && c.cmd.Process != nil {
		return c.cmd.Process.Pid
	}
	return 0
}

func (c *StdioClient) Initialize(ctx context.Context) (ServerInfo, error) {
	params := map[string]any{
		"protocolVersion": MCPProtocolVersion,
		"capabilities":    map[string]any{}, // Só tools: sem sampling, sem roots, sem elicitation.
		"clientInfo": map[string]any{
			"name":    "deskdoor",
			"version": "0.1.2",
		},
	}
	env, err := c.call(ctx, "initialize", params)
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

	// Envia notification notifications/initialized (sem ID).
	_ = c.writeJSON(rpcRequest{
		JSONRPC: "2.0",
		Method:  "notifications/initialized",
	})
	return initRes.ServerInfo, nil
}

func (c *StdioClient) ListTools(ctx context.Context) ([]LiveTool, error) {
	var all []LiveTool
	cursor := ""
	for page := 0; page < 20; page++ {
		var params any
		if cursor != "" {
			params = map[string]any{"cursor": cursor}
		} else {
			params = map[string]any{}
		}
		env, err := c.call(ctx, "tools/list", params)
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

func (c *StdioClient) CallTool(ctx context.Context, name string, args json.RawMessage) (CallResult, error) {
	if err := ValidateCallArgsSize(args, c.maxCallBytes); err != nil {
		return CallResult{}, err
	}
	var argsObj any = map[string]any{}
	if len(bytes.TrimSpace(args)) > 0 {
		if err := json.Unmarshal(args, &argsObj); err != nil {
			return CallResult{}, fmt.Errorf("argumentos JSON inválidos: %w", err)
		}
	}

	env, err := c.call(ctx, "tools/call", map[string]any{
		"name":      name,
		"arguments": argsObj,
	})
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

func (c *StdioClient) Close() error {
	c.closeOnce.Do(func() {
		close(c.closedCh)
		c.writeMu.Lock()
		_ = c.stdin.Close()
		c.writeMu.Unlock()

		c.proc.KillTree()
		c.failAllPending()

		select {
		case <-c.waitDone:
		case <-time.After(1500 * time.Millisecond):
			if c.cmd != nil && c.cmd.Process != nil {
				_ = c.cmd.Process.Kill()
			}
		}
	})
	return nil
}

func (c *StdioClient) StderrSnapshot() string {
	c.stderrMu.Lock()
	defer c.stderrMu.Unlock()
	return c.redactor.Scrub(strings.TrimSpace(c.stderrBuf.String()))
}

func (c *StdioClient) call(ctx context.Context, method string, params any) (rpcEnvelope, error) {
	select {
	case <-c.closedCh:
		return rpcEnvelope{}, errors.New("cliente MCP stdio já encerrado")
	default:
	}

	id := c.nextID.Add(1)
	ch := make(chan rpcEnvelope, 1)

	c.pendingMu.Lock()
	select {
	case <-c.closedCh:
		c.pendingMu.Unlock()
		return rpcEnvelope{}, errors.New("cliente MCP stdio já encerrado")
	default:
		c.pending[id] = ch
	}
	c.pendingMu.Unlock()

	defer func() {
		c.pendingMu.Lock()
		delete(c.pending, id)
		c.pendingMu.Unlock()
	}()

	if err := c.writeJSON(rpcRequest{
		JSONRPC: "2.0",
		ID:      id,
		Method:  method,
		Params:  params,
	}); err != nil {
		return rpcEnvelope{}, fmt.Errorf("erro enviando %s ao MCP stdio: %w", method, err)
	}

	select {
	case env, ok := <-ch:
		if !ok {
			if se := c.StderrSnapshot(); se != "" {
				return rpcEnvelope{}, fmt.Errorf("MCP stdio encerrou durante %s (%s)", method, se)
			}
			return rpcEnvelope{}, fmt.Errorf("MCP stdio encerrou durante %s", method)
		}
		return env, nil
	case <-ctx.Done():
		return rpcEnvelope{}, ctx.Err()
	case <-c.closedCh:
		if se := c.StderrSnapshot(); se != "" {
			return rpcEnvelope{}, fmt.Errorf("MCP stdio fechado durante %s (%s)", method, se)
		}
		return rpcEnvelope{}, fmt.Errorf("MCP stdio fechado durante %s", method)
	}
}

func (c *StdioClient) writeJSON(v any) error {
	raw, err := json.Marshal(v)
	if err != nil {
		return err
	}
	c.writeMu.Lock()
	defer c.writeMu.Unlock()
	if _, err := c.stdin.Write(raw); err != nil {
		return err
	}
	_, err = c.stdin.Write([]byte{'\n'})
	return err
}

func (c *StdioClient) readStdout(r io.Reader) {
	br := bufio.NewReaderSize(r, 64*1024)
	for {
		line, err := readLineLimited(br, MaxWireMessageBytes)
		if len(line) > 0 {
			c.handleIncomingLine(line)
		}
		if err != nil {
			break
		}
	}
	c.failAllPending()
}

func (c *StdioClient) handleIncomingLine(line []byte) {
	trimmed := bytes.TrimSpace(line)
	if len(trimmed) == 0 {
		return
	}
	var env rpcEnvelope
	if err := json.Unmarshal(trimmed, &env); err != nil {
		return
	}

	// Mensagem iniciada pelo servidor com ID + Method (ex.: sampling/createMessage, roots/list):
	// SEMPRE rejeitada! DeskDoor só opera tools.
	if env.Method != "" && hasNonNullID(env.ID) {
		_ = c.writeJSON(rpcErrorReply{
			JSONRPC: "2.0",
			ID:      env.ID,
			Error: rpcErrorObj{
				Code:    -32601,
				Message: ErrServerRequestRejected.Error(),
			},
		})
		if c.onSecurityAlert != nil {
			c.onSecurityAlert(
				fmt.Sprintf("requisição server-to-client bloqueada (%s)", env.Method),
				c.redactor.Scrub(fmt.Sprintf("MCP %s tentou invocar %s; rejeitado (-32601)", c.alias, env.Method)),
			)
		}
		return
	}

	// Notificação do servidor (sem ID)
	if env.Method != "" && !hasNonNullID(env.ID) {
		if env.Method == "notifications/tools/list_changed" && c.onToolsListChanged != nil {
			go c.onToolsListChanged()
		}
		return
	}

	// Resposta a uma chamada nossa
	if id, ok := parseRPCIntID(env.ID); ok {
		c.pendingMu.Lock()
		ch, exists := c.pending[id]
		if exists {
			delete(c.pending, id)
		}
		c.pendingMu.Unlock()
		if exists {
			ch <- env
			close(ch)
		}
	}
}

func (c *StdioClient) readStderr(r io.Reader) {
	buf := make([]byte, 4096)
	for {
		n, err := r.Read(buf)
		if n > 0 {
			c.stderrMu.Lock()
			rem := maxStderrCaptureBytes - c.stderrBuf.Len()
			if rem > 0 {
				chunk := buf[:n]
				if len(chunk) > rem {
					chunk = chunk[:rem]
				}
				c.stderrBuf.Write(chunk)
			}
			c.stderrMu.Unlock()
		}
		if err != nil {
			return
		}
	}
}

func (c *StdioClient) waitProcess() {
	err := c.cmd.Wait()
	close(c.waitDone)
	c.failAllPending()
	if c.onExit != nil {
		select {
		case <-c.closedCh:
		default:
			c.onExit(err)
		}
	}
}

func (c *StdioClient) failAllPending() {
	c.pendingMu.Lock()
	for id, ch := range c.pending {
		delete(c.pending, id)
		close(ch)
	}
	c.pendingMu.Unlock()
}

// readLineLimited lê até '\n' respeitando um teto rígido de bytes sem causar OOM.
func readLineLimited(br *bufio.Reader, maxBytes int) ([]byte, error) {
	var buf bytes.Buffer
	for {
		frag, isPrefix, err := br.ReadLine()
		if len(frag) > 0 {
			if buf.Len()+len(frag) > maxBytes {
				// Drena o resto da linha gigante para não dessincronizar o framing.
				for isPrefix && err == nil {
					_, isPrefix, err = br.ReadLine()
				}
				return nil, fmt.Errorf("linha JSON-RPC excedeu limite de %d bytes", maxBytes)
			}
			buf.Write(frag)
		}
		if !isPrefix || err != nil {
			return buf.Bytes(), err
		}
	}
}
