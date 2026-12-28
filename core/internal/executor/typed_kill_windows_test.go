//go:build windows

package executor

import "time"

// O pai/neto do teste de kill é o próprio binário de teste
// (TestTypedHelperProcess), que sobe em milissegundos. Sem
// PowerShell frio no caminho, 2s é folga larga para o neto existir
// antes do corte e o teste fica determinístico no CI.
const typedKillTimeout = 2 * time.Second
