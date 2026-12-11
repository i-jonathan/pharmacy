package types

import "context"

type cspNonceKey struct{}

// WithCSPNonce puts the request's Content-Security-Policy nonce in its context
// (middleware.SecurityHeaders), where pages read it for their inline scripts.
func WithCSPNonce(ctx context.Context, nonce string) context.Context {
	return context.WithValue(ctx, cspNonceKey{}, nonce)
}

// CSPNonce returns the request's nonce, or "" outside the middleware stack (an inline script
// then does not run, which is the safe way to fail).
func CSPNonce(ctx context.Context) string {
	nonce, _ := ctx.Value(cspNonceKey{}).(string)
	return nonce
}
