package instancelink

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"

	"github.com/makearr/Solarr/internal/api/apiclient/gen"
	"github.com/makearr/Solarr/internal/platform/httpx"
	"github.com/makearr/Solarr/internal/platform/pathmatch"
)

// Offer asks to pair, or asks where an offered pairing stands; it answers whether the other side has approved.
func (c *Client) Offer(ctx context.Context, offer gen.FederationOffer) (bool, error) {
	answer, err := c.api.OfferFederationPairingWithResponse(ctx, offer)
	if err != nil {
		return false, fmt.Errorf("instancelink: offer: %w", classify(err))
	}
	if answer.JSON200 == nil {
		return false, fmt.Errorf("instancelink: offer: %w: status %d", ErrAnswer, answer.StatusCode())
	}
	return answer.JSON200.Accepted, nil
}

// Accepted tells the side that offered that an administrator approved.
func (c *Client) Accepted(ctx context.Context) error {
	answer, err := c.api.AcceptFederationPairingWithResponse(ctx)
	if err != nil {
		return fmt.Errorf("instancelink: accepted: %w", classify(err))
	}
	if answer.StatusCode() != http.StatusNoContent {
		return fmt.Errorf("instancelink: accepted: %w: status %d", ErrAnswer, answer.StatusCode())
	}
	return nil
}

// LinkPoll fetches the calls the other side has queued for this one.
func (c *Client) LinkPoll(ctx context.Context) ([]Request, error) {
	answer, err := c.api.PollFederationLinkWithResponse(ctx)
	if err != nil {
		return nil, fmt.Errorf("instancelink: poll: %w", classify(err))
	}
	if answer.JSON200 == nil {
		return nil, fmt.Errorf("instancelink: poll: %w: status %d", ErrAnswer, answer.StatusCode())
	}
	calls := make([]Request, 0, len(answer.JSON200.Requests))
	for _, one := range answer.JSON200.Requests {
		call := Request{ID: one.Id, Method: one.Method, Path: one.Path, Header: http.Header(one.Headers)}
		if one.Body != nil {
			call.Body = *one.Body
		}
		calls = append(calls, call)
	}
	return calls, nil
}

// LinkAnswer delivers the answer to a fetched call, its body streamed.
func (c *Client) LinkAnswer(ctx context.Context, id string, status int, header http.Header, body io.Reader) error {
	encoded := EncodeHeader(header)
	answer, err := c.api.AnswerFederationLinkWithBodyWithResponse(ctx, id,
		&gen.AnswerFederationLinkParams{Status: status, XSolarrAnswerHeaders: &encoded}, "application/octet-stream", body)
	if err != nil {
		return fmt.Errorf("instancelink: answer: %w", classify(err))
	}
	if answer.StatusCode() != http.StatusNoContent {
		return fmt.Errorf("instancelink: answer: %w: status %d", ErrAnswer, answer.StatusCode())
	}
	return nil
}

// Libraries asks which libraries this instance may read there.
func (c *Client) Libraries(ctx context.Context) ([]gen.FederationLibrary, error) {
	answer, err := c.api.ListFederationLibrariesWithResponse(ctx)
	if err != nil {
		return nil, fmt.Errorf("instancelink: libraries: %w", classify(err))
	}
	if answer.JSON200 == nil {
		return nil, fmt.Errorf("instancelink: libraries: %w: status %d", ErrAnswer, answer.StatusCode())
	}
	return answer.JSON200.Libraries, nil
}

// LibrarySample asks for the external ids of some works of one of its libraries.
func (c *Client) LibrarySample(ctx context.Context, libraryID int64) ([]map[string]string, error) {
	answer, err := c.api.SampleFederationLibraryWithResponse(ctx, libraryID)
	if err != nil {
		return nil, fmt.Errorf("instancelink: sample: %w", classify(err))
	}
	if answer.JSON200 == nil {
		return nil, fmt.Errorf("instancelink: sample: %w: status %d", ErrAnswer, answer.StatusCode())
	}
	return answer.JSON200.Works, nil
}

