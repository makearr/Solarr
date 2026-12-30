package apiserver

import (
	"net/http"

	"github.com/makearr/Solarr/internal/api/apiserver/gen"
	"github.com/makearr/Solarr/internal/platform/procstat"
)

// GetSystemUsage answers the recent process figures of this instance and its nodes. Administrator only.
func (s *Server) GetSystemUsage(w http.ResponseWriter, r *http.Request) {
	if !s.requireAdministrator(w, r) {
		return
	}
	out := []gen.MachineUsage{{Points: s.usagePoints(0)}}
	for _, node := range s.auth.Settings.Snapshot().Nodes() {
		if node.Builtin {
			continue
		}
		out = append(out, gen.MachineUsage{NodeId: node.ID, Name: node.Name, Points: s.usagePoints(node.ID)})
	}
	writeJSON(w, s.logger, http.StatusOK, out)
}

func (s *Server) usagePoints(machine int64) []gen.ProcessUsage {
	points := []gen.ProcessUsage{}
	if s.usage == nil {
		return points
	}
	for _, point := range s.usage.Points(machine, s.wall.Now()) {
		points = append(points, gen.ProcessUsage{
			At: point.At, CpuPercent: point.CPUPercent, ResidentBytes: point.ResidentBytes,
			DiskReadBytesPerSec: point.DiskReadBytesPerSec, DiskWriteBytesPerSec: point.DiskWriteBytesPerSec,
		})
	}
	return points
}

// keepNodeUsage files what a polling node said about itself, on this instance's clock as the node's may differ.
func (s *Server) keepNodeUsage(node int64, usage *gen.ProcessUsage) {
	if s.usage == nil || usage == nil {
		return
	}
	s.usage.Add(node, procstat.Point{
		At: s.wall.Now(), CPUPercent: usage.CpuPercent, ResidentBytes: usage.ResidentBytes,
		DiskReadBytesPerSec: usage.DiskReadBytesPerSec, DiskWriteBytesPerSec: usage.DiskWriteBytesPerSec,
	})
}
