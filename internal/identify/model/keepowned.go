package model

import "context"

type keepOwned struct{}

// KeepOwned marks work whose arrivals only fill gaps, so no owned file is replaced, however much better they are.
func KeepOwned(ctx context.Context) context.Context { return context.WithValue(ctx, keepOwned{}, true) }

// KeepsOwned says the work was so marked.
func KeepsOwned(ctx context.Context) bool { return ctx.Value(keepOwned{}) != nil }
