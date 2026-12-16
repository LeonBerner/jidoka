package kuberunner

import (
	"archive/tar"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"syscall"
	"time"

	"github.com/google/go-containerregistry/pkg/authn"
	"github.com/google/go-containerregistry/pkg/name"
	v1 "github.com/google/go-containerregistry/pkg/v1"
	"github.com/google/go-containerregistry/pkg/v1/mutate"
	"github.com/google/go-containerregistry/pkg/v1/remote"
	"github.com/google/go-containerregistry/pkg/v1/remote/transport"
	"github.com/google/go-containerregistry/pkg/v1/stream"
	"github.com/google/go-containerregistry/pkg/v1/types"

	"github.com/LeonBerner/jidoka/internal/runner"
)

const (
	// WarmDirectory holds workspace/ and home/ in a warm workspace's image.
	WarmDirectory = "/warm"
	branchLabel   = "jidoka.warm.branch"
	commitLabel   = "jidoka.warm.commit"
	// findTimeout bounds the look for a warm workspace's image, so a registry
	// that does not answer holds no run up.
	findTimeout = 30 * time.Second
	// tarEnd is how many zero bytes end a whole tar.
	tarEnd = 1024
)

// WarmImages keeps a runner's warm workspaces as images in one repository:
// the runner image with one more layer, which holds the workspace and home a
// project's setup left. The tag is a hash of the runner image and the key, so
// a new one of either builds again, and runners that share the repository
// share what they built. The runner deletes no image: how long to keep one is
// the registry's to say.
type WarmImages struct {
	// Repository is where the images go, such as registry.example/jidoka-warm.
	Repository string

	builds runner.WarmBuilds
}

// warmImage is an image that holds a warm workspace. The zero value is none.
type warmImage struct {
	// reference pins the image by its digest.
	reference string
	// architecture is what the setup ran on, and so must the runs.
	architecture string
}

// warmLayer says what the layer of a build holds.
type warmLayer struct {
	runner.WarmMeta
	Architecture string `json:"architecture"`
}

func (w *WarmImages) tag(base, key string) (name.Tag, error) {
	sum := sha256.Sum256([]byte(base + "\x00" + key))
	return name.NewTag(w.Repository + ":" + hex.EncodeToString(sum[:]))
}

// registryOptions signs in to a registry as docker does, from the runner's
// Docker configuration.
func registryOptions(ctx context.Context) []remote.Option {
	return []remote.Option{remote.WithContext(ctx), remote.WithAuthFromKeychain(authn.DefaultKeychain)}
}

// find returns the image of the warm workspace for key on the runner image
// base, and false when the repository has none.
func (w *WarmImages) find(ctx context.Context, base, key string) (warmImage, runner.WarmMeta, bool, error) {
	ctx, cancel := context.WithTimeout(ctx, findTimeout)
	defer cancel()
	failure := func(err error) (warmImage, runner.WarmMeta, bool, error) {
		return warmImage{}, runner.WarmMeta{}, false, fmt.Errorf("look for its image in %s: %w", w.Repository, err)
	}
	tag, err := w.tag(base, key)
	if err != nil {
		return failure(err)
	}
	image, err := remote.Image(tag, registryOptions(ctx)...)
	var refused *transport.Error
	// Some registries deny a look into a repository that does not exist yet.
	if errors.As(err, &refused) && slices.Contains([]int{http.StatusNotFound, http.StatusUnauthorized, http.StatusForbidden}, refused.StatusCode) {
		return warmImage{}, runner.WarmMeta{}, false, nil
	}
	if err != nil {
		return failure(err)
	}
	digest, err := image.Digest()
	if err != nil {
		return failure(err)
	}
	file, err := image.ConfigFile()
	if err != nil {
		return failure(err)
	}
	meta := runner.WarmMeta{Branch: file.Config.Labels[branchLabel], Commit: file.Config.Labels[commitLabel]}
	return warmImage{reference: tag.Digest(digest.String()).String(), architecture: file.Architecture}, meta, true, nil
}

// checkPush says why the runner could not push an image, so that it runs no
// setup whose result it cannot keep.
func (w *WarmImages) checkPush(base, key string) error {
	tag, err := w.tag(base, key)
	if err == nil {
		err = remote.CheckPushPermission(tag, authn.DefaultKeychain, http.DefaultTransport)
	}
	if err != nil {
		return fmt.Errorf("the runner cannot push to %s: %w", w.Repository, err)
	}
	return nil
}

