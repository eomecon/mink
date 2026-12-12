package update

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"
)

// rewriteTransport sends every request to target's address, keeping the path
// and query. It is how a test answers a URL this package hardcodes — the region
// endpoint, a public release host — from a local server without editing
// production code to take a base URL it does not need.
type rewriteTransport struct{ target *url.URL }

func (t rewriteTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	clone := req.Clone(req.Context())
	clone.URL.Scheme = t.target.Scheme
	clone.URL.Host = t.target.Host
	clone.Host = t.target.Host
	return http.DefaultTransport.RoundTrip(clone)
}

// clientFor returns a client whose transport redirects to server.
func clientFor(t *testing.T, server *httptest.Server) *http.Client {
	t.Helper()
	target, err := url.Parse(server.URL)
	if err != nil {
		t.Fatalf("parse %s: %v", server.URL, err)
	}
	return &http.Client{Transport: rewriteTransport{target: target}}
}

func TestBaseURLForRepoNames(t *testing.T) {
	cases := []struct {
		repo string
		want string
	}{
		{"github", "https://github.com/eomecon/mink"},
		{"gitee", "https://gitee.com/eomecon/mink"},
		{"gitcode", "https://gitcode.com/eomecon/mink"},
		{"Gitee", "https://gitee.com/eomecon/mink"},
		{"  gitcode  ", "https://gitcode.com/eomecon/mink"},
	}
	for _, c := range cases {
		got, ok := BaseURLForRepo(c.repo)
		if !ok {
			t.Errorf("BaseURLForRepo(%q) = not found, want %s", c.repo, c.want)
			continue
		}
		if got != c.want {
			t.Errorf("BaseURLForRepo(%q) = %q, want %q", c.repo, got, c.want)
		}
	}
	for _, name := range []string{"", "svn", "GitHub2", "gitee.com"} {
		if got, ok := BaseURLForRepo(name); ok {
			t.Errorf("BaseURLForRepo(%q) = %q, want not found", name, got)
		}
	}
}

func TestReposListsTheAcceptedNames(t *testing.T) {
	got := strings.Join(Repos(), ", ")
	if got != "github, gitee, gitcode" {
		t.Errorf("Repos() = %q, want the three sources in help order", got)
	}
	for _, name := range Repos() {
		if _, ok := BaseURLForRepo(name); !ok {
			t.Errorf("Repos() names %q, which BaseURLForRepo does not accept", name)
		}
	}
}

func TestLatestAPIByHost(t *testing.T) {
	cases := []struct {
		base string
		want string
	}{
		{"https://gitee.com/eomecon/mink", "https://gitee.com/api/v5/repos/eomecon/mink/releases/latest"},
		{"https://gitee.com/eomecon/mink/", "https://gitee.com/api/v5/repos/eomecon/mink/releases/latest"},
		{"https://gitcode.com/eomecon/mink", "https://gitcode.com/api/v5/repos/eomecon/mink/releases/latest"},
	}
	for _, c := range cases {
		got, ok := latestAPI(c.base)
		if !ok {
			t.Errorf("latestAPI(%q) = redirect, want the v5 API", c.base)
			continue
		}
		if got != c.want {
			t.Errorf("latestAPI(%q) = %q, want %q", c.base, got, c.want)
		}
	}
	// GitHub and every other host keep the redirect: a mirror, a test server
	// and an enterprise host all serve /releases/latest, and none of them
	// speaks the Gitee v5 API.
	for _, base := range []string{
		DefaultBaseURL,
		"https://github.example.com/eomecon/mink",
		"https://mirror.example.com/mink",
		"http://127.0.0.1:8080",
		"https://gitee.com",
		"not a url",
	} {
		if got, ok := latestAPI(base); ok {
			t.Errorf("latestAPI(%q) = %q, want the redirect path", base, got)
		}
	}
}

