// Copyright The Luna Authors
// SPDX-License-Identifier: Apache-2.0

package luna

import (
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"regexp"
	"strings"
	"testing"
	"text/template"
	"time"

	"github.com/stretchr/testify/require"
	appsv1 "k8s.io/api/apps/v1"
	batchv1 "k8s.io/api/batch/v1"
	v1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/wait"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/elotl-luna/elotl-luna/pkg/e2etest"
	elotlk8s "github.com/elotl-luna/elotl-luna/pkg/kubernetes"
)

type Fixture struct {
	*e2eKubeClients

	T         *testing.T
	Namespace string
	SystestId string
	Context   context.Context
}

func SystestFixture(t *testing.T) *Fixture {
	if !*e2eLuna {
		t.Skip("skipping e2etest because -e2e-luna flag was not set")
	}
	t.Parallel()
	return SystestFixtureBase(t, nil)
}

func SystestFixtureNoParallel(t *testing.T, values map[string]string) *Fixture {
	if !*e2eLuna {
		t.Skip("skipping e2etest because -e2e-luna flag was not set")
	}
	return SystestFixtureBase(t, values)
}

func SystestFixtureWithConfig(
	t *testing.T,
	values map[string]string,
) *Fixture {
	if !*e2eLuna {
		t.Skip("skipping e2etest because -e2e-luna flag was not set")
	}
	t.Parallel()

	return SystestFixtureBase(t, values)
}

func SystestFixtureBase(
	t *testing.T,
	values map[string]string,
) *Fixture {
	// Compute systest Id from test name
	var s = strings.ToLower(t.Name()[len("Test"):])
	var result strings.Builder
	for i := 0; i < len(s); i++ {
		b := s[i]
		if ('a' <= b && b <= 'z') || ('0' <= b && b <= '9') {
			result.WriteByte(b)
		}
	}
	// Must be less than 63 characters long and the hash is 8 characters long
	var shortName = result.String()
	if len(shortName) > 50 {
		shortName = shortName[:50]
	}
	var systestId = (shortName + "-" + elotlk8s.ComputeShortHashFromString(t.Name()))

	var fixture = &Fixture{
		T:              t,
		Namespace:      os.Getenv("LUNA_CLUSTER_NAMESPACE"),
		SystestId:      systestId,
		Context:        context.Background(),
		e2eKubeClients: getKubeClients(),
	}
	require.NotEmpty(t, fixture.Namespace, "Please define LUNA_CLUSTER_NAMESPACE")
	fixture.installLuna(values)
	return fixture
}

var podIgnoreTemplate = template.Must(template.New("Pod ignore").Parse(`
apiVersion: v1
kind: Pod
metadata:
  name: webhook-test-{{ .SystestId }}
  annotations:
    pod.elotl.co/ignore: "true"
spec:
  containers:
    - name: webhook-test-{{ .SystestId }}
      image: docker.io/nginx
`))

// Wait up to a minute for the webhook to be ready
func (fixture *Fixture) waitForWebhookReady() {
	var (
		b   strings.Builder
		pod v1.Pod
	)
	require.NoError(fixture.T, podIgnoreTemplate.Execute(
		&b,
		struct {
			SystestId string
			Namespace string
		}{
			SystestId: fixture.SystestId,
			Namespace: fixture.Namespace,
		},
	))
	fixture.Resource(b.String(), &pod)
	// Create an ignored pod to test that the webhook is operational.
	var err = wait.PollUntilContextTimeout(
		fixture.Context,
		time.Second,
		time.Minute,
		true,
		func(c context.Context) (bool, error) {
			var err = fixture.lunaClient.Create(fixture.Context, &pod)
			if err == nil {
				fixture.Delete(&pod)
				return true, nil
			} else {
				// XXX temporary log
				fixture.T.Logf("%s %#v\n", err, err)
				return false, nil
			}
		},
	)
	require.NoError(fixture.T, err)
}

