package router

import (
	"flag"
	"os"
	"sort"
	"strings"
	"testing"

	"github.com/Paca-AI/api/internal/transport/http/handler"
)

var updateRoutes = flag.Bool("update-routes", false, "rewrite testdata/routes.txt")

// testdata/routes.txt is the list of every API route. apps/cli checks its
// commands against it, so a new route cannot be added without deciding how the
// CLI reaches it. After adding or removing a route:
//
//	go test ./internal/transport/http/router -run TestRouteList -update-routes
func TestRouteList(t *testing.T) {
	deps := coverageDeps(newTestIAM(&iamUserStore{}))
	// Registered only when set; the list has to hold every route.
	deps.Session = handler.NewSessionHandler(nil)
	deps.ProjectActivity = handler.NewProjectActivityHandler(nil, nil)
	deps.OAuthToken = handler.NewOAuthTokenHandler(nil, "https://paca.example.com")
	lines := []string{}
	for _, r := range walkGates(t, deps) {
		lines = append(lines, r.key())
	}
	sort.Strings(lines)
	got := strings.Join(lines, "\n") + "\n"

	const golden = "testdata/routes.txt"
	if *updateRoutes {
		if err := os.MkdirAll("testdata", 0o750); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(golden, []byte(got), 0o600); err != nil {
			t.Fatal(err)
		}
		return
	}
	want, err := os.ReadFile(golden)
	if err != nil {
		t.Fatalf("read %s: %v (run with -update-routes)", golden, err)
	}
	if string(want) != got {
		t.Errorf("%s is out of date: run go test ./internal/transport/http/router -run TestRouteList -update-routes, then update apps/cli", golden)
	}
}
