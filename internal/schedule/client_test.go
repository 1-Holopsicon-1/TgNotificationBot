package schedule

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

const testPayload = `{"status":"ok","grid":{},"group":{"title":"241-337"},"isSession":true}`

func newTestClient(srv *httptest.Server) *Client {
	cli := NewClient()
	cli.BaseURL = srv.URL
	cli.HTTP = srv.Client()
	cli.Backoff = []time.Duration{time.Millisecond, 2 * time.Millisecond}
	return cli
}

func checkDmamiRequest(t *testing.T, r *http.Request, wantGroup string) string {
	t.Helper()
	if r.Method != http.MethodGet {
		t.Errorf("method = %q, want GET", r.Method)
	}
	if r.URL.Path != "/site/group" {
		t.Errorf("path = %q, want /site/group", r.URL.Path)
	}
	if got := r.Header.Get("Referer"); got != "https://rasp.dmami.ru/" {
		t.Errorf("Referer = %q, want %q", got, "https://rasp.dmami.ru/")
	}
	ua := r.Header.Get("User-Agent")
	if ua == "" || !strings.Contains(ua, "Mozilla") {
		t.Errorf("User-Agent = %q, want non-empty browser-like value containing Mozilla", ua)
	}
	if got := r.URL.Query().Get("group"); got != wantGroup {
		t.Errorf("group = %q, want %q", got, wantGroup)
	}
	sess := r.URL.Query().Get("session")
	if sess != "0" && sess != "1" {
		t.Errorf("session = %q, want 0 or 1", sess)
	}
	return sess
}

func writePayload(w http.ResponseWriter) {
	w.Header().Set("Content-Type", "application/json")
	_, _ = io.WriteString(w, testPayload)
}

func TestNewClientDefaults(t *testing.T) {
	cli := NewClient()
	if cli == nil {
		t.Fatal("NewClient() = nil")
	}
	if cli.BaseURL != "https://rasp.dmami.ru" {
		t.Errorf("BaseURL = %q, want %q", cli.BaseURL, "https://rasp.dmami.ru")
	}
	if cli.HTTP == nil {
		t.Fatal("HTTP = nil, want client with 10s timeout")
	}
	if cli.HTTP.Timeout != 10*time.Second {
		t.Errorf("HTTP.Timeout = %v, want 10s", cli.HTTP.Timeout)
	}
	wantBackoff := []time.Duration{time.Second, 2 * time.Second}
	if !slices.Equal(cli.Backoff, wantBackoff) {
		t.Errorf("Backoff = %v, want %v", cli.Backoff, wantBackoff)
	}
}

func TestFetchSuccess(t *testing.T) {
	var mu sync.Mutex
	var sessions []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sess := checkDmamiRequest(t, r, "241-337")
		mu.Lock()
		sessions = append(sessions, sess)
		mu.Unlock()
		writePayload(w)
	}))
	defer srv.Close()
	cli := newTestClient(srv)

	semRaw, sesRaw, err := cli.Fetch(context.Background(), "241-337")
	if err != nil {
		t.Fatalf("Fetch() error = %v, want nil", err)
	}
	if string(semRaw) != testPayload {
		t.Errorf("semRaw = %q, want payload %q", semRaw, testPayload)
	}
	if string(sesRaw) != testPayload {
		t.Errorf("sesRaw = %q, want payload %q", sesRaw, testPayload)
	}
	sched, err := Parse("241-337", semRaw, sesRaw)
	if err != nil {
		t.Fatalf("Parse() error = %v, want nil", err)
	}
	if got := sched.Sem.Group.Title; got != "241-337" {
		t.Errorf("Sem.Group.Title = %q, want %q", got, "241-337")
	}
	if got := sched.Ses.Group.Title; got != "241-337" {
		t.Errorf("Ses.Group.Title = %q, want %q", got, "241-337")
	}

	mu.Lock()
	defer mu.Unlock()
	if len(sessions) != 2 {
		t.Fatalf("requests = %v, want exactly 2 (session=0, session=1)", sessions)
	}
	if sessions[0] != "0" || sessions[1] != "1" {
		t.Errorf("sessions = %v, want [0 1]", sessions)
	}
}

