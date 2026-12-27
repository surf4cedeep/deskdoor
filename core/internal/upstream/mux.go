package upstream

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"sync"
	"time"

	"deskdoor/core/internal/ipc"
	"deskdoor/core/internal/vault"
)

type ExposedToolDef struct {
	Name            string         `json:"name"`
	Description     string         `json:"description"`
	InputSchema     map[string]any `json:"inputSchema"`
	UpstreamID      string         `json:"-"`
	UpstreamAlias   string         `json:"-"`
	Transport       TransportType  `json:"-"`
	OriginalName    string         `json:"-"`
	RequireApproval bool           `json:"-"`
}

type ResolvedTool struct {
	ExposedName     string
	UpstreamID      string
	UpstreamAlias   string
	Transport       TransportType
	OriginalName    string
	RequireApproval bool
}

type MuxOptions struct {
	SessionID                string
	CallTimeout              time.Duration
	ConnectTimeout           time.Duration
	MaxCallBytes             int
	MaxConcurrentPerUpstream int
	MaxConcurrentPerSession  int
	IsElevatedFn             func() bool
	OnSecurityAlert          func(alias, transport, summary, detail string)
	OnPinDrift               func(drift PinDrift)
	OnStatusChange           func(statuses []ipc.SessionUpstreamStatus, drifts []ipc.PinDriftPayload)
}

type upstreamSlot struct {
	mu          sync.Mutex
	def         *Upstream // snapshot imutável do catálogo na criação da sessão
	client      Client
	sem         chan struct{}
	redactor    *vault.Redactor
	status      string // "CONNECTED" | "DEGRADED" | "DRIFT_BLOCKED" | "BLOCKED_UAC"
	errMsg      string
	activeTools map[string]ExposedToolDef // key: exposedName (alias__orig)
	pinDrifts   map[string]*PinDrift      // key: origToolName
	driftLive   map[string]LiveTool       // key: origToolName (para reaprovação explícita)
	pinsByOrig  map[string]ToolPin        // key: origToolName
	closed      bool
}

// SessionMux é o runtime efêmero de MCPs anexados a uma única sessão.
// Vive exclusivamente em RAM enquanto a sessão existir; Close() derruba tudo sem órfãos.
type SessionMux struct {
	sessionID  string
	opts       MuxOptions
	sessionSem chan struct{}

	mu         sync.RWMutex
	slots      []*upstreamSlot
	byID       map[string]*upstreamSlot
	byAlias    map[string]*upstreamSlot
	closed     bool
	closeOnce  sync.Once
	rootCtx    context.Context
	rootCancel context.CancelFunc
}

