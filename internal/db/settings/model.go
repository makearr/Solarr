// Package settings holds configuration policy: the contents of settings.db, loaded into memory
// at startup and kept there (ADR-25, Invariant 41).
package settings

import "time"

// Role is what a user may do outside any single category.
type Role string

// Roles as of ADR-14. OIDC, LDAP and WebAuthn are deferred until someone asks.
const (
	RoleAdmin    Role = "admin"
	RoleUser     Role = "user"
	RoleReadonly Role = "readonly"
)

// Tier is how much of the settings surface a user is shown (ADR-26). Raising it
// reveals settings; it never changes behaviour.
type Tier string

// Tiers in increasing order of detail.
const (
	TierNormal   Tier = "normal"
	TierAdvanced Tier = "advanced"
	TierExpert   Tier = "expert"
)

// Permission is per-category access (ADR-27). An absent grant is Denied, so a
// new category is private until shared rather than public until restricted.
type Permission string

// Permissions in increasing order of capability.
const (
	// PermissionNone means the category does not exist as far as this user is
	// concerned. A hidden category returns 404, never 403 (Invariant 37).
	PermissionNone Permission = "none"
	// PermissionRead allows browsing and searching.
	PermissionRead Permission = "read"
	// PermissionRequest adds requesting additions for approval.
	PermissionRequest Permission = "request"
	// PermissionAdd adds adding at once: a request that needs no approval.
	PermissionAdd Permission = "add"
	// PermissionManage adds monitoring, editing, upgrading and deleting.
	PermissionManage Permission = "manage"
)

// rank orders permissions so "at least read" is expressible.
func (p Permission) rank() int {
	switch p {
	case PermissionRead:
		return 1
	case PermissionRequest:
		return 2
	case PermissionAdd:
		return 3
	case PermissionManage:
		return 4
	default:
		return 0
	}
}

// AtLeast reports whether this permission includes the one asked for.
func (p Permission) AtLeast(required Permission) bool { return p.rank() >= required.rank() }

// User is a local account.
type User struct {
	ID       int64
	Username string
	// HasPassword is false for an account that authenticates only by proxy
	// header or API key. The hash itself is never held in the snapshot.
	HasPassword bool
	// SessionStamp is a digest of the password hash a session must carry; a new password changes it.
	SessionStamp string
	Role         Role
	CreatedAt    time.Time
	// Tier is the level the account is shown, never above Limits.TierMax.
	Tier   Tier
	Limits UserLimits
}

