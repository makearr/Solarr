package settings

import (
	"fmt"
	"slices"
	"sync"

	"github.com/makearr/Solarr/internal/identify/blockrules"
	"github.com/makearr/Solarr/internal/identify/score"
)

// Snapshot is an immutable view of settings.db (ADR-25).
type Snapshot struct {
	parsedProfiles    sync.Map // quality profile id -> parsedProfile, filled on first use and gone with the snapshot
	users             []User
	categories        []Category
	rootFolders       []RootFolder
	categoryRoot      []CategoryRoot
	qualityProfiles   []QualityProfile
	languageProfiles  []LanguageProfile
	exclusionPatterns []ExclusionPattern
	// blockEntries are the entries of every block list that is on; blockRules is them compiled, on first use.
	blockEntries []blockrules.Entry
	blockOnce    sync.Once
	blockRules   *blockrules.Set
	// policy is instance-wide settings by key, read through typed accessors.
	policy map[string]string
	// proxyCredentials is the egress proxy's "user:password", opened; set when the snapshot is built.
	proxyCredentials string

	// Indexes, built once, so a lookup is a map hit rather than a scan.
	userByID             map[int64]User
	userByUsername       map[string]User
	categoryByID         map[int64]Category
	rootFolderByID       map[int64]RootFolder
	accessByUser         map[int64]map[int64]Permission
	qualityProfileByID   map[int64]QualityProfile
	qualityTargets       []QualityTarget
	targetProfiles       []TargetProfile
	defaultLanguages     []string
	languageProfileByID  map[int64]LanguageProfile
	exclusionPatternByID map[int64]ExclusionPattern
	blockedTagsByUser    map[int64][]UserBlockedTag
	// localSources are the local providers (media servers used as metadata) each library is mapped to.
	localSources map[int64][]string
	nodes        []Node
	nodePaths    []NodePath
	peers        []Peer
	// peerLibraries are every linked library pair, of all peers.
	peerLibraries []PeerLibrary
	// librarySettings are each library's saved values of the registered per-library keys, as JSON.
	librarySettings map[int64]map[string]string
}

// Users returns every account, ordered by username.
func (s *Snapshot) Users() []User { return s.users }

// Categories returns every category, ordered by priority rank then name — the
// order the sidebar shows them in (§21.1).
func (s *Snapshot) Categories() []Category { return s.categories }

// RootFolders returns every root folder, ordered by path.
func (s *Snapshot) RootFolders() []RootFolder { return s.rootFolders }

// CategoryRoots returns every category-to-root attachment.
func (s *Snapshot) CategoryRoots() []CategoryRoot { return s.categoryRoot }

// User looks up an account by id.
func (s *Snapshot) User(id int64) (User, bool) {
	user, found := s.userByID[id]
	return user, found
}

// UserByUsername looks up an account for login.
func (s *Snapshot) UserByUsername(username string) (User, bool) {
	user, found := s.userByUsername[username]
	return user, found
}

// Category looks up a category by id.
func (s *Snapshot) Category(id int64) (Category, bool) {
	category, found := s.categoryByID[id]
	return category, found
}

// RootFolder looks up a root folder by id.
func (s *Snapshot) RootFolder(id int64) (RootFolder, bool) {
	folder, found := s.rootFolderByID[id]
	return folder, found
}

// QualityProfiles returns every quality profile, ordered by name.
func (s *Snapshot) QualityProfiles() []QualityProfile { return s.qualityProfiles }

// QualityProfile looks up a quality profile by id.
func (s *Snapshot) QualityProfile(id int64) (QualityProfile, bool) {
	profile, found := s.qualityProfileByID[id]
	return profile, found
}

// QualityTargets returns every quality target, by media type then name.
func (s *Snapshot) QualityTargets() []QualityTarget { return s.qualityTargets }

// QualityTarget looks up a quality target by id.
func (s *Snapshot) QualityTarget(id int64) (QualityTarget, bool) {
	for _, target := range s.qualityTargets {
		if target.ID == id {
			return target, true
		}
	}
	return QualityTarget{}, false
}

// LanguageProfiles returns every language profile, ordered by name.
func (s *Snapshot) LanguageProfiles() []LanguageProfile { return s.languageProfiles }

// LanguageProfile looks up a language profile by id.
func (s *Snapshot) LanguageProfile(id int64) (LanguageProfile, bool) {
	profile, found := s.languageProfileByID[id]
	return profile, found
}

// ExclusionPatterns returns every exclusion pattern, in id order.
func (s *Snapshot) ExclusionPatterns() []ExclusionPattern { return s.exclusionPatterns }

// ExclusionPattern looks up an exclusion pattern by id.
func (s *Snapshot) ExclusionPattern(id int64) (ExclusionPattern, bool) {
	pattern, found := s.exclusionPatternByID[id]
	return pattern, found
}

// Permission reports what a user may do in a category. An absent grant is None:
// a category with no row is invisible, not public.
func (s *Snapshot) Permission(userID, categoryID int64) Permission {
	granted, found := s.accessByUser[userID][categoryID]
	if !found {
		return PermissionNone
	}
	return granted
}

