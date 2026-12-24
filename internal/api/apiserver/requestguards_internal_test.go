package apiserver

import (
	"bufio"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/makearr/Solarr/internal/api/apiserver/gen"
)

// A caller that stops sending is cut off; one whose body arrived may be answered later than the limit.
func TestBoundBody_EndsAStalledBodyAndNotASlowHandler(t *testing.T) {
	const limit = 150 * time.Millisecond
	server := &Server{logger: slog.New(slog.DiscardHandler)}
	cancelled := make(chan bool, 1)
	served := httptest.NewServer(server.boundBody(limit)(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if _, err := io.ReadAll(r.Body); err != nil {
			w.WriteHeader(http.StatusRequestTimeout)
			return
		}
		select {
		case <-r.Context().Done():
			cancelled <- true
		case <-time.After(3 * limit):
			cancelled <- false
		}
		w.WriteHeader(http.StatusOK)
	})))
	defer served.Close()

	send := func(body string) int {
		connection, err := net.Dial("tcp", served.Listener.Addr().String())
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = connection.Close() }()
		_ = connection.SetDeadline(time.Now().Add(10 * time.Second))
		_, _ = io.WriteString(connection, "POST / HTTP/1.1\r\nHost: x\r\nContent-Length: 10\r\n\r\n"+body)
		answer, err := http.ReadResponse(bufio.NewReader(connection), nil)
		if err != nil {
			t.Fatalf("no answer to a body of %d of 10 bytes: %v", len(body), err)
		}
		_ = answer.Body.Close()
		return answer.StatusCode
	}
	if code := send("half"); code != http.StatusRequestTimeout {
		t.Errorf("a stalled body = %d, want it ended", code)
	}
	if code := send("0123456789"); code != http.StatusOK || <-cancelled {
		t.Errorf("a slow handler = %d, want 200 with its request still running", code)
	}
}

func TestRecoverPanic_LetsAnAbortedAnswerThroughAndLogsWhereTheRestCameFrom(t *testing.T) {
	var log strings.Builder
	server := &Server{logger: slog.New(slog.NewTextHandler(&log, nil))}
	serve := func(value any) (code int, passed any) {
		recorder := httptest.NewRecorder()
		defer func() { code, passed = recorder.Code, recover() }()
		server.recoverPanic(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { panic(value) })).ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/x", nil))
		return recorder.Code, nil
	}
	_, passed := serve(http.ErrAbortHandler)
	if err, _ := passed.(error); !errors.Is(err, http.ErrAbortHandler) || log.Len() != 0 {
		t.Errorf("an aborted answer: passed %v, logged %q", passed, log.String())
	}
	if code, passed := serve("broken"); code != http.StatusInternalServerError || passed != nil || !strings.Contains(log.String(), "requestguards_internal_test.go") {
		t.Errorf("a panic = %d, passed %v, logged %q", code, passed, log.String())
	}
}

// The figures of one indexer arrive apart from each other, with others in between.
func TestIndexerFigures_KeepsEveryFigureOfInterleavedIndexers(t *testing.T) {
	var figures []StatisticsFigure
	var want []gen.StatisticsIndexer
	for index, name := range []string{"A", "B", "C", "D", "E", "F"} {
		figures = append(figures, StatisticsFigure{Key: name + "|grabbed", Count: int64(100 - index)})
		want = append(want, gen.StatisticsIndexer{Name: name, Grabbed: int64(100 - index), Imported: int64(index + 1), Failed: 7})
	}
	for index, row := range want {
		figures = append(figures, StatisticsFigure{Key: row.Name + "|imported", Count: int64(index + 1)}, StatisticsFigure{Key: row.Name + "|failed", Count: 7})
	}
	if got := indexerFigures(figures); got == nil || !reflect.DeepEqual(*got, want) {
		t.Errorf("indexerFigures = %+v, want %+v", got, want)
	}
}

func TestGzipWriters_AreReusedWithoutMixingAnswers(t *testing.T) {
	server := &Server{logger: slog.New(slog.DiscardHandler)}
	for _, letter := range []string{"a", "b", "c"} {
		body := strings.Repeat(letter, 5000)
		served := httptest.NewServer(server.compress(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, body)
		})))
		answer, err := http.Get(served.URL)
		if err != nil {
			t.Fatal(err)
		}
		got, _ := io.ReadAll(answer.Body)
		_ = answer.Body.Close()
		served.Close()
		if string(got) != body || !answer.Uncompressed {
			t.Errorf("answer %q = %d bytes, compressed %v", letter, len(got), answer.Uncompressed)
		}
	}
}