// Metadata asks for a provider's answer the peer keeps: ErrFetching while it is asking for it itself, false when it has
// none.
func (c *Client) Metadata(ctx context.Context, kind, externalID string) (CachedAnswer, bool, error) {
	answer, err := c.api.GetFederationMetadataWithResponse(ctx, &gen.GetFederationMetadataParams{Kind: kind, Id: externalID})
	if err != nil {
		var status *httpx.StatusError
		if errors.As(err, &status) && status.Status == http.StatusNotFound {
			return CachedAnswer{}, false, nil
		}
		return CachedAnswer{}, false, fmt.Errorf("instancelink: metadata: %w", classify(err))
	}
	switch answer.StatusCode() {
	case http.StatusOK:
		if answer.JSON200 == nil {
			break
		}
		return CachedAnswer{Source: answer.JSON200.Source, Body: answer.JSON200.Body, FetchedAt: answer.JSON200.FetchedAt}, true, nil
	case http.StatusAccepted:
		return CachedAnswer{}, false, ErrFetching
	case http.StatusNotFound:
		return CachedAnswer{}, false, nil
	}
	return CachedAnswer{}, false, fmt.Errorf("instancelink: metadata: %w: status %d", ErrAnswer, answer.StatusCode())
}

// Facts asks what the other side already computed of these files.
func (c *Client) Facts(ctx context.Context, keys []FileKey) ([]FileFact, error) {
	request := gen.FederationFactsRequest{Files: make([]gen.FederationFileKey, len(keys))}
	for at, key := range keys {
		request.Files[at] = gen.FederationFileKey{Size: key.Size, QuickHash: key.QuickHash}
	}
	answer, err := c.api.LookupFederationFactsWithResponse(ctx, request)
	if err != nil {
		return nil, fmt.Errorf("instancelink: facts: %w", classify(err))
	}
	if answer.JSON200 == nil {
		return nil, fmt.Errorf("instancelink: facts: %w: status %d", ErrAnswer, answer.StatusCode())
	}
	facts := make([]FileFact, 0, len(answer.JSON200.Facts))
	for _, one := range answer.JSON200.Facts {
		fact := FileFact{FileKey: FileKey{Size: one.Size, QuickHash: one.QuickHash}, MediaObjectID: one.MediaObjectId,
			StashPhashVersion: one.StashPhashVersion, FingerprintVersion: one.FingerprintVersion,
			PreviewVersion: one.PreviewVersion, HasFrame: one.HasFrame, HasSheet: one.HasSheet}
		if one.StashPhash != nil {
			phash := uint64(*one.StashPhash)
			fact.StashPhash = &phash
		}
		if one.Fingerprint != nil {
			fact.Fingerprint = *one.Fingerprint
		}
		facts = append(facts, fact)
	}
	return facts, nil
}

// Preview fetches one preview picture of a file there, with its content type; false when it has none.
func (c *Client) Preview(ctx context.Context, mediaObjectID int64, kind string) (data []byte, contentType string, found bool, err error) {
	answer, err := c.api.GetFederationPreviewWithResponse(ctx, mediaObjectID, gen.GetFederationPreviewParamsKind(kind))
	if err != nil {
		var status *httpx.StatusError
		if errors.As(err, &status) && status.Status == http.StatusNotFound {
			return nil, "", false, nil
		}
		return nil, "", false, fmt.Errorf("instancelink: preview: %w", classify(err))
	}
	switch answer.StatusCode() {
	case http.StatusOK:
		return answer.Body, answer.HTTPResponse.Header.Get("Content-Type"), true, nil
	case http.StatusNotFound:
		return nil, "", false, nil
	}
	return nil, "", false, fmt.Errorf("instancelink: preview: %w: status %d", ErrAnswer, answer.StatusCode())
}

