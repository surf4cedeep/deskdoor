package executor

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"deskdoor/core/internal/session"
)

const (
	MaxListEntries = 500
	MaxReadBytes   = 128 * 1024 // 128 KB
	DefaultMaxLine = 300
	// MaxPrepareBytes é o teto de arquivo para preparar escrita/
	// patch/manage (DD-14), conferido ANTES de ler: sem ele um
	// arquivo de GB ia inteiro para a RAM no preparo, antes de
	// qualquer aprovação. Casa com o teto de undo da sessão.
	MaxPrepareBytes = 20 * 1024 * 1024
)

// readFileCapped lê no máximo max bytes, recusando antes pelo tamanho
// (stat) e durante a leitura (arquivo que cresce entre stat e read).
func readFileCapped(path string, max int64) ([]byte, error) {
	info, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	if info.IsDir() {
		return nil, fmt.Errorf("%s é um diretório", path)
	}
	if info.Size() > max {
		return nil, fmt.Errorf("arquivo acima de %d MB recusado: %s", max/(1024*1024), path)
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, max+1))
	if err != nil {
		return nil, err
	}
	if int64(len(b)) > max {
		return nil, fmt.Errorf("arquivo acima de %d MB recusado: %s", max/(1024*1024), path)
	}
	return b, nil
}

type ListEntry struct {
	Path  string `json:"path"`
	IsDir bool   `json:"is_dir"`
	Size  int64  `json:"size"`
}

type ListResult struct {
	Entries   []ListEntry `json:"entries"`
	Truncated bool        `json:"truncated"`
}

func FSList(root string, depth int, includeHidden bool) (ListResult, error) {
	if depth < 1 {
		depth = 1
	}
	if depth > 3 {
		depth = 3
	}

	var res ListResult
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil // pula entradas inacessíveis sem derrubar a listagem inteira
		}
		if p == root {
			return nil
		}

		rel, err := filepath.Rel(root, p)
		if err != nil {
			return nil
		}
		parts := strings.Split(rel, string(filepath.Separator))
		level := len(parts)
		name := d.Name()

		if !includeHidden && strings.HasPrefix(name, ".") {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if depth > 1 && d.IsDir() && (name == ".git" || name == "node_modules") {
			return filepath.SkipDir
		}

		if len(res.Entries) >= MaxListEntries {
			res.Truncated = true
			return filepath.SkipAll
		}

		var size int64
		if info, ierr := d.Info(); ierr == nil && !d.IsDir() {
			size = info.Size()
		}
		res.Entries = append(res.Entries, ListEntry{
			Path:  filepath.ToSlash(rel),
			IsDir: d.IsDir(),
			Size:  size,
		})

		if d.IsDir() && level >= depth {
			return filepath.SkipDir
		}
		return nil
	})
	return res, err
}

type ReadResult struct {
	Content    string `json:"content"`
	StartLine  int    `json:"start_line"`
	EndLine    int    `json:"end_line"`
	TotalLines int    `json:"total_lines"`
	Truncated  bool   `json:"truncated"`
}

func FSRead(path string, startLine, maxLines int) (ReadResult, error) {
	if startLine < 1 {
		startLine = 1
	}
	if maxLines <= 0 {
		maxLines = DefaultMaxLine
	}

	f, err := os.Open(path)
	if err != nil {
		return ReadResult{}, err
	}
	defer f.Close()

	// Leitura limitada para proteção de memória + checagem de arquivo binário.
	buf, err := io.ReadAll(io.LimitReader(f, MaxReadBytes+1))
	if err != nil {
		return ReadResult{}, err
	}

	sniffLen := len(buf)
	if sniffLen > 8192 {
		sniffLen = 8192
	}
	if bytes.IndexByte(buf[:sniffLen], 0) != -1 {
		return ReadResult{}, errors.New("arquivo binário detectado; leitura de texto recusada")
	}

	truncatedByBytes := len(buf) > MaxReadBytes
	if truncatedByBytes {
		buf = buf[:MaxReadBytes]
	}

	lines := strings.Split(string(buf), "\n")
	total := len(lines)
	if startLine > total {
		return ReadResult{StartLine: startLine, EndLine: startLine - 1, TotalLines: total}, nil
	}

	endIdx := startLine - 1 + maxLines
	truncatedByLines := false
	if endIdx < total {
		truncatedByLines = true
	} else {
		endIdx = total
	}

	slice := lines[startLine-1 : endIdx]
	return ReadResult{
		Content:    strings.Join(slice, "\n"),
		StartLine:  startLine,
		EndLine:    endIdx,
		TotalLines: total,
		Truncated:  truncatedByBytes || truncatedByLines,
	}, nil
}

type WritePlan struct {
	Path      string
	Existed   bool
	Mode      fs.FileMode
	PrevBytes []byte
	NextBytes []byte
	Diff      string
}

