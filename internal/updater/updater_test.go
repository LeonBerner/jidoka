package updater

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestUpdateInstallsLatestVerifiedRelease(t *testing.T) {
	binary := []byte("new jidoka")
	key := newReleaseKey(t)
	release := serveRelease(t, "v1.2.3", testArchive(t, binary), key.private)

	executable := oldExecutable(t)
	result, err := Update(t.Context(), release.options(executable, "v1.0.0", key.public))
	if err != nil {
		t.Fatal(err)
	}
	if result.Version != "v1.2.3" || result.AlreadyCurrent {
		t.Fatalf("result = %#v", result)
	}
	got, err := os.ReadFile(executable)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, binary) {
		t.Fatalf("installed binary = %q", got)
	}
}

func TestUpdateRefusesChecksumsNotSignedByTheReleaseKey(t *testing.T) {
	key := newReleaseKey(t)
	for _, tc := range []struct {
		name   string
		signer ed25519.PrivateKey
	}{
		{name: "signed by another key", signer: newReleaseKey(t).private},
		{name: "not signed"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// The archive matches checksums.txt, but the checksums are not the release's.
			release := serveRelease(t, "v1.2.3", testArchive(t, []byte("other jidoka")), tc.signer)
			executable := oldExecutable(t)
			_, err := Update(t.Context(), release.options(executable, "v1.0.0", key.public))
			if err == nil || !strings.Contains(err.Error(), "release key") {
				t.Fatalf("error = %v, want checksums.txt refused for want of the release key's signature", err)
			}
			assertUntouched(t, executable)
		})
	}
}

func TestUpdateRefusesADowngradeUnlessAllowed(t *testing.T) {
	key := newReleaseKey(t)
	release := serveRelease(t, "v1.2.3", testArchive(t, []byte("older jidoka")), key.private)

	executable := oldExecutable(t)
	options := release.options(executable, "v1.3.0", key.public)
	_, err := Update(t.Context(), options)
	if err == nil || !strings.Contains(err.Error(), "--allow-downgrade") {
		t.Fatalf("error = %v, want the downgrade refused", err)
	}
	assertUntouched(t, executable)

	options.AllowDowngrade = true
	if result, err := Update(t.Context(), options); err != nil || result.Version != "v1.2.3" {
		t.Fatalf("Update = %#v, %v, want v1.2.3 installed", result, err)
	}
}

func TestTheReleaseKeyParses(t *testing.T) {
	if key, err := releaseKey(); err != nil || len(key) != ed25519.PublicKeySize {
		t.Fatalf("releaseKey = %x, %v", key, err)
	}
}

func TestUpdateChecksumFailureLeavesExecutableUntouched(t *testing.T) {
	archive := testArchive(t, []byte("new jidoka"))
	key := newReleaseKey(t)
	checksums := []byte("aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa  jidoka_1.2.3_linux_amd64.tar.gz\n")
	server := httptest.NewServer(http.HandlerFunc(func(response http.ResponseWriter, request *http.Request) {
		switch {
		case strings.HasSuffix(request.URL.Path, "/checksums.txt"):
			response.Write(checksums)
		case strings.HasSuffix(request.URL.Path, "/checksums.txt.sig"):
			response.Write(ed25519.Sign(key.private, checksums))
		case strings.HasSuffix(request.URL.Path, ".tar.gz"):
			response.Write(archive)
		default:
			http.NotFound(response, request)
		}
	}))
	defer server.Close()

	executable := filepath.Join(t.TempDir(), "jidoka")
	original := []byte("old jidoka")
	if err := os.WriteFile(executable, original, 0o755); err != nil {
		t.Fatal(err)
	}
	_, err := Update(t.Context(), Options{
		Version:     "v1.2.3",
		Current:     "v1.0.0",
		Executable:  executable,
		GOOS:        "linux",
		GOARCH:      "amd64",
		Client:      server.Client(),
		ReleaseBase: server.URL,
		ReleaseKey:  key.public,
	})
	if err == nil || !strings.Contains(err.Error(), "checksum mismatch") {
		t.Fatalf("error = %v", err)
	}
	got, readErr := os.ReadFile(executable)
	if readErr != nil {
		t.Fatal(readErr)
	}
	if !bytes.Equal(got, original) {
		t.Fatalf("executable changed to %q", got)
	}
}

func TestUpdateRejectsInvalidVersionBeforeNetworkAccess(t *testing.T) {
	executable := filepath.Join(t.TempDir(), "jidoka")
	if err := os.WriteFile(executable, []byte("old"), 0o755); err != nil {
		t.Fatal(err)
	}
	_, err := Update(t.Context(), Options{Version: "latest", Executable: executable})
	if err == nil || !strings.Contains(err.Error(), "expected vMAJOR.MINOR.PATCH") {
		t.Fatalf("error = %v", err)
	}
}