// Category is the policy boundary for storage, naming, indexers, profiles and
// visibility (§19.1).
type Category struct {
	// saved is what the library keeps in library_setting, by key as JSON; read with GetCategory.
	saved     map[string]string
	ID        int64
	MediaType string
	Name      string
	// PriorityRank feeds the composite acquisition priority (ADR-36). Lower is
	// more important.
	PriorityRank int64
	// QualityProfileID and LanguageProfileID are nil until a profile is chosen;
	// both are section 19.1/19.8 category-level defaults, not requirements.
	QualityProfileID  *int64
	LanguageProfileID *int64
	// MonitorDiscovered governs what a scan does with an album it finds on
	// disk that nobody asked for: "monitored" (default), "unmonitored", or
	// "none" at all (section 19.6, todo 4.4).
	MonitorDiscovered string
	// TVMonitor is what a scan monitors of a series it finds: "existing" (the episodes on disk), "all", or "none".
	TVMonitor string
	// Kind is the library's kind within its media type, one the type declares (TV: "anime"); "" is none.
	Kind string
	// SearchShare is the library's weight in the total automatic search budget, against the other libraries'; 0 is none.
	SearchShare int64
	// SearchSplit is the library's own split of its part of the budget; used only while SearchSplitDefault is off.
	SearchSplit SearchSplit
	// SearchSplitDefault makes the library follow the general split and the general old-missing switch.
	SearchSplitDefault bool
	// MaxAge is the oldest youngest-viewer age a work may admit (13 for PG-13), nil for no limit; AllowUnrated lets in
	// a work with no rating understood.
	MaxAge       *int64
	AllowUnrated bool
	// LibraryID is the library this category is a further media type of, its first category; 0 for a first.
	LibraryID int64
	// Rules are the library's own rules for suggesting it; nil follows its kind's shipped rules.
	Rules []LibraryRule
	// MonitorReleaseTypes is which release types a monitored artist in this
	// library brings in, overridable per artist by the subscription's own
	// filters (2026-09-19).
	MonitorReleaseTypes []string
	// Naming is nil until the library's naming is first saved; nil means the media type's default.
	Naming *NamingProfile
	// QualityProfileIDs are the profiles the library accepts, earlier preferred; QualityProfileID
	// is always the first. Empty means the instance's default profile.
	QualityProfileIDs []int64
	// QualityCutoffID is the profile of the list at or above which upgrades stop.
	QualityCutoffID *int64
	// QualityTarget is the one exact quality the library aims for; nil when none is set.
	QualityTarget *QualityTarget
	// QualityTargetAuto says QualityTarget is worked out from the first profile (AutoTarget), not a stored one.
	QualityTargetAuto bool
	// QualityUpgrades is Lidarr's "Upgrades Allowed": off, an album with every track is complete.
	QualityUpgrades bool
	// PreferredProtocol and ProtocolDelayMinutes are the delay profile (D16): the other protocol's releases wait this long
	// after they were posted. No preference ("") or zero minutes is no delay.
	PreferredProtocol    string
	ProtocolDelayMinutes int64
	// FileManagement is Sonarr's File Management and Permissions; the defaults when never saved.
	FileManagement FileManagement
	// MetadataSources are the providers the library asks, best first; empty follows its type's default order.
	MetadataSources []string
	// IncludeBootlegOnly lists the release groups that only exist as bootlegs, promos or pseudo-releases; off by default.
	IncludeBootlegOnly bool
	// PreferAdvisory ranks the explicit or the clean edition of a music library first; empty prefers neither.
	PreferAdvisory Advisory
	// HuntEnabled is whether the automatic search serves the library at all; on unless the library says otherwise.
	HuntEnabled bool
	// HuntOldMissing is the library's own choice on searching missing items released before the freshness window; nil follows the general switch.
	HuntOldMissing *bool
	// UpgradesBelowTarget makes a file below the library's target the one thing an upgrade search looks for (and a file at or above it never); without a target the cutoff decides. On unless the library says otherwise.
	UpgradesBelowTarget bool
	// MusicVideos lists, searches and grabs video works of a music library; its own choice, else on only for the video kinds.
	MusicVideos bool
	// The *Inherited flags say the value above is its media type's default, not the library's own.
	QualityProfilesInherited, QualityTargetInherited, LanguageProfileInherited bool
}

// QualityTarget is a named quality a library aims for; a library picks one. BitrateKbps is nil for a lossless codec;
// otherwise a file within +-TolerancePct of it meets the target.
type QualityTarget struct {
	ID           int64
	Name         string
	MediaType    string
	AudioCodec   string
	Container    string
	BitrateKbps  *int64
	TolerancePct int64
	// Resolution, VideoCodec and HDR are a video library's target; empty means it does not care.
	Resolution string
	VideoCodec string
	HDR        string
	// AudioChannels is "2.0", "5.1" and so on; AudioLanguages and SubtitleLanguages are two-letter codes of which
	// one is enough; the bitrates are kbit/s within TolerancePct; FrameRate is frames a second within a small margin.
	AudioChannels     string
	AudioLanguages    []string
	SubtitleLanguages []string
	AudioBitrateKbps  *int64
	VideoBitrateKbps  *int64
	FrameRate         float64
	// CRF is the constant rate factor a file's encoder settings state; a file that states none is not held against it,
	// and one at or below it (the same quality or better) meets it. 0 when the target does not care.
	CRF float64
	// PreferOver ranks above the target before below and makes overshooting cheaper; IgnoreBelow ranks below last.
	PreferOver  bool
	IgnoreBelow bool
	// Label is the short tag a library's choice shows beside the spec name ("Space conscious"); Description is free text.
	Label       string
	Description string
	// SampleRateHz and BitDepth are an audio library's aim; 0 means it does not care. BitDepth on a video target is its colour depth, not judged.
	SampleRateHz int64
	BitDepth     int64
	// EncoderPreset (x265 "slower") is what an encode of this quality would use; MaxFrameRate caps "source frame rate"; Chapters wants chapter marks.
	EncoderPreset string
	MaxFrameRate  float64
	Chapters      bool
	// PageLong and PageShort are a comic library's aim for the median page edges in pixels, ImageFormat the page image format
	// and ImageQuality its quality; 0 or empty when the target does not care.
	PageLong, PageShort int64
	ImageFormat         string
	ImageQuality        int64
	// SubtitleForced and SubtitleHearing say which subtitle files are kept and fetched for a work judged by this target (video).
	SubtitleForced, SubtitleHearing string
	// Builtin marks a preset Solarr shipped; it is editable like any other.
	Builtin bool
	// ProfileID is the content profile the target is tuned for; EncoderTune ("animation", "grain") and Deinterlace
	// are what an encode of it would use, and a deinterlace target counts an interlaced file as short of it.
	ProfileID   *int64
	EncoderTune string
	Deinterlace bool
}

