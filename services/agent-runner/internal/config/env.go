package config

import (
	"fmt"
	"os"
	"strconv"
	"strings"
)

// SSH_BASTION_PORT_RANGE_*/PORT_FORWARD_RANGE_* env var pairs — both 0 (the
// shared default) means the feature is off and is always valid; anything
// else needs both set and End >= Start. Catching this at startup, not only
// per-request (the acpbridge handlers that actually assign a port already
// treat start==0 as "not configured" and simply never assign one), turns a
// silent "SSH access never works on this deployment" into an immediate,
// loud failure to boot.
func validatePortRange(envPrefix string, start, end int) error {
	if start == 0 && end == 0 {
		return nil
	}
	if start == 0 || end == 0 {
		return fmt.Errorf("config: %s_START and %s_END must both be set (or both left unset to disable this feature)", envPrefix, envPrefix)
	}
	if end < start {
		return fmt.Errorf("config: %s_END (%d) must be >= %s_START (%d)", envPrefix, end, envPrefix, start)
	}
	return nil
}

// inClusterNamespace reads the namespace Kubernetes mounts into every Pod
// via its ServiceAccount projection — the same file client-go's own
// rest.InClusterConfig-adjacent tooling (e.g. clientcmd's
// InClusterNamespace) reads. Returns "" when absent (not running in a pod,
// or SANDBOX_BACKEND=docker where this file was never expected to exist)
// so SandboxNamespace's SANDBOX_NAMESPACE env var can still be set
// explicitly either way.
func inClusterNamespace() string {
	b, err := os.ReadFile("/var/run/secrets/kubernetes.io/serviceaccount/namespace")
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(b))
}

func envOr(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}

// envBool reads a boolean env var, keeping fallback when it is unset or
// unparseable (an operator typo must not silently flip a security-relevant
// default).
func envBool(key string, fallback bool) bool {
	if v := os.Getenv(key); v != "" {
		if b, err := strconv.ParseBool(v); err == nil {
			return b
		}
	}
	return fallback
}

func envInt(key string, fallback int) int {
	v := os.Getenv(key)
	if v == "" {
		return fallback
	}
	n, err := strconv.Atoi(v)
	if err != nil {
		return fallback
	}
	return n
}