// Have asks what the other side has of these items, and is getting.
func (c *Client) Have(ctx context.Context, items []Item) ([]Having, error) {
	request := gen.FederationHaveRequest{Items: make([]gen.FederationItem, len(items))}
	for at, item := range items {
		request.Items[at] = gen.FederationItem{MediaType: item.MediaType, ExternalIds: item.ExternalIDs, MediaRef: item.MediaRef}
	}
	answer, err := c.api.LookupFederationHaveWithResponse(ctx, request)
	if err != nil {
		return nil, fmt.Errorf("instancelink: have: %w", classify(err))
	}
	if answer.JSON200 == nil || len(answer.JSON200.Items) != len(items) {
		return nil, fmt.Errorf("instancelink: have: %w: status %d", ErrAnswer, answer.StatusCode())
	}
	having := make([]Having, len(items))
	for at, one := range answer.JSON200.Items {
		have := Having{GettingWhole: one.GettingWhole, GettingParts: one.GettingParts}
		for _, file := range one.Files {
			have.Files = append(have.Files, HeldFile{MediaObjectID: file.MediaObjectId, FileKey: FileKey{Size: file.Size, QuickHash: file.QuickHash},
				RootFolderID: file.RootFolderId, RelPath: file.RelPath, Parts: file.Parts, AddedAt: file.AddedAt})
		}
		having[at] = have
	}
	return having, nil
}

// File opens a file there from byte from on; the body is the caller's to close.
func (c *Client) File(ctx context.Context, mediaObjectID, from int64) (Incoming, error) {
	var editors []gen.RequestEditorFn
	if from > 0 {
		editors = append(editors, func(_ context.Context, request *http.Request) error {
			request.Header.Set("Range", "bytes="+strconv.FormatInt(from, 10)+"-")
			return nil
		})
	}
	response, err := c.api.GetFederationFile(ctx, mediaObjectID, editors...)
	if err != nil {
		var status *httpx.StatusError
		if errors.As(err, &status) && (status.Status == http.StatusNotFound || status.Status == http.StatusInternalServerError) {
			return Incoming{}, fmt.Errorf("instancelink: file: %w: %w", ErrNoFile, err)
		}
		return Incoming{}, fmt.Errorf("instancelink: file: %w", classify(err))
	}
	want := http.StatusOK
	if from > 0 {
		want = http.StatusPartialContent
	}
	size, sizeErr := strconv.ParseInt(response.Header.Get("X-Solarr-Size"), 10, 64)
	if response.StatusCode != want || sizeErr != nil {
		_ = response.Body.Close()
		return Incoming{}, fmt.Errorf("instancelink: file: %w: status %d", ErrAnswer, response.StatusCode)
	}
	return Incoming{Body: response.Body, Size: size, QuickHash: response.Header.Get("X-Solarr-Quick-Hash")}, nil
}

// Changes asks which works of one of its libraries changed after a place in its change log, oldest first.
func (c *Client) Changes(ctx context.Context, libraryID, after int64) ([]ChangedWork, error) {
	answer, err := c.api.ListFederationChangesWithResponse(ctx, libraryID, &gen.ListFederationChangesParams{After: &after})
	if err != nil {
		return nil, fmt.Errorf("instancelink: changes: %w", classify(err))
	}
	if answer.JSON200 == nil {
		return nil, fmt.Errorf("instancelink: changes: %w: status %d", ErrAnswer, answer.StatusCode())
	}
	changed := make([]ChangedWork, len(answer.JSON200.Works))
	for at, one := range answer.JSON200.Works {
		changed[at] = ChangedWork{ID: one.Id, Seq: one.Seq, Send: one.Send != nil && *one.Send}
	}
	return changed, nil
}

// Works asks for what it knows of some works of one of its libraries.
func (c *Client) Works(ctx context.Context, libraryID int64, ids []int64) ([]Work, error) {
	answer, err := c.api.LookupFederationWorksWithResponse(ctx, libraryID, gen.FederationWorksRequest{Ids: ids})
	if err != nil {
		return nil, fmt.Errorf("instancelink: works: %w", classify(err))
	}
	if answer.JSON200 == nil {
		return nil, fmt.Errorf("instancelink: works: %w: status %d", ErrAnswer, answer.StatusCode())
	}
	works := make([]Work, len(answer.JSON200.Works))
	for at, one := range answer.JSON200.Works {
		work := Work{ID: one.Id, MediaType: one.MediaType, Title: one.Title, Year: one.Year, ExternalIDs: one.ExternalIds, Monitored: one.Monitored, Tags: one.Tags}
		if one.Files != nil {
			work.Files = *one.Files
		}
		if one.FilesAt != nil {
			work.FilesAt = *one.FilesAt
		}
		for _, field := range one.Fields {
			work.Fields = append(work.Fields, Field{Field: field.Field, Provider: field.Provider, Value: field.Value, FetchedAt: field.FetchedAt})
		}
		for _, part := range one.Parts {
			work.Parts = append(work.Parts, Part{Ref: part.Ref, ExternalIDs: part.ExternalIds, Monitored: part.Monitored})
		}
		works[at] = work
	}
	return works, nil
}

