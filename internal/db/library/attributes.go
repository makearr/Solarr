package library

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"

	"github.com/makearr/Solarr/internal/db/store"
	"github.com/makearr/Solarr/internal/db/store/gen/librarydb"
)

// AttributeClaim mirrors media_attributes' columns (ADR-39), claims and facts alike; unset fields stay zero and Intern stores NULL, not a false "known and empty".
type AttributeClaim struct {
	Resolution, Source, VideoCodec, HDR string
	AudioCodec, AudioChannels           string
	BitDepth                            int
	Languages, Subtitles, EditionTokens []string
	ReleaseGroup                        string
	ProperRepack                        bool
	FrameRate                           float64
	ScanType, Container                 string
	Lossless                            bool
	SampleRate                          int
	ImageFormat                         string
	ColourDepth, PageCount              int
	BitrateKbps                         int
	BitrateMode, VBRPreset              string
	LyricsLanguages                     []string
	// CRF is the constant rate factor the encoder's settings state; 0 when the file states none.
	CRF float64
	// ChapterCount is how many chapter marks the file carries; nil when never probed for them, which is every claim but a probed file's.
	ChapterCount *int
}

// Hash is media_attributes.attr_hash, a digest of every field in fixed order so identical sets intern to one row (section 5.2); the field order must never change once rows exist.
func (c AttributeClaim) Hash() string {
	sum := sha256.New()
	fields := []string{
		c.Resolution, c.Source, c.VideoCodec, c.HDR, c.AudioCodec, c.AudioChannels,
		strconv.Itoa(c.BitDepth), strings.Join(c.Languages, ","), strings.Join(c.Subtitles, ","),
		strings.Join(c.EditionTokens, ","), c.ReleaseGroup, strconv.FormatBool(c.ProperRepack),
		strconv.FormatFloat(c.FrameRate, 'f', -1, 64), c.ScanType, c.Container,
		strconv.FormatBool(c.Lossless), strconv.Itoa(c.SampleRate), c.ImageFormat,
		strconv.Itoa(c.ColourDepth), strconv.Itoa(c.PageCount), strconv.Itoa(c.BitrateKbps),
		c.BitrateMode, c.VBRPreset,
	}
	// Appended only when set, so every hash interned before the field existed still matches.
	if len(c.LyricsLanguages) > 0 {
		fields = append(fields, strings.Join(c.LyricsLanguages, ","))
	}
	if c.CRF > 0 {
		fields = append(fields, "crf="+strconv.FormatFloat(c.CRF, 'f', -1, 64))
	}
	if c.ChapterCount != nil {
		fields = append(fields, "chapters="+strconv.Itoa(*c.ChapterCount))
	}
	for _, field := range fields {
		sum.Write([]byte(field))
		sum.Write([]byte{0})
	}
	return hex.EncodeToString(sum.Sum(nil))
}

// Attributes interns media_attributes rows for both halves of ADR-39.
type Attributes struct{ store *store.Store }

// NewAttributes builds it over an open library store.
func NewAttributes(opened *store.Store) Attributes { return Attributes{store: opened} }

// Intern finds or creates the media_attributes row for claim, returning its
// id. This must be the only path that ever writes one, or two equivalent
// claims could land in different rows and defeat interning.
func (a Attributes) Intern(ctx context.Context, claim AttributeClaim) (int64, error) {
	var id int64
	err := a.store.Write(ctx, store.PrioBulk, func(ctx context.Context, tx *sql.Tx) error {
		row, err := librarydb.New(tx).InternAttributes(ctx, internParams(claim))
		if err != nil {
			return err
		}
		id = row.ID
		return nil
	})
	if err != nil {
		return 0, fmt.Errorf("library: intern attributes: %w", err)
	}
	return id, nil
}

