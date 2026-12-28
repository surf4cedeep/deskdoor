//go:build linux

package executor

import "time"

// O pai/neto do teste de kill é o próprio binário de teste
// (TestTypedHelperProcess), que sobe em milissegundos; 2s é folga
// larga para o neto existir antes do corte, sem depender de shell.
const typedKillTimeout = 2 * time.Second
