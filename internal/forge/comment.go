package forge

import (
	"strconv"
	"strings"
	"time"
)

// Marker ends every comment Jidoka posts, so its own comments never read as a
// person's, whichever account posted them. A forge shows it to nobody.
const Marker = "<!-- jidoka -->"

// Mark ends body with Marker, unless it already holds it.
func Mark(body string) string {
	if Marked(body) {
		return body
	}
	return strings.TrimRight(body, "\n") + "\n\n" + Marker
}

// Marked reports whether body is a comment Jidoka posted.
func Marked(body string) bool { return strings.Contains(body, Marker) }

// CommentKind is where on a pull request a text was written.
type CommentKind string

const (
	// CommentReview is the text of a submitted review.
	CommentReview CommentKind = "review"
	// CommentDiff is a comment on the diff.
	CommentDiff CommentKind = "diff"
	// CommentConversation is a comment on the pull request itself.
	CommentConversation CommentKind = "conversation"
)

// ReviewState is what a submitted review says of the change.
type ReviewState string

const (
	ReviewChangesRequested ReviewState = "changes_requested"
	// ReviewCommented is a review that takes no side, or one that was
	// dismissed and so takes none any more.
	ReviewCommented ReviewState = "commented"
	ReviewApproved  ReviewState = "approved"
)

// ReviewComment is one text written on a pull request.
type ReviewComment struct {
	// ID names the text among all those on its forge, and never changes.
	ID string
	// Account wrote the text. It is empty when the account is gone.
	Account Account
	Kind    CommentKind
	// Review is the state of the review a CommentReview or CommentDiff
	// belongs to, and empty for a CommentConversation.
	Review ReviewState
	// Path is the file a CommentDiff is on.
	Path string
	// Line is the line a CommentDiff is on: of the file as changed, or of the
	// file before the change when the line was removed. It is 0 when the
	// comment is on the whole file or its line has left the diff.
	Line int
	Body string
	// URL links to the text on the forge.
	URL string
	// At is when the text was written.
	At time.Time
	// PostedAt is when others could first read it. A comment in a draft review
	// is written at At and posted with the review, which may be days later, so
	// only PostedAt says what is new since an earlier look.
	PostedAt time.Time
}

// CommentID is the ReviewComment.ID of a text a forge numbers number. A forge
// numbers its kinds of text apart, so the number alone may name two.
func CommentID(kind CommentKind, number int64) string {
	return string(kind) + "-" + strconv.FormatInt(number, 10)
}
