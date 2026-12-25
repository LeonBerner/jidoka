package kuberunner

import (
	"strings"
	"testing"
)

func TestKubernetesChecksTheVolumeSize(t *testing.T) {
	valid := Settings{Context: "c", Namespace: "n", Image: "example.test/runner@sha256:" + strings.Repeat("a", 64), Secret: "s", ProxyURL: "http://egress:3128"}
	for _, test := range []struct {
		size      string
		mebibytes int
		want      string
	}{
		{"", 2048, ""},
		{"6Gi", 6144, ""},
		{"512Mi", 512, ""},
		{"0Gi", 0, "volume_size"},
		{"4G", 0, "volume_size"},
	} {
		cluster := valid
		cluster.VolumeSize = test.size
		err := cluster.Validate()
		if (err == nil) != (test.want == "") || err != nil && !strings.Contains(err.Error(), test.want) {
			t.Errorf("%q: error = %v, want %q", test.size, err, test.want)
		}
		if got := cluster.VolumeMebibytes(); got != test.mebibytes {
			t.Errorf("%q is %d MiB, want %d", test.size, got, test.mebibytes)
		}
	}
}
