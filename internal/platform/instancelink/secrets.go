package instancelink

import (
	"context"
	"errors"
	"fmt"

	"github.com/makearr/Solarr/internal/api/apiclient/gen"
	"github.com/makearr/Solarr/internal/platform/secrets"
)

// SecretSet is what a migration takes over only with an administrator's key: accounts, and connections with their keys.
type SecretSet struct {
	Users        []SharedUser
	Indexers     []SharedIndexer
	Clients      []SharedClient
	ProviderKeys []SharedKey
}

// SharedUser is an account without its password; Access is by the other instance's library id.
type SharedUser struct {
	Name, Role string
	Access     map[int64]string
}

// SharedIndexer is an indexer as it is set up there.
type SharedIndexer struct {
	Name, Impl, BaseURL, Definition string
	Priority, QueriesPerHour        int64
	MusicCategories                 []int
	APIKey                          secrets.Secret
}

// SharedClient is a download client as it is set up there.
type SharedClient struct {
	Name, Impl, BaseURL, Protocol, SettingsJSON string
	Credential                                  secrets.Secret
}

// SharedKey is a metadata provider's key.
type SharedKey struct {
	Provider string
	Key      secrets.Secret
}

// Secrets asks for the accounts and connections; confirmPlain says the person accepted an unencrypted connection.
func (c *Client) Secrets(ctx context.Context, confirmPlain bool) (SecretSet, error) {
	params := &gen.ExportFederationSettingsParams{Secrets: new(true)}
	if confirmPlain {
		params.ConfirmPlain = new(true)
	}
	answer, err := c.api.ExportFederationSettingsWithResponse(ctx, params)
	if err != nil {
		return SecretSet{}, fmt.Errorf("instancelink: secrets: %w", classify(err))
	}
	if answer.JSON200 == nil {
		return SecretSet{}, fmt.Errorf("instancelink: secrets: %w: status %d", ErrAnswer, answer.StatusCode())
	}
	var set SecretSet
	for _, one := range deref(answer.JSON200.Users) {
		user := SharedUser{Name: one.Name, Role: one.Role, Access: map[int64]string{}}
		for _, grant := range one.Access {
			user.Access[grant.LibraryId] = grant.Permission
		}
		set.Users = append(set.Users, user)
	}
	for _, one := range deref(answer.JSON200.Indexers) {
		set.Indexers = append(set.Indexers, SharedIndexer{
			Name: one.Name, Impl: one.Impl, BaseURL: one.BaseUrl, Definition: deref(one.Definition),
			Priority: one.Priority, QueriesPerHour: one.QueriesPerHour, MusicCategories: deref(one.MusicCategories),
			APIKey: secrets.Secret(deref(one.ApiKey)),
		})
	}
	for _, one := range deref(answer.JSON200.DownloadClients) {
		set.Clients = append(set.Clients, SharedClient{
			Name: one.Name, Impl: one.Impl, BaseURL: one.BaseUrl, Protocol: one.Protocol, SettingsJSON: one.SettingsJson,
			Credential: secrets.Secret(deref(one.Credential)),
		})
	}
	for _, one := range deref(answer.JSON200.ProviderKeys) {
		set.ProviderKeys = append(set.ProviderKeys, SharedKey{Provider: one.Provider, Key: secrets.Secret(one.Key)})
	}
	return set, nil
}

// deref is the value of an optional field, else its zero.
func deref[T any](value *T) (held T) {
	if value != nil {
		held = *value
	}
	return held
}

var (
	// ErrNoDirect refuses to send an administrator's key to a peer that only the reverse link reaches.
	ErrNoDirect = errors.New("instancelink: accounts and connections need the other instance's address")
	// ErrPlain refuses to send keys over an unencrypted connection nobody confirmed.
	ErrPlain = errors.New("instancelink: the connection to the other instance is not encrypted")
)

// MigrationState is how far a library of a migration is.
type MigrationState string

// The states, in the order a library goes through them.
const (
	MigrationWaiting MigrationState = "waiting"
	MigrationSyncing MigrationState = "syncing"
	MigrationDone    MigrationState = "done"
)

// Migrated is one library of a migration with what the passes did for it until it was read to the end.
type Migrated struct {
	Pair   Pair
	State  MigrationState
	Counts SyncCounts
	// Fetches are the files sent for the library's items, those of before the migration included.
	Fetches PairFetches

	// Earlier is what passes that stopped short had done.
	Earlier SyncCounts
}
