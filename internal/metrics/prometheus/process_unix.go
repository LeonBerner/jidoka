//go:build unix

package prometheus

import (
	"os"
	"strconv"
	"strings"
	"syscall"
)

// processFigures leaves out what this system does not give: the resident
// memory and the open files are read from /proc, which only Linux has.
func processFigures() []figure {
	var figures []figure
	var usage syscall.Rusage
	if syscall.Getrusage(syscall.RUSAGE_SELF, &usage) == nil {
		seconds := float64(usage.Utime.Sec+usage.Stime.Sec) + float64(usage.Utime.Usec+usage.Stime.Usec)/1e6
		figures = append(figures, figure{"process_cpu_seconds_total", "Total user and system CPU time spent in seconds.", "counter", seconds})
	}
	if statm, err := os.ReadFile("/proc/self/statm"); err == nil {
		if fields := strings.Fields(string(statm)); len(fields) > 1 {
			if pages, err := strconv.ParseFloat(fields[1], 64); err == nil {
				figures = append(figures, figure{"process_resident_memory_bytes", "Resident memory size in bytes.", "gauge", pages * float64(os.Getpagesize())})
			}
		}
	}
	if open, err := os.ReadDir("/proc/self/fd"); err == nil {
		figures = append(figures, figure{"process_open_fds", "Number of open file descriptors.", "gauge", float64(len(open))})
	}
	var limit syscall.Rlimit
	if syscall.Getrlimit(syscall.RLIMIT_NOFILE, &limit) == nil {
		figures = append(figures, figure{"process_max_fds", "Maximum number of open file descriptors.", "gauge", float64(limit.Cur)})
	}
	return figures
}