// TargetProfile is a kind of material (anime, sports, CD) with the settings that suit it, and the shipped target
// that fits it best; a target is made from one, or tuned for it, and stays editable afterwards.
type TargetProfile struct {
	ID          int64
	Name        string
	MediaTypes  []string
	Description string
	// The suggested settings; a part left empty is not suggested.
	Resolution       string
	VideoCodec       string
	FrameRate        float64
	MaxFrameRate     float64
	CRF              float64
	EncoderPreset    string
	EncoderTune      string
	Deinterlace      bool
	AudioCodec       string
	AudioChannels    string
	AudioBitrateKbps *int64
	SampleRateHz     int64
	BitDepth         int64
	BitrateKbps      *int64
	// RecommendedTarget is the name of the target, among each media type's, that fits the profile and is nearest the preferred settings.
	RecommendedTarget string
	Builtin           bool
}

// NamingProfile is one library's naming, Lidarr's shape: a template per slot the media type
// declares, and the character options applied to every rendered component.
type NamingProfile struct {
	RenameFiles              bool
	ReplaceIllegalCharacters bool
	ColonReplacement         string
	// RenameExisting is one of the RenameExisting* values; "" is RenameExistingOnRequest.
	RenameExisting string
	// Formats maps a slot key ("standard_track") to its template.
	Formats map[string]string
}

// Whether files already on disk are renamed to match a library's naming (plan/03 4.5); the rename is always previewed.
const (
	RenameExistingNever     = "never"
	RenameExistingOnRequest = "on_request"
	RenameExistingAutomatic = "automatic"
)

// RenameMode is RenameExisting with the default filled in.
func (p NamingProfile) RenameMode() string {
	if p.RenameExisting == "" {
		return RenameExistingOnRequest
	}
	return p.RenameExisting
}

// DefaultMonitorReleaseTypes is what a library monitors unless told
// otherwise: the three types anyone means by "their albums".
var DefaultMonitorReleaseTypes = []string{"Album", "EP", "Single"}

// Monitor-discovered policy values (section 19.6).
const (
	MonitorDiscoveredMonitored   = "monitored"
	MonitorDiscoveredUnmonitored = "unmonitored"
	MonitorDiscoveredNone        = "none"

	// The TV scan's choices (a TV library's own, beside MonitorDiscovered's album ones).
	TVMonitorExisting = "existing"
	TVMonitorAll      = "all"
	TVMonitorNone     = "none"
)

// Exclusion pattern actions (exclusion_pattern.action, ADR-53 part 1).
const (
	// ExclusionIgnore means "not media" -- skipped silently, never grouped,
	// never counted.
	ExclusionIgnore = "ignore"
	// ExclusionRefuse poisons the whole unit it is found in: nothing in that
	// unit imports. An executable beside media is the classic shape of a
	// fake, not clutter to skip past.
	ExclusionRefuse = "refuse"
)

