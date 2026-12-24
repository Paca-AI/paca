package environmentsvc

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"k8s.io/apimachinery/pkg/api/resource"

	environmentdom "github.com/Paca-AI/api/internal/domain/environment"
)

func TestValidateCPULimit(t *testing.T) {
	tests := []struct {
		name    string
		raw     string
		wantErr error
	}{
		{name: "default", raw: "2", wantErr: nil},
		{name: "exact minimum", raw: "100m", wantErr: nil},
		{name: "fractional core", raw: "0.5", wantErr: nil},
		{name: "below minimum", raw: "1m", wantErr: environmentdom.ErrEnvironmentCPULimitInvalid},
		{name: "unparseable", raw: "not-a-number", wantErr: environmentdom.ErrEnvironmentCPULimitInvalid},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			err := validateCPULimit(tc.raw)
			if tc.wantErr == nil {
				assert.NoError(t, err)
			} else {
				assert.ErrorIs(t, err, tc.wantErr)
			}
		})
	}
}

func TestValidateMemoryLimit(t *testing.T) {
	tests := []struct {
		name    string
		raw     string
		wantErr error
	}{
		{name: "default", raw: "4Gi", wantErr: nil},
		{name: "exact minimum", raw: "256Mi", wantErr: nil},
		// The exact mistake that reached Docker's daemon as a raw error
		// before this validation existed — "m" is milli, not mega.
		{name: "milli suffix mistaken for mega", raw: "500m", wantErr: environmentdom.ErrEnvironmentMemoryLimitInvalid},
		{name: "below minimum", raw: "10Mi", wantErr: environmentdom.ErrEnvironmentMemoryLimitInvalid},
		{name: "unparseable", raw: "not-a-number", wantErr: environmentdom.ErrEnvironmentMemoryLimitInvalid},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			err := validateMemoryLimit(tc.raw)
			if tc.wantErr == nil {
				assert.NoError(t, err)
			} else {
				assert.ErrorIs(t, err, tc.wantErr)
			}
		})
	}
}

func TestResolveQuantity(t *testing.T) {
	ptr := func(s string) *string { return &s }
	limit := resource.MustParse("8")

	for _, raw := range []string{"9", "8001m", "1e100", "99999999999999999999"} {
		_, err := resolveQuantity(ptr(raw), "2", limit, validateCPULimit)
		assert.ErrorIs(t, err, environmentdom.ErrEnvironmentResourceLimitExceeded, raw)
	}

	got, err := resolveQuantity(ptr("8"), "2", limit, validateCPULimit)
	assert.NoError(t, err)
	assert.Equal(t, "8", got)

	// A cap below the default lowers what an omitted field gets.
	got, err = resolveQuantity(nil, "2", resource.MustParse("1"), validateCPULimit)
	assert.NoError(t, err)
	assert.Equal(t, "1", got)
}

func TestResolveDiskGB(t *testing.T) {
	limits := DefaultLimits()
	over := limits.MaxDiskGB + 1
	_, err := limits.resolveDiskGB(&over)
	assert.ErrorIs(t, err, environmentdom.ErrEnvironmentResourceLimitExceeded)

	limits.MaxDiskGB = 5
	got, err := limits.resolveDiskGB(nil)
	assert.NoError(t, err)
	assert.Equal(t, 5, got)
}