func TestFetchRetriesSession0On500(t *testing.T) {
	var mu sync.Mutex
	counts := map[string]int{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sess := checkDmamiRequest(t, r, "241-337")
		mu.Lock()
		counts[sess]++
		n := counts[sess]
		mu.Unlock()
		if sess == "0" && n <= 2 {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		writePayload(w)
	}))
	defer srv.Close()
	cli := newTestClient(srv)

	semRaw, sesRaw, err := cli.Fetch(context.Background(), "241-337")
	if err != nil {
		t.Fatalf("Fetch() error = %v, want nil after two 500s then 200", err)
	}
	if _, err := Parse("241-337", semRaw, sesRaw); err != nil {
		t.Fatalf("Parse() error = %v, want nil", err)
	}

	mu.Lock()
	defer mu.Unlock()
	if counts["0"] != 3 {
		t.Errorf("session=0 requests = %d, want 3 (two failed + one success)", counts["0"])
	}
	if counts["1"] != 1 {
		t.Errorf("session=1 requests = %d, want 1", counts["1"])
	}
}

func TestFetchRetriesOn4xx(t *testing.T) {
	var mu sync.Mutex
	counts := map[string]int{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sess := checkDmamiRequest(t, r, "241-337")
		mu.Lock()
		counts[sess]++
		n := counts[sess]
		mu.Unlock()
		if sess == "0" && n == 1 {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		writePayload(w)
	}))
	defer srv.Close()
	cli := newTestClient(srv)

	semRaw, sesRaw, err := cli.Fetch(context.Background(), "241-337")
	if err != nil {
		t.Fatalf("Fetch() error = %v, want nil after 404 then 200", err)
	}
	if _, err := Parse("241-337", semRaw, sesRaw); err != nil {
		t.Fatalf("Parse() error = %v, want nil", err)
	}

	mu.Lock()
	defer mu.Unlock()
	if counts["0"] != 2 {
		t.Errorf("session=0 requests = %d, want 2 (404 retried)", counts["0"])
	}
	if counts["1"] != 1 {
		t.Errorf("session=1 requests = %d, want 1", counts["1"])
	}
}

func TestFetchRetriesOnNetworkError(t *testing.T) {
	var mu sync.Mutex
	counts := map[string]int{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sess := checkDmamiRequest(t, r, "241-337")
		mu.Lock()
		counts[sess]++
		n := counts[sess]
		mu.Unlock()
		if sess == "0" && n <= 2 {
			hj, ok := w.(http.Hijacker)
			if !ok {
				t.Error("ResponseWriter does not support hijacking")
				return
			}
			conn, _, err := hj.Hijack()
			if err != nil {
				t.Errorf("hijack: %v", err)
				return
			}
			_ = conn.Close()
			return
		}
		writePayload(w)
	}))
	defer srv.Close()
	cli := newTestClient(srv)

	semRaw, sesRaw, err := cli.Fetch(context.Background(), "241-337")
	if err != nil {
		t.Fatalf("Fetch() error = %v, want nil after two network errors then 200", err)
	}
	if _, err := Parse("241-337", semRaw, sesRaw); err != nil {
		t.Fatalf("Parse() error = %v, want nil", err)
	}

	mu.Lock()
	defer mu.Unlock()
	if counts["0"] != 3 {
		t.Errorf("session=0 requests = %d, want 3 (two network errors + one success)", counts["0"])
	}
	if counts["1"] != 1 {
		t.Errorf("session=1 requests = %d, want 1", counts["1"])
	}
}

func TestFetchFailsAfterThreeAttempts(t *testing.T) {
	var mu sync.Mutex
	counts := map[string]int{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sess := checkDmamiRequest(t, r, "241-337")
		mu.Lock()
		counts[sess]++
		mu.Unlock()
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer srv.Close()
	cli := newTestClient(srv)

	_, _, err := cli.Fetch(context.Background(), "241-337")
	if err == nil {
		t.Fatal("Fetch() error = nil, want error after three failed attempts")
	}

	mu.Lock()
	defer mu.Unlock()
	if counts["0"] != 3 {
		t.Errorf("session=0 requests = %d, want 3", counts["0"])
	}
	if counts["1"] != 0 {
		t.Errorf("session=1 requests = %d, want 0 (must stop after session=0 fails)", counts["1"])
	}
}

func TestFetchRetryBackoffRespectsContext(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		checkDmamiRequest(t, r, "241-337")
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer srv.Close()
	cli := newTestClient(srv)
	cli.Backoff = []time.Duration{5 * time.Second, 5 * time.Second}

	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	start := time.Now()
	_, _, err := cli.Fetch(ctx, "241-337")
	if err == nil {
		t.Fatal("Fetch() error = nil, want context error")
	}
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("Fetch() error = %v, want wrapping context.DeadlineExceeded", err)
	}
	if elapsed := time.Since(start); elapsed > time.Second {
		t.Errorf("Fetch() took %v, want backoff interrupted by context deadline", elapsed)
	}
}
