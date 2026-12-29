// Package receive gives each email that ses-mail received to core.
package receive

import "context"

// Handler is the code behind the receive function.
type Handler struct{}

// New runs once per cold start.
func New(_ context.Context) (*Handler, error) { return &Handler{}, nil }