func TestLatestFromAPIReadsTagName(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(`{"name":"v9.9.9","tag_name":"v9.9.9","prerelease":false}`))
	}))
	defer server.Close()

	tag, err := latestFromAPI(context.Background(), server.Client(), server.URL+"/api/v5/repos/eomecon/mink/releases/latest")
	if err != nil {
		t.Fatalf("latestFromAPI: %v", err)
	}
	if tag != testVersion {
		t.Errorf("tag = %q, want %q", tag, testVersion)
	}
}

func TestLatestFromAPIReportsServerFailure(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer server.Close()

	api := server.URL + "/api/v5/repos/eomecon/mink/releases/latest"
	_, err := latestFromAPI(context.Background(), server.Client(), api)
	if err == nil {
		t.Fatal("err = nil, want the 500 to surface")
	}
	for _, want := range []string{api, "500"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("message = %q, want it to carry %q", err, want)
		}
	}
}

func TestLatestFromAPIRejectsMissingTag(t *testing.T) {
	cases := map[string]string{
		"missing": `{"name":"v9.9.9"}`,
		"empty":   `{"tag_name":""}`,
		"blank":   `{"tag_name":"   "}`,
	}
	for name, body := range cases {
		t.Run(name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.Write([]byte(body))
			}))
			defer server.Close()

			api := server.URL + "/api/v5/repos/eomecon/mink/releases/latest"
			_, err := latestFromAPI(context.Background(), server.Client(), api)
			if err == nil {
				t.Fatal("err = nil, want the missing tag to surface")
			}
			if !strings.Contains(err.Error(), "tag_name") || !strings.Contains(err.Error(), api) {
				t.Errorf("message = %q, want it to name the API and the missing tag_name", err)
			}
		})
	}
}

func TestDetectRegion(t *testing.T) {
	cases := []struct {
		name   string
		status int
		body   string
		want   string
	}{
		{"china", http.StatusOK, "CN\n", "CN"},
		{"united states", http.StatusOK, "us", "US"},
		{"blank", http.StatusOK, "   \n", "?"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(c.status)
				w.Write([]byte(c.body))
			}))
			defer server.Close()

			code, err := DetectRegion(context.Background(), clientFor(t, server))
			if c.want == "?" {
				if err == nil {
					t.Fatalf("code = %q, want an error for a blank body", code)
				}
				return
			}
			if err != nil {
				t.Fatalf("DetectRegion: %v", err)
			}
			if code != c.want {
				t.Errorf("code = %q, want %q", code, c.want)
			}
		})
	}
}

func TestDetectRegionRejectsServerError(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	defer server.Close()

	if code, err := DetectRegion(context.Background(), clientFor(t, server)); err == nil {
		t.Fatalf("code = %q, want the 503 to surface", code)
	} else if !strings.Contains(err.Error(), "503") {
		t.Errorf("message = %q, want it to carry the status", err)
	}
}

func TestDetectRegionGivesUpOnATimeout(t *testing.T) {
	blocked := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, req *http.Request) {
		<-req.Context().Done()
	}))
	defer blocked.Close()

	// The probe caps itself at three seconds; a caller with a shorter deadline
	// keeps that deadline, and the test never waits for the cap.
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	start := time.Now()
	if code, err := DetectRegion(ctx, clientFor(t, blocked)); err == nil {
		t.Fatalf("code = %q, want the deadline to surface", code)
	}
	if elapsed := time.Since(start); elapsed > 2*time.Second {
		t.Errorf("probe took %v, want it bounded by the caller's deadline", elapsed)
	}
}

func TestRunReportsTheSourceItUsed(t *testing.T) {
	asset := tarball(t, testBinary)
	r := newRelease(t, asset, checksums(t, testAsset, asset))
	path := fakeBinary(t, "old-binary")

	res, err := Run(context.Background(), r.options(""), "1.0.0", path)
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	if res.Source != r.server.URL {
		t.Errorf("source = %q, want the release root %q", res.Source, r.server.URL)
	}
}
