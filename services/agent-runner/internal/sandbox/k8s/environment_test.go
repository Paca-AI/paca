package k8s

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/kubernetes/fake"
	k8stesting "k8s.io/client-go/testing"
	"k8s.io/client-go/tools/remotecommand"
	"k8s.io/utils/ptr"

	"github.com/Paca-AI/agent-runner/internal/sandbox"
)

// Same scoping precedent as manager_test.go's own doc comment: full
// CreateEnvironment/StartEnvironment coverage needs a real cluster (their
// readiness path ultimately does a real HTTP GET against a Pod IP, which
// a fake clientset can't serve), so these tests exercise this file's own
// pure/list-only logic instead — name derivation, image/disk defaulting,
// Pod-resolution polling against the fake clientset's object tracker,
// Deployment-replica patching, and the PTY resize-queue adapter.

func TestEnvironmentName_IsDeterministicAndPrefixed(t *testing.T) {
	const envID = "aaaaaaaa-bbbb-cccc-dddd-eeeeeeeeeeee"
	got := environmentName(envID)
	want := "paca-env-" + envID
	if got != want {
		t.Errorf("environmentName(%q) = %q, want %q", envID, got, want)
	}
	if got2 := environmentName(envID); got2 != got {
		t.Errorf("environmentName is not deterministic: got %q then %q for the same input", got, got2)
	}
}

func TestEnvironmentName_DifferentEnvironmentsGetDifferentNames(t *testing.T) {
	a := environmentName("11111111-2222-3333-4444-555555555555")
	b := environmentName("66666666-7777-8888-9999-000000000000")
	if a == b {
		t.Errorf("environmentName produced the same name for two different environment IDs: %q", a)
	}
}

func TestResolveEnvironmentImage_UsesCfgImageWhenSet(t *testing.T) {
	got := resolveEnvironmentImage("ghcr.io/paca-ai/custom:v1", "ghcr.io/paca-ai/default:latest")
	if got != "ghcr.io/paca-ai/custom:v1" {
		t.Errorf("resolveEnvironmentImage = %q, want the explicit cfg.Image", got)
	}
}

func TestResolveEnvironmentImage_FallsBackWhenEmpty(t *testing.T) {
	got := resolveEnvironmentImage("", "ghcr.io/paca-ai/default:latest")
	if got != "ghcr.io/paca-ai/default:latest" {
		t.Errorf("resolveEnvironmentImage = %q, want the fallback platform default", got)
	}
}

func TestResolveEnvironmentDiskLimitGB_UsesPositiveCfgValue(t *testing.T) {
	if got := resolveEnvironmentDiskLimitGB(25); got != 25 {
		t.Errorf("resolveEnvironmentDiskLimitGB(25) = %d, want 25", got)
	}
}

func TestResolveEnvironmentDiskLimitGB_FallsBackWhenZeroOrNegative(t *testing.T) {
	if got := resolveEnvironmentDiskLimitGB(0); got != defaultDiskLimitGB {
		t.Errorf("resolveEnvironmentDiskLimitGB(0) = %d, want defaultDiskLimitGB (%d)", got, defaultDiskLimitGB)
	}
	if got := resolveEnvironmentDiskLimitGB(-5); got != defaultDiskLimitGB {
		t.Errorf("resolveEnvironmentDiskLimitGB(-5) = %d, want defaultDiskLimitGB (%d)", got, defaultDiskLimitGB)
	}
}

func TestEnvironmentResources_FallsBackToManagerDefaults(t *testing.T) {
	m := &Manager{
		cpuLimit:    resource.MustParse("2"),
		memoryLimit: resource.MustParse("4Gi"),
	}
	resources, err := m.environmentResources(sandbox.EnvironmentConfig{})
	if err != nil {
		t.Fatalf("environmentResources: %v", err)
	}
	if resources.Limits.Cpu().String() != "2" {
		t.Errorf("environmentResources CPU = %s, want manager default 2", resources.Limits.Cpu().String())
	}
	if resources.Limits.Memory().String() != "4Gi" {
		t.Errorf("environmentResources memory = %s, want manager default 4Gi", resources.Limits.Memory().String())
	}
}

func TestEnvironmentResources_UsesPerEnvironmentOverride(t *testing.T) {
	m := &Manager{
		cpuLimit:    resource.MustParse("2"),
		memoryLimit: resource.MustParse("4Gi"),
	}
	resources, err := m.environmentResources(sandbox.EnvironmentConfig{CPULimit: "4", MemoryLimit: "8Gi"})
	if err != nil {
		t.Fatalf("environmentResources: %v", err)
	}
	if resources.Requests.Cpu().String() != "4" {
		t.Errorf("environmentResources CPU = %s, want overridden 4", resources.Requests.Cpu().String())
	}
	if resources.Requests.Memory().String() != "8Gi" {
		t.Errorf("environmentResources memory = %s, want overridden 8Gi", resources.Requests.Memory().String())
	}
}

func TestEnvironmentResources_ErrorsOnUnparsableOverride(t *testing.T) {
	m := &Manager{cpuLimit: resource.MustParse("2"), memoryLimit: resource.MustParse("4Gi")}
	if _, err := m.environmentResources(sandbox.EnvironmentConfig{CPULimit: "not-a-quantity"}); err == nil {
		t.Error("environmentResources: expected an error for an unparsable CPULimit override, got nil")
	}
}

func envPodFixture(name, envDeploymentLabel string, phase corev1.PodPhase, ip string) *corev1.Pod {
	return &corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{
			Name:   name,
			Labels: map[string]string{environmentLabel: envDeploymentLabel},
		},
		Status: corev1.PodStatus{Phase: phase, PodIP: ip},
	}
}

func TestPodNameForEnvironment_ResolvesToTheDeploymentsPod(t *testing.T) {
	const backendRef = "paca-env-envA"
	m := managerWithPods("paca", envPodFixture("paca-env-envA-abcde", backendRef, corev1.PodRunning, "10.0.0.9"))

	got, err := m.podNameForEnvironment(context.Background(), backendRef)
	if err != nil {
		t.Fatalf("podNameForEnvironment: %v", err)
	}
	if got != "paca-env-envA-abcde" {
		t.Errorf("podNameForEnvironment = %q, want %q", got, "paca-env-envA-abcde")
	}
}

func TestPodNameForEnvironment_ErrorsWhenNoPodExists(t *testing.T) {
	m := managerWithPods("paca")

	if _, err := m.podNameForEnvironment(context.Background(), "paca-env-missing"); err == nil {
		t.Error("podNameForEnvironment: expected an error when no pod matches, got nil")
	}
}

// TestPodNameForEnvironment_SkipsTerminatingPodDuringRollout is a
// regression test for the exact transient-rollout case selectEnvironmentPod
// exists for: a Deployment update (e.g. ensureEnvironmentEnv's one-time
// GOOSE_PROVIDER backfill) can briefly leave both the old, terminating Pod
// and the new one sharing environmentLabel. List order isn't guaranteed,
// so this must actively filter the terminating one out rather than rely
// on happening to see the live one first.
func TestPodNameForEnvironment_SkipsTerminatingPodDuringRollout(t *testing.T) {
	const backendRef = "paca-env-envC"
	terminating := envPodFixture("paca-env-envC-old", backendRef, corev1.PodRunning, "10.0.0.1")
	deleting := metav1.NewTime(time.Now())
	terminating.DeletionTimestamp = &deleting
	live := envPodFixture("paca-env-envC-new", backendRef, corev1.PodRunning, "10.0.0.2")
	m := managerWithPods("paca", terminating, live)

	got, err := m.podNameForEnvironment(context.Background(), backendRef)
	if err != nil {
		t.Fatalf("podNameForEnvironment: %v", err)
	}
	if got != "paca-env-envC-new" {
		t.Errorf("podNameForEnvironment = %q, want the non-terminating pod %q", got, "paca-env-envC-new")
	}
}