func internParams(c AttributeClaim) librarydb.InternAttributesParams {
	return librarydb.InternAttributesParams{
		AttrHash: c.Hash(), Resolution: nullString(c.Resolution), Source: nullString(c.Source),
		VideoCodec: nullString(c.VideoCodec), Hdr: nullString(c.HDR),
		AudioCodec: nullString(c.AudioCodec), AudioChannels: nullString(c.AudioChannels),
		BitDepth:  sql.NullInt64{Int64: int64(c.BitDepth), Valid: c.BitDepth > 0},
		Languages: jsonArray(c.Languages), Subtitles: jsonArray(c.Subtitles),
		EditionTokens: jsonArray(c.EditionTokens), ReleaseGroup: nullString(c.ReleaseGroup),
		ProperRepack: boolToInt(c.ProperRepack),
		FrameRate:    sql.NullFloat64{Float64: c.FrameRate, Valid: c.FrameRate > 0},
		ScanType:     nullString(c.ScanType), Container: nullString(c.Container),
		Lossless:    sql.NullInt64{Int64: boolToInt(c.Lossless), Valid: c.AudioCodec != ""},
		SampleRate:  sql.NullInt64{Int64: int64(c.SampleRate), Valid: c.SampleRate > 0},
		ImageFormat: nullString(c.ImageFormat),
		ColourDepth: sql.NullInt64{Int64: int64(c.ColourDepth), Valid: c.ColourDepth > 0},
		PageCount:   sql.NullInt64{Int64: int64(c.PageCount), Valid: c.PageCount > 0},
		BitrateKbps: sql.NullInt64{Int64: int64(c.BitrateKbps), Valid: c.BitrateKbps > 0},
		BitrateMode: nullString(c.BitrateMode), VbrPreset: nullString(c.VBRPreset),
		LyricsLanguages: jsonArray(c.LyricsLanguages),
		Crf:             sql.NullFloat64{Float64: c.CRF, Valid: c.CRF > 0},
		ChapterCount:    chapterCountColumn(c.ChapterCount),
	}
}

// attributeClaimFromRow reverses internParams so a looked-up row feeds CompareAttributes like the interned value.
func attributeClaimFromRow(row librarydb.MediaAttribute) AttributeClaim {
	return AttributeClaim{
		Resolution: row.Resolution.String, Source: row.Source.String,
		VideoCodec: row.VideoCodec.String, HDR: row.Hdr.String,
		AudioCodec: row.AudioCodec.String, AudioChannels: row.AudioChannels.String,
		BitDepth: int(row.BitDepth.Int64), Languages: jsonStrings(row.Languages),
		Subtitles: jsonStrings(row.Subtitles), EditionTokens: jsonStrings(row.EditionTokens),
		ReleaseGroup: row.ReleaseGroup.String, ProperRepack: row.ProperRepack != 0,
		FrameRate: row.FrameRate.Float64, ScanType: row.ScanType.String,
		Container: row.Container.String, Lossless: row.Lossless.Int64 != 0,
		SampleRate: int(row.SampleRate.Int64), ImageFormat: row.ImageFormat.String,
		ColourDepth: int(row.ColourDepth.Int64), PageCount: int(row.PageCount.Int64),
		BitrateKbps: int(row.BitrateKbps.Int64), BitrateMode: row.BitrateMode.String,
		VBRPreset: row.VbrPreset.String, LyricsLanguages: jsonStrings(row.LyricsLanguages),
		CRF: row.Crf.Float64, ChapterCount: chapterCountOf(row.ChapterCount),
	}
}

func chapterCountColumn(count *int) sql.NullInt64 {
	if count == nil {
		return sql.NullInt64{}
	}
	return sql.NullInt64{Int64: int64(*count), Valid: true}
}

func chapterCountOf(column sql.NullInt64) *int {
	if !column.Valid {
		return nil
	}
	count := int(column.Int64)
	return &count
}

func jsonStrings(column sql.NullString) []string {
	if !column.Valid || column.String == "" {
		return nil
	}
	var values []string
	if err := json.Unmarshal([]byte(column.String), &values); err != nil {
		return nil
	}
	return values
}

// jsonArray encodes a string slice the way media_attributes' JSON-array columns
// expect it, NULL for an empty slice rather than the literal string "[]" --
// GetAttributes' own callers already treat an empty column as "none stated".
func jsonArray(values []string) sql.NullString {
	if len(values) == 0 {
		return sql.NullString{}
	}
	encoded, err := json.Marshal(values)
	if err != nil {
		return sql.NullString{}
	}
	return sql.NullString{String: string(encoded), Valid: true}
}
