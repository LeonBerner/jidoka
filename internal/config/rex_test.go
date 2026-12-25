package config

import (
	"strings"
	"testing"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
)

const rexRunner = "control_plane: http://127.0.0.1:7331\nrex:\n  harnesses: [claude]\n  hosts:\n    - {name: studio, server: \"ssh://me@studio\", config: /etc/jidoka/runner.yaml, slots: 2}\n    - {name: laptop, server: laptop, config: /etc/jidoka/runner.yaml}\n"

func TestARexRunnerHasTheSlotsOfItsHosts(t *testing.T) {
	runner, _, err := loadRunnerBody(t, rexRunner)
	if err != nil {
		t.Fatal(err)
	}
	if runner.Slots != 3 || runner.Kind() != "rex" || runner.Local() || runner.Isolation() != runnerv1.IsolationProcess {
		t.Errorf("slots = %d, kind = %s, local = %v, isolation = %s", runner.Slots, runner.Kind(), runner.Local(), runner.Isolation())
	}
	if program := runner.Rex.Hosts[1].Program; program != "jidoka" {
		t.Errorf("program = %q", program)
	}
}

func TestLoadRunnerRejectsARexRunnerItCannotUse(t *testing.T) {
	for change, want := range map[string]string{
		"slots: 4\n":                     "remove slots",
		"sandbox: {enabled: true}\n":     "set sandbox in the runner.yaml of each host",
		"env: [TOKEN]\n":                 "set env in the runner.yaml of each host",
		"docker: {image: example}\n":     "set docker",
		"name: laptop=>name: studio":     "two hosts have the name studio",
		"server: laptop=>server: \"-x\"": "needs server",
		"slots: 2=>slots: -2":            "must be positive",
		"[claude]=>[nothing]":            "rex.harnesses",
	} {
		body := rexRunner + change
		if from, to, replaces := strings.Cut(change, "=>"); replaces {
			body = strings.Replace(rexRunner, from, to, 1)
		}
		if _, _, err := loadRunnerBody(t, body); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%q: error = %v, want %q", change, err, want)
		}
	}
}
