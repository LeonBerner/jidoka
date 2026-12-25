package contract

// DefaultBaseRef is the remote tracking ref used when a job targets the
// repository's default branch.
const DefaultBaseRef = "origin/HEAD"

// BaseRef returns the remote tracking ref for baseBranch, or DefaultBaseRef
// ("origin/HEAD") when baseBranch is empty.
func BaseRef(baseBranch string) string {
	if baseBranch == "" {
		return DefaultBaseRef
	}
	return "origin/" + baseBranch
}
