package k8s

import (
	"testing"

	corev1 "k8s.io/api/core/v1"

	"github.com/Paca-AI/agent-runner/internal/sandbox"
)

// GHSA-q6g7-6rw4-r4ff CRIT-08: a user-chosen environment image must not be
// pulled with the operator's registry credentials.
func TestEnvironmentDeployment_CustomImageGetsNoPullSecrets(t *testing.T) {
	m := &Manager{
		agentServerImage: "registry.acme.test/paca/agent-server:1",
		imagePullSecrets: []corev1.LocalObjectReference{{Name: "regcred"}},
	}

	d := m.buildEnvironmentDeployment("env", sandbox.EnvironmentConfig{
		Image: "registry.acme.test/finance/private-app:latest",
	}, corev1.ResourceRequirements{})

	if got := d.Spec.Template.Spec.ImagePullSecrets; len(got) != 0 {
		t.Fatalf("custom image got the operator's pull secrets: %v", got)
	}
}

func TestEnvironmentDeployment_OperatorImagesKeepPullSecrets(t *testing.T) {
	m := &Manager{
		agentServerImage: "registry.acme.test/paca/agent-server:1",
		imagePullSecrets: []corev1.LocalObjectReference{{Name: "regcred"}},
		allowedImages:    []string{"registry.acme.test/dev/*"},
	}

	for _, image := range []string{"", m.agentServerImage, "registry.acme.test/dev/go:2"} {
		d := m.buildEnvironmentDeployment("env", sandbox.EnvironmentConfig{Image: image}, corev1.ResourceRequirements{})
		if got := d.Spec.Template.Spec.ImagePullSecrets; len(got) != 1 || got[0].Name != "regcred" {
			t.Errorf("image %q: expected the operator's pull secrets, got %v", image, got)
		}
	}
}
