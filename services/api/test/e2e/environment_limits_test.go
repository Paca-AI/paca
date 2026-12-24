package e2e_test

import (
	"net/http"
	"testing"

	environmentsvc "github.com/Paca-AI/api/internal/service/environment"
)

// environmentCreator returns a signed-in admin's POST
// /projects/{id}/environments on a fresh project, yielding the status code and
// the response's error code (empty on success).
func environmentCreator(t *testing.T, env *e2eEnv) func(body map[string]any) (int, string) {
	t.Helper()
	seedUser(t, env, "envadmin", "envpassword", "Env Admin")
	assignPlatformRole(t, env, "envadmin", "SUPER_ADMIN")
	admin := newLoggedInClient(t, env, "envadmin", "envpassword")

	status, out := doJSON(t, env, admin, http.MethodPost, "/api/v1/projects", map[string]any{"name": "Env limits"})
	if status != http.StatusCreated {
		t.Fatalf("create project: %d (%s)", status, out.Error)
	}
	projectID, _ := assertDataMap(t, out)["id"].(string)

	return func(body map[string]any) (int, string) {
		t.Helper()
		status, out := doJSON(t, env, admin, http.MethodPost, "/api/v1/projects/"+projectID+"/environments", body)
		return status, out.ErrorCode
	}
}

// GHSA-q6g7-6rw4-r4ff CRIT-08: an environment's resources are reserved on the
// host (or cluster node) as requested, so they must have a ceiling.
func TestCreateEnvironment_RejectsResourcesAboveTheCap(t *testing.T) {
	t.Parallel()
	create := environmentCreator(t, newE2EEnv(t))

	for name, body := range map[string]map[string]any{
		"cpu":    {"cpu_limit": "1000"},
		"memory": {"memory_limit": "4Ti"},
		"disk":   {"disk_limit_gb": 1000000},
	} {
		body["name"] = "huge " + name
		if status, code := create(body); status != http.StatusBadRequest || code != "ENVIRONMENT_RESOURCE_LIMIT_EXCEEDED" {
			t.Errorf("%s above the cap: got %d %q", name, status, code)
		}
	}
}

func TestCreateEnvironment_EnforcesTheAllowedImageList(t *testing.T) {
	t.Parallel()
	env := newE2EEnv(t)
	limits := environmentsvc.DefaultLimits()
	limits.AllowedImages = []string{"ghcr.io/acme/*"}
	env.environmentSvc.WithLimits(limits)
	create := environmentCreator(t, env)

	status, code := create(map[string]any{"name": "outside", "image": "evil.test/miner:latest"})
	if status != http.StatusBadRequest || code != "ENVIRONMENT_IMAGE_NOT_ALLOWED" {
		t.Errorf("image outside the list: got %d %q", status, code)
	}
	for _, body := range []map[string]any{
		{"name": "listed", "image": "ghcr.io/acme/dev:1"},
		{"name": "default image"},
		{"name": "at the cap", "cpu_limit": "8", "memory_limit": "16Gi", "disk_limit_gb": 100},
	} {
		if status, code := create(body); status != http.StatusCreated {
			t.Errorf("%v: expected 201, got %d %q", body["name"], status, code)
		}
	}
}
