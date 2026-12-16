package domain

import "context"

type providerKey struct{}

// WithProvider scopes registrations of shared dependencies to the operator of
// the parent object. Jobs still resolve their own provider from persisted data.
func WithProvider(ctx context.Context, provider Provider) context.Context {
	return context.WithValue(ctx, providerKey{}, provider)
}

func ContextProvider(ctx context.Context) Provider {
	provider, ok := ctx.Value(providerKey{}).(Provider)
	if !ok {
		return ProviderYandex
	}
	return provider
}
