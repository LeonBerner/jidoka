// Package jobwords says in words how a job stands, for each client of the API. It knows no terminal, so a
// client filters the text for its own output.
package jobwords

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/types/known/timestamppb"

	tsunev1 "github.com/LeonBerner/tsune/api/tsune/v1"
)

var groups = []tsunev1.JobGroup{
	tsunev1.JobGroup_JOB_GROUP_NEEDS_PERSON, tsunev1.JobGroup_JOB_GROUP_FAILED,
	tsunev1.JobGroup_JOB_GROUP_WORKING, tsunev1.JobGroup_JOB_GROUP_ENDED,
}

// Groups gives the groups in the order in which a person reads them.
func Groups() []tsunev1.JobGroup { return slices.Clone(groups) }

func PlaceOf(group tsunev1.JobGroup) int { return max(slices.Index(groups, group), 0) }

func Group(group tsunev1.JobGroup) string {
	return strings.ReplaceAll(Enum(group, "JOB_GROUP_"), "_", "-")
}

func State(state tsunev1.JobState) string { return Enum(state, "JOB_STATE_") }

func RunState(state tsunev1.RunState) string { return Enum(state, "RUN_STATE_") }

// Enum gives the word of a value of the API, without the prefix that all values of its type have.
func Enum(value protoreflect.Enum, prefix string) string {
	known := value.Descriptor().Values().ByNumber(value.Number())
	if known == nil {
		return fmt.Sprintf("unknown (%d)", value.Number())
	}
	return strings.ToLower(strings.TrimPrefix(string(known.Name()), prefix))
}

func Time(at *timestamppb.Timestamp) string {
	if at == nil {
		return "-"
	}
	return at.AsTime().Format(time.RFC3339)
}
