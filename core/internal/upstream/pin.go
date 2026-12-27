package upstream

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strings"
)

// CanonicalSchema normaliza o inputSchema JSON ordenando chaves determinística e recursivamente.
// Esquemas vazios ou nulos viram "{}".
func CanonicalSchema(raw json.RawMessage) (json.RawMessage, error) {
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" || trimmed == "null" {
		return json.RawMessage("{}"), nil
	}
	var parsed any
	if err := json.Unmarshal([]byte(trimmed), &parsed); err != nil {
		return nil, fmt.Errorf("inputSchema JSON inválido: %w", err)
	}
	if parsed == nil {
		return json.RawMessage("{}"), nil
	}
	// encoding/json ordena todas as chaves de map[string]any lexicograficamente.
	canon, err := json.Marshal(parsed)
	if err != nil {
		return nil, err
	}
	return json.RawMessage(canon), nil
}

// ComputeToolSHA256 calcula o SHA-256 canônico de (name, description, inputSchema).
// Reordenação de chaves no inputSchema mantém o mesmo hash; qualquer alteração semântica muda o hash.
func ComputeToolSHA256(name, description string, inputSchema json.RawMessage) (string, error) {
	canonSchema, err := CanonicalSchema(inputSchema)
	if err != nil {
		return "", err
	}
	payload := struct {
		Description string          `json:"description"`
		InputSchema json.RawMessage `json:"inputSchema"`
		Name        string          `json:"name"`
	}{
		Description: description,
		InputSchema: canonSchema,
		Name:        name,
	}
	b, err := json.Marshal(payload)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:]), nil
}

func prettyCanonicalJSON(raw json.RawMessage) string {
	canon, err := CanonicalSchema(raw)
	if err != nil {
		return string(raw)
	}
	var parsed any
	if err := json.Unmarshal(canon, &parsed); err != nil {
		return string(canon)
	}
	pretty, err := json.MarshalIndent(parsed, "", "  ")
	if err != nil {
		return string(canon)
	}
	return string(pretty)
}

// BuildPinDiff gera um diff legível (estilo unificado) entre o pin aprovado e a definição ao vivo.
func BuildPinDiff(pinned ToolPin, live LiveTool) string {
	liveHash := live.SHA256
	if liveHash == "" {
		liveHash, _ = ComputeToolSHA256(live.Name, live.Description, live.InputSchema)
	}

	var b strings.Builder
	fmt.Fprintf(&b, "--- pinned (%s)\n", shortHash(pinned.SHA256))
	fmt.Fprintf(&b, "+++ live   (%s)\n", shortHash(liveHash))

	if pinned.Name != live.Name {
		fmt.Fprintf(&b, "- name: %s\n", pinned.Name)
		fmt.Fprintf(&b, "+ name: %s\n", live.Name)
	}
	if pinned.Description != live.Description {
		fmt.Fprintf(&b, "@@ description @@\n")
		for _, line := range strings.Split(pinned.Description, "\n") {
			fmt.Fprintf(&b, "- %s\n", line)
		}
		for _, line := range strings.Split(live.Description, "\n") {
			fmt.Fprintf(&b, "+ %s\n", line)
		}
	}

	oldSchema := prettyCanonicalJSON(pinned.InputSchema)
	newSchema := prettyCanonicalJSON(live.InputSchema)
	if oldSchema != newSchema {
		fmt.Fprintf(&b, "@@ inputSchema @@\n")
		oldLines := strings.Split(oldSchema, "\n")
		newLines := strings.Split(newSchema, "\n")
		maxLen := len(oldLines)
		if len(newLines) > maxLen {
			maxLen = len(newLines)
		}
		for i := 0; i < maxLen; i++ {
			var o, n string
			hasO := i < len(oldLines)
			hasN := i < len(newLines)
			if hasO {
				o = oldLines[i]
			}
			if hasN {
				n = newLines[i]
			}
			if hasO && hasN && o == n {
				fmt.Fprintf(&b, "  %s\n", o)
				continue
			}
			if hasO {
				fmt.Fprintf(&b, "- %s\n", o)
			}
			if hasN {
				fmt.Fprintf(&b, "+ %s\n", n)
			}
		}
	}
	return b.String()
}

// VerifyPin compara uma tool ao vivo contra seu pin aprovado.
// Se divergir, retorna ok=false e um PinDrift contendo o diff completo para reaprovação.
func VerifyPin(upstreamID, alias string, pinned ToolPin, live LiveTool) (bool, *PinDrift, error) {
	liveHash, err := ComputeToolSHA256(live.Name, live.Description, live.InputSchema)
	if err != nil {
		return false, nil, err
	}
	if liveHash == pinned.SHA256 {
		return true, nil, nil
	}
	live.SHA256 = liveHash
	exposed, _ := ExposeToolName(alias, pinned.Name)
	canonLiveSchema, _ := CanonicalSchema(live.InputSchema)
	return false, &PinDrift{
		UpstreamID:      upstreamID,
		UpstreamAlias:   alias,
		ToolName:        pinned.Name,
		ExposedName:     exposed,
		PinnedSHA256:    pinned.SHA256,
		LiveSHA256:      liveHash,
		Diff:            BuildPinDiff(pinned, live),
		LiveDescription: live.Description,
		LiveInputSchema: canonLiveSchema,
	}, nil
}

func shortHash(h string) string {
	if len(h) <= 12 {
		return h
	}
	return h[:12]
}
