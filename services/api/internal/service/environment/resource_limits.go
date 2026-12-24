package environmentsvc

import (
	"k8s.io/apimachinery/pkg/api/resource"

	"github.com/Paca-AI/api/internal/pkg/imageref"

	environmentdom "github.com/Paca-AI/api/internal/domain/environment"
)

// minCPULimitMillicores/minMemoryLimitBytes are floors well above what
// Docker/Kubernetes would technically accept (Docker's own hard floor is a
// flat 6MB of memory, no minimum at all on CPU) — chosen instead as
// "plausibly enough to boot the agent-server image and not OOM/throttle
// immediately," which is the failure mode this validation exists to catch
// before it reaches the sandbox backend. See CreateEnvironment's call site.
const (
	minCPULimitMillicores = 100       // 100m == 0.1 vCPU
	minMemoryLimitBytes   = 256 << 20 // 256Mi
)

// validateCPULimit/validateMemoryLimit parse a caller-supplied cpu_limit/
// memory_limit override with the exact same resource.ParseQuantity both
// sandbox backends (services/agent-runner's docker and k8s packages) use to
// interpret these strings, so "valid here" means "valid there" — and reject
// anything that parses but is too small to actually run a container in,
// rather than letting it reach the backend and fail as a raw daemon error
// (see errors.go's ErrEnvironmentCPULimitInvalid doc comment for the
// motivating incident).
func validateCPULimit(raw string) error {
	q, err := resource.ParseQuantity(raw)
	if err != nil || q.MilliValue() < minCPULimitMillicores {
		return environmentdom.ErrEnvironmentCPULimitInvalid
	}
	return nil
}

func validateMemoryLimit(raw string) error {
	q, err := resource.ParseQuantity(raw)
	if err != nil || q.Value() < minMemoryLimitBytes {
		return environmentdom.ErrEnvironmentMemoryLimitInvalid
	}
	return nil
}

// Limits bounds what a caller may ask of a new environment. The operator sets
// it (ENVIRONMENT_ALLOWED_IMAGES and ENVIRONMENT_MAX_*, see config.Load);
// environments that already exist are not re-checked.
type Limits struct {
	// AllowedImages restricts custom images (see imageref.Allowed). Empty
	// allows any. The platform's default image needs no entry.
	AllowedImages []string
	MaxCPU        resource.Quantity
	MaxMemory     resource.Quantity
	MaxDiskGB     int
}

// DefaultLimits is what applies when the operator configures nothing.
func DefaultLimits() Limits {
	return Limits{
		MaxCPU:    resource.MustParse("8"),
		MaxMemory: resource.MustParse("16Gi"),
		MaxDiskGB: 100,
	}
}

func (l Limits) checkImage(image string) error {
	if len(l.AllowedImages) > 0 && !imageref.Allowed(image, l.AllowedImages) {
		return environmentdom.ErrEnvironmentImageNotAllowed
	}
	return nil
}

// resolveQuantity returns the caller's override when given, after checking it
// against validate and max, and otherwise def lowered to max if need be.
func resolveQuantity(override *string, def string, max resource.Quantity, validate func(string) error) (string, error) {
	if override == nil || *override == "" {
		if q := resource.MustParse(def); q.Cmp(max) > 0 {
			return max.String(), nil
		}
		return def, nil
	}
	// The cap comes first: a huge value overflows the minimum check's int64.
	if q, err := resource.ParseQuantity(*override); err == nil && q.Cmp(max) > 0 {
		return "", environmentdom.ErrEnvironmentResourceLimitExceeded
	}
	if err := validate(*override); err != nil {
		return "", err
	}
	return *override, nil
}

func (l Limits) resolveDiskGB(override *int) (int, error) {
	if override == nil || *override <= 0 {
		return min(defaultDiskLimitGB, l.MaxDiskGB), nil
	}
	if *override > l.MaxDiskGB {
		return 0, environmentdom.ErrEnvironmentResourceLimitExceeded
	}
	return *override, nil
}