func NewSessionMux(
	parentCtx context.Context,
	cat *Catalog,
	upstreamIDs []string,
	opts MuxOptions,
) (*SessionMux, error) {
	if opts.CallTimeout <= 0 {
		opts.CallTimeout = DefaultCallTimeout
	}
	if opts.ConnectTimeout <= 0 {
		opts.ConnectTimeout = DefaultConnectTimeout
	}
	if opts.MaxCallBytes <= 0 {
		opts.MaxCallBytes = MaxCallPayloadBytes
	}
	if opts.MaxConcurrentPerUpstream <= 0 {
		opts.MaxConcurrentPerUpstream = MaxConcurrentPerUpstream
	}
	if opts.MaxConcurrentPerSession <= 0 {
		opts.MaxConcurrentPerSession = MaxConcurrentPerSession
	}

	// Valida e congela todos os MCPs marcados na criação da sessão (imutáveis após criação).
	seen := make(map[string]struct{}, len(upstreamIDs))
	defs := make([]*Upstream, 0, len(upstreamIDs))
	for _, id := range upstreamIDs {
		if _, dup := seen[id]; dup {
			continue
		}
		seen[id] = struct{}{}
		u, ok := cat.Get(id)
		if !ok {
			return nil, fmt.Errorf("MCP selecionado %q não encontrado no catálogo", id)
		}
		defs = append(defs, u)
	}

	if parentCtx == nil {
		parentCtx = context.Background()
	}
	rootCtx, rootCancel := context.WithCancel(parentCtx)

	mux := &SessionMux{
		sessionID:  opts.SessionID,
		opts:       opts,
		sessionSem: make(chan struct{}, opts.MaxConcurrentPerSession),
		byID:       make(map[string]*upstreamSlot, len(defs)),
		byAlias:    make(map[string]*upstreamSlot, len(defs)),
		rootCtx:    rootCtx,
		rootCancel: rootCancel,
	}

	for _, u := range defs {
		pins := make(map[string]ToolPin, len(u.Tools))
		for _, p := range u.Tools {
			pins[p.Name] = p
		}
		slot := &upstreamSlot{
			def:         u,
			sem:         make(chan struct{}, opts.MaxConcurrentPerUpstream),
			redactor:    vault.NewRedactor(),
			status:      "DEGRADED",
			activeTools: make(map[string]ExposedToolDef),
			pinDrifts:   make(map[string]*PinDrift),
			driftLive:   make(map[string]LiveTool),
			pinsByOrig:  pins,
		}
		mux.slots = append(mux.slots, slot)
		mux.byID[u.ID] = slot
		mux.byAlias[u.Alias] = slot
	}

	// Conecta todos os MCPs selecionados em paralelo com degradação graciosa por slot.
	var wg sync.WaitGroup
	for _, slot := range mux.slots {
		wg.Add(1)
		go func(sl *upstreamSlot) {
			defer wg.Done()
			mux.connectSlot(cat, sl)
		}(slot)
	}
	wg.Wait()

	mux.notifyStatusChange()
	return mux, nil
}

func (m *SessionMux) connectSlot(cat *Catalog, slot *upstreamSlot) {
	u := slot.def
	connCtx, cancel := context.WithTimeout(m.rootCtx, m.opts.ConnectTimeout)
	defer cancel()

	var (
		cli Client
		err error
	)

	alertFn := func(summary, detail string) {
		if m.opts.OnSecurityAlert != nil {
			m.opts.OnSecurityAlert(u.Alias, string(u.Transport), summary, detail)
		}
	}

	switch u.Transport {
	case TransportStdio:
		envSecrets, secErr := cat.ResolveEnvSecrets(u)
		if secErr != nil {
			m.markSlotDegraded(slot, "DEGRADED", secErr.Error())
			return
		}
		for _, v := range envSecrets {
			slot.redactor.Add(v)
		}
		cli, err = NewStdioClient(StdioClientOptions{
			Alias:           u.Alias,
			Config:          u.Stdio,
			SecretEnv:       envSecrets,
			Redactor:        slot.redactor,
			MaxCallBytes:    m.opts.MaxCallBytes,
			IsElevatedFn:    m.opts.IsElevatedFn,
			OnSecurityAlert: alertFn,
			OnToolsListChanged: func() {
				m.reverifySlotTools(slot)
			},
			OnExit: func(exitErr error) {
				msg := "processo MCP stdio encerrou inesperadamente"
				if exitErr != nil {
					msg = fmt.Sprintf("processo MCP stdio caiu: %s", slot.redactor.Scrub(exitErr.Error()))
				}
				m.markSlotDegraded(slot, "DEGRADED", msg)
				m.notifyStatusChange()
			},
		})
		for _, v := range envSecrets {
			vault.ZeroBytes(v)
		}
		if err != nil {
			st := "DEGRADED"
			if errors.Is(err, ErrStdioBlockedUnderElevation) {
				st = "BLOCKED_UAC"
			}
			m.markSlotDegraded(slot, st, slot.redactor.Scrub(err.Error()))
			return
		}

	case TransportHTTP:
		authSecret, secErr := cat.ResolveAuthSecret(u)
		if secErr != nil {
			m.markSlotDegraded(slot, "DEGRADED", secErr.Error())
			return
		}
		if len(authSecret) > 0 {
			slot.redactor.Add(authSecret)
		}
		cli, err = newHTTPClient(connCtx, u, authSecret, slot.redactor, m.opts.MaxCallBytes, alertFn)
		vault.ZeroBytes(authSecret)
		if err != nil {
			m.markSlotDegraded(slot, "DEGRADED", slot.redactor.Scrub(err.Error()))
			return
		}
	default:
		m.markSlotDegraded(slot, "DEGRADED", fmt.Sprintf("transporte desconhecido: %s", u.Transport))
		return
	}

	if _, err := cli.Initialize(connCtx); err != nil {
		_ = cli.Close()
		m.markSlotDegraded(slot, "DEGRADED", "handshake initialize falhou: "+slot.redactor.Scrub(err.Error()))
		return
	}

	liveTools, err := cli.ListTools(connCtx)
	if err != nil {
		_ = cli.Close()
		m.markSlotDegraded(slot, "DEGRADED", "tools/list falhou: "+slot.redactor.Scrub(err.Error()))
		return
	}

	slot.mu.Lock()
	if slot.closed {
		slot.mu.Unlock()
		_ = cli.Close()
		return
	}
	slot.client = cli
	slot.mu.Unlock()

	m.applyVerifiedTools(slot, liveTools)
}

