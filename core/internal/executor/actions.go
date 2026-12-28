package executor

import (
	"bytes"
	"encoding/base64"
	"errors"
	"fmt"
	"image"
	"image/color"
	_ "image/gif"
	"image/jpeg"
	"image/png"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"

	"deskdoor/core/internal/session"
)

// ---------- fs_glob ----------

type GlobResult struct {
	Matches   []string `json:"matches"`
	Truncated bool     `json:"truncated"`
}

// matchGlob casa pattern com caminho slash; ** atravessa diretórios.
func matchGlob(pattern, name string) bool {
	pattern = strings.TrimPrefix(path.Clean("/"+pattern), "/")
	name = strings.TrimPrefix(path.Clean("/"+name), "/")
	return matchSegs(strings.Split(pattern, "/"), strings.Split(name, "/"))
}
func matchSegs(pat, name []string) bool {
	for len(pat) > 0 {
		if pat[0] == "**" {
			if len(pat) == 1 {
				return true
			}
			for i := 0; i <= len(name); i++ {
				if matchSegs(pat[1:], name[i:]) {
					return true
				}
			}
			return false
		}
		if len(name) == 0 {
			return false
		}
		ok, err := path.Match(pat[0], name[0])
		if err != nil || !ok {
			return false
		}
		pat, name = pat[1:], name[1:]
	}
	return len(name) == 0
}

func loadGitignore(root string) []string {
	b, err := readFileCapped(filepath.Join(root, ".gitignore"), 1024*1024)
	if err != nil {
		return nil
	}
	var out []string
	for _, l := range strings.Split(string(b), "\n") {
		l = strings.TrimSpace(l)
		if l == "" || strings.HasPrefix(l, "#") || strings.HasPrefix(l, "!") {
			continue
		}
		out = append(out, strings.TrimSuffix(l, "/"))
	}
	return out
}
func gitignored(pats []string, rel string, isDir bool) bool {
	base := path.Base(rel)
	for _, p := range pats {
		pp := strings.TrimPrefix(p, "/")
		if !strings.Contains(pp, "/") {
			if ok, _ := path.Match(pp, base); ok {
				return true
			}
			continue
		}
		if matchGlob(pp, rel) || matchGlob(pp+"/**", rel) {
			return true
		}
		_ = isDir
	}
	return false
}

