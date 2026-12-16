package config

import (
	"strings"
	"testing"
)

func TestKubernetesChecksTheWarmRepositoryAndVolumeSize(t *testing.T) {
	valid := Kubernetes{Context: "c", Namespace: "n", Image: "example.test/runner@sha256:" + strings.Repeat("a", 64), Secret: "s", ProxyURL: "http://egress:3128"}
	for _, test := range []struct {
		repository, size string
		mebibytes        int
		want             string
	}{
		{"", "", 2048, ""},
		{"registry.example.com:5000/team/jidoka-warm", "6Gi", 6144, ""},
		{"registry.example.com/jidoka-warm", "512Mi", 512, ""},
		{"registry.example.com/jidoka-warm:latest", "", 2048, "warm_repository"},
		{"jidoka-warm", "", 2048, "warm_repository"},
		{"", "0Gi", 0, "volume_size"},
		{"", "4G", 0, "volume_size"},
	} {
		cluster := valid
		cluster.WarmRepository, cluster.VolumeSize = test.repository, test.size
		err := cluster.Validate()
		if (err == nil) != (test.want == "") || err != nil && !strings.Contains(err.Error(), test.want) {
			t.Errorf("%q, %q: error = %v, want %q", test.repository, test.size, err, test.want)
		}
		if got := cluster.VolumeMebibytes(); got != test.mebibytes {
			t.Errorf("%q is %d MiB, want %d", test.size, got, test.mebibytes)
		}
	}
}