func (m *SessionMux) reverifySlotTools(slot *upstreamSlot) {
	slot.mu.Lock()
	cli := slot.client
	closed := slot.closed
	slot.mu.Unlock()
	if closed || cli == nil {
		return
	}
	ctx, cancel := context.WithTimeout(m.rootCtx, m.opts.ConnectTimeout)
	defer cancel()
	liveTools, err := cli.ListTools(ctx)
	if err != nil {
		m.markSlotDegraded(slot, "DEGRADED", "falha revalidando tools/list: "+slot.redactor.Scrub(err.Error()))
		m.notifyStatusChange()
		return
	}
	m.applyVerifiedTools(slot, liveTools)
	m.notifyStatusChange()
}

func (m *SessionMux) applyVerifiedTools(slot *upstreamSlot, liveTools []LiveTool) {
	u := slot.def
	newActive := make(map[string]ExposedToolDef)
	newDrifts := make(map[string]*PinDrift)
	newDriftLive := make(map[string]LiveTool)
	var emittedDrifts []PinDrift

	for _, lt := range liveTools {
		pin, known := slot.pinsByOrig[lt.Name]
		if !known || !pin.Enabled {
			// Ferramenta desmarcada ou não aprovada no catálogo nem aparece no tools/list.
			continue
		}
		ok, drift, err := VerifyPin(u.ID, u.Alias, pin, lt)
		if err != nil {
			continue
		}
		if !ok && drift != nil {
			drift.SessionID = m.sessionID
			newDrifts[lt.Name] = drift
			newDriftLive[lt.Name] = lt
			emittedDrifts = append(emittedDrifts, *drift)
			continue
		}
		exposed, err := ExposeToolName(u.Alias, lt.Name)
		if err != nil {
			continue
		}
		var schemaMap map[string]any
		if err := json.Unmarshal(lt.InputSchema, &schemaMap); err != nil || schemaMap == nil {
			schemaMap = map[string]any{"type": "object"}
		}
		newActive[exposed] = ExposedToolDef{
			Name:            exposed,
			Description:     lt.Description,
			InputSchema:     schemaMap,
			UpstreamID:      u.ID,
			UpstreamAlias:   u.Alias,
			Transport:       u.Transport,
			OriginalName:    lt.Name,
			RequireApproval: pin.RequireApproval,
		}
	}

	slot.mu.Lock()
	slot.activeTools = newActive
	slot.pinDrifts = newDrifts
	slot.driftLive = newDriftLive
	if len(newDrifts) > 0 {
		slot.status = "DRIFT_BLOCKED"
		slot.errMsg = fmt.Sprintf("%d ferramenta(s) bloqueada(s) por mudança no SHA-256", len(newDrifts))
	} else {
		slot.status = "CONNECTED"
		slot.errMsg = ""
	}
	slot.mu.Unlock()

	for _, d := range emittedDrifts {
		if m.opts.OnPinDrift != nil {
			m.opts.OnPinDrift(d)
		}
	}
}

