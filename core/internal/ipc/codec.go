package ipc

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"sync"
	"time"
)

const maxLineBytes = 4 * 1024 * 1024 // 4 MB (evita teto de 64 KB do bufio.Scanner)

// Emitter serializa eventos NDJSON no stdout com segurança para concorrência.
type Emitter struct {
	mu sync.Mutex
	w  io.Writer
}

func NewEmitter(w io.Writer) *Emitter {
	return &Emitter{w: w}
}

func (e *Emitter) Emit(eventType string, payload any) error {
	raw, err := json.Marshal(Event{
		Type:    eventType,
		TS:      time.Now().UTC().Format(time.RFC3339Nano),
		Payload: payload,
	})
	if err != nil {
		return err
	}
	raw = append(raw, '\n')

	e.mu.Lock()
	defer e.mu.Unlock()
	_, err = e.w.Write(raw)
	return err
}

func (e *Emitter) ReplyOK(replyTo string, data any) error {
	return e.Emit("cmd.result", CmdResultPayload{
		ReplyTo: replyTo,
		OK:      true,
		Data:    data,
	})
}

func (e *Emitter) ReplyErr(replyTo string, err error) error {
	return e.Emit("cmd.result", CmdResultPayload{
		ReplyTo: replyTo,
		OK:      false,
		Error:   err.Error(),
	})
}

// ReadLoop lê comandos NDJSON do stdin até EOF (que sinaliza morte do processo pai).
func ReadLoop(r io.Reader, onCmd func(Command), onMalformed func(error)) error {
	br := bufio.NewReaderSize(r, 64*1024)

	for {
		line, err := br.ReadBytes('\n')
		if len(line) > maxLineBytes {
			if onMalformed != nil {
				onMalformed(fmt.Errorf("linha excedeu limite de %d bytes", maxLineBytes))
			}
			continue
		}

		trimmed := bytes.TrimSpace(line)
		if len(trimmed) > 0 {
			var cmd Command
			if uerr := json.Unmarshal(trimmed, &cmd); uerr != nil {
				if onMalformed != nil {
					onMalformed(fmt.Errorf("json inválido: %w", uerr))
				}
			} else {
				onCmd(cmd)
			}
		}

		if err != nil {
			if err == io.EOF {
				return nil
			}
			return err
		}
	}
}
