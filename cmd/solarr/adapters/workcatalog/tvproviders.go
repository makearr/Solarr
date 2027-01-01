package workcatalog

import (
	"context"

	"github.com/makearr/Solarr/internal/api/apiserver"
	"github.com/makearr/Solarr/internal/platform/httpx"
)

// TVProviderProbe is one TV metadata provider: how it is listed, what key state it is in and one cheap question to ask it.
type TVProviderProbe struct {
	Info apiserver.TVProviderInfo
	// Hidden keeps a provider that is only tested out of the list.
	Hidden bool
	// Keyed answers the key state live, since a key saved in the interface applies at once; nil keeps Info.Key.
	Keyed func() string
	Ping  func(ctx context.Context) error
}

// TVProviders is apiserver.TVProviders over the process's providers.
type TVProviders struct{ Probes []TVProviderProbe }

// List answers every provider with its current key state.
func (p TVProviders) List() []apiserver.TVProviderInfo {
	listed := make([]apiserver.TVProviderInfo, 0, len(p.Probes))
	for _, probe := range p.Probes {
		if probe.Hidden {
			continue
		}
		info := probe.Info
		if probe.Keyed != nil {
			info.Key = probe.Keyed()
		}
		listed = append(listed, info)
	}
	return listed
}

// Test asks one provider its one question; a provider that needs a key it lacks is reported, not asked.
func (p TVProviders) Test(ctx context.Context, id string) (apiserver.TVProviderResult, bool) {
	for _, probe := range p.Probes {
		if probe.Info.ID != id {
			continue
		}
		result := apiserver.TVProviderResult{ID: id}
		if probe.Keyed != nil && probe.Keyed() == "missing" {
			result.Message = "No key stored: add yours to use this provider."
		} else if err := probe.Ping(ctx); err != nil {
			result.Message = httpx.Explain(err)
		} else {
			result.OK, result.Message = true, "Answered."
		}
		return result, true
	}
	return apiserver.TVProviderResult{}, false
}
