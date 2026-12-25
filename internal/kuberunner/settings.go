//lint:file-ignore ST1005 Kubernetes is a name, so it starts with a capital.

package kuberunner

import (
	"fmt"
	"regexp"
	"strconv"
)

type Settings struct {
	Context      string   `yaml:"context"`
	Kubeconfig   string   `yaml:"kubeconfig"`
	Namespace    string   `yaml:"namespace"`
	Image        string   `yaml:"image"`
	Secret       string   `yaml:"secret"`
	ProxyURL     string   `yaml:"proxy_url"`
	AllowedHosts []string `yaml:"allowed_hosts"`
	VolumeSize   string   `yaml:"volume_size"`
}

const DefaultVolumeSize = "2Gi"

var volumeSizePattern = regexp.MustCompile(`^([1-9][0-9]{0,5})(Mi|Gi)$`)

func (s Settings) VolumeMebibytes() int {
	size := s.VolumeSize
	if size == "" {
		size = DefaultVolumeSize
	}
	parts := volumeSizePattern.FindStringSubmatch(size)
	if parts == nil {
		return 0
	}
	amount, _ := strconv.Atoi(parts[1])
	if parts[2] == "Gi" {
		amount *= 1024
	}
	return amount
}

func (s Settings) Validate() error {
	name := regexp.MustCompile(`^[a-z0-9]([-a-z0-9]*[a-z0-9])?$`)
	if s.Context == "" || !name.MatchString(s.Namespace) || len(s.Namespace) > 63 || !name.MatchString(s.Secret) || len(s.Secret) > 63 {
		return fmt.Errorf("Kubernetes requires an explicit context, namespace and secret")
	}
	host := regexp.MustCompile(`^[a-z0-9]([-a-z0-9.]*[a-z0-9])?$`)
	for _, allowed := range s.AllowedHosts {
		if !host.MatchString(allowed) {
			return fmt.Errorf("Kubernetes allowed_hosts entry %q is not a host name", allowed)
		}
	}
	if !regexp.MustCompile(`^[a-zA-Z0-9./:_-]+@sha256:[a-f0-9]{64}$`).MatchString(s.Image) {
		return fmt.Errorf("Kubernetes runner image must be pinned by sha256 digest")
	}
	if !regexp.MustCompile(`^http://[a-z0-9.-]+:3128$`).MatchString(s.ProxyURL) {
		return fmt.Errorf("Kubernetes requires the restricted HTTP CONNECT proxy on port 3128")
	}
	if s.VolumeMebibytes() == 0 {
		return fmt.Errorf("Kubernetes volume_size %q is not a size such as 4Gi or 512Mi", s.VolumeSize)
	}
	return nil
}
