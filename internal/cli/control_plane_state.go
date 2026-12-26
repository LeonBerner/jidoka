package cli

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"syscall"

	"github.com/LeonBerner/tsune/internal/config"
)

const controlPlaneStateFile = "control-plane.json"

var errNoControlPlane = errors.New("no control plane runs")

type controlPlaneState struct {
	URL string `json:"url"`
}

func statePath(configPath, name string) (string, error) {
	path, err := filepath.Abs(cmp.Or(configPath, "config.yaml"))
	if err != nil {
		return "", err
	}
	return filepath.Join(filepath.Dir(path), config.StateDir, name), nil
}

func controlPlaneURL(listen string, tls bool) string {
	scheme := "http"
	if tls {
		scheme = "https"
	}
	host, port, err := net.SplitHostPort(listen)
	if err != nil {
		return scheme + "://" + listen
	}
	switch host {
	case "", "0.0.0.0":
		host = "127.0.0.1"
	case "::":
		host = "::1"
	}
	return scheme + "://" + net.JoinHostPort(host, port)
}

func writeControlPlaneState(tsuneConfig config.Config, addr net.Addr) (release func(), err error) {
	path, err := statePath(tsuneConfig.Path(), controlPlaneStateFile)
	if err != nil {
		return nil, err
	}
	encoded, err := json.Marshal(controlPlaneState{URL: controlPlaneURL(addr.String(), tsuneConfig.Server.TLSCert != "")})
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, fmt.Errorf("write %s: %w", path, err)
	}
	file, err := os.CreateTemp(filepath.Dir(path), "."+controlPlaneStateFile+"-*")
	if err != nil {
		return nil, fmt.Errorf("write %s: %w", path, err)
	}
	// The lock says that the address is live, so the file takes its name only when it has both.
	err = flock(file, syscall.LOCK_EX|syscall.LOCK_NB)
	if err == nil {
		_, err = file.Write(append(encoded, '\n'))
	}
	if err == nil {
		err = os.Rename(file.Name(), path)
	}
	if err != nil {
		_ = os.Remove(file.Name())
		_ = file.Close()
		return nil, fmt.Errorf("write %s: %w", path, err)
	}
	return func() {
		_ = flock(file, syscall.LOCK_UN)
		_ = file.Close()
	}, nil
}

func readControlPlaneURL(configPath string) (string, error) {
	path, err := statePath(configPath, controlPlaneStateFile)
	if err != nil {
		return "", err
	}
	noControlPlane := fmt.Errorf("%w from %s; run tsune start there, name another configuration with --config, or pass --url and --token (or set TSUNE_URL and TSUNE_TOKEN)", errNoControlPlane, filepath.Dir(filepath.Dir(path)))
	file, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if errors.Is(err, fs.ErrNotExist) || errors.Is(err, syscall.ELOOP) {
		return "", noControlPlane
	}
	if err != nil {
		return "", err
	}
	defer file.Close()
	// Only a live control plane refuses the lock. A crash, or a file that a repository brings, leaves nobody who holds it.
	if err := flock(file, syscall.LOCK_SH|syscall.LOCK_NB); !errors.Is(err, syscall.EWOULDBLOCK) {
		return "", noControlPlane
	}
	var state controlPlaneState
	if err := json.NewDecoder(io.LimitReader(file, 4<<10)).Decode(&state); err != nil {
		return "", fmt.Errorf("read %s: %w", path, err)
	}
	return state.URL, nil
}

func sameLoopbackAddress(one, other string) bool {
	first, firstErr := url.Parse(one)
	second, secondErr := url.Parse(other)
	if firstErr != nil || secondErr != nil || first.Scheme != second.Scheme {
		return false
	}
	address, err := netip.ParseAddrPort(first.Host)
	if err != nil || !address.Addr().IsLoopback() {
		return false
	}
	named, err := netip.ParseAddrPort(second.Host)
	return err == nil && address == named
}

func flock(file *os.File, how int) error {
	for {
		if err := syscall.Flock(int(file.Fd()), how); !errors.Is(err, syscall.EINTR) {
			return err
		}
	}
}
