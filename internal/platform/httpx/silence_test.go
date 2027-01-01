package httpx_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/makearr/Solarr/internal/platform/httpx"
)

func TestHeed_KeepsTheLongestSilenceOfASource(t *testing.T) {
	soon := time.Date(2030, 1, 1, 10, 0, 0, 0, time.UTC)
	ctx, silences := httpx.Listen(context.Background())
	if _, silent := silences.Longest(); silent {
		t.Fatal("silent before anything was asked")
	}
	httpx.Heed(ctx, errors.New("no such series"))
	httpx.Heed(ctx, &httpx.StatusError{Provider: "shop", Class: httpx.ClassTerminal})
	if _, silent := silences.Longest(); silent {
		t.Fatal("an answer counted as silence")
	}
	httpx.Heed(ctx, &httpx.OpenError{Provider: "catalogue", RetryAt: soon})
	httpx.Heed(ctx, &httpx.PausedError{Provider: "archive", Until: soon.Add(time.Hour)})
	httpx.Heed(ctx, &httpx.StatusError{Provider: "shop", Class: httpx.ClassRetryable})
	got, silent := silences.Longest()
	if want := (httpx.Silence{Source: "archive", Until: soon.Add(time.Hour)}); !silent || got != want {
		t.Fatalf("Longest = %+v %v, want %+v", got, silent, want)
	}
}
