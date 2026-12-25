package apiserver

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"slices"
	"strings"

	"github.com/goccy/go-yaml"

	"github.com/makearr/Solarr/internal/api/apiserver/gen"
	"github.com/makearr/Solarr/internal/api/authz"
	"github.com/makearr/Solarr/internal/db/settings"
	"github.com/makearr/Solarr/internal/platform/instancelink"
	"github.com/makearr/Solarr/internal/platform/secrets"
)

// sharedSettings is the part of a settings document that every paired instance may read: how quality and language are judged.
func sharedSettings(document settings.Document) settings.Document {
	return settings.Document{Version: document.Version, QualityProfiles: document.QualityProfiles, QualityTargets: document.QualityTargets,
		TargetProfiles: document.TargetProfiles, DefaultLanguages: document.DefaultLanguages, LanguageProfiles: document.LanguageProfiles}
}

// librarySettings is what a paired instance is told of one library's choices: no folders, rules or addresses.
func librarySettings(entry settings.CategoryEntry) settings.CategoryEntry {
	return settings.CategoryEntry{
		MediaType: entry.MediaType, Name: entry.Name,
		QualityProfiles: entry.QualityProfiles, QualityCutoff: entry.QualityCutoff, QualityTarget: entry.QualityTarget,
		QualityTargetAuto: entry.QualityTargetAuto, LanguageProfile: entry.LanguageProfile,
		Settings: entry.Settings, Naming: entry.Naming, FileManagement: entry.FileManagement,
	}
}

// takenLibrary is what a migration writes into a library here: everything of theirs where it was just made, else only
// what it has not chosen itself. False is nothing to write.
func takenLibrary(ours, theirs settings.CategoryEntry, made bool) (settings.CategoryEntry, bool) {
	taken := settings.CategoryEntry{MediaType: ours.MediaType, Name: ours.Name, PriorityRank: ours.PriorityRank}
	wrote := false
	if made || len(ours.QualityProfiles) == 0 {
		taken.QualityProfiles, taken.QualityCutoff = theirs.QualityProfiles, theirs.QualityCutoff
		wrote = len(theirs.QualityProfiles) > 0
	}
	if made || ours.QualityTarget == nil && !ours.QualityTargetAuto {
		taken.QualityTarget, taken.QualityTargetAuto = theirs.QualityTarget, theirs.QualityTargetAuto
		wrote = wrote || theirs.QualityTarget != nil || theirs.QualityTargetAuto
	}
	if made || ours.LanguageProfile == "" {
		taken.LanguageProfile = theirs.LanguageProfile
		wrote = wrote || theirs.LanguageProfile != ""
	}
	if made || ours.Naming == nil {
		taken.Naming = theirs.Naming
		wrote = wrote || theirs.Naming != nil
	}
	if made || ours.FileManagement == nil {
		taken.FileManagement = theirs.FileManagement
		wrote = wrote || theirs.FileManagement != nil
	}
	for key, value := range theirs.Settings {
		if _, chosen := ours.Settings[key]; chosen && !made {
			continue
		}
		if taken.Settings == nil {
			taken.Settings = map[string]any{}
		}
		taken.Settings[key], wrote = value, true
	}
	return taken, wrote
}

// ExportFederationSettings answers an instance that migrates from this one.
func (s *Server) ExportFederationSettings(w http.ResponseWriter, r *http.Request, params gen.ExportFederationSettingsParams) {
	access, err := authz.FromContext(r.Context())
	if err != nil {
		writeError(w, s.logger, err)
		return
	}
	if params.Secrets != nil && *params.Secrets {
		s.exportSecrets(w, r, access, params.ConfirmPlain != nil && *params.ConfirmPlain)
		return
	}
	if _, ok := s.pairedAccess(w, r); !ok {
		return
	}
	full := s.auth.Settings.Export()
	document := sharedSettings(full)
	for _, category := range access.Categories(settings.PermissionRead) {
		at := slices.IndexFunc(full.Categories, func(entry settings.CategoryEntry) bool {
			return entry.MediaType == category.MediaType && entry.Name == category.Name
		})
		if at >= 0 {
			document.Categories = append(document.Categories, librarySettings(full.Categories[at]))
		}
	}
	encoded, err := yaml.Marshal(document)
	if err != nil {
		writeError(w, s.logger, err)
		return
	}
	writeJSON(w, s.logger, http.StatusOK, gen.FederationExport{Document: string(encoded)})
}

