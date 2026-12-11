package ship

// ScreenshotsBranch is the branch that holds a job's screenshots. It is not
// the job's own branch, so a pull request can show the screenshots without
// carrying them in its diff. The control plane deletes it when the job ends.
func ScreenshotsBranch(jobID string) string {
	return "jidoka/screenshots/" + jobID
}
