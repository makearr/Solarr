package settings

import (
	"context"
	"encoding/json"
	"math"
	"strconv"

	"github.com/makearr/Solarr/internal/platform/config"

	"github.com/makearr/Solarr/internal/platform/clock"
)

// KeyImportTransferLadder is the ordered list of transfer methods import walks
// until one succeeds, tier normal: which of them placed a file is invisible on
// disk, so the order has to be stated rather than inferred (2026-09-18).
const KeyImportTransferLadder = "import.transfer_ladder"

// The transfer methods a ladder may name. These pair one-for-one with
// mover.PlaceMethod, which this package may not import (ADR-25 layering);
// music.Committer maps between them.
const (
	TransferReflink  = "reflink"
	TransferHardlink = "hardlink"
	TransferMove     = "move"
	TransferCopy     = "copy"
	TransferSymlink  = "symlink"
)

// DefaultImportTransferLadder is the order the user gave on 2026-09-18, symlink dropped 2026-09-30 (ADR-11).
// Mirrors mover.DefaultLadder, which this package may not import.
var DefaultImportTransferLadder = []string{TransferReflink, TransferHardlink, TransferMove, TransferCopy}

// ValidTransferMethod reports whether name is one of the five known methods.
func ValidTransferMethod(name string) bool {
	switch name {
	case TransferReflink, TransferHardlink, TransferMove, TransferCopy, TransferSymlink:
		return true
	default:
		return false
	}
}

// ImportTransferLadder reads the configured order, falling back to the shipped
// default when nothing is stored -- an absent row means "use the default
// ladder", never "place nothing".
func (s *Snapshot) ImportTransferLadder() []string {
	ladder := s.policyStringList(KeyImportTransferLadder)
	if len(ladder) == 0 {
		return DefaultImportTransferLadder
	}
	return ladder
}

// SetImportTransferLadder writes the order (ADR-44: validated on write, since
// an unknown or empty ladder would fail every future import at placement time).
func (c *Cache) SetImportTransferLadder(ctx context.Context, cl clock.Clock, ladder []string) error {
	if problems := validateImportTransferLadder(ladder); len(problems) > 0 {
		return problems
	}
	encoded, err := json.Marshal(ladder)
	if err != nil {
		return err
	}
	return c.setPolicy(ctx, cl, KeyImportTransferLadder, string(encoded))
}

// KeyImportAutoCommitConfidence is ADR-48's single commit-line knob, tier normal:
// the confidence a unit's IDENTIFY result must clear to import automatically
// rather than wait in the manual identification queue (F29).
const KeyImportAutoCommitConfidence = "import.auto_commit_confidence"

// DefaultImportAutoCommitConfidence is ADR-48's own default, named "Confident" in
// its table of five levels.
const DefaultImportAutoCommitConfidence = 0.90

// ImportAutoCommitConfidence reads the configured commit line, or
// DefaultImportAutoCommitConfidence when nothing has been stored yet -- an absent
// policy row means "use the shipped default", not "reject everything".
func (s *Snapshot) ImportAutoCommitConfidence() float64 {
	value, found := s.policy[KeyImportAutoCommitConfidence]
	if !found {
		return DefaultImportAutoCommitConfidence
	}
	parsed, err := strconv.ParseFloat(value, 64)
	if err != nil || math.IsNaN(parsed) || math.IsInf(parsed, 0) || parsed < 0 || parsed > 1 {
		return DefaultImportAutoCommitConfidence
	}
	return parsed
}

// SetImportAutoCommitConfidence writes the commit line (ADR-44: validated on
// write, since a bad value here silently changes whether the software acts or
// asks on every future import).
func (c *Cache) SetImportAutoCommitConfidence(ctx context.Context, cl clock.Clock, confidence float64) error {
	if problems := validateImportAutoCommitConfidence(confidence); len(problems) > 0 {
		return problems
	}
	return c.setPolicy(ctx, cl, KeyImportAutoCommitConfidence, strconv.FormatFloat(confidence, 'f', -1, 64))
}

// KeyImportRenameOnImport is Lidarr's own "rename tracks" switch at the
// import boundary, tier normal: on, an imported file is named by the
// category's template; off, it keeps the name it arrived with.
const KeyImportRenameOnImport = "import.rename_on_import"

// DefaultImportRenameOnImport is on, the shape every shipped naming template
// assumes (2026-09-19).
const DefaultImportRenameOnImport = true