var cmdTemplate = template.Must(template.New("Helm command").Parse(
	"install {{ .SystestId }} {{ .ChartPath }} " +
		"--wait " +
		"--atomic " +
		"--namespace={{ .Namespace }} " +
		"--timeout=3m " +
		"--set fullnameOverride={{ .SystestId }} " +
		"--values={{ .ValuesFilename }} " +
		"--set imageRepo={{ .ImageRepo }} " +
		"--set webhookRepo={{ .WebhookRepo }} " +
		"--set imagePullSecretName=dockerhub " +
		"--set loggingVerbosity=3 " +
		"--set telemetry={{ .Telemetry }} " +
		"--set nodeTags.testTag={{ .SystestId }} " +
		"--set labels=elotl-systest-instance={{ .SystestId }} " +
		"--set webhook.failurePolicy=Fail " +
		"--set webhook.replicas=1 " +
		"--set-json webhook.objectSelector.matchLabels=" +
		`{"elotl-systest-instance":"{{ .SystestId }}"} ` +
		"--set serviceAccount.create=false" +
		`{{range $key,$value := .Values}} --set {{ $key }}={{ $value }}{{end}}`,
))

const (
	helmInstallAttempts   = 3
	helmInstallRetryDelay = 15 * time.Second
	certManagerNamespace  = "cert-manager"
)

// logCommand runs a diagnostic command and logs its output under title. A
// failing command is logged too, but doesn't fail the test.
func (fixture *Fixture) logCommand(title string, name string, args ...string) {
	ctx, cancel := context.WithTimeout(fixture.Context, time.Minute)
	defer cancel()
	out, err := exec.CommandContext(ctx, name, args...).CombinedOutput()
	if err != nil {
		fixture.T.Logf("ERROR: %s: %s\n%s", title, err, out)
		return
	}
	fixture.T.Logf("%s:\n%s", title, out)
}

// dumpCertManagerState logs what is needed to tell why the cert-manager webhook
// is unreachable.
func (fixture *Fixture) dumpCertManagerState() {
	const ns = certManagerNamespace
	fixture.logCommand("CERT-MANAGER PODS", "kubectl", "-n", ns, "get", "pods", "-o", "wide")
	fixture.logCommand("CERT-MANAGER POD DETAILS", "kubectl", "-n", ns, "describe", "pods")
	fixture.logCommand("CERT-MANAGER EVENTS",
		"kubectl", "-n", ns, "get", "events", "-o", "wide", "--sort-by=.lastTimestamp")
	fixture.logCommand("CERT-MANAGER WEBHOOK LOGS",
		"kubectl", "-n", ns, "logs", "deployment/cert-manager-webhook", "--tail=100")
	fixture.logCommand("NODE STATUS", "kubectl", "get", "nodes", "-o", "wide")
}

// waitForCertManagerWebhook waits up to two minutes for the cert-manager webhook
// to be available. It only logs a timeout: the next install reports the error.
func (fixture *Fixture) waitForCertManagerWebhook() {
	out, err := exec.Command(
		"kubectl",
		"-n",
		certManagerNamespace,
		"rollout",
		"status",
		"deployment/cert-manager-webhook",
		"--timeout=2m",
	).CombinedOutput()
	if err != nil {
		fixture.T.Logf("cert-manager webhook is not available: %s\n%s", err, out)
	}
}

func (fixture *Fixture) installLuna(
	values map[string]string,
) {
	var v = struct {
		ChartPath             string
		ImageRepo             string
		Namespace             string
		SystestId             string
		SystestValuesFilename string
		Telemetry             bool
		ValuesFilename        string
		Values                map[string]string
		WebhookRepo           string
	}{
		ChartPath:      os.Getenv("CHART_PATH"),
		ImageRepo:      getenvDefault("LUNA_MANAGER_REPO", "ghcr.io/elotl-luna/luna-dev"),
		Namespace:      fixture.Namespace,
		SystestId:      fixture.SystestId,
		Telemetry:      os.Getenv("TELEMETRY") == "true",
		Values:         values,
		ValuesFilename: os.Getenv("HELM_INITIAL_VALUES_FILENAME"),
		WebhookRepo:    getenvDefault("LUNA_WEBHOOK_REPO", "ghcr.io/elotl-luna/luna-admission-webhook-dev"),
	}
	// Because there are potential race conditions
	var b strings.Builder
	require.NoError(fixture.T, cmdTemplate.Execute(&b, v))
	var (
		cmdLine = strings.Split(b.String(), " ")
		err     error
		out     []byte
	)
	// The install creates cert-manager resources, so it fails whenever the
	// cert-manager webhook is unreachable. That is usually brief: wait for the
	// webhook to recover and try again before giving up.
	for i := 1; i <= helmInstallAttempts; i++ {
		out, err = exec.Command("helm", cmdLine...).CombinedOutput()
		if err == nil {
			break
		}
		fixture.T.Logf(
			"Failed to install Helm chart (attempt %d/%d): %s\n%s",
			i, helmInstallAttempts, err, string(out),
		)
		// Dump the state now: it may have changed by the next attempt, and
		// cleanup, which dumps the rest, only runs after a successful install.
		fixture.dumpCertManagerState()
		if i == helmInstallAttempts {
			fixture.logCommand("NODES", "kubectl", "describe", "nodes")
			break
		}
		// The webhook can look available while it is flapping, so always pause
		// as well, for longer each time.
		time.Sleep(time.Duration(i) * helmInstallRetryDelay)
		fixture.waitForCertManagerWebhook()
	}
	require.NoError(fixture.T, err, string(out))
	lunaInstalls.Add(1)
	ensureLunaIsNotRunningOnNodeManagedByLuna(
		fixture.T,
		fixture.lunaClient,
		fixture.SystestId,
	)
	fixture.waitForWebhookReady()
	fixture.T.Cleanup(fixture.cleanup)
}

