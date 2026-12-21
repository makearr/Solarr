package archive

// MissingVolumes reports the volume numbers from 1 to the highest present that are absent.
func (m MultipartSet) MissingVolumes() []int {
	highest := 0
	for n := range m.Present {
		highest = max(highest, n)
	}
	var missing []int
	for n := 1; n <= highest; n++ {
		if !m.Present[n] {
			missing = append(missing, n)
		}
	}
	return missing
}
