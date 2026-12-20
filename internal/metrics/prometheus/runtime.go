package prometheus

import (
	"bytes"
	"fmt"
	"runtime"
	"runtime/metrics"
	"time"
)

// started stands for when the process started: the package is initialised
// as the process starts.
var started = time.Now()

// CollectRuntime adds the Go runtime's and the process's figures under the
// names that the Prometheus Go client gives them, go_ and process_. Dashboards
// for any Go program read those names. They are the adapter's, not a module's,
// so they are the one exception to the jidoka_ prefix.
func (r *Registry) CollectRuntime() {
	r.add("go_", goRuntime{})
	r.add("process_", process{})
}

// runtimeNames are every figure CollectRuntime may write. The process's
// resident memory and open files come only on Linux.
var runtimeNames = []string{
	"go_goroutines", "go_info", "go_memstats_heap_alloc_bytes", "go_memstats_next_gc_bytes", "go_memstats_sys_bytes", "go_threads",
	"process_cpu_seconds_total", "process_max_fds", "process_open_fds", "process_resident_memory_bytes", "process_start_time_seconds",
}

// goSamples are read from runtime/metrics, which stops no goroutine.
var goSamples = []struct{ name, help, key string }{
	{"go_goroutines", "Number of goroutines that currently exist.", "/sched/goroutines:goroutines"},
	{"go_memstats_heap_alloc_bytes", "Number of heap bytes allocated and still in use.", "/memory/classes/heap/objects:bytes"},
	{"go_memstats_next_gc_bytes", "Number of heap bytes when the next garbage collection takes place.", "/gc/heap/goal:bytes"},
	{"go_memstats_sys_bytes", "Number of bytes obtained from the system.", "/memory/classes/total:bytes"},
}

type goRuntime struct{}

func (goRuntime) write(w *bytes.Buffer) {
	samples := make([]metrics.Sample, len(goSamples))
	for i, sample := range goSamples {
		samples[i].Name = sample.key
	}
	metrics.Read(samples)
	w.WriteString(header("go_info", "Information about the Go environment.", "gauge"))
	fmt.Fprintf(w, "go_info%s 1\n", labelSet([]string{"version"}, []string{runtime.Version()}))
	for i, sample := range goSamples {
		if samples[i].Value.Kind() != metrics.KindUint64 {
			continue
		}
		w.WriteString(header(sample.name, sample.help, "gauge"))
		fmt.Fprintf(w, "%s %d\n", sample.name, samples[i].Value.Uint64())
	}
	threads, _ := runtime.ThreadCreateProfile(nil)
	w.WriteString(header("go_threads", "Number of OS threads created.", "gauge"))
	fmt.Fprintf(w, "go_threads %d\n", threads)
}

type process struct{}

func (process) write(w *bytes.Buffer) {
	w.WriteString(header("process_start_time_seconds", "Start time of the process since unix epoch in seconds.", "gauge"))
	fmt.Fprintf(w, "process_start_time_seconds %s\n", number(float64(started.UnixNano())/1e9))
	for _, figure := range processFigures() {
		w.WriteString(header(figure.name, figure.help, figure.kind))
		fmt.Fprintf(w, "%s %s\n", figure.name, number(figure.value))
	}
}

// figure is one of the process's figures that the system gave.
type figure struct {
	name, help, kind string
	value            float64
}