func (fixture *Fixture) cleanup() {
	if fixture.T.Failed() {
		// The test failed, dump logs, pods, and nodes belonging to the test
		var managerName = fmt.Sprintf("deployments/%s-manager", fixture.SystestId)
		var out, err = exec.Command(
			"kubectl",
			"-n",
			fixture.Namespace,
			"logs",
			managerName,
			"-c",
			"luna-manager",
		).CombinedOutput()
		if err != nil {
			fixture.T.Logf(
				"ERROR: Unable to dump manager logs (%s/%s): %s",
				fixture.Namespace,
				managerName,
				err,
			)
		} else {
			fixture.T.Logf("MANAGER LOGS:\n%s", out)
		}

		var webhookName = fmt.Sprintf("deployment/%s-webhook", fixture.SystestId)
		out, err = exec.Command(
			"kubectl",
			"-n",
			fixture.Namespace,
			"logs",
			webhookName,
			"-c",
			"luna-webhook",
		).CombinedOutput()
		if err != nil {
			fixture.T.Logf(
				"ERROR: Unable to dump webhook logs (%s/%s): %s",
				fixture.Namespace,
				webhookName,
				err,
			)
		} else {
			fixture.T.Logf("WEBHOOK LOGS:\n%s", out)
		}

		out, err = exec.Command(
			"kubectl",
			"-n",
			fixture.Namespace,
			"get",
			"events",
			"-o",
			"wide",
			"--sort-by=.lastTimestamp",
		).CombinedOutput()
		if err != nil {
			fixture.T.Logf("ERROR: Unable to get events: %s", err)
		} else {
			fixture.T.Logf("PODS:\n%s", out)
		}

		out, err = exec.Command(
			"kubectl",
			"-n",
			fixture.Namespace,
			"describe",
			"pods",
		).CombinedOutput()
		if err != nil {
			fixture.T.Logf("ERROR: Unable to describe pods: %s", err)
		} else {
			fixture.T.Logf("PODS:\n%s", out)
		}

		out, err = exec.Command(
			"kubectl",
			"describe",
			"nodes",
		).CombinedOutput()
		if err != nil {
			fixture.T.Logf("ERROR: Unable to describe nodes: %s", err)
		} else {
			fixture.T.Logf("NODES:\n%s", out)
		}
	}
	fixture.uninstallLuna()
}

func (fixture *Fixture) uninstallLuna() {
	var out, err = exec.Command(
		"helm",
		"-n",
		fixture.Namespace,
		"uninstall",
		"--cascade=foreground",
		fixture.SystestId,
	).CombinedOutput()
	if err != nil {
		fixture.T.Fatalf(
			"WARNING: Unable to uninstall helm chart %s: %s\n%s\n", fixture.SystestId, err, out,
		)
	}
	lunaInstalls.Done()
}

