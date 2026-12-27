package executor

import (
	"errors"
	"fmt"
	"os/exec"
	"sync"
	"time"
)

const MaxProcsPerSession = 5
const procRingBytes = 64 * 1024

type ringBuf struct {
	mu        sync.Mutex
	data      []byte
	truncated bool
}

func (r *ringBuf) Write(p []byte) (int, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.data = append(r.data, p...)
	if len(r.data) > procRingBytes {
		r.data = append([]byte(nil), r.data[len(r.data)-procRingBytes:]...)
		r.truncated = true
	}
	return len(p), nil
}
func (r *ringBuf) snapshot(offset int) (string, int, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if offset < 0 {
		offset = 0
	}
	// offset é absoluto desde o início lógico; ring guarda só a cauda.
	// Simplificação honesta: offset conta a partir da cauda atual quando truncado.
	if offset > len(r.data) {
		offset = len(r.data)
	}
	return string(r.data[offset:]), len(r.data), r.truncated
}

type bgProc struct {
	id        string
	sessionID string
	command   string
	cwd       string
	startedAt time.Time
	stdout    *ringBuf
	stderr    *ringBuf
	kill      func()
	done      chan struct{}
	mu        sync.Mutex
	exited    bool
	exitCode  int
}

type ProcInfo struct {
	ID        string `json:"proc_id"`
	Command   string `json:"command"`
	CWD       string `json:"cwd"`
	Running   bool   `json:"running"`
	ExitCode  *int   `json:"exit_code,omitempty"`
	StartedAt string `json:"started_at"`
}
type ProcReadResult struct {
	ProcInfo
	Stdout    string `json:"stdout"`
	Stderr    string `json:"stderr"`
	NextOut   int    `json:"next_stdout_offset"`
	NextErr   int    `json:"next_stderr_offset"`
	Truncated bool   `json:"truncated"`
}

type ProcManager struct {
	mu    sync.Mutex
	procs map[string]*bgProc
	seq   int
}

func NewProcManager() *ProcManager { return &ProcManager{procs: map[string]*bgProc{}} }

// Start sobe comando de shell em background. onExit é chamado 1x ao terminar (natural ou kill).
func (m *ProcManager) Start(sessionID, command, cwd string, asAdmin bool, admin *AdminVault, onExit func()) (ProcInfo, error) {
	m.mu.Lock()
	count := 0
	for _, p := range m.procs {
		p.mu.Lock()
		running := !p.exited
		p.mu.Unlock()
		if p.sessionID == sessionID && running {
			count++
		}
	}
	if count >= MaxProcsPerSession {
		m.mu.Unlock()
		return ProcInfo{}, fmt.Errorf("limite de %d processos em background por sessão atingido", MaxProcsPerSession)
	}
	m.seq++
	id := fmt.Sprintf("proc_%d", m.seq)
	m.mu.Unlock()

	p := &bgProc{id: id, sessionID: sessionID, command: command, cwd: cwd, startedAt: time.Now(), stdout: &ringBuf{}, stderr: &ringBuf{}, done: make(chan struct{})}
	kill, wait, err := startPlatformProc(command, cwd, asAdmin, admin, p.stdout, p.stderr)
	if err != nil {
		return ProcInfo{}, err
	}
	p.kill = kill
	m.mu.Lock()
	m.procs[id] = p
	m.mu.Unlock()
	go func() {
		werr := wait()
		p.mu.Lock()
		p.exited = true
		if werr != nil {
			var ee *exec.ExitError
			if errors.As(werr, &ee) {
				p.exitCode = ee.ExitCode()
			} else {
				p.exitCode = -1
			}
		}
		p.mu.Unlock()
		close(p.done)
		if onExit != nil {
			onExit()
		}
	}()
	return p.info(), nil
}

func (p *bgProc) info() ProcInfo {
	p.mu.Lock()
	defer p.mu.Unlock()
	inf := ProcInfo{ID: p.id, Command: p.command, CWD: p.cwd, Running: !p.exited, StartedAt: p.startedAt.UTC().Format(time.RFC3339)}
	if p.exited {
		ec := p.exitCode
		inf.ExitCode = &ec
	}
	return inf
}

func (m *ProcManager) get(sessionID, id string) (*bgProc, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	p, ok := m.procs[id]
	if !ok || p.sessionID != sessionID {
		return nil, errors.New("processo não encontrado nesta sessão")
	}
	return p, nil
}

func (m *ProcManager) Read(sessionID, id string, outOff, errOff int) (ProcReadResult, error) {
	p, err := m.get(sessionID, id)
	if err != nil {
		return ProcReadResult{}, err
	}
	out, nextOut, t1 := p.stdout.snapshot(outOff)
	errS, nextErr, t2 := p.stderr.snapshot(errOff)
	return ProcReadResult{ProcInfo: p.info(), Stdout: out, Stderr: errS, NextOut: nextOut, NextErr: nextErr, Truncated: t1 || t2}, nil
}

func (m *ProcManager) Stop(sessionID, id string) (ProcInfo, error) {
	p, err := m.get(sessionID, id)
	if err != nil {
		return ProcInfo{}, err
	}
	p.mu.Lock()
	running := !p.exited
	p.mu.Unlock()
	if running && p.kill != nil {
		p.kill()
		select {
		case <-p.done:
		case <-time.After(5 * time.Second):
		}
	}
	return p.info(), nil
}

// KillSession mata todos os processos da sessão (kill/TTL/STOP ALL/fechar).
func (m *ProcManager) KillSession(sessionID string) {
	m.mu.Lock()
	var list []*bgProc
	for _, p := range m.procs {
		if p.sessionID == sessionID {
			list = append(list, p)
		}
	}
	m.mu.Unlock()
	for _, p := range list {
		_, _ = m.Stop(sessionID, p.id)
	}
}
func (m *ProcManager) KillAll() {
	m.mu.Lock()
	ids := map[string]bool{}
	for _, p := range m.procs {
		ids[p.sessionID] = true
	}
	m.mu.Unlock()
	for sid := range ids {
		m.KillSession(sid)
	}
}