// TestPodNameForEnvironment_PicksTheNewestRunningPodDuringRollout confirms
// the tie-break among multiple live-and-Running matches (both the old and
// new Pod briefly Running, neither terminating yet) deterministically
// picks the one the rollout is converging toward, not whichever the
// Kubernetes API happened to list first.
func TestPodNameForEnvironment_PicksTheNewestRunningPodDuringRollout(t *testing.T) {
	const backendRef = "paca-env-envD"
	older := envPodFixture("paca-env-envD-old", backendRef, corev1.PodRunning, "10.0.0.1")
	older.CreationTimestamp = metav1.NewTime(time.Now().Add(-time.Hour))
	newer := envPodFixture("paca-env-envD-new", backendRef, corev1.PodRunning, "10.0.0.2")
	newer.CreationTimestamp = metav1.NewTime(time.Now())
	m := managerWithPods("paca", older, newer)

	got, err := m.podNameForEnvironment(context.Background(), backendRef)
	if err != nil {
		t.Fatalf("podNameForEnvironment: %v", err)
	}
	if got != "paca-env-envD-new" {
		t.Errorf("podNameForEnvironment = %q, want the newer pod %q", got, "paca-env-envD-new")
	}
}

// TestPodNameForEnvironment_ErrorsWhenOnlyMatchIsNotRunning guards against
// routing an exec/copy/attach at a Pod that's merely Pending (not yet
// running the actual container) — a clear "no pod found" error is more
// useful than one that looks resolved but fails on the very next call.
func TestPodNameForEnvironment_ErrorsWhenOnlyMatchIsNotRunning(t *testing.T) {
	const backendRef = "paca-env-envE"
	m := managerWithPods("paca", envPodFixture("paca-env-envE-pending", backendRef, corev1.PodPending, ""))

	if _, err := m.podNameForEnvironment(context.Background(), backendRef); err == nil {
		t.Error("podNameForEnvironment: expected an error when the only matching pod isn't Running, got nil")
	}
}

func TestWaitForPodIP_ResolvesEnvironmentSelector(t *testing.T) {
	// waitForPodIP itself is generic (see its own doc comment in
	// manager.go) — this confirms it works with environmentLabel's
	// selector shape too, not just a Job's job-name one.
	const backendRef = "paca-env-envB"
	m := managerWithPods("paca", envPodFixture("paca-env-envB-x1", backendRef, corev1.PodRunning, "10.0.0.7"))

	podName, podIP, err := m.waitForPodIP(context.Background(), environmentLabel+"="+backendRef)
	if err != nil {
		t.Fatalf("waitForPodIP: %v", err)
	}
	if podName != "paca-env-envB-x1" || podIP != "10.0.0.7" {
		t.Errorf("waitForPodIP = (%q, %q), want (%q, %q)", podName, podIP, "paca-env-envB-x1", "10.0.0.7")
	}
}

func managerWithDeployment(namespace string, dep *appsv1.Deployment) *Manager {
	clientset := fake.NewClientset()
	if _, err := clientset.AppsV1().Deployments(namespace).Create(context.Background(), dep, metav1.CreateOptions{}); err != nil {
		panic(err)
	}
	return &Manager{clientset: clientset, namespace: namespace}
}

func deploymentFixture(name string, replicas int32) *appsv1.Deployment {
	return &appsv1.Deployment{
		ObjectMeta: metav1.ObjectMeta{Name: name},
		Spec: appsv1.DeploymentSpec{
			Replicas: ptr.To(replicas),
			Selector: &metav1.LabelSelector{MatchLabels: map[string]string{environmentLabel: name}},
			Template: corev1.PodTemplateSpec{
				ObjectMeta: metav1.ObjectMeta{Labels: map[string]string{environmentLabel: name}},
				Spec:       corev1.PodSpec{Containers: []corev1.Container{{Name: containerName, Image: "img"}}},
			},
		},
	}
}

func TestScaleDeployment_SetsReplicas(t *testing.T) {
	const name = "paca-env-scale1"
	m := managerWithDeployment("paca", deploymentFixture(name, 0))

	if err := m.scaleDeployment(context.Background(), name, 1); err != nil {
		t.Fatalf("scaleDeployment: %v", err)
	}

	got, err := m.clientset.AppsV1().Deployments("paca").Get(context.Background(), name, metav1.GetOptions{})
	if err != nil {
		t.Fatalf("get deployment: %v", err)
	}
	if got.Spec.Replicas == nil || *got.Spec.Replicas != 1 {
		t.Errorf("deployment replicas after scaleDeployment = %v, want 1", got.Spec.Replicas)
	}
}

// TestScaleDeployment_IsIdempotentWhenAlreadyAtTargetReplicas covers the
// StartEnvironment-called-twice case its own doc comment describes as
// safe: patching replicas to a value it's already at must not error and
// must leave the Deployment's Pod template (the only thing that could
// trigger a Pod restart) untouched.
func TestScaleDeployment_IsIdempotentWhenAlreadyAtTargetReplicas(t *testing.T) {
	const name = "paca-env-scale2"
	m := managerWithDeployment("paca", deploymentFixture(name, 1))

	beforeTemplate := deploymentFixture(name, 1).Spec.Template

	if err := m.scaleDeployment(context.Background(), name, 1); err != nil {
		t.Fatalf("first scaleDeployment(1): %v", err)
	}
	if err := m.scaleDeployment(context.Background(), name, 1); err != nil {
		t.Fatalf("second scaleDeployment(1): %v", err)
	}

	got, err := m.clientset.AppsV1().Deployments("paca").Get(context.Background(), name, metav1.GetOptions{})
	if err != nil {
		t.Fatalf("get deployment: %v", err)
	}
	if got.Spec.Replicas == nil || *got.Spec.Replicas != 1 {
		t.Errorf("deployment replicas after repeated scaleDeployment(1) = %v, want 1", got.Spec.Replicas)
	}
	if len(got.Spec.Template.Spec.Containers) != len(beforeTemplate.Spec.Containers) ||
		got.Spec.Template.Spec.Containers[0].Image != beforeTemplate.Spec.Containers[0].Image {
		t.Errorf("scaleDeployment must not touch spec.template — got %+v, want unchanged %+v",
			got.Spec.Template.Spec.Containers, beforeTemplate.Spec.Containers)
	}
}

func TestScaleDeployment_ErrorsWhenDeploymentMissing(t *testing.T) {
	m := managerWithPods("paca") // fake clientset, no deployments created

	if err := m.scaleDeployment(context.Background(), "paca-env-missing", 1); err == nil {
		t.Error("scaleDeployment: expected an error for a nonexistent deployment, got nil")
	}
}