// exportSecrets is the one way keys leave an instance (G17): to a full-purpose key of an administrator, encrypted on the
// way unless the person said otherwise.
func (s *Server) exportSecrets(w http.ResponseWriter, r *http.Request, access authz.Access, confirmPlain bool) {
	if access.KeyID() == 0 || access.Purpose() != settings.KeyFull || access.Role() != settings.RoleAdmin {
		writeProblem(w, s.logger, http.StatusForbidden, TypeForbidden, "Forbidden",
			"accounts and connections are given only to a full API key of an administrator")
		return
	}
	if !confirmPlain && !s.overTLS(r) {
		writeProblem(w, s.logger, http.StatusForbidden, TypeForbidden, "Forbidden",
			"the connection is not encrypted; confirm that keys may be sent over it")
		return
	}
	answer, err := s.secretExport(r.Context())
	if err != nil {
		writeError(w, s.logger, err)
		return
	}
	s.logger.InfoContext(r.Context(), "accounts and connections given to another instance")
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, s.logger, http.StatusOK, answer)
}

func (s *Server) secretExport(ctx context.Context) (gen.FederationExport, error) {
	snapshot := s.auth.Settings.Snapshot()
	users := []gen.FederationAccount{}
	for _, user := range snapshot.Users() {
		account := gen.FederationAccount{Name: user.Username, Role: string(user.Role), Access: []gen.FederationAccountAccess{}}
		for _, category := range snapshot.Categories() {
			if permission := snapshot.Permission(user.ID, category.ID); permission != settings.PermissionNone {
				account.Access = append(account.Access, gen.FederationAccountAccess{LibraryId: category.ID, Permission: string(permission)})
			}
		}
		users = append(users, account)
	}
	indexers := []gen.FederationIndexer{}
	stored, err := s.auth.Settings.Indexers(ctx)
	if err != nil {
		return gen.FederationExport{}, err
	}
	for _, one := range stored {
		indexer := gen.FederationIndexer{Name: one.Name, Impl: one.Impl, BaseUrl: one.BaseURL, Priority: one.Priority, QueriesPerHour: one.QueriesPerHour()}
		if categories := one.StoredMusicCategories(); len(categories) > 0 {
			indexer.MusicCategories = &categories
		}
		if definition := one.Definition(); definition != "" {
			indexer.Definition = &definition
		}
		if one.HasAPIKey {
			key, err := s.auth.Settings.DecryptedIndexerAPIKey(ctx, one.ID)
			if err != nil {
				return gen.FederationExport{}, err
			}
			indexer.ApiKey = new(key.Reveal())
		}
		indexers = append(indexers, indexer)
	}
	clients := []gen.FederationDownloadClient{}
	downloaders, err := s.auth.Settings.Downloaders(ctx)
	if err != nil {
		return gen.FederationExport{}, err
	}
	for _, one := range downloaders {
		client := gen.FederationDownloadClient{Name: one.Name, Impl: one.Impl, BaseUrl: one.BaseURL, Protocol: one.Protocol, SettingsJson: one.SettingsJSON}
		if one.HasCredentials {
			credential, err := s.auth.Settings.DecryptedDownloaderCredentials(ctx, one.ID)
			if err != nil {
				return gen.FederationExport{}, err
			}
			client.Credential = new(credential.Reveal())
		}
		clients = append(clients, client)
	}
	keys := []gen.FederationProviderKey{}
	for _, provider := range settings.ProviderKeyProviders() {
		if !snapshot.ProviderKeyStored(provider) {
			continue
		}
		key, err := s.auth.Settings.ProviderKey(provider)
		if err != nil {
			return gen.FederationExport{}, err
		}
		keys = append(keys, gen.FederationProviderKey{Provider: provider, Key: key.Reveal()})
	}
	return gen.FederationExport{Users: &users, Indexers: &indexers, DownloadClients: &clients, ProviderKeys: &keys}, nil
}

