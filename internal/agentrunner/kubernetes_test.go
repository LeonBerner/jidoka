package agentrunner

import (
	"strings"
	"testing"

	"github.com/LeonBerner/jidoka/internal/kuberunner"
)

func TestNewKubernetesValidatesAndNeedsNoLocalCredentials(t *testing.T) {
	t.Setenv("GH_TOKEN", "")
	if _, err := NewKubernetes(Settings{}); err == nil || !strings.Contains(err.Error(), "kubernetes") {
		t.Fatalf("error = %v", err)
	}
	if _, err := NewKubernetes(Settings{Kubernetes: &kuberunner.Settings{}}); err == nil {
		t.Fatal("invalid configuration accepted")
	}
	valid := kuberunner.Settings{Context: "c", Namespace: "n", Image: "example.test/runner@sha256:" + strings.Repeat("a", 64), Secret: "s", ProxyURL: "http://egress:3128"}
	if _, err := NewKubernetes(Settings{Kubernetes: &valid}); err != nil {
		t.Fatal(err)
	}
	valid.AllowedHosts = []string{"bad host,evil.test"}
	if _, err := NewKubernetes(Settings{Kubernetes: &valid}); err == nil || !strings.Contains(err.Error(), "allowed_hosts") {
		t.Fatalf("error = %v", err)
	}
}
