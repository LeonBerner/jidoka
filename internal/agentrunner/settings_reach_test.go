package agentrunner

import (
	"io"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/LeonBerner/tsune/internal/egress"
)

func reachSettings(controlPlane string, reach ...string) Settings {
	return Settings{ControlPlane: controlPlane, Slots: 1, Sandbox: Sandbox{Enabled: true, Reach: reach}}
}

func TestSettingsReadEachHostAndPortOfReach(t *testing.T) {
	settings, directory, err := completeBody(t, runnerBase+"sandbox:\n  enabled: true\n  reach: [\" Forge.Home:3000\", \"localhost:11434\", \"192.0.2.7:80\", \"[fd12::7]:8080\"]\n")
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"forge.home:3000", "localhost:11434", "192.0.2.7:80", "[fd12::7]:8080"}
	if !slices.Equal(settings.Sandbox.Reach, want) {
		t.Errorf("sandbox.reach = %q, want %q", settings.Sandbox.Reach, want)
	}
	if twice, err := settings.Complete(directory); err != nil || !reflect.DeepEqual(twice, settings) {
		t.Errorf("Complete again = %+v, %v, want %+v", twice, err, settings)
	}
	given := []string{" Forge.Home:3000"}
	if _, err := reachSettings("http://192.0.2.5:4711", given...).completeSteps(""); err != nil || given[0] != " Forge.Home:3000" {
		t.Errorf("the settings of the caller became %q, %v", given, err)
	}
}

func TestSettingsRefuseAReachWithoutOneHostAndOnePort(t *testing.T) {
	for _, entry := range []string{
		"", "forge.home", "forge.home:", ":3000", "forge.home:0", "forge.home:65536", "forge.home:http", "forge.home:-1",
		"*.home:3000", "*:3000", "http://forge.home:3000", "forge.home:3000/api", "forge home:3000", "user@forge.home:3000", "192.0.2.0/24:80", "fd12::7", "fd12::7:8080",
	} {
		_, err := reachSettings("http://192.0.2.5:4711", entry).Complete(t.TempDir())
		if err == nil || !strings.Contains(err.Error(), "sandbox.reach") || !strings.Contains(err.Error(), strconv.Quote(entry)) {
			t.Errorf("%q: %v, want an error that names sandbox.reach and the entry", entry, err)
		}
	}
}

func TestSettingsRefuseTheControlPlaneInReach(t *testing.T) {
	loopback := []string{
		"localhost:4711", "LOCALHOST:4711", "localhost.:4711", "tsune.localhost:4711", "127.0.0.1:4711", "127.0.0.2:4711", "[::1]:4711",
		"[::ffff:127.0.0.1]:4711", "0.0.0.0:4711", "[::]:4711", "2130706433:4711", "0x7f000001:4711", "0177.0.0.1:4711", "127.1:4711", "localhost:04711",
	}
	for controlPlane, entries := range map[string][]string{
		"http://127.0.0.1:4711":         loopback,
		"http://localhost:4711":         loopback,
		"http://[::1]:4711":             loopback,
		"http://192.0.2.5:4711":         {"192.0.2.5:4711", "[::ffff:192.0.2.5]:4711", "3221225989:4711", "0xc0000205:4711", "192.0.517:4711"},
		"https://Tsune.example.test":    {"tsune.example.test:443", "TSUNE.example.test:443", "tsune.example.test.:443"},
		"http://tsune.example.test/api": {"tsune.example.test:80"},
	} {
		for _, entry := range entries {
			settings := reachSettings(controlPlane, "forge.home:3000", entry)
			_, whole := settings.Complete(t.TempDir())
			_, steps := settings.completeSteps("")
			for name, err := range map[string]error{"Complete": whole, "completeSteps": steps} {
				if err == nil || !strings.Contains(err.Error(), "sandbox.reach") || !strings.Contains(err.Error(), "control plane") {
					t.Errorf("%s with the control plane %s and %q: %v, want an error that names both", name, controlPlane, entry, err)
				}
			}
		}
	}
}

func TestSettingsTakeWhatIsBesideTheControlPlaneInReach(t *testing.T) {
	for controlPlane, reach := range map[string][]string{
		"http://127.0.0.1:4711":      {"localhost:4712", "127.0.0.1:80", "192.0.2.9:4711", "forge.home:4711"},
		"http://192.0.2.5:4711":      {"192.0.2.5:4712", "localhost:4711", "192.0.2.6:4711"},
		"https://tsune.example.test": {"tsune.example.test:8443", "tsune.example.test:80", "forge.example.test:443"},
	} {
		if _, err := reachSettings(controlPlane, reach...).Complete(t.TempDir()); err != nil {
			t.Errorf("%s: %v", controlPlane, err)
		}
	}
}

func TestTheProxyOfALocalRunnerFollowsItsSandbox(t *testing.T) {
	reach := []string{"forge.home:3000"}
	for controlPlane, want := range map[string]string{
		"http://127.0.0.1:4711":      "127.0.0.1:4711",
		"https://tsune.example.test": "tsune.example.test:443",
		"http://tsune.example.test/": "tsune.example.test:80",
		"http://[::1]:4711":          "[::1]:4711",
		"":                           "",
	} {
		settings := reachSettings(controlPlane, reach...)
		on := (&Local{config: settings}).proxyOptions(io.Discard)
		if wanted := (egress.Options{Log: io.Discard, PublicOnly: true, Reach: reach, ReachSetting: "sandbox.reach", ControlPlane: want}); !reflect.DeepEqual(on, wanted) {
			t.Errorf("with the sandbox and the control plane %q: %+v, want %+v", controlPlane, on, wanted)
		}
		settings.Sandbox.Enabled = false
		if off := (&Local{config: settings}).proxyOptions(io.Discard); !reflect.DeepEqual(off, egress.Options{Log: io.Discard}) {
			t.Errorf("without the sandbox: %+v, want nothing but the log", off)
		}
	}
}