// UserBlockedTags are the tags the account is kept from: the items carrying one are not shown to it.
func (s *Snapshot) TagBlockedForAnyUser(tagID int64) bool {
	for _, blocked := range s.blockedTagsByUser {
		for _, tag := range blocked {
			if tag.TagID == tagID {
				return true
			}
		}
	}
	return false
}

// BlockedTagsOfAnyUser lists each tag some account is kept from once.
func (s *Snapshot) BlockedTagsOfAnyUser() []UserBlockedTag {
	var all []UserBlockedTag
	seen := map[int64]bool{}
	for _, blocked := range s.blockedTagsByUser {
		for _, tag := range blocked {
			if !seen[tag.TagID] {
				seen[tag.TagID] = true
				all = append(all, tag)
			}
		}
	}
	return all
}

// UserBlockedTags is the tags an account is kept from.
func (s *Snapshot) UserBlockedTags(userID int64) []UserBlockedTag { return s.blockedTagsByUser[userID] }

// VisibleCategoryIDs returns the categories a user may see at the given level, in snapshot
// order (Invariant 36).
func (s *Snapshot) VisibleCategoryIDs(userID int64, required Permission) []int64 {
	visible := make([]int64, 0, len(s.categories))
	for _, category := range s.categories {
		if s.Permission(userID, category.ID).AtLeast(required) {
			visible = append(visible, category.ID)
		}
	}
	return visible
}

// RootFoldersForCategory returns the roots attached to a category, in
// attachment order.
func (s *Snapshot) RootFoldersForCategory(categoryID int64) []RootFolder {
	var folders []RootFolder
	for _, attachment := range s.categoryRoot {
		if attachment.CategoryID != categoryID {
			continue
		}
		if folder, found := s.rootFolderByID[attachment.RootFolderID]; found {
			folders = append(folders, folder)
		}
	}
	return folders
}

// AcquisitionHeadroom is the most free space above its reserve on a category's roots taking new files
// (ADR-12); measured is false while none has been measured, which gates nothing.
func (s *Snapshot) AcquisitionHeadroom(categoryID int64) (bytes int64, measured bool) {
	for _, attachment := range s.categoryRoot {
		folder, found := s.rootFolderByID[attachment.RootFolderID]
		if attachment.CategoryID != categoryID || !found || !attachment.AcceptsNew ||
			!folder.Online || !folder.Writable || folder.ReadOnly || folder.FreeBytes == nil {
			continue
		}
		room := max(*folder.FreeBytes-folder.ReserveBytes(), 0)
		if !measured || room > bytes {
			bytes, measured = room, true
		}
	}
	return bytes, measured
}

// ExclusiveRootFolderIDs are the roots only this library uses: what a removal of it leaves without a library.
func (s *Snapshot) ExclusiveRootFolderIDs(categoryID int64) []int64 {
	var ids []int64
	for _, attachment := range s.categoryRoot {
		if attachment.CategoryID == categoryID && len(s.CategoriesForRootFolder(attachment.RootFolderID)) == 1 {
			ids = append(ids, attachment.RootFolderID)
		}
	}
	return ids
}

// DetachedRootFolderIDs are the roots no library uses.
func (s *Snapshot) DetachedRootFolderIDs() []int64 {
	var ids []int64
	for _, folder := range s.rootFolders {
		if len(s.CategoriesForRootFolder(folder.ID)) == 0 {
			ids = append(ids, folder.ID)
		}
	}
	return ids
}

// CategoryIDs are the ids of every library.
func (s *Snapshot) CategoryIDs() []int64 {
	ids := make([]int64, len(s.categories))
	for i, category := range s.categories {
		ids[i] = category.ID
	}
	return ids
}

// CategoriesForRootFolder returns attached category ids in attachment order, the reverse of RootFoldersForCategory, for ADR-51 drain destination scoping.
func (s *Snapshot) CategoriesForRootFolder(rootFolderID int64) []int64 {
	var categoryIDs []int64
	for _, attachment := range s.categoryRoot {
		if attachment.RootFolderID == rootFolderID {
			categoryIDs = append(categoryIDs, attachment.CategoryID)
		}
	}
	return categoryIDs
}

// RootStrategy is how a library picks a root folder for a new item.
func (s *Snapshot) RootStrategy(categoryID int64) string {
	category, _ := s.Category(categoryID)
	return GetCategory(category, RootStrategyKey)
}

// CategoryIDsOf returns the ids of the categories (libraries) of one media type, in the order Categories lists them.
func (s *Snapshot) CategoryIDsOf(mediaType string) []int64 {
	var ids []int64
	for _, category := range s.categories {
		if category.MediaType == mediaType {
			ids = append(ids, category.ID)
		}
	}
	return ids
}

// CategoryMediaTypes returns the media types the categories (libraries) hold, each once, in the order they first appear.
func (s *Snapshot) CategoryMediaTypes() []string {
	var types []string
	for _, category := range s.categories {
		if !slices.Contains(types, category.MediaType) {
			types = append(types, category.MediaType)
		}
	}
	return types
}