func TestDeleteEnvironment_DeletesDeploymentAndPVC(t *testing.T) {
	const name = "paca-env-del1"
	clientset := fake.NewClientset()
	m := &Manager{clientset: clientset, namespace: "paca"}
	if _, err := clientset.AppsV1().Deployments("paca").Create(context.Background(), deploymentFixture(name, 1), metav1.CreateOptions{}); err != nil {
		t.Fatalf("seed deployment: %v", err)
	}
	pvc := &corev1.PersistentVolumeClaim{ObjectMeta: metav1.ObjectMeta{Name: name}}
	if _, err := clientset.CoreV1().PersistentVolumeClaims("paca").Create(context.Background(), pvc, metav1.CreateOptions{}); err != nil {
		t.Fatalf("seed pvc: %v", err)
	}

	if err := m.DeleteEnvironment(context.Background(), name, name); err != nil {
		t.Fatalf("DeleteEnvironment: %v", err)
	}

	if _, err := clientset.AppsV1().Deployments("paca").Get(context.Background(), name, metav1.GetOptions{}); err == nil {
		t.Error("DeleteEnvironment: deployment still exists after delete")
	}
	if _, err := clientset.CoreV1().PersistentVolumeClaims("paca").Get(context.Background(), name, metav1.GetOptions{}); err == nil {
		t.Error("DeleteEnvironment: pvc still exists after delete")
	}
}

// TestDeleteEnvironment_IsIdempotentOnAlreadyDeletedObjects mirrors
// deleteJob's own "already-gone is not an error" stance (manager.go) — a
// caller retrying DeleteEnvironment after a partial failure must not get
// a spurious NotFound error for whichever object it already removed.
func TestDeleteEnvironment_IsIdempotentOnAlreadyDeletedObjects(t *testing.T) {
	m := managerWithPods("paca") // nothing seeded at all

	if err := m.DeleteEnvironment(context.Background(), "paca-env-nope", "paca-env-nope"); err != nil {
		t.Errorf("DeleteEnvironment on already-gone objects = %v, want nil", err)
	}
}

func TestDiagnoseUnreadyEnvironment_ReportsPodNameAndPhase(t *testing.T) {
	const backendRef = "paca-env-envC"
	m := managerWithPods("paca", envPodFixture("paca-env-envC-zz", backendRef, corev1.PodPending, ""))

	got := m.diagnoseUnreadyEnvironment(context.Background(), backendRef)
	if !strings.Contains(got, "paca-env-envC-zz") {
		t.Errorf("diagnoseUnreadyEnvironment = %q, want it to mention the pod name", got)
	}
	if !strings.Contains(got, "Pending") {
		t.Errorf("diagnoseUnreadyEnvironment = %q, want it to mention the pod phase", got)
	}
}

func TestDiagnoseUnreadyEnvironment_ReportsWhenNoPodFound(t *testing.T) {
	m := managerWithPods("paca")

	got := m.diagnoseUnreadyEnvironment(context.Background(), "paca-env-missing")
	if !strings.Contains(got, "no pod found") {
		t.Errorf("diagnoseUnreadyEnvironment = %q, want it to say no pod was found", got)
	}
}

func TestResizeQueue_TranslatesSize(t *testing.T) {
	ch := make(chan sandbox.TermSize, 1)
	ch <- sandbox.TermSize{Rows: 24, Cols: 80}
	q := &resizeQueue{ctx: context.Background(), resize: ch}

	got := q.Next()
	if got == nil {
		t.Fatal("resizeQueue.Next() = nil, want a TerminalSize")
	}
	if got.Width != 80 || got.Height != 24 {
		t.Errorf("resizeQueue.Next() = %+v, want Width=80 Height=24", got)
	}
}

func TestResizeQueue_ReturnsNilWhenChannelCloses(t *testing.T) {
	ch := make(chan sandbox.TermSize)
	close(ch)
	q := &resizeQueue{ctx: context.Background(), resize: ch}

	if got := q.Next(); got != nil {
		t.Errorf("resizeQueue.Next() on a closed channel = %+v, want nil", got)
	}
}