func FSGlob(root, pattern string, maxResults int, includeHidden bool, skipPath func(string) bool) (GlobResult, error) {
	pattern = strings.TrimSpace(strings.ReplaceAll(pattern, `\`, "/"))
	if pattern == "" {
		return GlobResult{}, errors.New("pattern é obrigatório em fs_glob")
	}
	if strings.HasPrefix(pattern, "/") || strings.Contains(pattern, "..") {
		return GlobResult{}, errors.New("pattern deve ser relativo ao workspace, sem '..'")
	}
	if maxResults <= 0 {
		maxResults = 200
	}
	if maxResults > 1000 {
		maxResults = 1000
	}
	ign := loadGitignore(root)
	res := GlobResult{Matches: []string{}}
	errStop := errors.New("stop")
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil || p == root {
			return nil
		}
		if skipPath != nil && skipPath(p) {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		rel, rerr := filepath.Rel(root, p)
		if rerr != nil {
			return nil
		}
		relSlash := filepath.ToSlash(rel)
		if !includeHidden && strings.HasPrefix(d.Name(), ".") && d.Name() != ".gitignore" {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if d.IsDir() && defaultSkipDirs[d.Name()] {
			return filepath.SkipDir
		}
		if gitignored(ign, relSlash, d.IsDir()) {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if matchGlob(pattern, relSlash) {
			res.Matches = append(res.Matches, relSlash)
			if len(res.Matches) >= maxResults {
				res.Truncated = true
				return errStop
			}
		}
		return nil
	})
	if err != nil && !errors.Is(err, errStop) {
		return GlobResult{}, err
	}
	sort.Strings(res.Matches)
	return res, nil
}

// ---------- fs_patch ----------

type PatchEdit struct {
	OldText    string `json:"old_text"`
	NewText    string `json:"new_text"`
	ReplaceAll bool   `json:"replace_all,omitempty"`
}
type PatchFile struct {
	Path  string // já resolvido absoluto
	Edits []PatchEdit
}
type PatchPlan struct {
	Files []*WritePlan
	Diff  string
}

// PreparePatch valida TODOS os arquivos antes de qualquer escrita (atômico na validação).
func PreparePatch(files []PatchFile) (*PatchPlan, error) {
	if len(files) == 0 {
		return nil, errors.New("files é obrigatório em fs_patch")
	}
	if len(files) > 20 {
		return nil, errors.New("fs_patch aceita no máximo 20 arquivos por chamada")
	}
	plan := &PatchPlan{}
	var diffs []string
	seen := map[string]bool{}
	for _, f := range files {
		if seen[f.Path] {
			return nil, fmt.Errorf("arquivo repetido em fs_patch: %s", f.Path)
		}
		seen[f.Path] = true
		if len(f.Edits) == 0 || len(f.Edits) > 50 {
			return nil, fmt.Errorf("edits deve ter 1..50 itens em %s", f.Path)
		}
		info, err := os.Stat(f.Path)
		if err != nil {
			return nil, fmt.Errorf("fs_patch exige arquivo existente %s: %w", f.Path, err)
		}
		prev, err := readFileCapped(f.Path, MaxPrepareBytes)
		if err != nil {
			return nil, err
		}
		if bytes.IndexByte(prev, 0) >= 0 {
			return nil, fmt.Errorf("arquivo binário recusado em fs_patch: %s", f.Path)
		}
		next := string(prev)
		for i, e := range f.Edits {
			if e.OldText == "" {
				return nil, fmt.Errorf("old_text vazio em %s edição %d", f.Path, i+1)
			}
			count := strings.Count(next, e.OldText)
			if count == 0 {
				return nil, fmt.Errorf("old_text não encontrado em %s edição %d", f.Path, i+1)
			}
			if count > 1 && !e.ReplaceAll {
				return nil, fmt.Errorf("old_text aparece %d vezes em %s edição %d; use replace_all ou mais contexto", count, f.Path, i+1)
			}
			if e.ReplaceAll {
				next = strings.ReplaceAll(next, e.OldText, e.NewText)
			} else {
				next = strings.Replace(next, e.OldText, e.NewText, 1)
			}
		}
		wp := &WritePlan{Path: f.Path, Existed: true, Mode: info.Mode().Perm(), PrevBytes: prev, NextBytes: []byte(next), Diff: buildCompactDiff(f.Path, string(prev), next, true)}
		plan.Files = append(plan.Files, wp)
		diffs = append(diffs, wp.Diff)
	}
	plan.Diff = strings.Join(diffs, "\n")
	return plan, nil
}

// ApplyPatch grava todos; em erro no meio, restaura os já gravados.
func ApplyPatch(s *session.Session, entryID string, plan *PatchPlan) (bool, error) {
	reversible := true
	for i, wp := range plan.Files {
		if err := atomicWriteFile(wp.Path, wp.NextBytes, wp.Mode); err != nil {
			for _, done := range plan.Files[:i] {
				_ = atomicWriteFile(done.Path, done.PrevBytes, done.Mode)
			}
			return false, err
		}
		snap := &session.FileSnapshot{EntryID: fmt.Sprintf("%s#%d", entryID, i), Path: wp.Path, Existed: true, Mode: uint32(wp.Mode), PrevBytes: wp.PrevBytes, SizeBytes: len(wp.PrevBytes)}
		if !s.SaveSnapshot(snap) {
			reversible = false
		}
	}
	// snapshot principal p/ undo da entrada (primeiro arquivo); demais via #i
	if len(plan.Files) > 0 {
		_ = s.SaveSnapshot(&session.FileSnapshot{EntryID: entryID, Path: plan.Files[0].Path, Existed: true, Mode: uint32(plan.Files[0].Mode), PrevBytes: plan.Files[0].PrevBytes, SizeBytes: len(plan.Files[0].PrevBytes)})
	}
	return reversible, nil
}

// ---------- fs_manage ----------

type ManagePlan struct {
	Op       string
	Path     string
	Dest     string
	IsDir    bool
	Prev     []byte
	Mode     fs.FileMode
	DestPrev []byte
	DestHad  bool
	Summary  string
}

func PrepareManage(op, p, dest string, overwrite bool) (*ManagePlan, error) {
	info, err := os.Stat(p)
	if err != nil {
		return nil, err
	}
	plan := &ManagePlan{Op: op, Path: p, Dest: dest, IsDir: info.IsDir(), Mode: info.Mode().Perm()}
	switch op {
	case "delete":
		if info.IsDir() {
			entries, _ := os.ReadDir(p)
			if len(entries) > 0 {
				return nil, errors.New("fs_manage delete só apaga arquivo ou diretório vazio (use shell_exec aprovado p/ recursivo)")
			}
		} else {
			if info.Size() > 20*1024*1024 {
				return nil, errors.New("arquivo acima de 20 MB: delete sem snapshot recusado")
			}
			plan.Prev, err = readFileCapped(p, MaxPrepareBytes)
			if err != nil {
				return nil, err
			}
		}
		plan.Summary = "delete " + p
	case "move":
		if dest == "" || dest == p {
			return nil, errors.New("dest válido é obrigatório em fs_manage move")
		}
		if di, derr := os.Stat(dest); derr == nil {
			if !overwrite {
				return nil, errors.New("dest já existe; use overwrite=true")
			}
			if di.IsDir() || info.IsDir() {
				return nil, errors.New("overwrite só entre arquivos")
			}
			plan.DestHad = true
			plan.DestPrev, err = readFileCapped(dest, MaxPrepareBytes)
			if err != nil {
				return nil, err
			}
		}
		if !info.IsDir() {
			if info.Size() > 20*1024*1024 {
				return nil, errors.New("arquivo acima de 20 MB: move sem snapshot recusado")
			}
			plan.Prev, err = readFileCapped(p, MaxPrepareBytes)
			if err != nil {
				return nil, err
			}
		}
		plan.Summary = "move " + p + " -> " + dest
	default:
		return nil, fmt.Errorf("op inválido em fs_manage %q (use: delete, move)", op)
	}
	return plan, nil
}

func ApplyManage(s *session.Session, entryID string, plan *ManagePlan) (bool, error) {
	switch plan.Op {
	case "delete":
		if err := os.Remove(plan.Path); err != nil {
			return false, err
		}
		if plan.IsDir {
			return false, nil
		}
		return s.SaveSnapshot(&session.FileSnapshot{EntryID: entryID, Path: plan.Path, Existed: true, Mode: uint32(plan.Mode), PrevBytes: plan.Prev, SizeBytes: len(plan.Prev)}), nil
	case "move":
		if err := os.MkdirAll(filepath.Dir(plan.Dest), 0755); err != nil {
			return false, err
		}
		if err := os.Rename(plan.Path, plan.Dest); err != nil {
			// cross-volume: copia+remove (arquivo)
			if plan.IsDir {
				return false, err
			}
			if werr := atomicWriteFile(plan.Dest, plan.Prev, plan.Mode); werr != nil {
				return false, werr
			}
			if rerr := os.Remove(plan.Path); rerr != nil {
				return false, rerr
			}
		}
		if plan.IsDir {
			return false, nil
		}
		// undo restaura a origem; dest sobrescrito guardado em #dest
		ok := s.SaveSnapshot(&session.FileSnapshot{EntryID: entryID, Path: plan.Path, Existed: true, Mode: uint32(plan.Mode), PrevBytes: plan.Prev, SizeBytes: len(plan.Prev)})
		if plan.DestHad {
			_ = s.SaveSnapshot(&session.FileSnapshot{EntryID: entryID + "#dest", Path: plan.Dest, Existed: true, Mode: 0644, PrevBytes: plan.DestPrev, SizeBytes: len(plan.DestPrev)})
		}
		return ok, nil
	}
	return false, errors.New("op inválido")
}

// ---------- fs_read_image ----------

type ImageResult struct {
	MimeType string `json:"mime_type"`
	DataB64  string `json:"-"`
	Width    int    `json:"width"`
	Height   int    `json:"height"`
	Bytes    int    `json:"bytes"`
	Resized  bool   `json:"resized"`
}

const maxImageBytes = 512 * 1024
const maxImageDim = 1280

func FSReadImage(p string) (ImageResult, error) {
	raw, err := readFileCapped(p, 32*1024*1024)
	if err != nil {
		return ImageResult{}, err
	}
	cfg, format, err := image.DecodeConfig(bytes.NewReader(raw))
	if err != nil {
		// webp e afins sem decoder stdlib: entrega original se couber no cap
		if len(raw) <= maxImageBytes && isWebP(raw) {
			return ImageResult{MimeType: "image/webp", DataB64: base64.StdEncoding.EncodeToString(raw), Bytes: len(raw)}, nil
		}
		return ImageResult{}, errors.New("formato de imagem não suportado (use PNG, JPEG, GIF ou WebP até 512 KB)")
	}
	mime := "image/" + format
	if format == "jpeg" {
		mime = "image/jpeg"
	}
	if cfg.Width <= maxImageDim && cfg.Height <= maxImageDim && len(raw) <= maxImageBytes {
		return ImageResult{MimeType: mime, DataB64: base64.StdEncoding.EncodeToString(raw), Width: cfg.Width, Height: cfg.Height, Bytes: len(raw)}, nil
	}
	img, _, err := image.Decode(bytes.NewReader(raw))
	if err != nil {
		return ImageResult{}, err
	}
	scale := 1.0
	if cfg.Width > maxImageDim || cfg.Height > maxImageDim {
		sx := float64(maxImageDim) / float64(cfg.Width)
		sy := float64(maxImageDim) / float64(cfg.Height)
		if sx < sy {
			scale = sx
		} else {
			scale = sy
		}
	}
	for attempt := 0; attempt < 6; attempt++ {
		nw := int(float64(cfg.Width) * scale)
		nh := int(float64(cfg.Height) * scale)
		if nw < 1 {
			nw = 1
		}
		if nh < 1 {
			nh = 1
		}
		dst := resizeBilinear(img, nw, nh)
		var buf bytes.Buffer
		if format == "png" && attempt < 2 {
			enc := png.Encoder{CompressionLevel: png.BestCompression}
			if err := enc.Encode(&buf, dst); err != nil {
				return ImageResult{}, err
			}
			mime = "image/png"
		} else {
			if err := jpeg.Encode(&buf, dst, &jpeg.Options{Quality: 82 - attempt*10}); err != nil {
				return ImageResult{}, err
			}
			mime = "image/jpeg"
		}
		if buf.Len() <= maxImageBytes {
			return ImageResult{MimeType: mime, DataB64: base64.StdEncoding.EncodeToString(buf.Bytes()), Width: nw, Height: nh, Bytes: buf.Len(), Resized: true}, nil
		}
		scale *= 0.7
	}
	return ImageResult{}, errors.New("não foi possível reduzir a imagem para 512 KB")
}

func isWebP(b []byte) bool {
	return len(b) > 12 && string(b[:4]) == "RIFF" && string(b[8:12]) == "WEBP"
}

func resizeBilinear(src image.Image, nw, nh int) image.Image {
	b := src.Bounds()
	sw, sh := b.Dx(), b.Dy()
	dst := image.NewRGBA(image.Rect(0, 0, nw, nh))
	for y := 0; y < nh; y++ {
		sy := float64(y) * float64(sh) / float64(nh)
		y0 := int(sy)
		y1 := y0 + 1
		if y1 >= sh {
			y1 = sh - 1
		}
		fy := sy - float64(y0)
		for x := 0; x < nw; x++ {
			sx := float64(x) * float64(sw) / float64(nw)
			x0 := int(sx)
			x1 := x0 + 1
			if x1 >= sw {
				x1 = sw - 1
			}
			fx := sx - float64(x0)
			c00 := color.RGBAModel.Convert(src.At(b.Min.X+x0, b.Min.Y+y0)).(color.RGBA)
			c10 := color.RGBAModel.Convert(src.At(b.Min.X+x1, b.Min.Y+y0)).(color.RGBA)
			c01 := color.RGBAModel.Convert(src.At(b.Min.X+x0, b.Min.Y+y1)).(color.RGBA)
			c11 := color.RGBAModel.Convert(src.At(b.Min.X+x1, b.Min.Y+y1)).(color.RGBA)
			mix := func(a, bb, c, d uint8) uint8 {
				v := float64(a)*(1-fx)*(1-fy) + float64(bb)*fx*(1-fy) + float64(c)*(1-fx)*fy + float64(d)*fx*fy
				return uint8(v + 0.5)
			}
			dst.SetRGBA(x, y, color.RGBA{mix(c00.R, c10.R, c01.R, c11.R), mix(c00.G, c10.G, c01.G, c11.G), mix(c00.B, c10.B, c01.B, c11.B), 255})
		}
	}
	return dst
}
