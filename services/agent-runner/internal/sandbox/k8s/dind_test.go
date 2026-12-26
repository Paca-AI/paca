package k8s

import (
	"context"
	"slices"
	"strings"
	"testing"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes/fake"
)

// The Engine API is unauthenticated on a privileged container: the sidecar
// must never leave it listening beyond the Pod's loopback interface.
func TestDindContainer_ListensOnLoopbackOnly(t *testing.T) {
	args := dindContainer(corev1.ResourceRequirements{}).Args

	// Without a leading "dockerd" the image's entrypoint adds 0.0.0.0:2375.
	if len(args) == 0 || args[0] != "dockerd" {
		t.Fatalf("dind args = %q, want them to start with dockerd", args)
	}
	var tcpHosts []string
	for _, a := range args {
		if h, ok := strings.CutPrefix(a, "--host=tcp://"); ok {
			tcpHosts = append(tcpHosts, h)
		}
	}
	if !slices.Equal(tcpHosts, []string{"127.0.0.1:2375"}) {
		t.Errorf("dind tcp listeners = %q, want only 127.0.0.1:2375", tcpHosts)
	}
}

func TestEnsureEnvironmentDindArgs_PatchesExistingDeployment(t *testing.T) {
	const name = "paca-env-legacy"
	ctx := context.Background()
	clientset := fake.NewClientset(&appsv1.Deployment{
		ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: "paca"},
		Spec: appsv1.DeploymentSpec{Template: corev1.PodTemplateSpec{Spec: corev1.PodSpec{
			Containers: []corev1.Container{
				{Name: containerName, Args: []string{"serve"}},
				{Name: dindContainerName},
			},
		}}},
	})
	m := &Manager{clientset: clientset, namespace: "paca"}

	if err := m.ensureEnvironmentDindArgs(ctx, name); err != nil {
		t.Fatalf("ensureEnvironmentDindArgs: %v", err)
	}
	dep, err := clientset.AppsV1().Deployments("paca").Get(ctx, name, metav1.GetOptions{})
	if err != nil {
		t.Fatalf("get deployment: %v", err)
	}
	containers := dep.Spec.Template.Spec.Containers
	if len(containers) != 2 || !slices.Equal(containers[0].Args, []string{"serve"}) {
		t.Fatalf("containers = %+v, want the primary container untouched", containers)
	}
	if !slices.Equal(containers[1].Args, dindArgs()) {
		t.Errorf("dind args = %q, want %q", containers[1].Args, dindArgs())
	}

	// Already current: no second patch, which would replace the Pod again.
	clientset.ClearActions()
	if err := m.ensureEnvironmentDindArgs(ctx, name); err != nil {
		t.Fatalf("second ensureEnvironmentDindArgs: %v", err)
	}
	for _, a := range clientset.Actions() {
		if a.GetVerb() != "get" {
			t.Errorf("unexpected %s on an up-to-date deployment", a.GetVerb())
		}
	}
}

func TestEnsureEnvironmentDindArgs_MissingDeploymentIsNotAnError(t *testing.T) {
	m := &Manager{clientset: fake.NewClientset(), namespace: "paca"}
	if err := m.ensureEnvironmentDindArgs(context.Background(), "paca-env-gone"); err != nil {
		t.Errorf("ensureEnvironmentDindArgs = %v, want nil so StartEnvironment can recreate it", err)
	}
}
