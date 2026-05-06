package transport

import "context"

type ForwardRequest struct {
	ListenAddr string
	TargetAddr string
}

type Transport interface {
	Name() string
	Serve(ctx context.Context, req ForwardRequest) error
}
