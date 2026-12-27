package ingress

import (
	"context"
	"net"

	"deskdoor/core/internal/ipc"
)

// Ingress isola o transporte público (v1: tsnet+Funnel, v2: relay próprio).
type Ingress interface {
	Start(ctx context.Context) (net.Listener, string, error)
	Status() ipc.IngressState
	PublicURL() string
	Close() error
}
