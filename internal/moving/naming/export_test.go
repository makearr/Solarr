package naming

// Render renders parsed segments for the external tests.
func Render(segments []Segment, ctx Context, opts Options) (string, []Warning) {
	var warnings []Warning
	return renderSegments(segments, ctx, opts, &warnings), warnings
}
