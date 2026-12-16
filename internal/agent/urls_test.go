package agent

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestExtractURLs(t *testing.T) {
	for text, want := range map[string][]string{
		"no links here": nil,
		"See https://a.example/x?q=1, then (http://b.example).": {"https://a.example/x?q=1", "http://b.example"},
		"[docs](https://a.example/d) and <HTTPS://b.example/>":  {"https://a.example/d", "HTTPS://b.example/"},
		"https://en.wikipedia.org/wiki/Go_(game)":               {"https://en.wikipedia.org/wiki/Go_(game)"},
		"file:///etc/passwd http://":                            nil,
	} {
		if got := ExtractURLs(text); !slices.Equal(got, want) {
			t.Errorf("ExtractURLs(%q) = %q, want %q", text, got, want)
		}
	}
}

func TestIsPublicAddr(t *testing.T) {
	for addr, want := range map[string]bool{
		"1.1.1.1": true, "2606:4700::1111": true,
		"127.0.0.1": false, "::1": false, "::ffff:127.0.0.1": false, "0.0.0.0": false,
		"10.0.0.1": false, "192.168.1.1": false, "169.254.169.254": false, "100.64.0.1": false,
		"fe80::1": false, "fd00::1": false,
	} {
		if got := isPublicAddr(netip.MustParseAddr(addr)); got != want {
			t.Errorf("isPublicAddr(%s) = %v, want %v", addr, got, want)
		}
	}
}

func TestFetchURLTool(t *testing.T) {
	hits := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		hits++
		_, _ = w.Write([]byte("<p>page text</p>"))
	}))
	defer srv.Close()
	fetch := func(client *http.Client, url string) (string, error) {
		tool := findTool(buildTools(&toolState{httpClient: client}, nil, []string{srv.URL}), "fetch_url")
		args, _ := json.Marshal(map[string]string{"url": url})
		res, err := tool.Execute(context.Background(), "c1", args, nil)
		return resultTextOf(res), err
	}

	if findTool(buildTools(&toolState{}, nil, nil), "fetch_url") != nil {
		t.Fatal("fetch_url must not be registered without a referenced URL")
	}
	if got, err := fetch(srv.Client(), srv.URL+"/#top"); err != nil || !strings.Contains(got, "page text") {
		t.Fatalf("referenced URL: %q, %v", got, err)
	}
	hits = 0
	if _, err := fetch(srv.Client(), srv.URL+"/?leak=secret"); err == nil || hits != 0 {
		t.Fatalf("a URL the user did not reference was fetched: hits=%d err=%v", hits, err)
	}
	if _, err := fetch(newPublicHTTPClient(time.Second), srv.URL); !errors.Is(err, errNotPublic) || hits != 0 {
		t.Fatalf("a loopback URL was fetched: hits=%d err=%v", hits, err)
	}
	local := strings.Replace(srv.URL, "127.0.0.1", "localhost", 1)
	if _, err := newPublicHTTPClient(time.Second).Get(local); !errors.Is(err, errNotPublic) || hits != 0 {
		t.Fatalf("a hostname with a loopback address was fetched: hits=%d err=%v", hits, err)
	}
}