// MigratePeer links libraries to take everything from, after taking over what was asked for. Administrator only.
func (s *Server) MigratePeer(w http.ResponseWriter, r *http.Request, id int64) {
	federation, ok := s.accessiblePeer(w, r, id)
	if !ok {
		return
	}
	var body gen.PeerMigration
	if !s.decodeBody(w, r, maxPeerBody, &body, "expected a JSON object with libraries and settings") {
		return
	}
	access, err := authz.FromContext(r.Context())
	if err != nil {
		writeError(w, s.logger, err)
		return
	}
	if !s.auth.Settings.Snapshot().AcceptChanges() {
		s.badRequest(w, "this instance is set to take no changes from others")
		return
	}
	detection, err := federation.Detected(r.Context(), id, false)
	if err != nil {
		s.peerError(w, err)
		return
	}
	// Everything is checked and fetched before anything is made.
	theirs := make([]instancelink.RemoteLibrary, len(body.Libraries))
	for at, one := range body.Libraries {
		found := slices.IndexFunc(detection.Libraries, func(library instancelink.RemoteLibrary) bool { return library.ID == one.LibraryId })
		if found < 0 {
			s.notFound(w, "the instance has no such library")
			return
		}
		theirs[at] = detection.Libraries[found]
		if one.CategoryId == 0 {
			if slices.ContainsFunc(access.Categories(settings.PermissionManage), func(category settings.Category) bool {
				return category.MediaType == theirs[at].MediaType && strings.EqualFold(category.Name, theirs[at].Name)
			}) {
				s.badRequest(w, "a library of that name exists here; choose it")
				return
			}
			continue
		}
		category, err := access.Category(one.CategoryId, settings.PermissionManage)
		if err != nil {
			writeError(w, s.logger, err)
			return
		}
		if category.MediaType != theirs[at].MediaType {
			s.badRequest(w, "the two libraries hold different media types")
			return
		}
	}
	wantUsers, wantConnections := body.Users != nil && *body.Users, body.Connections != nil && *body.Connections
	var taken instancelink.SecretSet
	if wantUsers || wantConnections {
		if body.ApiKey == nil || *body.ApiKey == "" {
			s.badRequest(w, "accounts and connections need an administrator's API key of the other instance")
			return
		}
		taken, err = federation.Secrets(r.Context(), id, secrets.Secret(*body.ApiKey), body.ConfirmPlain != nil && *body.ConfirmPlain)
		switch {
		case errors.Is(err, instancelink.ErrNoDirect):
			s.badRequest(w, "this instance cannot reach the other one by itself, so no keys are sent")
			return
		case errors.Is(err, instancelink.ErrPlain):
			s.badRequest(w, "the connection to the other instance is not encrypted; confirm that keys may be sent over it")
			return
		case err != nil:
			s.peerError(w, err)
			return
		}
	}
	var document settings.Document
	if body.Settings {
		raw, err := federation.Export(r.Context(), id)
		if err != nil {
			s.peerError(w, err)
			return
		}
		if err := yaml.Unmarshal([]byte(raw), &document); err != nil {
			s.badRequest(w, "the instance's settings could not be read")
			return
		}
		// Only what a migration takes over, whatever the other side sent.
		if !s.importTaken(w, r, sharedSettings(document)) {
			return
		}
	}
	// Their library id to the one here.
	mine := map[int64]int64{}
	made := map[int64]bool{}
	for at, one := range body.Libraries {
		categoryID := one.CategoryId
		if categoryID == 0 {
			created, err := s.auth.Settings.CreateCategory(r.Context(), theirs[at].MediaType, theirs[at].Name, 0)
			if err != nil {
				writeError(w, s.logger, err)
				return
			}
			categoryID, made[theirs[at].ID] = created.ID, true
		}
		mine[theirs[at].ID] = categoryID
	}
	// The libraries just made are not in the access taken before them.
	if access, err = s.accessNow(access); err != nil {
		writeError(w, s.logger, err)
		return
	}
	if body.Settings && !s.importLibraries(w, r, access, document, theirs, mine, made) {
		return
	}
	var started gen.PeerMigrationStarted
	if wantUsers {
		started.Users = s.takeUsers(r.Context(), taken.Users, mine)
	}
	if wantConnections {
		s.takeConnections(r.Context(), taken, &started)
	}
	pairs := make([]instancelink.Pair, len(theirs))
	for at, library := range theirs {
		pairs[at] = instancelink.Pair{PeerID: id, CategoryID: mine[library.ID], PeerCategoryID: library.ID}
	}
	federation.Migrating(id, pairs)
	for at, pair := range pairs {
		if err := s.auth.Settings.SetPeerLibrary(r.Context(), settings.PeerLibrary{
			PeerID: id, CategoryID: pair.CategoryID, PeerCategoryID: pair.PeerCategoryID, PeerName: theirs[at].Name,
			Direction: settings.PeerDirectionPull, Files: settings.PeerFilesAll, Acquire: settings.PeerAcquireEither, SyncWatch: true,
		}); err != nil {
			writeError(w, s.logger, err)
			return
		}
	}
	federation.Notified(id)
	writeJSON(w, s.logger, http.StatusAccepted, started)
}