// PrepareWrite calcula o novo conteúdo e gera o diff ANTES de pedir aprovação ou gravar.
func PrepareWrite(path, mode, content, oldText string) (*WritePlan, error) {
	var existed bool
	var prev []byte
	fileMode := fs.FileMode(0644)

	if len(content) > MaxPrepareBytes || len(oldText) > MaxPrepareBytes {
		return nil, fmt.Errorf("conteúdo acima de %d MB recusado em fs_write", MaxPrepareBytes/(1024*1024))
	}
	if info, err := os.Stat(path); err == nil {
		existed = true
		fileMode = info.Mode().Perm()
		// DD-14: teto conferido antes de ler o arquivo inteiro.
		prev, err = readFileCapped(path, MaxPrepareBytes)
		if err != nil {
			return nil, err
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}

	var next []byte
	switch mode {
	case "", "overwrite":
		next = []byte(content)
	case "replace":
		if !existed {
			return nil, errors.New("mode=replace exige que o arquivo já exista")
		}
		if oldText == "" {
			return nil, errors.New("old_text é obrigatório quando mode=replace")
		}
		prevStr := string(prev)
		count := strings.Count(prevStr, oldText)
		if count == 0 {
			return nil, errors.New("old_text não encontrado no arquivo")
		}
		if count > 1 {
			return nil, fmt.Errorf("old_text aparece %d vezes; forneça mais contexto para substituição única", count)
		}
		next = []byte(strings.Replace(prevStr, oldText, content, 1))
	default:
		return nil, fmt.Errorf("mode inválido: %s (use overwrite ou replace)", mode)
	}

	return &WritePlan{
		Path:      path,
		Existed:   existed,
		Mode:      fileMode,
		PrevBytes: prev,
		NextBytes: next,
		Diff:      buildCompactDiff(path, string(prev), string(next), existed),
	}, nil
}

// ApplyWrite grava atomicamente e salva o snapshot de Undo na sessão.
func ApplyWrite(s *session.Session, entryID string, plan *WritePlan) (reversible bool, err error) {
	if err := os.MkdirAll(filepath.Dir(plan.Path), 0755); err != nil {
		return false, err
	}
	if err := atomicWriteFile(plan.Path, plan.NextBytes, plan.Mode); err != nil {
		return false, err
	}

	snap := &session.FileSnapshot{
		EntryID:   entryID,
		Path:      plan.Path,
		Existed:   plan.Existed,
		Mode:      uint32(plan.Mode),
		PrevBytes: plan.PrevBytes,
		SizeBytes: len(plan.PrevBytes),
	}
	return s.SaveSnapshot(snap), nil
}

// RevertWrite desfaz uma escrita de fs_write usando o snapshot em memória.
func RevertWrite(s *session.Session, entryID string) (string, error) {
	snap, ok := s.GetSnapshot(entryID)
	if !ok {
		return "", errors.New("snapshot não encontrado ou descartado por limite de memória")
	}
	if snap.Reverted {
		return "", errors.New("esta escrita já foi revertida")
	}

	if !snap.Existed {
		if err := os.Remove(snap.Path); err != nil && !errors.Is(err, os.ErrNotExist) {
			return "", err
		}
	} else {
		if err := atomicWriteFile(snap.Path, snap.PrevBytes, fs.FileMode(snap.Mode)); err != nil {
			return "", err
		}
	}

	s.MarkReverted(entryID)
	return snap.Path, nil
}

// buildCompactDiff produz um preview enxuto (+/-) para o card de aprovação e log.
func buildCompactDiff(path, prev, next string, existed bool) string {
	var b strings.Builder
	if !existed {
		fmt.Fprintf(&b, "--- /dev/null\n+++ %s\n", path)
	} else {
		fmt.Fprintf(&b, "--- %s\n+++ %s\n", path, path)
	}

	oldLines := strings.Split(prev, "\n")
	newLines := strings.Split(next, "\n")
	if !existed {
		oldLines = nil
	}

	// Encontra prefixo e sufixo idênticos para exibir apenas o miolo alterado.
	prefix := 0
	for prefix < len(oldLines) && prefix < len(newLines) && oldLines[prefix] == newLines[prefix] {
		prefix++
	}
	oldEnd := len(oldLines)
	newEnd := len(newLines)
	for oldEnd > prefix && newEnd > prefix && oldLines[oldEnd-1] == newLines[newEnd-1] {
		oldEnd--
		newEnd--
	}

	const maxPreviewLines = 120
	emitted := 0
	fmt.Fprintf(&b, "@@ -%d,%d +%d,%d @@\n", prefix+1, oldEnd-prefix, prefix+1, newEnd-prefix)

	for i := prefix; i < oldEnd; i++ {
		if emitted >= maxPreviewLines {
			b.WriteString("... (diff truncado)\n")
			return b.String()
		}
		b.WriteString("-" + oldLines[i] + "\n")
		emitted++
	}
	for i := prefix; i < newEnd; i++ {
		if emitted >= maxPreviewLines {
			b.WriteString("... (diff truncado)\n")
			return b.String()
		}
		b.WriteString("+" + newLines[i] + "\n")
		emitted++
	}
	return b.String()
}
