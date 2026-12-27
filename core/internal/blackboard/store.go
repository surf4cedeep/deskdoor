package blackboard

import (
	"errors"
	"fmt"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"
)

const (
	MaxEntriesPerScope = 64
	MaxValueBytes      = 16 * 1024
	MaxRecentEvents    = 25
)

var validKeyRe = regexp.MustCompile(`^[a-zA-Z0-9_./-]{1,64}$`)

type Entry struct {
	Key       string   `json:"key"`
	Value     string   `json:"value"`
	Author    string   `json:"author,omitempty"`
	Tags      []string `json:"tags,omitempty"`
	UpdatedAt string   `json:"updated_at"`
}

type HandoffNote struct {
	SessionID      string   `json:"session_id"`
	Label          string   `json:"label"`
	Workspace      string   `json:"workspace"`
	FreedomLevel   string   `json:"freedom_level"`
	GitStaging     bool     `json:"git_staging,omitempty"`
	StagingBranch  string   `json:"staging_branch,omitempty"`
	Summary        string   `json:"summary"`
	NextSteps      []string `json:"next_steps,omitempty"`
	Author         string   `json:"author,omitempty"`
	CreatedAt      string   `json:"created_at"`
	Blackboard     []Entry  `json:"blackboard,omitempty"`
	RecentActivity []string `json:"recent_activity,omitempty"`
}

type scopeBoard struct {
	entries  map[string]Entry
	activity []string
	handoff  *HandoffNote
}

// Store mantém quadros compartilhados (blackboard) e pacotes de handoff 100% em RAM,
// indexados por escopo (ex.: workspace canonicalizado). Zera ao fechar ou no STOP ALL.
type Store struct {
	mu     sync.RWMutex
	scopes map[string]*scopeBoard
}

func NewStore() *Store {
	return &Store{
		scopes: make(map[string]*scopeBoard),
	}
}

func ValidateKey(key string) error {
	if !validKeyRe.MatchString(key) || strings.Contains(key, "..") {
		return errors.New("chave inválida no blackboard (use 1..64 chars em [a-zA-Z0-9_./-], sem '..')")
	}
	return nil
}

func (s *Store) getOrCreate(scope string) *scopeBoard {
	b, ok := s.scopes[scope]
	if !ok {
		b = &scopeBoard{
			entries: make(map[string]Entry),
		}
		s.scopes[scope] = b
	}
	return b
}

func (s *Store) Set(scope, key, value, author string, tags []string) (Entry, error) {
	if err := ValidateKey(key); err != nil {
		return Entry{}, err
	}
	if len(value) > MaxValueBytes {
		return Entry{}, fmt.Errorf("valor excede limite de %d bytes no blackboard", MaxValueBytes)
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	b := s.getOrCreate(scope)
	if _, exists := b.entries[key]; !exists && len(b.entries) >= MaxEntriesPerScope {
		return Entry{}, fmt.Errorf("limite de %d entradas no blackboard atingido", MaxEntriesPerScope)
	}

	cleanTags := make([]string, 0, len(tags))
	for _, tg := range tags {
		if t := strings.TrimSpace(tg); t != "" {
			cleanTags = append(cleanTags, t)
		}
	}

	entry := Entry{
		Key:       key,
		Value:     value,
		Author:    strings.TrimSpace(author),
		Tags:      cleanTags,
		UpdatedAt: time.Now().UTC().Format(time.RFC3339),
	}
	b.entries[key] = entry
	return entry, nil
}

func (s *Store) Delete(scope, key string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	b, ok := s.scopes[scope]
	if !ok {
		return false
	}
	if _, exists := b.entries[key]; !exists {
		return false
	}
	delete(b.entries, key)
	return true
}

func (s *Store) Get(scope, key string) (Entry, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	b, ok := s.scopes[scope]
	if !ok {
		return Entry{}, false
	}
	e, exists := b.entries[key]
	return e, exists
}

func (s *Store) List(scope, prefix string) []Entry {
	s.mu.RLock()
	defer s.mu.RUnlock()
	b, ok := s.scopes[scope]
	if !ok {
		return []Entry{}
	}
	out := make([]Entry, 0, len(b.entries))
	for k, v := range b.entries {
		if prefix != "" && !strings.HasPrefix(k, prefix) {
			continue
		}
		out = append(out, v)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Key < out[j].Key })
	return out
}

func (s *Store) RecordActivity(scope, line string) {
	line = strings.TrimSpace(line)
	if scope == "" || line == "" {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	b := s.getOrCreate(scope)
	b.activity = append(b.activity, line)
	if len(b.activity) > MaxRecentEvents {
		b.activity = append([]string(nil), b.activity[len(b.activity)-MaxRecentEvents:]...)
	}
}

func (s *Store) SaveHandoff(scope string, note HandoffNote) HandoffNote {
	s.mu.Lock()
	defer s.mu.Unlock()
	b := s.getOrCreate(scope)

	entries := make([]Entry, 0, len(b.entries))
	for _, v := range b.entries {
		entries = append(entries, v)
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].Key < entries[j].Key })

	note.CreatedAt = time.Now().UTC().Format(time.RFC3339)
	note.Blackboard = entries
	note.RecentActivity = append([]string(nil), b.activity...)
	cp := note
	b.handoff = &cp
	return note
}

func (s *Store) GetHandoff(scope string) (HandoffNote, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	b, ok := s.scopes[scope]
	if !ok || b.handoff == nil {
		return HandoffNote{}, false
	}
	return *b.handoff, true
}

// ClearScope remove todo o quadro e handoff de um escopo específico.
func (s *Store) ClearScope(scope string) {
	s.mu.Lock()
	delete(s.scopes, scope)
	s.mu.Unlock()
}

// ClearAll apaga todos os quadros e handoffs da RAM (STOP ALL / encerramento).
func (s *Store) ClearAll() {
	s.mu.Lock()
	s.scopes = make(map[string]*scopeBoard)
	s.mu.Unlock()
}