func (s *Server) importTaken(w http.ResponseWriter, r *http.Request, document settings.Document) bool {
	if err := s.auth.Settings.Import(r.Context(), s.wall, s.resolvedClientAddress(r), document); err != nil {
		s.writeSettingsProblem(w, err, "The other instance's settings have problems", "the document", "Nothing further was changed.")
		return false
	}
	return true
}

// importLibraries writes their libraries' choices into the libraries here that take from them.
func (s *Server) importLibraries(w http.ResponseWriter, r *http.Request, access authz.Access, document settings.Document,
	theirs []instancelink.RemoteLibrary, mine map[int64]int64, made map[int64]bool,
) bool {
	ours := s.auth.Settings.Export()
	taking := sharedSettings(document)
	for _, library := range theirs {
		from := slices.IndexFunc(document.Categories, func(entry settings.CategoryEntry) bool {
			return entry.MediaType == library.MediaType && entry.Name == library.Name
		})
		category, err := access.Category(mine[library.ID], settings.PermissionManage)
		if from < 0 || err != nil {
			continue
		}
		to := slices.IndexFunc(ours.Categories, func(entry settings.CategoryEntry) bool {
			return entry.MediaType == category.MediaType && entry.Name == category.Name
		})
		if to < 0 {
			continue
		}
		if entry, wrote := takenLibrary(ours.Categories[to], librarySettings(document.Categories[from]), made[library.ID]); wrote {
			taking.Categories = append(taking.Categories, entry)
		}
	}
	return len(taking.Categories) == 0 || s.importTaken(w, r, taking)
}

// takeUsers creates the accounts that do not exist here, without password or key, with their rights on the libraries
// taken over. An account that exists keeps what it has.
func (s *Server) takeUsers(ctx context.Context, theirs []instancelink.SharedUser, mine map[int64]int64) int {
	made := 0
	for _, user := range theirs {
		role := settings.Role(user.Role)
		if role != settings.RoleAdmin && role != settings.RoleUser && role != settings.RoleReadonly {
			continue
		}
		if slices.ContainsFunc(s.auth.Settings.Snapshot().Users(), func(here settings.User) bool { return strings.EqualFold(here.Username, user.Name) }) {
			continue
		}
		access := map[int64]settings.Permission{}
		for theirID, categoryID := range mine {
			access[categoryID] = settings.PermissionNone
			if granted, found := user.Access[theirID]; found {
				access[categoryID] = settings.Permission(granted)
			}
		}
		_, err := s.auth.Settings.CreateAccount(ctx, s.wall, settings.NewAccount{
			Username: user.Name, Role: role, Limits: s.auth.Settings.DefaultLimits(role), Access: access,
		})
		if err != nil {
			s.logger.WarnContext(ctx, "an account of a paired instance was not taken over", slog.Any("error", err))
			continue
		}
		made++
	}
	return made
}