func (fixture *Fixture) WaitForLog(regexpLog string, duration time.Duration) {
	var (
		r        = regexp.MustCompile(regexpLog)
		t        = fixture.T
		name     = fmt.Sprintf("%s-manager", fixture.SystestId)
		deadline = time.Now().Add(duration)
	)

	p := fixture.lunaClientSet.CoreV1().Pods(fixture.Namespace)
	// Get Luna manager pod
	podList, err := p.List(
		fixture.Context,
		metav1.ListOptions{
			LabelSelector: fmt.Sprintf(
				`app.kubernetes.io/name=%s,app.kubernetes.io/component=luna-manager`,
				name,
			)},
	)
	require.NoError(t, err)
	require.Len(t, podList.Items, 1)
	podName := podList.Items[0].Name

	t.Logf("WaitForLog: %s", regexpLog)
	for time.Now().Before(deadline) {
		logRequest := p.GetLogs(
			podName,
			&v1.PodLogOptions{Container: "luna-manager"},
		)
		reader, err := logRequest.Stream(fixture.Context)
		if err != nil {
			fixture.T.Logf("Ignoring error %s in WaitForLog logRequest.Stream.", err.Error())
			continue
		}
		data, err := io.ReadAll(reader)
		if err != nil {
			fixture.T.Logf("Ignoring error %s in WaitForLog io.ReadAll.", err.Error())
			continue
		}
		if r.Match(data) {
			return
		}
		time.Sleep(time.Second)
	}
	t.Fatalf(
		"Timed out waiting for log %s from pod %s",
		regexpLog,
		podName,
	)
}

func (fixture *Fixture) markForSystest(obj metav1.Object) {
	obj.SetNamespace(fixture.Namespace)
	labels := obj.GetLabels()
	if labels == nil {
		labels = make(map[string]string)
	}
	labels["elotl-systest-instance"] = fixture.SystestId
	obj.SetLabels(labels)
}

func (fixture *Fixture) Resource(input string, output metav1.Object) {
	elotlk8s.ResourceFromString(fixture.T, input, output)
	fixture.markForSystest(output)
}

func (fixture *Fixture) ResourceCreate(input string, output metav1.Object) {
	fixture.Resource(input, output)
	fixture.markForSystest(output)
	require.NoError(fixture.T, fixture.lunaClient.Create(fixture.Context, output.(client.Object)))
}

func (fixture *Fixture) PodTemplateSpec(template *v1.PodTemplateSpec) {
	labels := template.GetLabels()
	if labels == nil {
		labels = make(map[string]string)
	}
	labels["elotl-systest-instance"] = fixture.SystestId
	template.SetLabels(labels)
	template.Spec.Containers = e2etest.SetSystestInstanceAsContainerName(
		&template.Spec,
		fixture.SystestId,
	)
}

func (fixture *Fixture) Deployment(deploy *appsv1.Deployment) {
	fixture.markForSystest(deploy)
	fixture.PodTemplateSpec(&deploy.Spec.Template)
}

func (fixture *Fixture) Job(job *batchv1.Job) {
	job.SetNamespace(fixture.Namespace)
	fixture.PodTemplateSpec(&job.Spec.Template)
}

func (fixture *Fixture) Pod(pod *v1.Pod) {
	pod.SetNamespace(fixture.Namespace)
	fixture.markForSystest(pod)
	// Use our dockerhub secret to avoid getting rate limited by docker.io
	if pod.Spec.ImagePullSecrets == nil {
		pod.Spec.ImagePullSecrets = make([]v1.LocalObjectReference, 0)
	}
	pod.Spec.ImagePullSecrets = append(
		pod.Spec.ImagePullSecrets,
		v1.LocalObjectReference{Name: "dockerhub"},
	)
}

func (fixture *Fixture) Service(service *v1.Service) {
	fixture.markForSystest(service)
}

func (fixture *Fixture) Create(obj client.Object) {
	require.NoError(fixture.T, fixture.lunaClient.Create(fixture.Context, obj), "create %v", obj)
	fixture.T.Logf("Object %s/%s created.", obj.GetNamespace(), obj.GetName())
}

func (fixture *Fixture) Delete(obj client.Object) {
	require.NoError(fixture.T, fixture.lunaClient.Delete(fixture.Context, obj), "delete %v", obj)
	fixture.T.Logf("Object %s/%s deleted.", obj.GetNamespace(), obj.GetName())
}

func (fixture *Fixture) GetPod(name string) v1.Pod {
	var pod v1.Pod
	var err = fixture.lunaClient.Get(
		fixture.Context,
		types.NamespacedName{Name: name, Namespace: fixture.Namespace},
		&pod,
	)
	require.NoError(fixture.T, err)
	return pod
}

func (fixture *Fixture) GetNode(name string) v1.Node {
	var node v1.Node
	require.NoError(
		fixture.T,
		fixture.lunaClient.Get(
			fixture.Context, types.NamespacedName{Name: name}, &node,
		),
	)
	return node
}

// getenvDefault returns the value of the environment variable key, or def if
// it is unset or empty.
func getenvDefault(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}
