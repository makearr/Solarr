package namelist

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"slices"
	"strings"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/db/settings"
	"github.com/makearr/Solarr/internal/identify/blockrules"
	"github.com/makearr/Solarr/internal/identify/listfile"
)

// own is the list of entries typed here for a purpose.
func (s Service) own(ctx context.Context, purpose string) (settings.NameList, error) {
	lists, err := s.Lists.NameLists(ctx)
	if err != nil {
		return settings.NameList{}, fmt.Errorf("namelist: own list: %w", err)
	}
	for _, list := range lists {
		if list.Purpose == purpose && list.Kind == settings.NameListOwn {
			return list, nil
		}
	}
	return settings.NameList{}, fmt.Errorf("namelist: own %s list: %w", purpose, settings.ErrNotFound)
}

// counted records how many entries the own list holds now.
func (s Service) counted(ctx context.Context, list settings.NameList, count int64) error {
	list.Entries, list.LoadedAt, list.CheckedAt = count, s.Clock.Now().Unix(), s.Clock.Now().Unix()
	return s.Lists.SetNameListState(ctx, list)
}

func (s Service) countBlocks(ctx context.Context, list settings.NameList) error {
	stored, err := s.Lists.BlockEntries(ctx)
	if err != nil {
		return err
	}
	count := int64(0)
	for _, entry := range stored {
		if entry.ListID == list.ID {
			count++
		}
	}
	return s.counted(ctx, list, count)
}

func (s Service) countAliases(ctx context.Context, list settings.NameList) error {
	count, err := s.Names.Count(ctx, list.ID)
	if err != nil {
		return err
	}
	return s.counted(ctx, list, count)
}

// SaveBlock adds (id 0) or changes an entry typed here.
func (s Service) SaveBlock(ctx context.Context, id int64, entry listfile.Block) error {
	list, err := s.own(ctx, settings.PurposeBlock)
	if err != nil {
		return err
	}
	if _, err := s.Lists.SaveBlockEntry(ctx, list.ID, id, entry); err != nil {
		return err
	}
	return s.countBlocks(ctx, list)
}

// DeleteBlock removes an entry typed here.
func (s Service) DeleteBlock(ctx context.Context, id int64) error {
	list, err := s.own(ctx, settings.PurposeBlock)
	if err != nil {
		return err
	}
	if err := s.Lists.DeleteBlockEntry(ctx, list.ID, id); err != nil {
		return err
	}
	return s.countBlocks(ctx, list)
}

// SaveAlias adds (id 0) or changes a name typed here; one that cannot be kept answers the code of why.
func (s Service) SaveAlias(ctx context.Context, id int64, entry listfile.Entry) (string, error) {
	if code := listfile.Check(&entry); code != "" {
		return code, nil
	}
	list, err := s.own(ctx, settings.PurposeAlias)
	if err != nil {
		return "", err
	}
	if err := s.Names.SaveOwn(ctx, list.ID, id, listAlias(entry)); err != nil {
		return "", err
	}
	return "", s.countAliases(ctx, list)
}

// DeleteAlias removes a name typed here.
func (s Service) DeleteAlias(ctx context.Context, id int64) error {
	list, err := s.own(ctx, settings.PurposeAlias)
	if err != nil {
		return err
	}
	if err := s.Names.DeleteOwn(ctx, list.ID, id); err != nil {
		return err
	}
	return s.countAliases(ctx, list)
}

// Import adds a pasted list to the entries typed here.
func (s Service) Import(ctx context.Context, purpose, format string, text []byte) (Outcome, error) {
	var aliases []listfile.Entry
	var blocks []listfile.Block
	report, err := parse(purpose, format, text, func(e listfile.Entry) { aliases = append(aliases, e) },
		func(b listfile.Block) { blocks = append(blocks, b) })
	if err != nil {
		return Outcome{Report: report, Failure: failureOf(err)}, nil
	}
	if purpose == settings.PurposeBlock {
		return Outcome{Report: report}, s.AddOwnBlocks(ctx, blocks)
	}
	return Outcome{Report: report}, s.AddOwnAliases(ctx, aliases)
}

// AddOwnBlocks adds checked entries to the ones typed here, changing those that are there already.
func (s Service) AddOwnBlocks(ctx context.Context, blocks []listfile.Block) error {
	list, err := s.own(ctx, settings.PurposeBlock)
	if err != nil {
		return err
	}
	if err := s.Lists.AddBlockEntries(ctx, list.ID, blocks); err != nil {
		return err
	}
	return s.countBlocks(ctx, list)
}

// AddOwnAliases adds checked names to the ones typed here.
func (s Service) AddOwnAliases(ctx context.Context, entries []listfile.Entry) error {
	list, err := s.own(ctx, settings.PurposeAlias)
	if err != nil {
		return err
	}
	aliases := make([]library.ListAlias, len(entries))
	for i, entry := range entries {
		aliases[i] = listAlias(entry)
	}
	if err := s.Names.SaveOwn(ctx, list.ID, 0, aliases...); err != nil {
		return err
	}
	return s.countAliases(ctx, list)
}

// OwnBlocks are the block entries typed here.
func (s Service) OwnBlocks(ctx context.Context) ([]listfile.Block, error) {
	stored, err := s.Lists.BlockEntries(ctx)
	if err != nil {
		return nil, fmt.Errorf("namelist: own block entries: %w", err)
	}
	var out []listfile.Block
	for _, entry := range stored {
		if entry.ListKind == settings.NameListOwn {
			out = append(out, entry.Block)
		}
	}
	return out, nil
}

