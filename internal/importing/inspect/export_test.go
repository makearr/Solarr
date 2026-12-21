package inspect

// Classify is classify for the external tests, without ebooks.
func Classify(relPath string, sizeBytes, floor int64) Class {
	return classify(relPath, sizeBytes, floor, false)
}