// Followed asks whom it follows in one of its libraries.
func (c *Client) Followed(ctx context.Context, libraryID int64) ([]Followed, error) {
	answer, err := c.api.ListFederationFollowedWithResponse(ctx, libraryID)
	if err != nil {
		return nil, fmt.Errorf("instancelink: followed: %w", classify(err))
	}
	if answer.JSON200 == nil {
		return nil, fmt.Errorf("instancelink: followed: %w: status %d", ErrAnswer, answer.StatusCode())
	}
	followed := make([]Followed, len(answer.JSON200.People))
	for at, one := range answer.JSON200.People {
		followed[at] = Followed{ExternalIDs: one.ExternalIds}
	}
	return followed, nil
}

// Notify hints that one of this instance's libraries changed; correctness comes from the other side's own pass.
func (c *Client) Notify(ctx context.Context, libraryID int64) error {
	answer, err := c.api.NotifyFederationChangeWithResponse(ctx, libraryID)
	if err != nil {
		return fmt.Errorf("instancelink: notify: %w", classify(err))
	}
	if answer.StatusCode() != http.StatusNoContent {
		return fmt.Errorf("instancelink: notify: %w: status %d", ErrAnswer, answer.StatusCode())
	}
	return nil
}

// Removals asks what people removed from one of its libraries after a place in its log, oldest first.
func (c *Client) Removals(ctx context.Context, libraryID, after int64) ([]Removal, error) {
	answer, err := c.api.ListFederationRemovalsWithResponse(ctx, libraryID, &gen.ListFederationRemovalsParams{After: &after})
	if err != nil {
		return nil, fmt.Errorf("instancelink: removals: %w", classify(err))
	}
	if answer.JSON200 == nil {
		return nil, fmt.Errorf("instancelink: removals: %w: status %d", ErrAnswer, answer.StatusCode())
	}
	removals := make([]Removal, len(answer.JSON200.Removals))
	for at, one := range answer.JSON200.Removals {
		removals[at] = Removal{Seq: one.Seq, ExternalIDs: one.ExternalIds}
	}
	return removals, nil
}

// Accounts asks who its users are.
func (c *Client) Accounts(ctx context.Context) ([]Account, error) {
	answer, err := c.api.ListFederationUsersWithResponse(ctx)
	if err != nil {
		return nil, fmt.Errorf("instancelink: users: %w", classify(err))
	}
	if answer.JSON200 == nil {
		return nil, fmt.Errorf("instancelink: users: %w: status %d", ErrAnswer, answer.StatusCode())
	}
	accounts := make([]Account, len(answer.JSON200.Users))
	for at, one := range answer.JSON200.Users {
		accounts[at] = Account{ID: one.Id, Name: one.Name}
	}
	return accounts, nil
}

// Digest asks it to read one of its files in full and say what it is.
func (c *Client) Digest(ctx context.Context, mediaObjectID int64) (size int64, sum string, err error) {
	answer, err := c.api.GetFederationFileDigestWithResponse(ctx, mediaObjectID)
	if err != nil {
		return 0, "", fmt.Errorf("instancelink: digest: %w", classify(err))
	}
	if answer.JSON200 == nil {
		return 0, "", fmt.Errorf("instancelink: digest: %w: status %d", ErrAnswer, answer.StatusCode())
	}
	return answer.JSON200.Size, answer.JSON200.Sha256, nil
}