// OwnAliases hands on the names typed here, one at a time.
func (s Service) OwnAliases(ctx context.Context, each func(listfile.Entry) error) error {
	list, err := s.own(ctx, settings.PurposeAlias)
	if err != nil {
		return err
	}
	after, afterID := "", int64(0)
	for {
		page, err := s.Names.Merged(ctx, "", after, afterID, exportPage)
		if err != nil {
			return fmt.Errorf("namelist: own names: %w", err)
		}
		for _, merged := range page {
			if slices.Contains(merged.ListIDs, list.ID) {
				if err := each(fileEntry(merged.ListAlias)); err != nil {
					return err
				}
			}
		}
		if len(page) < exportPage {
			return nil
		}
		after, afterID = page[len(page)-1].Key, page[len(page)-1].FirstID
	}
}

// Export writes the entries typed here as a list file; for aliases the library's own names come with them.
func (s Service) Export(ctx context.Context, out io.Writer, purpose, format string) error {
	if purpose == settings.PurposeBlock {
		return s.exportBlocks(ctx, out, format)
	}
	writer, err := listfile.NewWriter(out, format)
	if err != nil {
		return fmt.Errorf("namelist: export: %w", err)
	}
	if err := s.Names.Own(ctx, func(a library.ListAlias) error { return writer.Write(fileEntry(a)) }); err != nil {
		return fmt.Errorf("namelist: export: %w", err)
	}
	if err := s.OwnAliases(ctx, writer.Write); err != nil {
		return fmt.Errorf("namelist: export: %w", err)
	}
	return writer.Close()
}

const exportPage = 500

func (s Service) exportBlocks(ctx context.Context, out io.Writer, format string) error {
	own, err := s.OwnBlocks(ctx)
	if err != nil {
		return fmt.Errorf("namelist: export: %w", err)
	}
	writer, err := listfile.NewBlockWriter(out, format)
	if err != nil {
		return fmt.Errorf("namelist: export: %w", err)
	}
	for _, entry := range own {
		if err := writer.Write(entry); err != nil {
			return fmt.Errorf("namelist: export: %w", err)
		}
	}
	return writer.Close()
}

// MergedBlock is one blocked name with every media type it is listed for and every list that brings it.
type MergedBlock struct {
	// Block is the entry as the first list has it; its Type is the first of Types.
	listfile.Block
	// Types are the media types, "" for every one.
	Types []string
	Lists []string
	// OwnIDs are the entries typed here, none when only other lists bring it; Off says an allowing entry switches it off.
	OwnIDs []int64
	Off    bool
}

// MergedBlocks is every list that is on as one: an entry several bring counts once, the first of them speaking
// (typed here, then added, then shipped), and so does one listed alike for several media types. Typed entries come
// first; search is a part of the value, its name, note or category.
func (s Service) MergedBlocks(ctx context.Context, search string) ([]MergedBlock, error) {
	stored, err := s.Lists.BlockEntries(ctx)
	if err != nil {
		return nil, fmt.Errorf("namelist: block entries: %w", err)
	}
	key := func(b listfile.Block) string {
		return b.Type + "\x00" + b.Match + "\x00" + blockrules.Key(b.Match, b.Value)
	}
	allowed := map[string]bool{}
	for _, entry := range stored {
		if entry.Allow {
			allowed[key(entry.Block)] = true
		}
	}
	var typed []MergedBlock
	at := map[string]int{}
	for _, entry := range stored {
		index, found := at[key(entry.Block)]
		if !found {
			index = len(typed)
			at[key(entry.Block)] = index
			anyType := entry.Block
			anyType.Type = ""
			typed = append(typed, MergedBlock{Block: entry.Block, Types: []string{entry.Type}, Off: !entry.Allow && (allowed[key(entry.Block)] || allowed[key(anyType)])})
		}
		if !slices.Contains(typed[index].Lists, entry.ListName) {
			typed[index].Lists = append(typed[index].Lists, entry.ListName)
		}
		if entry.ListKind == settings.NameListOwn {
			typed[index].OwnIDs = append(typed[index].OwnIDs, entry.ID)
		}
	}
	// Alike in all but the media type, and in the same state, makes one row.
	var out []MergedBlock
	rows := map[string]int{}
	for _, one := range typed {
		alike := fmt.Sprintf("%s\x00%s\x00%s\x00%t\x00%t\x00%t\x00%s", one.Match, blockrules.Key(one.Match, one.Value), one.Category,
			one.Allow, one.Off, len(one.OwnIDs) > 0, strings.Join(one.Lists, "\x00"))
		index, found := rows[alike]
		if !found {
			rows[alike] = len(out)
			out = append(out, one)
			continue
		}
		out[index].Types = append(out[index].Types, one.Types...)
		out[index].OwnIDs = append(out[index].OwnIDs, one.OwnIDs...)
	}
	search = strings.ToLower(strings.TrimSpace(search))
	out = slices.DeleteFunc(out, func(m MergedBlock) bool {
		return !strings.Contains(strings.ToLower(m.Value+"\x00"+m.Name+"\x00"+m.Note+"\x00"+m.Category), search)
	})
	slices.SortStableFunc(out, func(a, b MergedBlock) int {
		if own := min(len(b.OwnIDs), 1) - min(len(a.OwnIDs), 1); own != 0 {
			return own
		}
		if order := slices.Index(listfile.Categories, a.Category) - slices.Index(listfile.Categories, b.Category); order != 0 {
			return order
		}
		return bytes.Compare([]byte(strings.ToLower(a.Value)), []byte(strings.ToLower(b.Value)))
	})
	return out, nil
}
