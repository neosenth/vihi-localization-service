package middleware

import (
	"context"
	"errors"
	"net/http"

	"connectrpc.com/connect"
	"git.xsenth.com/neosenth/vihi-localization-service/internal/config"
)

const (
	HeaderUserID        = "X-User-ID"
	HeaderAuthenticated = "X-Authenticated"
	HeaderServiceName   = "X-Service-Name"
)

func NewAuthInterceptor(cfg *config.Config) connect.Interceptor {
	return &authInterceptor{cfg: cfg}
}

type authInterceptor struct {
	cfg *config.Config
}

func (i *authInterceptor) WrapUnary(next connect.UnaryFunc) connect.UnaryFunc {
	return func(ctx context.Context, req connect.AnyRequest) (connect.AnyResponse, error) {
		if err := i.authenticate(req.Spec().Procedure, req.Header()); err != nil {
			return nil, err
		}
		return next(ctx, req)
	}
}

func (i *authInterceptor) WrapStreamingClient(next connect.StreamingClientFunc) connect.StreamingClientFunc {
	return next
}

func (i *authInterceptor) WrapStreamingHandler(next connect.StreamingHandlerFunc) connect.StreamingHandlerFunc {
	return func(ctx context.Context, conn connect.StreamingHandlerConn) error {
		if err := i.authenticate(conn.Spec().Procedure, conn.RequestHeader()); err != nil {
			return err
		}
		return next(ctx, conn)
	}
}

func (i *authInterceptor) authenticate(procedure string, header http.Header) error {
	if i.cfg.Service.PublicEndpoints[procedure] {
		return nil
	}
	if i.cfg.Service.InternalEndpoints[procedure] {
		if header.Get(HeaderServiceName) == "" {
			return connect.NewError(connect.CodePermissionDenied, errors.New("internal endpoint - service header required"))
		}
		if header.Get(HeaderUserID) != "" || header.Get(HeaderAuthenticated) != "" {
			return connect.NewError(connect.CodePermissionDenied, errors.New("internal endpoint - cannot be accessed via gateway"))
		}
		return nil
	}
	return connect.NewError(connect.CodeUnauthenticated, errors.New("authentication required"))
}
