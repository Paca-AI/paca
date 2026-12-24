package imageref

import "testing"

func TestAllowed(t *testing.T) {
	const digest = "@sha256:aa3df78ecf320f5fafdce71c659f1629e96e9de0968305fe1de670e0ca9176ce"
	patterns := []string{"ghcr.io/acme/*", "registry.acme.test:5000/dev", "python:3.12", "library/*"}

	for ref, want := range map[string]bool{
		"ghcr.io/acme/dev":                     true,
		"ghcr.io/acme/team/dev:2" + digest:     true,
		"ghcr.io/acme-evil/dev":                false,
		"ghcr.io.evil.test/acme/dev":           false,
		"ghcr.io/other/dev":                    false,
		"registry.acme.test:5000/dev":          true,
		"registry.acme.test:5000/dev:9":        true,
		"registry.acme.test:5000/dev" + digest: true,
		"registry.acme.test:5000/dev-other":    false,
		"registry.acme.test/dev":               false,
		"python:3.12":                          true,
		"docker.io/library/python:3.12":        true,
		"nginx":                                true, // library/*
		"evil.test/library/nginx":              false,
		"someuser/python:3.12":                 false,
		"ghcr.io/acme/../other":                false,
		"":                                     false,
		"Not A Reference":                      false,
	} {
		if got := Allowed(ref, patterns); got != want {
			t.Errorf("Allowed(%q) = %v, want %v", ref, got, want)
		}
	}

	exact := []string{"python:3.12"}
	if Allowed("python:3.12"+digest, exact) {
		t.Error("a digest overrides the tag, so a tag pattern must not allow it")
	}
	if Allowed("python", exact) {
		t.Error("an untagged reference is :latest, not :3.12")
	}
}

func TestValidate(t *testing.T) {
	if err := Validate([]string{"ghcr.io/*", "ghcr.io/acme/*", "nginx:1", "localhost:5000/app"}); err != nil {
		t.Fatalf("valid patterns rejected: %v", err)
	}
	for _, p := range []string{"*", "ghcr.io/acme*", "https://ghcr.io/acme/*", "ghcr.io/acme/app:*"} {
		if Validate([]string{p}) == nil {
			t.Errorf("Validate(%q) accepted", p)
		}
	}
}
