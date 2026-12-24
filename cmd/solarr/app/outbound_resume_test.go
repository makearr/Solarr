package app

import (
	"testing"

	"github.com/makearr/Solarr/internal/api/apiserver"
	"github.com/makearr/Solarr/internal/db/settings"
)

func TestResumeMetadataProvider_AsksAFailingOneAgain(t *testing.T) {
	running := newGoldenServer(t).process
	breaker, bucket := running.outbound().breaker, bucketOf(settings.SourceAcoustID)
	for range 5 {
		breaker.Observe(bucket, false)
	}
	if got := running.metadataProviderStatus(settings.SourceAcoustID); got.State != apiserver.ProviderFailing || len(got.Calls) != 24 {
		t.Fatalf("status = %+v", got)
	}
	running.resumeMetadataProvider(settings.SourceAcoustID)
	if err := breaker.Allow(bucket); err != nil {
		t.Errorf("after Resume = %v", err)
	}
	if got := running.metadataProviderStatus(settings.SourceAcoustID).Calls; got[23] != 1 {
		t.Errorf("calls = %v", got)
	}
}