func TestResizeQueue_ReturnsNilWhenContextDone(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	ch := make(chan sandbox.TermSize)
	q := &resizeQueue{ctx: ctx, resize: ch}

	done := make(chan *remotecommand.TerminalSize, 1)
	go func() {
		done <- q.Next()
	}()

	select {
	case got := <-done:
		if got != nil {
			t.Errorf("resizeQueue.Next() with a cancelled context = %+v, want nil", got)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("resizeQueue.Next() did not return promptly when ctx was already cancelled")
	}
}

func TestEnvironmentServicePortName_SSHGetsAFixedName(t *testing.T) {
	if got := environmentServicePortName(sandbox.EnvironmentSSHPort); got != "ssh" {
		t.Errorf("environmentServicePortName(%d) = %q, want \"ssh\"", sandbox.EnvironmentSSHPort, got)
	}
}

func TestEnvironmentServicePortName_ForwardsAreNamedByContainerPort(t *testing.T) {
	if got := environmentServicePortName(3000); got != "pf-3000" {
		t.Errorf("environmentServicePortName(3000) = %q, want \"pf-3000\"", got)
	}
}

func TestEnvironmentServicePorts_BuildsOneEntryPerMapping(t *testing.T) {
	ports := environmentServicePorts([]sandbox.PortMapping{
		{ContainerPort: sandbox.EnvironmentSSHPort, HostPort: 22001},
		{ContainerPort: 3000, HostPort: 30001},
	})

	if len(ports) != 2 {
		t.Fatalf("environmentServicePorts returned %d entries, want 2", len(ports))
	}
	if ports[0].Name != "ssh" || ports[0].NodePort != 22001 || ports[0].Port != int32(sandbox.EnvironmentSSHPort) {
		t.Errorf("ports[0] = %+v, want ssh entry on 22001", ports[0])
	}
	if ports[1].Name != "pf-3000" || ports[1].NodePort != 30001 || ports[1].Port != 3000 {
		t.Errorf("ports[1] = %+v, want pf-3000 entry on 30001", ports[1])
	}
}

func managerWithNamespace(namespace string) *Manager {
	return &Manager{clientset: fake.NewClientset(), namespace: namespace}
}

// TestEnsureEnvironmentService_CreatesWhenMissing verifies a brand-new
// environment (CreateEnvironment's own call site) gets a NodePort Service
// with the given mappings when none exists yet.
func TestEnsureEnvironmentService_CreatesWhenMissing(t *testing.T) {
	const name = "paca-env-svc1"
	m := managerWithNamespace("paca")
	labels := map[string]string{environmentLabel: name}

	err := m.ensureEnvironmentService(context.Background(), name, labels, []sandbox.PortMapping{
		{ContainerPort: sandbox.EnvironmentSSHPort, HostPort: 22001},
	})
	if err != nil {
		t.Fatalf("ensureEnvironmentService: %v", err)
	}

	svc, err := m.clientset.CoreV1().Services("paca").Get(context.Background(), name, metav1.GetOptions{})
	if err != nil {
		t.Fatalf("get service: %v", err)
	}
	if svc.Spec.Type != corev1.ServiceTypeNodePort {
		t.Errorf("service type = %v, want NodePort", svc.Spec.Type)
	}
	if len(svc.Spec.Ports) != 1 || svc.Spec.Ports[0].NodePort != 22001 {
		t.Errorf("service ports = %+v, want one entry with NodePort 22001", svc.Spec.Ports)
	}
}

// TestEnsureEnvironmentService_PatchesPortsWhenExists verifies calling it
// again with a different mapping set (the RestartEnvironmentPorts case —
// a user added a forward) replaces spec.ports wholesale rather than
// erroring on an already-existing Service.
func TestEnsureEnvironmentService_PatchesPortsWhenExists(t *testing.T) {
	const name = "paca-env-svc2"
	m := managerWithNamespace("paca")
	labels := map[string]string{environmentLabel: name}
	ctx := context.Background()

	if err := m.ensureEnvironmentService(ctx, name, labels, []sandbox.PortMapping{
		{ContainerPort: sandbox.EnvironmentSSHPort, HostPort: 22001},
	}); err != nil {
		t.Fatalf("initial ensureEnvironmentService: %v", err)
	}

	if err := m.ensureEnvironmentService(ctx, name, labels, []sandbox.PortMapping{
		{ContainerPort: sandbox.EnvironmentSSHPort, HostPort: 22001},
		{ContainerPort: 3000, HostPort: 30001},
	}); err != nil {
		t.Fatalf("second ensureEnvironmentService: %v", err)
	}

	svc, err := m.clientset.CoreV1().Services("paca").Get(ctx, name, metav1.GetOptions{})
	if err != nil {
		t.Fatalf("get service: %v", err)
	}
	if len(svc.Spec.Ports) != 2 {
		t.Fatalf("service ports after patch = %+v, want 2 entries", svc.Spec.Ports)
	}
}

// TestEnsureEnvironmentService_DeletesWhenMappingsEmpty verifies the
// "user deleted their only forward and SSH isn't configured" case: an
// existing Service is removed rather than left with an invalid empty
// spec.ports.
func TestEnsureEnvironmentService_DeletesWhenMappingsEmpty(t *testing.T) {
	const name = "paca-env-svc3"
	m := managerWithNamespace("paca")
	labels := map[string]string{environmentLabel: name}
	ctx := context.Background()

	if err := m.ensureEnvironmentService(ctx, name, labels, []sandbox.PortMapping{
		{ContainerPort: sandbox.EnvironmentSSHPort, HostPort: 22001},
	}); err != nil {
		t.Fatalf("initial ensureEnvironmentService: %v", err)
	}

	if err := m.ensureEnvironmentService(ctx, name, labels, nil); err != nil {
		t.Fatalf("ensureEnvironmentService with empty mappings: %v", err)
	}

	if _, err := m.clientset.CoreV1().Services("paca").Get(ctx, name, metav1.GetOptions{}); err == nil {
		t.Error("service still exists after ensureEnvironmentService with empty mappings, want it deleted")
	}
}

// TestEnsureEnvironmentService_NoopWhenAlreadyAbsentAndMappingsEmpty
// verifies DeleteEnvironment's own call site (an environment that never
// had any ports configured at all) doesn't error just because there was
// never a Service to delete.
func TestEnsureEnvironmentService_NoopWhenAlreadyAbsentAndMappingsEmpty(t *testing.T) {
	m := managerWithNamespace("paca")

	if err := m.ensureEnvironmentService(context.Background(), "paca-env-svc4", nil, nil); err != nil {
		t.Errorf("ensureEnvironmentService on a never-created service = %v, want nil error", err)
	}
}

// deploymentFixtureWithEnv mirrors deploymentFixture but lets a test set
// the container's own starting Env — what ensureEnvironmentEnv reads to
// decide whether GOOSE_PROVIDER still needs backfilling.
func deploymentFixtureWithEnv(name string, env []corev1.EnvVar) *appsv1.Deployment {
	dep := deploymentFixture(name, 1)
	dep.Spec.Template.Spec.Containers[0].Env = env
	return dep
}

// TestEnsureEnvironmentEnv_BackfillsMissingProvider covers the actual bug
// this method fixes: a Deployment created by handleCreateEnvironment (no
// agent/LLM context) never got GOOSE_PROVIDER, so goose serve fails every
// session/new until the first conversation attach backfills it here.
func TestEnsureEnvironmentEnv_BackfillsMissingProvider(t *testing.T) {
	const name = "paca-env-env1"
	m := managerWithDeployment("paca", deploymentFixtureWithEnv(name, nil))

	cfg := sandbox.EnvironmentConfig{Env: map[string]string{
		"GOOSE_PROVIDER":    "anthropic",
		"GOOSE_MODEL":       "claude-sonnet-5",
		"ANTHROPIC_API_KEY": "sk-test",
	}}
	if err := m.ensureEnvironmentEnv(context.Background(), name, cfg); err != nil {
		t.Fatalf("ensureEnvironmentEnv: %v", err)
	}

	got, err := m.clientset.AppsV1().Deployments("paca").Get(context.Background(), name, metav1.GetOptions{})
	if err != nil {
		t.Fatalf("get deployment: %v", err)
	}
	gotEnv := map[string]string{}
	for _, ev := range got.Spec.Template.Spec.Containers[0].Env {
		gotEnv[ev.Name] = ev.Value
	}
	for k, want := range cfg.Env {
		if gotEnv[k] != want {
			t.Errorf("deployment env[%q] = %q, want %q", k, gotEnv[k], want)
		}
	}
}

// TestEnsureEnvironmentEnv_NoopWhenProviderAlreadyPresent verifies the
// "fixed for the environment's whole life" semantic: once GOOSE_PROVIDER
// is set, a later conversation attach from a different agent (a different
// provider in cfg.Env) must not overwrite it — the existing value wins,
// unchanged.
func TestEnsureEnvironmentEnv_NoopWhenProviderAlreadyPresent(t *testing.T) {
	const name = "paca-env-env2"
	existing := []corev1.EnvVar{{Name: "GOOSE_PROVIDER", Value: "anthropic"}}
	m := managerWithDeployment("paca", deploymentFixtureWithEnv(name, existing))

	cfg := sandbox.EnvironmentConfig{Env: map[string]string{"GOOSE_PROVIDER": "openai"}}
	if err := m.ensureEnvironmentEnv(context.Background(), name, cfg); err != nil {
		t.Fatalf("ensureEnvironmentEnv: %v", err)
	}

	got, err := m.clientset.AppsV1().Deployments("paca").Get(context.Background(), name, metav1.GetOptions{})
	if err != nil {
		t.Fatalf("get deployment: %v", err)
	}
	gotEnv := got.Spec.Template.Spec.Containers[0].Env
	if len(gotEnv) != 1 || gotEnv[0].Name != "GOOSE_PROVIDER" || gotEnv[0].Value != "anthropic" {
		t.Errorf("deployment env after ensureEnvironmentEnv = %+v, want unchanged [GOOSE_PROVIDER=anthropic]", gotEnv)
	}
}

// TestEnsureEnvironmentEnv_NoopWhenCfgHasNoProvider covers the ephemeral/
// unconfigured case (e.g. a caller that never set up LLM env at all) —
// nothing to backfill, so the Deployment must be left untouched.
func TestEnsureEnvironmentEnv_NoopWhenCfgHasNoProvider(t *testing.T) {
	const name = "paca-env-env3"
	m := managerWithDeployment("paca", deploymentFixtureWithEnv(name, nil))

	if err := m.ensureEnvironmentEnv(context.Background(), name, sandbox.EnvironmentConfig{}); err != nil {
		t.Fatalf("ensureEnvironmentEnv: %v", err)
	}

	got, err := m.clientset.AppsV1().Deployments("paca").Get(context.Background(), name, metav1.GetOptions{})
	if err != nil {
		t.Fatalf("get deployment: %v", err)
	}
	if len(got.Spec.Template.Spec.Containers[0].Env) != 0 {
		t.Errorf("deployment env after ensureEnvironmentEnv with no cfg.Env = %+v, want empty", got.Spec.Template.Spec.Containers[0].Env)
	}
}

// TestEnsureEnvironmentInfraEnv_NoopWhenCfgHasNoEnv guards against
// handleStartEnvironment's plain restart (whose EnvironmentConfig never
// sets Env at all — see its own doc comment) silently wiping
// pacaInfraEnvKeys (PACA_API_KEY, GOOSE_PATH_ROOT, etc.) off an
// already-configured Deployment: a nil/empty cfg.Env must be treated as
// "nothing to reconcile", not "clear every key" (the staleness diff's
// cfg.Env[key] != existing[key] would otherwise see every key as newly
// stale and delete it). The Deployment here already carries
// GOOSE_PATH_ROOT and PACA_API_KEY, mirroring a container this PR already
// backfilled once; it must come back unchanged.
func TestEnsureEnvironmentInfraEnv_NoopWhenCfgHasNoEnv(t *testing.T) {
	const name = "paca-env-env4"
	existing := []corev1.EnvVar{
		{Name: "PACA_API_KEY", Value: "secret"},
		{Name: "GOOSE_PATH_ROOT", Value: "/home/paca/workspaces/.goose"},
	}
	m := managerWithDeployment("paca", deploymentFixtureWithEnv(name, existing))

	if err := m.ensureEnvironmentInfraEnv(context.Background(), name, sandbox.EnvironmentConfig{}); err != nil {
		t.Fatalf("ensureEnvironmentInfraEnv: %v", err)
	}

	got, err := m.clientset.AppsV1().Deployments("paca").Get(context.Background(), name, metav1.GetOptions{})
	if err != nil {
		t.Fatalf("get deployment: %v", err)
	}
	gotEnv := got.Spec.Template.Spec.Containers[0].Env
	if len(gotEnv) != len(existing) {
		t.Fatalf("deployment env after ensureEnvironmentInfraEnv with no cfg.Env = %+v, want unchanged %+v", gotEnv, existing)
	}
	for i, ev := range existing {
		if gotEnv[i] != ev {
			t.Errorf("deployment env[%d] after ensureEnvironmentInfraEnv with no cfg.Env = %+v, want unchanged %+v", i, gotEnv[i], ev)
		}
	}
}

// TestBuildEnvironmentDeployment_CarriesCoreFieldsForwardFromCfg confirms
// the CreateEnvironment/recreateGoneEnvironmentDeployment extraction
// (buildEnvironmentDeployment) preserves the object shape CreateEnvironment
// built inline before that extraction: the resolved image, cfg.Env plus
// the injected secret-key env var, and the workspace volume mount pointing
// at name's own PVC. Calls buildEnvironmentDeployment directly — it never
// touches m.clientset, so no fake clientset is needed at all.
func TestBuildEnvironmentDeployment_CarriesCoreFieldsForwardFromCfg(t *testing.T) {
	const name = "paca-env-build1"
	m := &Manager{namespace: "paca", agentServerImage: "paca/agent-server:pinned"}
	cfg := sandbox.EnvironmentConfig{SecretKey: "sk-test", Env: map[string]string{"FOO": "bar"}}

	dep := m.buildEnvironmentDeployment(name, cfg, corev1.ResourceRequirements{})

	if dep.Name != name || dep.Namespace != "paca" {
		t.Errorf("deployment ObjectMeta = {Name:%q Namespace:%q}, want {Name:%q Namespace:%q}", dep.Name, dep.Namespace, name, "paca")
	}
	if len(dep.Spec.Template.Spec.Containers) != 1 {
		t.Fatalf("deployment containers = %d, want 1 (no dind sidecar without DockerEnabled)", len(dep.Spec.Template.Spec.Containers))
	}
	container := dep.Spec.Template.Spec.Containers[0]
	if container.Image != "paca/agent-server:pinned" {
		t.Errorf("container image = %q, want the resolved default %q", container.Image, "paca/agent-server:pinned")
	}
	gotEnv := map[string]string{}
	for _, ev := range container.Env {
		gotEnv[ev.Name] = ev.Value
	}
	if gotEnv["FOO"] != "bar" {
		t.Errorf("container env[FOO] = %q, want %q (cfg.Env must carry through)", gotEnv["FOO"], "bar")
	}
	if gotEnv["GOOSE_SERVER__SECRET_KEY"] != "sk-test" {
		t.Errorf("container env[GOOSE_SERVER__SECRET_KEY] = %q, want cfg.SecretKey %q", gotEnv["GOOSE_SERVER__SECRET_KEY"], "sk-test")
	}
	if len(dep.Spec.Template.Spec.Volumes) != 1 || dep.Spec.Template.Spec.Volumes[0].PersistentVolumeClaim == nil ||
		dep.Spec.Template.Spec.Volumes[0].PersistentVolumeClaim.ClaimName != name {
		t.Errorf("deployment volume = %+v, want a single volume claiming PVC %q", dep.Spec.Template.Spec.Volumes, name)
	}
}

// TestBuildEnvironmentDeployment_AddsDindSidecarWhenDockerEnabled confirms
// the dind sidecar (and DOCKER_HOST pointing at it) is only added when
// cfg.DockerEnabled is set — the same conditional CreateEnvironment
// applied inline before the extraction.
func TestBuildEnvironmentDeployment_AddsDindSidecarWhenDockerEnabled(t *testing.T) {
	const name = "paca-env-build2"
	m := &Manager{namespace: "paca", agentServerImage: "paca/agent-server:pinned"}
	cfg := sandbox.EnvironmentConfig{SecretKey: "sk-test", DockerEnabled: true}

	dep := m.buildEnvironmentDeployment(name, cfg, corev1.ResourceRequirements{})

	if len(dep.Spec.Template.Spec.Containers) != 2 {
		t.Fatalf("deployment containers = %d, want 2 (primary + dind sidecar) when DockerEnabled", len(dep.Spec.Template.Spec.Containers))
	}
	gotEnv := map[string]string{}
	for _, ev := range dep.Spec.Template.Spec.Containers[0].Env {
		gotEnv[ev.Name] = ev.Value
	}
	if gotEnv["DOCKER_HOST"] != "tcp://127.0.0.1:2375" {
		t.Errorf("container env[DOCKER_HOST] = %q, want tcp://127.0.0.1:2375 when DockerEnabled", gotEnv["DOCKER_HOST"])
	}
}

// TestRecreateGoneEnvironmentDeployment_ErrorsWhenPVCAlsoGone covers the
// terminal case: a Deployment removed outside of Paca whose PVC is also
// gone has no data left to recover. This must return an error wrapping
// sandbox.ErrEnvironmentGone — the same error StartEnvironment's caller
// used to return unconditionally for every gone-Deployment case — rather
// than silently letting Kubernetes auto-provision a fresh empty PVC under
// the same name, which would misrepresent real data loss as a successful
// resume.
func TestRecreateGoneEnvironmentDeployment_ErrorsWhenPVCAlsoGone(t *testing.T) {
	m := managerWithPods("paca") // fake clientset, no deployments or PVCs seeded

	_, err := m.recreateGoneEnvironmentDeployment(context.Background(), sandbox.EnvironmentConfig{EnvironmentID: "gone-envid"})
	if !errors.Is(err, sandbox.ErrEnvironmentGone) {
		t.Errorf("recreateGoneEnvironmentDeployment with no PVC = %v, want an error wrapping sandbox.ErrEnvironmentGone", err)
	}
}

// TestRecreateGoneEnvironmentDeployment_ProceedsPastGoneCheckWhenPVCSurvives
// covers the actual self-heal path: a Deployment removed outside of Paca
// whose PVC survives must not take the ErrEnvironmentGone shortcut above.
// Full CreateEnvironment/StartEnvironment-style coverage needs a real Pod
// to actually get an IP (see this file's own package-level doc comment),
// which a fake clientset can't serve, so the context is cancelled up front
// — the same technique TestWaitForPodIP_ReturnsContextErrorWhenCancelled
// already establishes — so the later waitForPodIP call fails fast via
// ctx.Done() instead of waiting out its full poll timeout. A bare
// context.Canceled can only surface through this call chain once the PVC
// check has already passed and the Deployment has already been
// (re)created: that's what this test actually verifies, not the
// cancellation itself.
func TestRecreateGoneEnvironmentDeployment_ProceedsPastGoneCheckWhenPVCSurvives(t *testing.T) {
	const envID = "recreate1"
	name := environmentName(envID)
	clientset := fake.NewClientset()
	m := &Manager{clientset: clientset, namespace: "paca", agentServerImage: "paca/agent-server:pinned"}
	pvc := &corev1.PersistentVolumeClaim{ObjectMeta: metav1.ObjectMeta{Name: name}}
	if _, err := clientset.CoreV1().PersistentVolumeClaims("paca").Create(context.Background(), pvc, metav1.CreateOptions{}); err != nil {
		t.Fatalf("seed pvc: %v", err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	_, err := m.recreateGoneEnvironmentDeployment(ctx, sandbox.EnvironmentConfig{EnvironmentID: envID, SecretKey: "sk-test"})
	if errors.Is(err, sandbox.ErrEnvironmentGone) {
		t.Fatalf("recreateGoneEnvironmentDeployment with a surviving PVC returned ErrEnvironmentGone: %v", err)
	}
	if !errors.Is(err, context.Canceled) {
		t.Errorf("recreateGoneEnvironmentDeployment with a cancelled context = %v, want it to reach the pod-wait step and fail via context.Canceled", err)
	}
}

// TestEnsureEnvironmentInfraEnv_RefreshesGooseModelForSameProvider guards the
// bug where editing an agent's model (cli_model) never reached a static
// environment: GOOSE_MODEL was frozen at first attach, so a bad model could
// not be fixed. With a matching GOOSE_PROVIDER it must be replaced, while
// GOOSE_PROVIDER itself stays untouched.
func TestEnsureEnvironmentInfraEnv_RefreshesGooseModelForSameProvider(t *testing.T) {
	const name = "paca-env-env5"
	m := managerWithDeployment("paca", deploymentFixtureWithEnv(name, []corev1.EnvVar{
		{Name: "GOOSE_PROVIDER", Value: "codex-acp"},
		{Name: "GOOSE_MODEL", Value: "old-model"},
	}))

	cfg := sandbox.EnvironmentConfig{Env: map[string]string{"GOOSE_PROVIDER": "codex-acp", "GOOSE_MODEL": "gpt-6-luna"}}
	if err := m.ensureEnvironmentInfraEnv(context.Background(), name, cfg); err != nil {
		t.Fatalf("ensureEnvironmentInfraEnv: %v", err)
	}
	if got := deploymentEnvMap(t, m, name); got["GOOSE_MODEL"] != "gpt-6-luna" || got["GOOSE_PROVIDER"] != "codex-acp" {
		t.Errorf("env = %v, want GOOSE_MODEL=gpt-6-luna and GOOSE_PROVIDER=codex-acp", got)
	}
}

// TestEnsureEnvironmentInfraEnv_KeepsGooseModelForDifferentProvider: a model
// id from another provider's agent must never be applied to the provider the
// environment is frozen to.
func TestEnsureEnvironmentInfraEnv_KeepsGooseModelForDifferentProvider(t *testing.T) {
	const name = "paca-env-env6"
	m := managerWithDeployment("paca", deploymentFixtureWithEnv(name, []corev1.EnvVar{
		{Name: "GOOSE_PROVIDER", Value: "codex-acp"},
		{Name: "GOOSE_MODEL", Value: "gpt-6-luna"},
	}))

	cfg := sandbox.EnvironmentConfig{Env: map[string]string{"GOOSE_PROVIDER": "anthropic", "GOOSE_MODEL": "claude-x"}}
	if err := m.ensureEnvironmentInfraEnv(context.Background(), name, cfg); err != nil {
		t.Fatalf("ensureEnvironmentInfraEnv: %v", err)
	}
	if got := deploymentEnvMap(t, m, name); got["GOOSE_MODEL"] != "gpt-6-luna" || got["GOOSE_PROVIDER"] != "codex-acp" {
		t.Errorf("env = %v, want frozen GOOSE_PROVIDER=codex-acp/GOOSE_MODEL=gpt-6-luna", got)
	}
}

func deploymentEnvMap(t *testing.T, m *Manager, name string) map[string]string {
	t.Helper()
	got, err := m.clientset.AppsV1().Deployments("paca").Get(context.Background(), name, metav1.GetOptions{})
	if err != nil {
		t.Fatalf("get deployment: %v", err)
	}
	out := map[string]string{}
	for _, ev := range got.Spec.Template.Spec.Containers[0].Env {
		out[ev.Name] = ev.Value
	}
	return out
}

// envMapOf reads backendRef's Deployment container env into a map.
func envMapOf(t *testing.T, m *Manager, name string) map[string]string {
	t.Helper()
	got, err := m.clientset.AppsV1().Deployments(m.namespace).Get(context.Background(), name, metav1.GetOptions{})
	if err != nil {
		t.Fatalf("get deployment: %v", err)
	}
	out := map[string]string{}
	for _, ev := range got.Spec.Template.Spec.Containers[0].Env {
		out[ev.Name] = ev.Value
	}
	return out
}

// TestEnsureEnvironmentInfraEnv_RefreshesSameProviderLLMKeys pins the fix
// for a static environment that fails every attach with "Authentication
// required": the Pod keeps whatever model, key and base URL it was created
// with while the agent row has moved on, so the next start must reconcile
// all three — a rotated key is the case that actually breaks the turn.
func TestEnsureEnvironmentInfraEnv_RefreshesSameProviderLLMKeys(t *testing.T) {
	const name = "paca-env-env5"
	existing := []corev1.EnvVar{
		{Name: "GOOSE_PROVIDER", Value: "openai"},
		{Name: "GOOSE_MODEL", Value: "old-model"},
		{Name: "OPENAI_API_KEY", Value: "sk-revoked"},
		{Name: "OPENAI_HOST", Value: "https://gateway.example"},
		{Name: "GITHUB_TOKEN", Value: "gh-keep"},
	}
	m := managerWithDeployment("paca", deploymentFixtureWithEnv(name, existing))

	cfg := sandbox.EnvironmentConfig{
		Env: map[string]string{
			"GOOSE_PROVIDER": "openai",
			"GOOSE_MODEL":    "new-model",
			"OPENAI_API_KEY": "sk-fresh",
			"OPENAI_HOST":    "https://ollama.com",
			"PACA_API_KEY":   "paca-key",
			"GITHUB_TOKEN":   "gh-keep",
		},
		LLMKeyEnvVar: "OPENAI_API_KEY",
	}
	if err := m.ensureEnvironmentInfraEnv(context.Background(), name, cfg); err != nil {
		t.Fatalf("ensureEnvironmentInfraEnv: %v", err)
	}

	got := envMapOf(t, m, name)
	for k, want := range cfg.Env {
		if got[k] != want {
			t.Errorf("deployment env[%q] = %q, want %q", k, got[k], want)
		}
	}
	if got["GITHUB_TOKEN"] != "gh-keep" {
		t.Errorf("deployment env[GITHUB_TOKEN] = %q, want the user env var left alone", got["GITHUB_TOKEN"])
	}
}

// TestEnsureEnvironmentInfraEnv_LeavesLLMKeysWhenProviderDiffers is the
// other half of the gate: a model id, key var and base URL belonging to a
// different provider than the one the Pod is frozen to are meaningless
// there, so they must not be applied — only the PACA_* keys reconcile.
func TestEnsureEnvironmentInfraEnv_LeavesLLMKeysWhenProviderDiffers(t *testing.T) {
	const name = "paca-env-env6"
	existing := []corev1.EnvVar{
		{Name: "GOOSE_PROVIDER", Value: "openai"},
		{Name: "GOOSE_MODEL", Value: "frozen-model"},
		{Name: "OPENAI_API_KEY", Value: "sk-frozen"},
		{Name: "OPENAI_HOST", Value: "https://ollama.com"},
	}
	m := managerWithDeployment("paca", deploymentFixtureWithEnv(name, existing))

	cfg := sandbox.EnvironmentConfig{
		Env: map[string]string{
			"GOOSE_PROVIDER":    "anthropic",
			"GOOSE_MODEL":       "claude-sonnet-5",
			"ANTHROPIC_API_KEY": "sk-ant",
			"PACA_API_KEY":      "paca-key",
		},
		LLMKeyEnvVar: "ANTHROPIC_API_KEY",
	}
	if err := m.ensureEnvironmentInfraEnv(context.Background(), name, cfg); err != nil {
		t.Fatalf("ensureEnvironmentInfraEnv: %v", err)
	}

	got := envMapOf(t, m, name)
	for k, want := range map[string]string{
		"GOOSE_PROVIDER": "openai",
		"GOOSE_MODEL":    "frozen-model",
		"OPENAI_API_KEY": "sk-frozen",
		"OPENAI_HOST":    "https://ollama.com",
		"PACA_API_KEY":   "paca-key",
	} {
		if got[k] != want {
			t.Errorf("deployment env[%q] = %q, want %q", k, got[k], want)
		}
	}
	if _, ok := got["ANTHROPIC_API_KEY"]; ok {
		t.Errorf("deployment env[ANTHROPIC_API_KEY] = %q, want it absent (another provider's key var)", got["ANTHROPIC_API_KEY"])
	}
}

// Conversation-scoped keys of the paca MCP server's env must be reconciled on
// every attach to an existing environment (the container's own env is what the
// MCP subprocess reads), or a later conversation sees the first one's value.
func TestPacaInfraEnvKeys_IncludeGooseMode(t *testing.T) {
	found := false
	for _, k := range pacaInfraEnvKeys {
		if k == "GOOSE_MODE" {
			found = true
			break
		}
	}
	if !found {
		t.Error("pacaInfraEnvKeys is missing GOOSE_MODE")
	}
}

func TestPacaInfraEnvKeys_IncludeConversationScopedKeys(t *testing.T) {
	for _, want := range []string{"PACA_WORKDIR", "PACA_REPO_PLUGIN_IDS", "PACA_OWNER_MEMBER_ID"} {
		found := false
		for _, k := range pacaInfraEnvKeys {
			if k == want {
				found = true
			}
		}
		if !found {
			t.Errorf("pacaInfraEnvKeys is missing %s", want)
		}
	}
}

// roundTripFunc stands in for goose serve's /status, which a fake clientset's
// Pod IPs can't answer.
type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func answerStatus(t *testing.T) {
	t.Helper()
	original := http.DefaultTransport
	t.Cleanup(func() { http.DefaultTransport = original })
	http.DefaultTransport = roundTripFunc(func(*http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: http.StatusOK, Body: http.NoBody}, nil
	})
}

// managerWithRunningEnvironment returns a Manager whose cluster holds name's
// Deployment, never attached to an agent (no GOOSE_PROVIDER), with one Running
// Pod. onRollout runs in its own goroutine once the Pod template is patched, in
// place of the Deployment controller.
func managerWithRunningEnvironment(t *testing.T, name string, onRollout func(*fake.Clientset)) *Manager {
	t.Helper()
	const namespace = "paca"
	clientset := fake.NewClientset()
	dep := deploymentFixtureWithEnv(name, nil)
	dep.Namespace = namespace
	dep.Generation = 1
	dep.Status = appsv1.DeploymentStatus{ObservedGeneration: 1, Replicas: 1, UpdatedReplicas: 1}
	if _, err := clientset.AppsV1().Deployments(namespace).Create(t.Context(), dep, metav1.CreateOptions{}); err != nil {
		t.Fatalf("create deployment: %v", err)
	}
	if _, err := clientset.CoreV1().Pods(namespace).Create(t.Context(), envPodFixture(name+"-old", name, corev1.PodRunning, "10.0.0.1"), metav1.CreateOptions{}); err != nil {
		t.Fatalf("create pod: %v", err)
	}
	clientset.PrependReactor("patch", "deployments", func(action k8stesting.Action) (bool, runtime.Object, error) {
		if !strings.Contains(string(action.(k8stesting.PatchAction).GetPatch()), "template") {
			return false, nil, nil
		}
		// The API server bumps the generation on a spec change; the fake doesn't.
		gvr := appsv1.SchemeGroupVersion.WithResource("deployments")
		obj, err := clientset.Tracker().Get(gvr, namespace, name)
		if err != nil {
			return true, nil, err
		}
		patched := obj.(*appsv1.Deployment).DeepCopy()
		patched.Generation++
		if err := clientset.Tracker().Update(gvr, patched, namespace); err != nil {
			return true, nil, err
		}
		if onRollout != nil {
			go onRollout(clientset)
		}
		return false, nil, nil
	})
	return &Manager{clientset: clientset, namespace: namespace}
}

// TestStartEnvironment_ReturnsThePodThatStays is a regression test for #1182:
// the first attach patches the Pod template, and until the Deployment
// controller acts on that the old Pod is still Running and answers /status.
// StartEnvironment must not settle for it, nor return while the new Pod is not
// yet Running, since the caller's next exec would find no running Pod.
func TestStartEnvironment_ReturnsThePodThatStays(t *testing.T) {
	answerStatus(t)
	synctest.Test(t, func(t *testing.T) {
		const name = "paca-env-rollout"
		ctx := t.Context()
		m := managerWithRunningEnvironment(t, name, func(c *fake.Clientset) {
			deployments, pods := c.AppsV1().Deployments("paca"), c.CoreV1().Pods("paca")
			setStatus := func(replicas, updated int32) {
				dep, err := deployments.Get(ctx, name, metav1.GetOptions{})
				if err != nil {
					t.Errorf("get deployment: %v", err)
					return
				}
				dep.Status = appsv1.DeploymentStatus{ObservedGeneration: dep.Generation, Replicas: replicas, UpdatedReplicas: updated}
				if _, err := deployments.UpdateStatus(ctx, dep, metav1.UpdateOptions{}); err != nil {
					t.Errorf("update deployment status: %v", err)
				}
			}
			// The Recreate strategy: the old Pod goes first, then the new one comes.
			time.Sleep(time.Second)
			setStatus(1, 0)
			time.Sleep(time.Second)
			if err := pods.Delete(ctx, name+"-old", metav1.DeleteOptions{}); err != nil {
				t.Errorf("delete old pod: %v", err)
			}
			setStatus(0, 0)
			time.Sleep(time.Second)
			next := envPodFixture(name+"-new", name, corev1.PodPending, "10.0.0.2")
			if _, err := pods.Create(ctx, next, metav1.CreateOptions{}); err != nil {
				t.Errorf("create new pod: %v", err)
			}
			setStatus(1, 1)
			time.Sleep(time.Second)
			next.Status.Phase = corev1.PodRunning
			if _, err := pods.UpdateStatus(ctx, next, metav1.UpdateOptions{}); err != nil {
				t.Errorf("update new pod: %v", err)
			}
		})

		handle, err := m.StartEnvironment(ctx, name, sandbox.EnvironmentConfig{Env: map[string]string{"GOOSE_PROVIDER": "anthropic"}})
		if err != nil {
			t.Fatalf("StartEnvironment: %v", err)
		}
		if want := sandbox.GooseURL("10.0.0.2", sandbox.GooseServePort); handle.BaseURL != want {
			t.Errorf("BaseURL = %q, want the new pod's %q", handle.BaseURL, want)
		}
		if got, err := m.podNameForEnvironment(ctx, name); err != nil || got != name+"-new" {
			t.Errorf("podNameForEnvironment right after StartEnvironment = %q, %v; want %q", got, err, name+"-new")
		}
		time.Sleep(10 * time.Second) // let the simulated controller finish
	})
}

// TestStartEnvironment_FailsWhenTheRolloutNeverHappens keeps the wait bounded:
// the old Pod still answers, but handing it out would be the bug above.
func TestStartEnvironment_FailsWhenTheRolloutNeverHappens(t *testing.T) {
	answerStatus(t)
	synctest.Test(t, func(t *testing.T) {
		const name = "paca-env-stuck"
		m := managerWithRunningEnvironment(t, name, nil)
		m.podReadyTimeout = time.Minute

		start := time.Now()
		_, err := m.StartEnvironment(t.Context(), name, sandbox.EnvironmentConfig{Env: map[string]string{"GOOSE_PROVIDER": "anthropic"}})
		if err == nil || !strings.Contains(err.Error(), "after 1m0s") {
			t.Fatalf("StartEnvironment error = %v, want a timeout after 1m0s", err)
		}
		if elapsed := time.Since(start); elapsed > time.Minute+podReadyPollEvery {
			t.Errorf("StartEnvironment gave up after %s, want about 1m0s", elapsed)
		}
	})
}

// TestStartEnvironment_AlreadyRunningReturnsAtOnce: attaching to an environment
// that needs no patch must not wait for a rollout that isn't coming.
func TestStartEnvironment_AlreadyRunningReturnsAtOnce(t *testing.T) {
	answerStatus(t)
	synctest.Test(t, func(t *testing.T) {
		const name = "paca-env-warm"
		m := managerWithRunningEnvironment(t, name, nil)

		start := time.Now()
		handle, err := m.StartEnvironment(t.Context(), name, sandbox.EnvironmentConfig{})
		if err != nil {
			t.Fatalf("StartEnvironment: %v", err)
		}
		if want := sandbox.GooseURL("10.0.0.1", sandbox.GooseServePort); handle.BaseURL != want {
			t.Errorf("BaseURL = %q, want %q", handle.BaseURL, want)
		}
		if elapsed := time.Since(start); elapsed != 0 {
			t.Errorf("StartEnvironment took %s for a running environment, want no wait", elapsed)
		}
	})
}

// lateRunningPod stands in for a cluster whose new Pod has an IP, and so
// answers /status, a second before the kubelet reports it as Running.
func lateRunningPod(t *testing.T, c *fake.Clientset, name string) {
	t.Helper()
	pods := c.CoreV1().Pods("paca")
	time.Sleep(time.Second)
	pod := envPodFixture(name+"-new", name, corev1.PodPending, "10.0.0.2")
	if _, err := pods.Create(t.Context(), pod, metav1.CreateOptions{}); err != nil {
		t.Errorf("create pod: %v", err)
	}
	time.Sleep(time.Second)
	pod.Status.Phase = corev1.PodRunning
	if _, err := pods.UpdateStatus(t.Context(), pod, metav1.UpdateOptions{}); err != nil {
		t.Errorf("update pod: %v", err)
	}
}

// TestEnvironment_PodIsRunningOnReturn: whichever way an environment comes up,
// an exec right after it must find its Pod (#1182).
func TestEnvironment_PodIsRunningOnReturn(t *testing.T) {
	answerStatus(t)
	cfg := sandbox.EnvironmentConfig{EnvironmentID: "late"}
	name := environmentName(cfg.EnvironmentID)
	for label, tc := range map[string]struct {
		prepare func(*testing.T, *fake.Clientset)
		run     func(*Manager, context.Context) (*sandbox.EnvironmentHandle, error)
	}{
		"created": {
			prepare: func(*testing.T, *fake.Clientset) {},
			run: func(m *Manager, ctx context.Context) (*sandbox.EnvironmentHandle, error) {
				return m.CreateEnvironment(ctx, cfg)
			},
		},
		"started after a stop": {
			prepare: func(t *testing.T, c *fake.Clientset) {
				if _, err := c.AppsV1().Deployments("paca").Create(t.Context(), deploymentFixture(name, 0), metav1.CreateOptions{}); err != nil {
					t.Fatalf("create deployment: %v", err)
				}
			},
			run: func(m *Manager, ctx context.Context) (*sandbox.EnvironmentHandle, error) {
				return m.StartEnvironment(ctx, name, cfg)
			},
		},
		"recreated from its volume": {
			prepare: func(t *testing.T, c *fake.Clientset) {
				pvc := &corev1.PersistentVolumeClaim{ObjectMeta: metav1.ObjectMeta{Name: name}}
				if _, err := c.CoreV1().PersistentVolumeClaims("paca").Create(t.Context(), pvc, metav1.CreateOptions{}); err != nil {
					t.Fatalf("create pvc: %v", err)
				}
			},
			run: func(m *Manager, ctx context.Context) (*sandbox.EnvironmentHandle, error) {
				return m.StartEnvironment(ctx, name, cfg)
			},
		},
	} {
		t.Run(label, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				clientset := fake.NewClientset()
				tc.prepare(t, clientset)
				m := &Manager{clientset: clientset, namespace: "paca", agentServerImage: "img"}
				go lateRunningPod(t, clientset, name)

				if _, err := tc.run(m, t.Context()); err != nil {
					t.Fatalf("environment did not come up: %v", err)
				}
				if got, err := m.podNameForEnvironment(t.Context(), name); err != nil || got != name+"-new" {
					t.Errorf("podNameForEnvironment = %q, %v; want %q", got, err, name+"-new")
				}
				time.Sleep(10 * time.Second) // let the simulated cluster finish
			})
		})
	}
}