// SeesBeside asks whether the folder holding one of its files shows a proof written here.
func (c *Client) SeesBeside(ctx context.Context, mediaObjectID int64, proof pathmatch.Proof) (bool, error) {
	answer, err := c.api.LookFederationFileProofWithResponse(ctx, mediaObjectID, gen.SameFolderProof{Name: proof.Name, Content: proof.Content})
	if err != nil {
		var status *httpx.StatusError
		if errors.As(err, &status) && status.Status == http.StatusNotFound {
			return false, fmt.Errorf("instancelink: proof: %w: %w", ErrNoFile, err)
		}
		return false, fmt.Errorf("instancelink: proof: %w", classify(err))
	}
	if answer.JSON200 == nil {
		if answer.StatusCode() == http.StatusNotFound {
			return false, fmt.Errorf("instancelink: proof: %w", ErrNoFile)
		}
		return false, fmt.Errorf("instancelink: proof: %w: status %d", ErrAnswer, answer.StatusCode())
	}
	return answer.JSON200.Seen, nil
}

// ErrNotShared is a peer that does not have user sync on for this pairing.
var ErrNotShared = errors.New("instancelink: accounts are not shared")

// SharedAccounts asks for the accounts user sync takes over.
func (c *Client) SharedAccounts(ctx context.Context) ([]SharedAccount, error) {
	answer, err := c.api.ListFederationAccountsWithResponse(ctx)
	if err != nil {
		if classified := classify(err); !errors.Is(classified, ErrRefused) {
			return nil, fmt.Errorf("instancelink: accounts: %w", classified)
		}
		return nil, ErrNotShared
	}
	if answer.StatusCode() == http.StatusForbidden {
		return nil, ErrNotShared
	}
	if answer.JSON200 == nil {
		return nil, fmt.Errorf("instancelink: accounts: %w: status %d", ErrAnswer, answer.StatusCode())
	}
	accounts := make([]SharedAccount, len(answer.JSON200.Accounts))
	for at, one := range answer.JSON200.Accounts {
		accounts[at] = SharedAccount{ID: one.Id, Name: one.Name, Role: string(one.Role), PasswordHash: one.PasswordHash,
			Access: map[int64]string{}, MaxAge: one.MaxAge, Restricted: one.Restricted}
		for _, grant := range one.Access {
			accounts[at].Access[grant.LibraryId] = grant.Permission
		}
	}
	return accounts, nil
}

// Watched asks what its users played in one of its libraries since a time of its own clock.
func (c *Client) Watched(ctx context.Context, libraryID, since, after int64) (WatchPage, error) {
	answer, err := c.api.ListFederationPlaybackWithResponse(ctx, libraryID, &gen.ListFederationPlaybackParams{Since: &since, After: &after})
	if err != nil {
		return WatchPage{}, fmt.Errorf("instancelink: watch state: %w", classify(err))
	}
	if answer.JSON200 == nil {
		return WatchPage{}, fmt.Errorf("instancelink: watch state: %w: status %d", ErrAnswer, answer.StatusCode())
	}
	page := WatchPage{Next: answer.JSON200.Next, Rows: make([]Watch, len(answer.JSON200.Rows))}
	for at, one := range answer.JSON200.Rows {
		page.Rows[at] = Watch{UserID: one.UserId, ExternalIDs: one.ExternalIds, MediaRef: one.MediaRef, Played: one.Played, PlayCount: one.PlayCount,
			PositionMS: one.PositionMs, DurationMS: one.DurationMs, LastPlayedAt: one.LastPlayedAt, UpdatedAt: one.UpdatedAt}
	}
	return page, nil
}

// Export asks for the settings a migration may take over, as a settings document.
func (c *Client) Export(ctx context.Context) (string, error) {
	answer, err := c.api.ExportFederationSettingsWithResponse(ctx, &gen.ExportFederationSettingsParams{})
	if err != nil {
		return "", fmt.Errorf("instancelink: export: %w", classify(err))
	}
	if answer.JSON200 == nil {
		return "", fmt.Errorf("instancelink: export: %w: status %d", ErrAnswer, answer.StatusCode())
	}
	return answer.JSON200.Document, nil
}
