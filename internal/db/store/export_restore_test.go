package store

import "github.com/makearr/Solarr/internal/platform/fsx"

// FileSum is the checksum a restore compares.
func FileSum(fsys fsx.FS, path string) string {
	sum, err := fileSum(fsys, path)
	if err != nil {
		return err.Error()
	}
	return sum
}
