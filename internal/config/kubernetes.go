package config

import (
	"fmt"
	"regexp"
	"strconv"
)

// Kubernetes is operator-owned execution configuration. Tasks cannot change it.
type Kubernetes struct {
	Context      string   `yaml:"context"`
	Kubeconfig   string   `yaml:"kubeconfig"`
	Namespace    string   `yaml:"namespace"`
	Image        string   `yaml:"image"`
	Secret       string   `yaml:"secret"`
	ProxyURL     string   `yaml:"proxy_url"`
	AllowedHosts []string `yaml:"allowed_hosts"`
	// WarmRepository is the image repository the runner pushes warm
	// workspaces to and the cluster pulls them from.
	WarmRepository string `yaml:"warm_repository"`
	// VolumeSize limits each of a run's volumes, such as its workspace and its
	// home. Empty is DefaultVolumeSize.
	VolumeSize string `yaml:"volume_size"`
}

// DefaultVolumeSize is the size of each of a run's volumes.
const DefaultVolumeSize = "2Gi"

var (
	warmRepositoryPattern = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9.-]*(:[0-9]+)?(/[a-z0-9]+([._-]+[a-z0-9]+)*)+$`)
	volumeSizePattern     = regexp.MustCompile(`^([1-9][0-9]{0,5})(Mi|Gi)$`)
)

// VolumeMebibytes is VolumeSize in MiB, or 0 when it is not a size.
func (k Kubernetes) VolumeMebibytes() int {
	size := k.VolumeSize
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

func (k Kubernetes) Validate() error {
	name := regexp.MustCompile(`^[a-z0-9]([-a-z0-9]*[a-z0-9])?$`)
	if k.Context == "" || !name.MatchString(k.Namespace) || len(k.Namespace) > 63 || !name.MatchString(k.Secret) || len(k.Secret) > 63 {
		return fmt.Errorf("Kubernetes requires an explicit context, namespace and secret")
	}
	host := regexp.MustCompile(`^[a-z0-9]([-a-z0-9.]*[a-z0-9])?$`)
	for _, allowed := range k.AllowedHosts {
		if !host.MatchString(allowed) {
			return fmt.Errorf("Kubernetes allowed_hosts entry %q is not a host name", allowed)
		}
	}
	if !regexp.MustCompile(`^[a-zA-Z0-9./:_-]+@sha256:[a-f0-9]{64}$`).MatchString(k.Image) {
		return fmt.Errorf("Kubernetes runner image must be pinned by sha256 digest")
	}
	if !regexp.MustCompile(`^http://[a-z0-9.-]+:3128$`).MatchString(k.ProxyURL) {
		return fmt.Errorf("Kubernetes requires the restricted HTTP CONNECT proxy on port 3128")
	}
	if k.WarmRepository != "" && !warmRepositoryPattern.MatchString(k.WarmRepository) {
		return fmt.Errorf("Kubernetes warm_repository %q is not an image repository such as registry.example.com/jidoka-warm, without a tag", k.WarmRepository)
	}
	if k.VolumeMebibytes() == 0 {
		return fmt.Errorf("Kubernetes volume_size %q is not a size such as 4Gi or 512Mi", k.VolumeSize)
	}
	return nil
}
