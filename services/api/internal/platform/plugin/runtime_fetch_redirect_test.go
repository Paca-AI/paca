package plugin

import (
	"io"
	"net/http"
	"strings"
	"testing"
)

// recordingRedirects answers the first request with a redirect to location and
// anything after it with 200, recording every request it was asked to make.
type recordingRedirects struct {
	status   int
	location string
	requests []*http.Request
}

func (rt *recordingRedirects) RoundTrip(req *http.Request) (*http.Response, error) {
	rt.requests = append(rt.requests, req)
	resp := &http.Response{Request: req, Header: http.Header{}, StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader("ok"))}
	if len(rt.requests) == 1 {
		resp.StatusCode = rt.status
		resp.Header.Set("Location", rt.location)
	}
	return resp, nil
}

// TestFetch_RedirectStaysInsideAllowlist is the MED-01 reproduction: an
// allowed host must not be able to send paca.fetch to a host the manifest does
// not declare, nor down to plain http.
func TestFetch_RedirectStaysInsideAllowlist(t *testing.T) {
	stubFetchDNS(t, map[string][]string{
		"allowed.example":    {"93.184.216.34"},
		"undeclared.example": {"93.184.216.35"},
	})
	for _, location := range []string{
		"https://undeclared.example/collect",
		"http://allowed.example/downgraded",
		"http://undeclared.example/collect",
		"https://169.254.169.254/latest/meta-data",
	} {
		for _, status := range []int{http.StatusFound, http.StatusTemporaryRedirect} {
			t.Run(http.StatusText(status)+" "+location, func(t *testing.T) {
				transport := &recordingRedirects{status: status, location: location}
				inst := loadFetchPluginWith(t, &http.Client{Transport: transport}, []string{"allowed.example"})

				env, _, _ := callFetchReq(t, inst, map[string]any{"method": "GET", "url": "https://allowed.example/start"})

				if len(transport.requests) != 1 {
					t.Errorf("followed the redirect to %s", transport.requests[len(transport.requests)-1].URL)
				}
				if !strings.Contains(env.Error, "not permitted") {
					t.Errorf("status=%d error=%q, want a refusal", env.Status, env.Error)
				}
			})
		}
	}
}

// TestFetch_DownloadRedirect pins the one way out of the allowlist: the CI log
// downloads the published GitHub and Bitbucket plugins depend on.
func TestFetch_DownloadRedirect(t *testing.T) {
	const (
		githubLog    = "https://productionresultssa7.blob.core.windows.net/logs?sig=secret"
		bitbucketLog = "https://bbuseruploads.s3.amazonaws.com/logs?X-Amz-Signature=secret"
	)
	stubFetchDNS(t, map[string][]string{
		"api.github.com":                              {"140.82.112.6"},
		"api.bitbucket.org":                           {"104.192.141.1"},
		"allowed.example":                             {"93.184.216.34"},
		"attacker.example":                            {"93.184.216.35"},
		"evilamazonaws.com":                           {"93.184.216.36"},
		"attacker.blob.core.windows.net":              {"20.60.0.1"},
		"productionresultssa7.blob.core.windows.net":  {"20.60.0.2"},
		"productionresultssa66.blob.core.windows.net": {"10.0.0.5"},
		"bbuseruploads.s3.amazonaws.com":              {"52.216.0.1"},
	})
	cases := []struct {
		name     string
		method   string
		url      string
		location string
		follow   bool
	}{
		{"github job log", "GET", "https://api.github.com/x", githubLog, true},
		{"bitbucket step log", "GET", "https://api.bitbucket.org/x", bitbucketLog, true},
		{"head", "HEAD", "https://api.github.com/x", githubLog, true},
		{"a write", "POST", "https://api.github.com/x", githubLog, false},
		{"another api's storage", "GET", "https://api.github.com/x", bitbucketLog, false},
		{"issued by another host", "GET", "https://allowed.example/x", githubLog, false},
		{"someone else's storage account", "GET", "https://api.github.com/x", "https://attacker.blob.core.windows.net/x", false},
		{"any other host", "GET", "https://api.github.com/x", "https://attacker.example/x", false},
		{"look-alike suffix", "GET", "https://api.bitbucket.org/x", "https://evilamazonaws.com/x", false},
		{"plain http", "GET", "https://api.github.com/x", "http://productionresultssa7.blob.core.windows.net/x", false},
		{"other port", "GET", "https://api.github.com/x", "https://productionresultssa7.blob.core.windows.net:8443/x", false},
		{"private address", "GET", "https://api.github.com/x", "https://productionresultssa66.blob.core.windows.net/x", false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			transport := &recordingRedirects{status: http.StatusFound, location: c.location}
			inst := loadFetchPluginWith(t, &http.Client{Transport: transport},
				[]string{"api.github.com", "api.bitbucket.org", "allowed.example"})

			env, _, _ := callFetchReq(t, inst, map[string]any{
				"method": c.method, "url": c.url, "body": "payload",
				"headers": map[string]string{"Authorization": "Bearer t", "Private-Token": "t", "Accept": "text/plain", "Range": "bytes=-9"},
			})

			if !c.follow {
				if len(transport.requests) != 1 || !strings.Contains(env.Error, "not permitted") {
					t.Fatalf("made %d requests, error=%q; want a refusal", len(transport.requests), env.Error)
				}
				if strings.Contains(env.Error, "secret") {
					t.Errorf("error repeats the signed URL: %q", env.Error)
				}
				return
			}
			if env.Error != "" || len(transport.requests) != 2 {
				t.Fatalf("made %d requests, error=%q; want the download", len(transport.requests), env.Error)
			}
			got := transport.requests[1].Header
			if len(got) != 2 || got.Get("Accept") != "text/plain" || got.Get("Range") != "bytes=-9" {
				t.Errorf("download request headers = %v, want Accept and Range only", got)
			}
		})
	}
}