// push adds layer, a tar that Export wrote, to the runner image base and
// pushes the result for key. The layer goes to the registry as it is read, so
// the runner stores none of it.
func (w *WarmImages) push(ctx context.Context, base, key string, about warmLayer, layer io.ReadCloser) error {
	tag, err := w.tag(base, key)
	if err != nil {
		return err
	}
	reference, err := name.NewDigest(base)
	if err != nil {
		return err
	}
	options := registryOptions(ctx)
	image, err := remote.Image(reference, append(options, remote.WithPlatform(v1.Platform{OS: "linux", Architecture: about.Architecture}))...)
	if err != nil {
		return fmt.Errorf("read the runner image %s: %w", base, err)
	}
	file, err := image.ConfigFile()
	if err != nil {
		return fmt.Errorf("read the runner image %s: %w", base, err)
	}
	if file.Architecture != about.Architecture {
		return fmt.Errorf("the runner image %s is for %s, and the setup ran on %s", base, file.Architecture, about.Architecture)
	}
	configuration := *file.Config.DeepCopy()
	if configuration.Labels == nil {
		configuration.Labels = map[string]string{}
	}
	configuration.Labels[branchLabel], configuration.Labels[commitLabel] = about.Branch, about.Commit
	if image, err = mutate.Config(image, configuration); err != nil {
		return err
	}
	media := types.DockerLayer
	if kind, err := image.MediaType(); err == nil && kind == types.OCIManifestSchema1 {
		media = types.OCILayer
	}
	if image, err = mutate.AppendLayers(image, stream.NewLayer(layer, stream.WithMediaType(media))); err != nil {
		return err
	}
	if err := remote.Write(tag, image, options...); err != nil {
		return fmt.Errorf("push to %s: %w", w.Repository, err)
	}
	return nil
}

// Export writes the workspace in source and the home as the layer of a warm
// workspace's image: a tar of warm/workspace and warm/home. It keeps links,
// modes and times, and leaves out what is not a file, directory or link.
func Export(out io.Writer, source, home string) error {
	writer := tar.NewWriter(out)
	root := WarmDirectory[1:]
	if err := writer.WriteHeader(&tar.Header{Typeflag: tar.TypeDir, Name: root + "/", Mode: 0o755, Uid: os.Getuid(), Gid: os.Getgid()}); err != nil {
		return err
	}
	// seen names the first path of each file with several.
	seen := map[[2]uint64]string{}
	for _, each := range [][2]string{{filepath.Join(source, "workspace"), root + "/workspace"}, {home, root + "/home"}} {
		if err := exportTree(writer, each[0], each[1], seen); err != nil {
			return err
		}
	}
	return writer.Close()
}

func exportTree(writer *tar.Writer, from, to string, seen map[[2]uint64]string) error {
	return filepath.WalkDir(from, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		target := ""
		switch {
		case info.Mode()&fs.ModeSymlink != 0:
			if target, err = os.Readlink(path); err != nil {
				return err
			}
		case !info.IsDir() && !info.Mode().IsRegular():
			return nil
		}
		header, err := tar.FileInfoHeader(info, target)
		if err != nil {
			return err
		}
		relative, err := filepath.Rel(from, path)
		if err != nil {
			return err
		}
		header.Name = filepath.ToSlash(filepath.Join(to, relative))
		if info.IsDir() {
			header.Name += "/"
		}
		header.Uname, header.Gname = "", ""
		if stat, ok := info.Sys().(*syscall.Stat_t); ok && info.Mode().IsRegular() && stat.Nlink > 1 {
			file := [2]uint64{uint64(stat.Dev), stat.Ino}
			if first, ok := seen[file]; ok {
				header.Typeflag, header.Linkname, header.Size = tar.TypeLink, first, 0
				return writer.WriteHeader(header)
			}
			seen[file] = header.Name
		}
		if err := writer.WriteHeader(header); err != nil || !info.Mode().IsRegular() {
			return err
		}
		file, err := os.Open(path)
		if err != nil {
			return err
		}
		defer file.Close()
		_, err = io.CopyN(writer, file, header.Size)
		return err
	})
}

// wholeTar reads a tar that a command prints. A stream that breaks off, or
// whose command failed, ends with an error, so no part of a layer is taken
// for the whole.
type wholeTar struct {
	stream io.Reader
	// finish waits for the command, and says how it failed.
	finish func() error
	// zeros counts the zero bytes the stream ends with so far.
	zeros int
	ended error
}

func (t *wholeTar) Read(p []byte) (int, error) {
	if t.ended != nil {
		return 0, t.ended
	}
	n, err := t.stream.Read(p)
	for _, each := range p[:n] {
		if t.zeros++; each != 0 {
			t.zeros = 0
		}
	}
	if err == nil {
		return n, nil
	}
	if failed := t.finish(); errors.Is(err, io.EOF) && failed != nil {
		err = failed
	}
	if errors.Is(err, io.EOF) && t.zeros < tarEnd {
		err = io.ErrUnexpectedEOF
	}
	t.ended = err
	return n, err
}