// ExclusionPattern is ADR-53 part 1: a name/extension glob saying a file is not media; nil MediaType or CategoryID means every one, since .iso is poison in music and fine for ROMs.
type ExclusionPattern struct {
	ID         int64
	Pattern    string
	Action     string
	MediaType  string
	CategoryID *int64
	Note       string
	// Builtin marks a shipped default -- still editable and removable, never
	// a reason to hide it from the same list a user-added pattern appears in.
	Builtin bool
	Enabled bool
}

// QualityProfile is ADR-40's policy for internal/identify/score; RulesJSON and UpgradeJSON stay raw because score is the only package that interprets them.
type QualityProfile struct {
	ID          int64
	Name        string
	RulesJSON   string
	UpgradeJSON string
	// MediaType is what the profile judges; a library is offered only profiles of its own type.
	MediaType string
	// SubtitleForced and SubtitleHearing say which subtitle files are kept and fetched (video profiles).
	SubtitleForced, SubtitleHearing string
}

// LanguageProfile is section 19.8's policy: language is its own axis, belonging to
// a category rather than a media type. Required is any_of semantics -- at least one
// listed language must be present, evaluated from the probe, never the release name.
type LanguageProfile struct {
	ID                  int64
	Name                string
	AudioPreferred      []string
	AudioRequired       []string
	SubtitlePreferred   []string
	SubtitleRequired    []string
	PreferOriginalAudio bool
	RejectDubbed        bool
}

// DefaultMinFreeBytes is the reserve a newly created root folder starts
// with: 8 GB, asked for 2026-09-19.
const DefaultMinFreeBytes int64 = 8_000_000_000

// RootFolder is a library directory; Writable is a probed fact, ReadOnly the user's policy and AcceptsNew (per category) draining, and none derives from another (section 11.7).
type RootFolder struct {
	ID    int64
	Path  string
	Label string
	// Online is false for an unmounted or unreachable root, which counts as
	// unavailable rather than as free space (Invariant 20a).
	Online bool
	// Writable is probed, never set by hand -- true until the capacity job
	// finds otherwise, so a freshly created root is not treated as broken
	// before it has ever been checked.
	Writable       bool
	WritableReason string
	// ReadOnly blocks new placement, upgrade-in-place, tag write-back and (unless AllowRename) renaming (Invariant 69), never reads.
	ReadOnly    bool
	AllowRename bool
	// TotalBytes and FreeBytes are nil until the capacity job has run once.
	TotalBytes *int64
	FreeBytes  *int64
	// MinFreeBytes is the user's own reserve: placement.Resolve refuses a
	// root once FreeBytes minus an item's size would fall below this.
	MinFreeBytes int64
	// MinFreePercent is the share of the root's size kept free as well; the larger of the two reserves counts.
	MinFreePercent int64
	// LibraryBytes is what the library holds on the root, as the capacity sweep last measured it.
	LibraryBytes int64
	// CapacityCheckedAt is nil until the capacity job has run once; a nil
	// or stale reading is the caller's signal to refresh before relying on
	// TotalBytes/FreeBytes/Writable for a placement decision.
	CapacityCheckedAt *int64
	// FSID identifies the filesystem this root lives on, for ADR-11's
	// reflink/hardlink tiebreak -- empty until the capacity job runs.
	FSID string
	// VolumeID is shared by roots whose free space is the same space, whatever their FSID; empty until the capacity job runs.
	VolumeID string
	// CapabilitiesJSON is deliberately not typed further here (section
	// 11.7): which filesystem capabilities matter is expected to grow.
	CapabilitiesJSON string
	// DrainState is ADR-51's own state machine (NONE/DRAINING/PAUSED/
	// DRAINED); DrainJobID is library.db's move_job id behind it, nil when
	// DrainState is NONE.
	DrainState string
	DrainJobID *int64
	// OfflineAuto is true when Solarr declared the root offline because it could not reach it; only such a
	// declaration is lifted again by a probe, never a person's (Invariant 87).
	OfflineAuto   bool
	OfflineReason string
	// SeenEntries is 1 when the root held any entry when last reached, else 0.
	SeenEntries int64
}

// Root folder drain states (root_folder.drain_state).
const (
	DrainStateNone     = "NONE"
	DrainStateDraining = "DRAINING"
	DrainStateDrained  = "DRAINED"
)