// newSnapshot builds the indexes. It clones the slices it is given, so a caller
// keeping a reference cannot mutate a published snapshot.
func newSnapshot(users []User, categories []Category, rootFolders []RootFolder,
	attachments []CategoryRoot, access map[int64]map[int64]Permission,
	qualityProfiles []QualityProfile, qualityTargets []QualityTarget, languageProfiles []LanguageProfile,
	exclusionPatterns []ExclusionPattern, policy map[string]string) *Snapshot {
	snapshot := &Snapshot{
		policy:               policy,
		users:                slices.Clone(users),
		categories:           slices.Clone(categories),
		rootFolders:          slices.Clone(rootFolders),
		categoryRoot:         slices.Clone(attachments),
		qualityProfiles:      slices.Clone(qualityProfiles),
		qualityTargets:       slices.Clone(qualityTargets),
		languageProfiles:     slices.Clone(languageProfiles),
		exclusionPatterns:    slices.Clone(exclusionPatterns),
		userByID:             make(map[int64]User, len(users)),
		userByUsername:       make(map[string]User, len(users)),
		categoryByID:         make(map[int64]Category, len(categories)),
		rootFolderByID:       make(map[int64]RootFolder, len(rootFolders)),
		accessByUser:         access,
		qualityProfileByID:   make(map[int64]QualityProfile, len(qualityProfiles)),
		languageProfileByID:  make(map[int64]LanguageProfile, len(languageProfiles)),
		exclusionPatternByID: make(map[int64]ExclusionPattern, len(exclusionPatterns)),
	}
	for _, user := range snapshot.users {
		snapshot.userByID[user.ID] = user
		snapshot.userByUsername[user.Username] = user
	}
	for _, category := range snapshot.categories {
		snapshot.categoryByID[category.ID] = category
	}
	for _, folder := range snapshot.rootFolders {
		snapshot.rootFolderByID[folder.ID] = folder
	}
	for _, profile := range snapshot.qualityProfiles {
		snapshot.qualityProfileByID[profile.ID] = profile
	}
	for _, profile := range snapshot.languageProfiles {
		snapshot.languageProfileByID[profile.ID] = profile
	}
	for _, pattern := range snapshot.exclusionPatterns {
		snapshot.exclusionPatternByID[pattern.ID] = pattern
	}
	return snapshot
}

// LibraryOf is the first category of the library categoryID belongs to: itself unless it is a further media type.
func (s *Snapshot) LibraryOf(categoryID int64) int64 {
	if category, found := s.Category(categoryID); found && category.LibraryID != 0 {
		return category.LibraryID
	}
	return categoryID
}

// memberTypeNames are the words a library's types are told apart by in a list that shows each type on its own row.
var memberTypeNames = map[string]string{
	"tv": "Series", "movie": "Movies", "music": "Music", "audiobook": "Audiobooks", "book": "Books", "adult": "Adult",
	"comic": "Comics", "rom": "Games", "podcast": "Podcasts", "news": "News", "youtube": "YouTube",
}

// LabelOf is the name a list shows a category by: the library's name, with the type after it ("Anime - Series") when the
// library holds several types and each has a row of its own.
func (s *Snapshot) LabelOf(categoryID int64) string {
	category, found := s.Category(categoryID)
	if !found {
		return ""
	}
	if len(s.LibraryCategories(categoryID)) < 2 {
		return category.Name
	}
	kind := memberTypeNames[category.MediaType]
	if kind == "" {
		kind = category.MediaType
	}
	return category.Name + " \u00b7 " + kind
}

// LibraryCategories is every category of the library categoryID belongs to, its first category first.
func (s *Snapshot) LibraryCategories(categoryID int64) []Category {
	head := s.LibraryOf(categoryID)
	var categories []Category
	if first, found := s.Category(head); found {
		categories = append(categories, first)
	}
	for _, category := range s.Categories() {
		if category.LibraryID == head {
			categories = append(categories, category)
		}
	}
	return categories
}

type parsedProfile struct {
	rules score.Profile
	err   error
}

// BlockRules are the block lists as one set, compiled once per snapshot so a change applies to the next judgement.
func (s *Snapshot) BlockRules() *blockrules.Set {
	s.blockOnce.Do(func() { s.blockRules = blockrules.Compile(s.blockEntries) })
	return s.blockRules
}

// ParsedQualityProfile is the profile's rules parsed once per snapshot, so a settings change drops it with the
// snapshot. The result is shared: a caller copies before changing it.
func (s *Snapshot) ParsedQualityProfile(id int64) (score.Profile, error) {
	if cached, found := s.parsedProfiles.Load(id); found {
		parsed := cached.(parsedProfile)
		return parsed.rules, parsed.err
	}
	profile, found := s.qualityProfileByID[id]
	if !found {
		return score.Profile{}, fmt.Errorf("settings: quality profile %d: %w", id, ErrNotFound)
	}
	rules, err := score.Parse([]byte(profile.RulesJSON))
	s.parsedProfiles.Store(id, parsedProfile{rules: rules, err: err})
	return rules, err
}
