package transcoder

import "context"

// UpNext lists the files the dispatcher would start next, in its order, as if every lane had room: the same
// state and the same PickNext as a real dispatch, so the preview is what will run. Zero ids match everything.
func (s *Service) UpNext(ctx context.Context, categoryID int64, kind string, limit int) ([]Pick, error) {
	libraries, err := s.dispatchLibraries(ctx)
	if err != nil {
		return nil, err
	}
	roomForAll := map[Lane]int{}
	for _, lane := range LaneOrder {
		roomForAll[lane] = 1 << 20
	}
	state, err := s.dispatchState(ctx, libraries, roomForAll)
	if err != nil {
		return nil, err
	}
	var next []Pick
	for _, pick := range PickNext(state) {
		if (categoryID == 0 || pick.LibraryID == categoryID) && (kind == "" || pick.Kind == kind) {
			next = append(next, pick)
		}
	}
	if len(next) > limit {
		next = next[:limit]
	}
	return next, nil
}