// ImportRenameOnImport reads the switch, defaulting to on when nothing is
// stored -- an absent row means "name it by the template", never "keep
// whatever the indexer called it".
func (s *Snapshot) ImportRenameOnImport() bool {
	return s.policyBool(KeyImportRenameOnImport, DefaultImportRenameOnImport)
}

// KeyImportAddUnknown is whether an automatic import adds an item no library tracks yet, tier normal.
const KeyImportAddUnknown = "import.add_unknown"

// ImportAddUnknown reads the switch, on when nothing is stored.
func (s *Snapshot) ImportAddUnknown() bool { return s.policyBool(KeyImportAddUnknown, true) }

// UpdateImportSettings validates and writes the supplied import policy values
// in one transaction. A nil value leaves that setting untouched.
func (c *Cache) UpdateImportSettings(ctx context.Context, cl clock.Clock, confidence *float64, ladder *[]string, rename, addUnknown *bool, maxArchiveBytes, historyKeepDays *int64) error {
	var problems config.Problems
	values := map[string]string{}
	if confidence != nil {
		problems = append(problems, validateImportAutoCommitConfidence(*confidence)...)
		values[KeyImportAutoCommitConfidence] = strconv.FormatFloat(*confidence, 'f', -1, 64)
	}
	if ladder != nil {
		problems = append(problems, validateImportTransferLadder(*ladder)...)
		encoded, err := json.Marshal(*ladder)
		if err != nil {
			return err
		}
		values[KeyImportTransferLadder] = string(encoded)
	}
	if rename != nil {
		values[KeyImportRenameOnImport] = boolPolicy(*rename)
	}
	if addUnknown != nil {
		values[KeyImportAddUnknown] = boolPolicy(*addUnknown)
	}
	if maxArchiveBytes != nil {
		problems = append(problems, validateImportMaxArchiveBytes(*maxArchiveBytes)...)
		values[KeyImportMaxArchiveBytes] = strconv.FormatInt(*maxArchiveBytes, 10)
	}
	if historyKeepDays != nil {
		problems = append(problems, validateImportHistoryKeepDays(*historyKeepDays)...)
		values[KeyImportHistoryKeepDays] = strconv.FormatInt(*historyKeepDays, 10)
	}
	if len(problems) > 0 {
		return problems
	}
	if len(values) == 0 {
		return nil
	}
	return c.setPolicies(ctx, cl, values)
}

// KeyImportHistoryKeepDays is how long finished imports, downloads and move jobs are kept before the daily clean-up.
const KeyImportHistoryKeepDays = "import.history_keep_days"

// The bounds of the history setting and its default, in days.
const (
	DefaultImportHistoryKeepDays int64 = 30
	MinImportHistoryKeepDays     int64 = 7
	MaxImportHistoryKeepDays     int64 = 3650
)

// ImportHistoryKeepDays reads how many days finished import history is kept, 30 when nothing is stored.
func (s *Snapshot) ImportHistoryKeepDays() int64 {
	days := s.policyInt(KeyImportHistoryKeepDays, DefaultImportHistoryKeepDays)
	if days < MinImportHistoryKeepDays || days > MaxImportHistoryKeepDays {
		return DefaultImportHistoryKeepDays
	}
	return days
}

func validateImportHistoryKeepDays(days int64) config.Problems {
	if days < MinImportHistoryKeepDays || days > MaxImportHistoryKeepDays {
		return config.Problems{{
			Path: "history_keep_days", Value: strconv.FormatInt(days, 10), Expectation: "between 7 and 3650 days",
		}}
	}
	return nil
}

// KeyImportMaxArchiveBytes is the largest archive an import unpacks: what a release unpacks to may not pass it.
const KeyImportMaxArchiveBytes = "import.max_archive_bytes"

// The bounds of the largest-archive setting and its default.
const (
	DefaultImportMaxArchiveBytes int64 = 20 << 30
	MinImportMaxArchiveBytes     int64 = 1 << 30
	MaxImportMaxArchiveBytes     int64 = 2 << 40
)

// ImportMaxArchiveBytes reads the largest archive an import unpacks, 20 GiB when nothing is stored.
func (s *Snapshot) ImportMaxArchiveBytes() int64 {
	return s.policyInt(KeyImportMaxArchiveBytes, DefaultImportMaxArchiveBytes)
}

func validateImportMaxArchiveBytes(bytes int64) config.Problems {
	if bytes < MinImportMaxArchiveBytes || bytes > MaxImportMaxArchiveBytes {
		return config.Problems{{
			Path: "max_archive_bytes", Value: strconv.FormatInt(bytes, 10), Expectation: "between 1 GiB and 2 TiB",
		}}
	}
	return nil
}