// takeConnections adds the connections not set up here: indexers and download clients switched off, so that two
// instances do not use the same accounts unasked.
func (s *Server) takeConnections(ctx context.Context, theirs instancelink.SecretSet, started *gen.PeerMigrationStarted) {
	now := s.wall.Now().Unix()
	refused := func(kind string, err error) {
		s.logger.WarnContext(ctx, "a connection of a paired instance was not taken over", slog.String("kind", kind), slog.Any("error", err))
	}
	indexers, err := s.auth.Settings.Indexers(ctx)
	if err != nil {
		refused("indexer", err)
	} else {
		for _, one := range theirs.Indexers {
			if slices.ContainsFunc(indexers, func(here settings.Indexer) bool { return strings.EqualFold(here.Name, one.Name) }) {
				continue
			}
			if _, err := s.auth.Settings.CreateIndexer(ctx, settings.IndexerRequest{
				Name: one.Name, Impl: one.Impl, BaseURL: one.BaseURL, Priority: one.Priority, MusicCategories: one.MusicCategories,
				Definition: one.Definition, QueriesPerHour: one.QueriesPerHour,
			}, one.APIKey, now); err != nil {
				refused("indexer", err)
				continue
			}
			started.Indexers++
		}
	}
	downloaders, err := s.auth.Settings.Downloaders(ctx)
	if err != nil {
		refused("download client", err)
	} else {
		for _, one := range theirs.Clients {
			if slices.ContainsFunc(downloaders, func(here settings.Downloader) bool { return strings.EqualFold(here.Name, one.Name) }) {
				continue
			}
			if _, err := s.auth.Settings.CreateDownloader(ctx, settings.DownloaderRequest{
				Name: one.Name, Impl: one.Impl, BaseURL: one.BaseURL, Protocol: one.Protocol, SettingsJSON: one.SettingsJSON,
			}, one.Credential, now); err != nil {
				refused("download client", err)
				continue
			}
			started.DownloadClients++
		}
	}
	for _, one := range theirs.ProviderKeys {
		if !slices.Contains(settings.ProviderKeyProviders(), one.Provider) || s.auth.Settings.Snapshot().ProviderKeyStored(one.Provider) {
			continue
		}
		if err := s.auth.Settings.SetProviderKey(ctx, s.wall, one.Provider, one.Key); err != nil {
			refused("provider key", err)
			continue
		}
		started.ProviderKeys++
	}
}

// accessNow is the same administrator's access over the libraries as they are now.
func (s *Server) accessNow(before authz.Access) (authz.Access, error) {
	snapshot := s.auth.Settings.Snapshot()
	user, found := snapshot.User(before.UserID())
	if !found {
		return authz.Access{}, settings.ErrNotFound
	}
	return authz.ForUser(snapshot, user), nil
}

// GetPeerMigration says how far the migration from a peer is. Administrator only.
func (s *Server) GetPeerMigration(w http.ResponseWriter, r *http.Request, id int64) {
	federation, ok := s.accessiblePeer(w, r, id)
	if !ok {
		return
	}
	libraries, err := federation.Migration(r.Context(), id)
	if err != nil {
		writeError(w, s.logger, err)
		return
	}
	access, err := authz.FromContext(r.Context())
	if err != nil {
		writeError(w, s.logger, err)
		return
	}
	answer := gen.PeerMigrationState{Libraries: []gen.PeerMigrationProgress{}}
	for _, one := range libraries {
		category, err := access.Category(one.Pair.CategoryID, settings.PermissionRead)
		if err != nil {
			continue
		}
		state := gen.PeerMigrationProgressState(one.State)
		if one.State == instancelink.MigrationDone && len(s.auth.Settings.Snapshot().RootFoldersForCategory(category.ID)) == 0 {
			state = gen.PeerMigrationProgressStateNoFolder
		}
		answer.Libraries = append(answer.Libraries, gen.PeerMigrationProgress{
			CategoryId: category.ID, Name: category.Name, State: state,
			Added: one.Counts.Added, Updated: one.Counts.Updated, Declined: one.Counts.Declined, Ambiguous: one.Counts.Ambiguous,
			NoIds: one.Counts.NoIDs, Failed: one.Counts.Failed,
			Files: one.Fetches.Files, Bytes: one.Fetches.Bytes, FilesPending: one.Fetches.Pending, FilesFailed: one.Fetches.Failed,
		})
	}
	writeJSON(w, s.logger, http.StatusOK, answer)
}