func TestUpdateReportsCurrentVersionWithoutDownloadingAssets(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(response http.ResponseWriter, request *http.Request) {
		if request.URL.Path != "/releases/latest" {
			t.Fatalf("unexpected request: %s", request.URL.Path)
		}
		fmt.Fprint(response, `{"tag_name":"v1.2.3"}`)
	}))
	defer server.Close()
	result, err := Update(t.Context(), Options{Current: "v1.2.3", Client: server.Client(), APIBase: server.URL})
	if err != nil {
		t.Fatal(err)
	}
	if !result.AlreadyCurrent || result.Version != "v1.2.3" {
		t.Fatalf("result = %#v", result)
	}
}

func TestReplaceExecutablePreservesSymlinks(t *testing.T) {
	for _, relative := range []bool{false, true} {
		t.Run(fmt.Sprintf("relative=%t", relative), func(t *testing.T) {
			directory := t.TempDir()
			target := filepath.Join(directory, "jidoka-real")
			if err := os.WriteFile(target, []byte("old jidoka"), 0o751); err != nil {
				t.Fatal(err)
			}
			linkTarget := target
			if relative {
				linkTarget = filepath.Base(target)
			}
			link := filepath.Join(directory, "jidoka")
			if err := os.Symlink(linkTarget, link); err != nil {
				t.Fatal(err)
			}
			if err := replaceExecutable(link, []byte("new jidoka")); err != nil {
				t.Fatal(err)
			}
			for _, path := range []string{target, link} {
				got, err := os.ReadFile(path)
				if err != nil {
					t.Fatal(err)
				}
				if string(got) != "new jidoka" {
					t.Errorf("binary at %s = %q, want new jidoka", path, got)
				}
			}
			if got, err := os.Readlink(link); err != nil || got != linkTarget {
				t.Errorf("symlink = %q, %v; want %q", got, err, linkTarget)
			}
			info, err := os.Stat(target)
			if err != nil {
				t.Fatal(err)
			}
			if got := info.Mode().Perm(); got != 0o751 {
				t.Errorf("permissions = %o, want 751", got)
			}
		})
	}
}

type releaseKeyPair struct {
	public  ed25519.PublicKey
	private ed25519.PrivateKey
}

func newReleaseKey(t *testing.T) releaseKeyPair {
	t.Helper()
	public, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	return releaseKeyPair{public: public, private: private}
}

type testRelease struct {
	server *httptest.Server
}

// serveRelease serves version as the latest release, with archive as its
// linux/amd64 archive and a checksums.txt that matches it. signer signs
// checksums.txt; without one there is no checksums.txt.sig.
func serveRelease(t *testing.T, version string, archive []byte, signer ed25519.PrivateKey) testRelease {
	t.Helper()
	digest := sha256.Sum256(archive)
	archiveName := "jidoka_" + strings.TrimPrefix(version, "v") + "_linux_amd64.tar.gz"
	checksums := fmt.Appendf(nil, "%x  %s\n", digest, archiveName)
	server := httptest.NewServer(http.HandlerFunc(func(response http.ResponseWriter, request *http.Request) {
		switch request.URL.Path {
		case "/api/releases/latest":
			fmt.Fprintf(response, `{"tag_name":%q}`, version)
		case "/downloads/" + version + "/checksums.txt":
			response.Write(checksums)
		case "/downloads/" + version + "/checksums.txt.sig":
			if signer == nil {
				http.NotFound(response, request)
				return
			}
			response.Write(ed25519.Sign(signer, checksums))
		case "/downloads/" + version + "/" + archiveName:
			response.Write(archive)
		default:
			http.NotFound(response, request)
		}
	}))
	t.Cleanup(server.Close)
	return testRelease{server: server}
}

func (r testRelease) options(executable, current string, key ed25519.PublicKey) Options {
	return Options{
		Current:     current,
		Executable:  executable,
		GOOS:        "linux",
		GOARCH:      "amd64",
		Client:      r.server.Client(),
		APIBase:     r.server.URL + "/api",
		ReleaseBase: r.server.URL + "/downloads",
		ReleaseKey:  key,
	}
}

func oldExecutable(t *testing.T) string {
	t.Helper()
	executable := filepath.Join(t.TempDir(), "jidoka")
	if err := os.WriteFile(executable, []byte("old jidoka"), 0o755); err != nil {
		t.Fatal(err)
	}
	return executable
}

func assertUntouched(t *testing.T, executable string) {
	t.Helper()
	got, err := os.ReadFile(executable)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != "old jidoka" {
		t.Fatalf("executable changed to %q", got)
	}
}

func testArchive(t *testing.T, binary []byte) []byte {
	t.Helper()
	var buffer bytes.Buffer
	gzipWriter := gzip.NewWriter(&buffer)
	tarWriter := tar.NewWriter(gzipWriter)
	if err := tarWriter.WriteHeader(&tar.Header{Name: "jidoka", Mode: 0o755, Size: int64(len(binary))}); err != nil {
		t.Fatal(err)
	}
	if _, err := tarWriter.Write(binary); err != nil {
		t.Fatal(err)
	}
	if err := tarWriter.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gzipWriter.Close(); err != nil {
		t.Fatal(err)
	}
	return buffer.Bytes()
}
