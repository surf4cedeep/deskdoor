//go:build windows

package executor

import "time"

// O pai/neto do teste de kill é o próprio binário de teste
// (TestTypedHelperProcess), sem PowerShell frio no caminho. Mesmo
// assim o timeout é relógio de parede desde o Start: sob carga do
// runner (pacotes em paralelo + Defender escaneando cada spawn) os
// dois spawns do binário de teste podem passar de 2s e o corte
// chegaria antes de o neto registrar o PID, reprovando o teste sem
// defeito do runner. 10s é folga para o neto existir; as asserções
// (timed_out, teto de retorno, neto morto) não mudam.
const typedKillTimeout = 10 * time.Second