func (m *SessionMux) markSlotDegraded(slot *upstreamSlot, status, reason string) {
	slot.mu.Lock()
	slot.status = status
	slot.errMsg = reason
	slot.activeTools = make(map[string]ExposedToolDef)
	slot.mu.Unlock()
}

func (m *SessionMux) ExposedTools() []ExposedToolDef {
	m.mu.RLock()
	slots := append([]*upstreamSlot(nil), m.slots...)
	m.mu.RUnlock()

	var out []ExposedToolDef
	for _, sl := range slots {
		sl.mu.Lock()
		for _, td := range sl.activeTools {
			if IsNativeTool(td.Name) {
				continue
			}
			out = append(out, td)
		}
		sl.mu.Unlock()
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

func (m *SessionMux) LookupTool(exposedName string) (*ResolvedTool, *PinDrift, error) {
	alias, origName, ok := SplitExposedToolName(exposedName)
	if !ok {
		return nil, nil, fmt.Errorf("tool desconhecida: %s", exposedName)
	}
	m.mu.RLock()
	slot, exists := m.byAlias[alias]
	m.mu.RUnlock()
	if !exists {
		return nil, nil, fmt.Errorf("MCP %q não está anexado a esta sessão", alias)
	}

	slot.mu.Lock()
	defer slot.mu.Unlock()

	if drift, hasDrift := slot.pinDrifts[origName]; hasDrift {
		cp := *drift
		return nil, &cp, fmt.Errorf("tool %s bloqueada por divergência no pin SHA-256; reaprovação com diff obrigatória no DeskDoor", exposedName)
	}
	if td, active := slot.activeTools[exposedName]; active {
		return &ResolvedTool{
			ExposedName:     td.Name,
			UpstreamID:      td.UpstreamID,
			UpstreamAlias:   td.UpstreamAlias,
			Transport:       td.Transport,
			OriginalName:    td.OriginalName,
			RequireApproval: td.RequireApproval,
		}, nil, nil
	}
	if slot.status == "BLOCKED_UAC" {
		return nil, nil, fmt.Errorf("MCP %q bloqueado sob UAC/root: %s", alias, slot.errMsg)
	}
	if slot.status == "DEGRADED" || slot.client == nil {
		return nil, nil, fmt.Errorf("MCP %q indisponível (degradado): %s", alias, slot.errMsg)
	}
	return nil, nil, fmt.Errorf("tool %s não habilitada ou ausente no catálogo deste MCP", exposedName)
}

func (m *SessionMux) CallTool(ctx context.Context, exposedName string, args json.RawMessage) (CallResult, *ResolvedTool, error) {
	if err := ValidateCallArgsSize(args, m.opts.MaxCallBytes); err != nil {
		return CallResult{}, nil, err
	}

	resolved, drift, err := m.LookupTool(exposedName)
	if err != nil {
		if drift != nil {
			return CallResult{}, nil, err
		}
		return CallResult{}, nil, err
	}

	m.mu.RLock()
	slot := m.byID[resolved.UpstreamID]
	closed := m.closed
	m.mu.RUnlock()
	if closed || slot == nil {
		return CallResult{}, resolved, errors.New("sessão MCP encerrada")
	}

	callCtx, cancel := context.WithTimeout(ctx, m.opts.CallTimeout)
	defer cancel()

	// Concorrência limitada: semáforo da sessão + semáforo por upstream.
	select {
	case m.sessionSem <- struct{}{}:
		defer func() { <-m.sessionSem }()
	case <-callCtx.Done():
		return CallResult{}, resolved, fmt.Errorf("limite de concorrência da sessão atingido: %w", callCtx.Err())
	case <-m.rootCtx.Done():
		return CallResult{}, resolved, errors.New("sessão encerrada")
	}

	select {
	case slot.sem <- struct{}{}:
		defer func() { <-slot.sem }()
	case <-callCtx.Done():
		return CallResult{}, resolved, fmt.Errorf("limite de concorrência do MCP %s atingido: %w", resolved.UpstreamAlias, callCtx.Err())
	case <-m.rootCtx.Done():
		return CallResult{}, resolved, errors.New("sessão encerrada")
	}

	slot.mu.Lock()
	cli := slot.client
	slotClosed := slot.closed
	if _, hasDrift := slot.pinDrifts[resolved.OriginalName]; hasDrift {
		slot.mu.Unlock()
		return CallResult{}, resolved, fmt.Errorf("tool %s bloqueada por divergência no pin SHA-256", exposedName)
	}
	slot.mu.Unlock()
	if slotClosed || cli == nil {
		return CallResult{}, resolved, fmt.Errorf("MCP %q indisponível (degradado)", resolved.UpstreamAlias)
	}

	res, callErr := cli.CallTool(callCtx, resolved.OriginalName, args)
	if callErr != nil {
		return CallResult{}, resolved, errors.New(slot.redactor.Scrub(callErr.Error()))
	}
	return CapCallResult(res, m.opts.MaxCallBytes, slot.redactor), resolved, nil
}

// ReapproveToolPin desbloqueia uma tool em pin drift após o dono revisar o diff e aprovar o novo hash.
func (m *SessionMux) ReapproveToolPin(upstreamID, toolName, expectedSHA256 string) (LiveTool, error) {
	m.mu.RLock()
	slot, ok := m.byID[upstreamID]
	m.mu.RUnlock()
	if !ok {
		return LiveTool{}, fmt.Errorf("MCP %s não está anexado a esta sessão", upstreamID)
	}

	slot.mu.Lock()
	drift, hasDrift := slot.pinDrifts[toolName]
	live, hasLive := slot.driftLive[toolName]
	if !hasDrift || !hasLive {
		slot.mu.Unlock()
		return LiveTool{}, fmt.Errorf("nenhum drift pendente para %s em %s", toolName, slot.def.Alias)
	}
	if expectedSHA256 != "" && drift.LiveSHA256 != expectedSHA256 {
		slot.mu.Unlock()
		return LiveTool{}, fmt.Errorf("hash esperado (%s) difere do hash atual (%s)", shortHash(expectedSHA256), shortHash(drift.LiveSHA256))
	}

	pin := slot.pinsByOrig[toolName]
	pin.Description = live.Description
	pin.InputSchema = live.InputSchema
	pin.SHA256 = drift.LiveSHA256
	slot.pinsByOrig[toolName] = pin

	delete(slot.pinDrifts, toolName)
	delete(slot.driftLive, toolName)

	if pin.Enabled {
		if exposed, err := ExposeToolName(slot.def.Alias, toolName); err == nil {
			var schemaMap map[string]any
			if err := json.Unmarshal(live.InputSchema, &schemaMap); err != nil || schemaMap == nil {
				schemaMap = map[string]any{"type": "object"}
			}
			slot.activeTools[exposed] = ExposedToolDef{
				Name:            exposed,
				Description:     live.Description,
				InputSchema:     schemaMap,
				UpstreamID:      slot.def.ID,
				UpstreamAlias:   slot.def.Alias,
				Transport:       slot.def.Transport,
				OriginalName:    toolName,
				RequireApproval: pin.RequireApproval,
			}
		}
	}

	if len(slot.pinDrifts) == 0 && slot.client != nil {
		slot.status = "CONNECTED"
		slot.errMsg = ""
	}
	slot.mu.Unlock()

	m.notifyStatusChange()
	return live, nil
}

func (m *SessionMux) SnapshotStatus() ([]ipc.SessionUpstreamStatus, []ipc.PinDriftPayload) {
	m.mu.RLock()
	slots := append([]*upstreamSlot(nil), m.slots...)
	m.mu.RUnlock()

	statuses := make([]ipc.SessionUpstreamStatus, 0, len(slots))
	var drifts []ipc.PinDriftPayload

	for _, sl := range slots {
		sl.mu.Lock()
		statuses = append(statuses, ipc.SessionUpstreamStatus{
			ID:           sl.def.ID,
			Alias:        sl.def.Alias,
			Transport:    string(sl.def.Transport),
			Status:       sl.status,
			EnabledTools: len(sl.activeTools),
			DriftCount:   len(sl.pinDrifts),
			Error:        sl.errMsg,
		})
		for _, d := range sl.pinDrifts {
			drifts = append(drifts, ipc.PinDriftPayload{
				SessionID:       m.sessionID,
				UpstreamID:      d.UpstreamID,
				UpstreamAlias:   d.UpstreamAlias,
				ToolName:        d.ToolName,
				ExposedName:     d.ExposedName,
				PinnedSHA256:    d.PinnedSHA256,
				LiveSHA256:      d.LiveSHA256,
				Diff:            d.Diff,
				LiveDescription: d.LiveDescription,
				LiveInputSchema: d.LiveInputSchema,
			})
		}
		sl.mu.Unlock()
	}

	sort.Slice(drifts, func(i, j int) bool {
		return drifts[i].ExposedName < drifts[j].ExposedName
	})
	return statuses, drifts
}

func (m *SessionMux) ChildPIDs() []int {
	m.mu.RLock()
	slots := append([]*upstreamSlot(nil), m.slots...)
	m.mu.RUnlock()

	var pids []int
	for _, sl := range slots {
		sl.mu.Lock()
		if sl.client != nil && sl.client.PID() > 0 {
			pids = append(pids, sl.client.PID())
		}
		sl.mu.Unlock()
	}
	return pids
}

func (m *SessionMux) Close() {
	m.closeOnce.Do(func() {
		m.mu.Lock()
		m.closed = true
		slots := append([]*upstreamSlot(nil), m.slots...)
		m.mu.Unlock()

		m.rootCancel()

		var wg sync.WaitGroup
		for _, sl := range slots {
			wg.Add(1)
			go func(s *upstreamSlot) {
				defer wg.Done()
				s.mu.Lock()
				s.closed = true
				cli := s.client
				s.client = nil
				s.activeTools = make(map[string]ExposedToolDef)
				s.mu.Unlock()
				if cli != nil {
					_ = cli.Close()
				}
				s.redactor.Clear()
			}(sl)
		}
		wg.Wait()
	})
}

func (m *SessionMux) notifyStatusChange() {
	if m.opts.OnStatusChange != nil {
		st, dr := m.SnapshotStatus()
		m.opts.OnStatusChange(st, dr)
	}
}

// --- Inspeção efêmera sob demanda (ao cadastrar/revisar MCP na UI) ---

type InspectUpstreamRequest struct {
	UpstreamID      string            `json:"upstream_id,omitempty"`
	Alias           string            `json:"alias"`
	Transport       TransportType     `json:"transport"`
	Stdio           *StdioConfig      `json:"stdio,omitempty"`
	HTTP            *HTTPConfig       `json:"http,omitempty"`
	AuthSecret      string            `json:"auth_secret,omitempty"`
	SecretEnvValues map[string]string `json:"secret_env_values,omitempty"`
}

type DiscoveredTool struct {
	Name            string          `json:"name"`
	ExposedName     string          `json:"exposed_name"`
	Description     string          `json:"description"`
	InputSchema     json.RawMessage `json:"input_schema"`
	SHA256          string          `json:"sha256"`
	Enabled         bool            `json:"enabled"`
	RequireApproval bool            `json:"require_approval"` // padrão true ("aprovar tudo")
	Changed         bool            `json:"changed,omitempty"`
	Diff            string          `json:"diff,omitempty"`
}

type InspectUpstreamResult struct {
	ServerInfo ServerInfo       `json:"server_info"`
	Tools      []DiscoveredTool `json:"tools"`
}

// InspectUpstream conecta UMA vez sob demanda, lista tools com SHA-256 e fecha imediatamente (zero órfão).
func InspectUpstream(
	ctx context.Context,
	cat *Catalog,
	req InspectUpstreamRequest,
	isElevatedFn func() bool,
) (InspectUpstreamResult, error) {
	if err := ValidateAlias(req.Alias); err != nil {
		return InspectUpstreamResult{}, err
	}
	if req.Transport != TransportStdio && req.Transport != TransportHTTP {
		return InspectUpstreamResult{}, fmt.Errorf("transporte inválido: %q", req.Transport)
	}

	inspectCtx, cancel := context.WithTimeout(ctx, DefaultConnectTimeout)
	defer cancel()

	var existing *Upstream
	if req.UpstreamID != "" && cat != nil {
		existing, _ = cat.Get(req.UpstreamID)
	}

	red := vault.NewRedactor()
	defer red.Clear()

	var (
		cli Client
		err error
	)

	switch req.Transport {
	case TransportStdio:
		if err := ValidateStdioConfig(req.Stdio); err != nil {
			return InspectUpstreamResult{}, err
		}
		secMap := make(map[string][]byte)
		if existing != nil && cat != nil {
			if saved, sErr := cat.ResolveEnvSecrets(existing); sErr == nil {
				for k, v := range saved {
					secMap[k] = v
				}
			}
		}
		for k, v := range req.SecretEnvValues {
			secMap[k] = []byte(v)
		}
		for _, v := range secMap {
			red.Add(v)
		}
		cli, err = NewStdioClient(StdioClientOptions{
			Alias:        req.Alias,
			Config:       req.Stdio,
			SecretEnv:    secMap,
			Redactor:     red,
			MaxCallBytes: MaxCallPayloadBytes,
			IsElevatedFn: isElevatedFn,
		})
		for _, v := range secMap {
			vault.ZeroBytes(v)
		}
		if err != nil {
			return InspectUpstreamResult{}, errors.New(red.Scrub(err.Error()))
		}

	case TransportHTTP:
		if err := ValidateHTTPConfig(req.HTTP); err != nil {
			return InspectUpstreamResult{}, err
		}
		var authSec []byte
		if req.HTTP.Auth.Enabled {
			if req.AuthSecret != "" {
				authSec = []byte(req.AuthSecret)
			} else if existing != nil && cat != nil {
				var sErr error
				authSec, sErr = cat.ResolveAuthSecret(existing)
				if sErr != nil {
					return InspectUpstreamResult{}, sErr
				}
			}
		}
		if len(authSec) > 0 {
			red.Add(authSec)
		}
		tmpUp := &Upstream{
			ID:        req.UpstreamID,
			Alias:     req.Alias,
			Transport: TransportHTTP,
			HTTP:      req.HTTP,
		}
		cli, err = newHTTPClient(inspectCtx, tmpUp, authSec, red, MaxCallPayloadBytes, nil)
		vault.ZeroBytes(authSec)
		if err != nil {
			return InspectUpstreamResult{}, errors.New(red.Scrub(err.Error()))
		}
	}
	defer func() { _ = cli.Close() }()

	info, err := cli.Initialize(inspectCtx)
	if err != nil {
		return InspectUpstreamResult{}, errors.New(red.Scrub(err.Error()))
	}
	liveTools, err := cli.ListTools(inspectCtx)
	if err != nil {
		return InspectUpstreamResult{}, errors.New(red.Scrub(err.Error()))
	}

	existingPins := make(map[string]ToolPin)
	if existing != nil {
		for _, p := range existing.Tools {
			existingPins[p.Name] = p
		}
	}

	out := make([]DiscoveredTool, 0, len(liveTools))
	for _, lt := range liveTools {
		exposed, err := ExposeToolName(req.Alias, lt.Name)
		if err != nil {
			continue
		}
		dt := DiscoveredTool{
			Name:            lt.Name,
			ExposedName:     exposed,
			Description:     lt.Description,
			InputSchema:     lt.InputSchema,
			SHA256:          lt.SHA256,
			Enabled:         true,
			RequireApproval: true, // padrão aprovar tudo
		}
		if prev, ok := existingPins[lt.Name]; ok {
			dt.Enabled = prev.Enabled
			dt.RequireApproval = prev.RequireApproval
			if prev.SHA256 != lt.SHA256 {
				dt.Changed = true
				dt.Diff = BuildPinDiff(prev, lt)
			}
		}
		out = append(out, dt)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return InspectUpstreamResult{
		ServerInfo: info,
		Tools:      out,
	}, nil
}
