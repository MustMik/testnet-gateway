// Package reqlog carries per-request details (method, upstream, error) from the
// chain handlers to the gateway statistics shown in the UI.
package reqlog

import (
	"context"
	"sync"
)

// Info is filled by a handler while serving one request.
type Info struct {
	mu       sync.Mutex
	method   string
	upstream string
	err      string
}

type ctxKey struct{}

// With returns a context carrying a fresh Info.
func With(ctx context.Context) (context.Context, *Info) {
	info := &Info{}
	return context.WithValue(ctx, ctxKey{}, info), info
}

func from(ctx context.Context) *Info {
	info, _ := ctx.Value(ctxKey{}).(*Info)
	return info
}

// SetMethod records the RPC method / API path being served.
func SetMethod(ctx context.Context, method string) {
	if i := from(ctx); i != nil {
		i.mu.Lock()
		if i.method == "" {
			i.method = method
		} else if i.method != method {
			i.method += ", " + method
			if len(i.method) > 120 {
				i.method = i.method[:117] + "..."
			}
		}
		i.mu.Unlock()
	}
}

// SetUpstream records which upstream answered.
func SetUpstream(ctx context.Context, upstream string) {
	if i := from(ctx); i != nil && upstream != "" {
		i.mu.Lock()
		i.upstream = upstream
		i.mu.Unlock()
	}
}

// SetError records an error returned to the client.
func SetError(ctx context.Context, err string) {
	if i := from(ctx); i != nil {
		i.mu.Lock()
		i.err = err
		i.mu.Unlock()
	}
}

// Values returns the collected details.
func (i *Info) Values() (method, upstream, err string) {
	i.mu.Lock()
	defer i.mu.Unlock()
	return i.method, i.upstream, i.err
}
