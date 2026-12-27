package ai

import (
	"context"
	"errors"
)

type modelTargetKey struct{}

type modelTarget struct {
	provider, model, baseURL string
	api                      API
}

func targetOf(m *Model) modelTarget {
	if m == nil {
		return modelTarget{}
	}
	return modelTarget{m.ProviderMeta.ProviderID, m.ID, m.ProviderMeta.BaseURL, m.ProviderMeta.API}
}

// WithModelTarget binds a disclosure to the model and endpoint approved by
// the caller. Copy the identity, since request authentication can change it.
func WithModelTarget(ctx context.Context, model *Model) context.Context {
	return context.WithValue(ctx, modelTargetKey{}, targetOf(model))
}

// CheckModelTarget runs after request preparation and before handing the
// transcript to the provider. Ordinary requests have no target constraint.
func CheckModelTarget(ctx context.Context, model *Model) error {
	if expected, ok := ctx.Value(modelTargetKey{}).(modelTarget); ok && (model == nil || expected.baseURL == "" || targetOf(model) != expected) {
		// Endpoints can carry credentials. Never include either one in the error.
		return errors.New("model request target differs from the approved destination")
	}
	return nil
}