// CategoryRoot attaches a root folder to a category (§11.7).
type CategoryRoot struct {
	CategoryID   int64
	RootFolderID int64
	Order        int64
	Weight       int64
	// AcceptsNew drains a root without unmounting it.
	AcceptsNew bool
}

// APIKey is a non-interactive credential.
type APIKey struct {
	ID         int64
	UserID     int64
	Name       string
	CreatedAt  time.Time
	LastUsedAt time.Time
	// ExpiresAt is when the key stops working; zero is never.
	ExpiresAt time.Time
	// Revealable is true when a sealed copy is kept, so the key can be shown again.
	Revealable bool
	// DisabledAt is when the key was deactivated; zero is active.
	DisabledAt time.Time
	Purpose    KeyPurpose
	// CreatedBy is the administrator who made the key for this account; zero is the account itself.
	CreatedBy int64
}

// KeyPurpose limits what a key can reach.
type KeyPurpose string

// The purposes a key can have.
const (
	// KeyFull acts as its user everywhere.
	KeyFull KeyPurpose = "full"
	// KeyNode reaches the worker-node protocol only.
	KeyNode KeyPurpose = "node"
	// KeyFederation reaches the federation protocol only.
	KeyFederation KeyPurpose = "federation"
)

// Valid says whether p is a purpose a key can be made with.
func (p KeyPurpose) Valid() bool { return p == KeyFull || p == KeyNode || p == KeyFederation }

// KeyState is whether a key can be used.
type KeyState string

// The states of a key.
const (
	KeyActive   KeyState = "active"
	KeyDisabled KeyState = "disabled"
	KeyExpired  KeyState = "expired"
)

// State is what the key is at now; deactivated wins over expired, because reactivating it is what a person can do first.
func (k APIKey) State(now time.Time) KeyState {
	switch {
	case !k.DisabledAt.IsZero():
		return KeyDisabled
	case !k.ExpiresAt.IsZero() && !k.ExpiresAt.After(now):
		return KeyExpired
	}
	return KeyActive
}

// AdmitsAge says whether a work admitting age (-1 when unrated) may be in the library under its maximum rating.
func (c Category) AdmitsAge(age int64) bool {
	switch {
	case c.MaxAge == nil:
		return true
	case age < 0:
		return c.AllowUnrated
	default:
		return age <= *c.MaxAge
	}
}

// LibraryRule says a work belongs in a library when every condition holds (plan 10-libraries L5).
type LibraryRule struct {
	Conditions []RuleCondition `json:"conditions" yaml:"conditions"`
}

// RuleCondition is one fact a rule asks of a work: a genre (or one below it), its original language or a country it
// comes from (ISO codes), that AniList knows it, a whole word of its title or its artist's name, or that no
// metadata source knows it (AniList and unmatched use no Value).
type RuleCondition struct {
	Field RuleField `json:"field" yaml:"field"`
	Value string    `json:"value,omitempty" yaml:"value,omitempty"`
}

// RuleField names what a condition reads.
type RuleField string

// The facts a rule may ask.
const (
	RuleGenre     RuleField = "genre"
	RuleLanguage  RuleField = "language"
	RuleCountry   RuleField = "country"
	RuleAniList   RuleField = "anilist"
	RuleKeyword   RuleField = "keyword"
	RuleUnmatched RuleField = "unmatched"
)

// RuleFields are every field a condition may name.
var RuleFields = []RuleField{RuleGenre, RuleLanguage, RuleCountry, RuleAniList, RuleKeyword, RuleUnmatched}

// ReserveBytes is the free space the root keeps: the larger of the absolute reserve and its percentage of the size
// last measured. Every write path reads the reserve here.
func (r RootFolder) ReserveBytes() int64 {
	var total int64
	if r.TotalBytes != nil {
		total = *r.TotalBytes
	}
	return max(r.MinFreeBytes, total/100*r.MinFreePercent)
}

// Advisory is whether a release is marked explicit or clean; empty is neither or unknown.
type Advisory string

// The advisories an edition can carry.
const (
	AdvisoryExplicit Advisory = "explicit"
	AdvisoryClean    Advisory = "clean"
)
