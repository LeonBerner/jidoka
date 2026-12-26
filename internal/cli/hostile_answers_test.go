package cli

import (
	"bytes"
	"fmt"
	"strings"
	"testing"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"

	tsunev1 "github.com/LeonBerner/tsune/api/tsune/v1"
	"github.com/LeonBerner/tsune/api/tsune/v1/tsunev1connect"
)

const (
	forged      = "a\x1b[2J\u202e\u009b\x7f\t\r\nforged"
	forgedStart = "a [2J "
)

type answerFiller struct {
	round   int
	without string
	paths   []string
	rounds  int
}

func (f *answerFiller) pick(choices int) int {
	f.rounds = max(f.rounds, choices)
	return f.round % choices
}

func (f *answerFiller) fill(message protoreflect.Message, path string, depth int) {
	fields := message.Descriptor().Fields()
	for i := range fields.Len() {
		field := fields.Get(i)
		at := path + "." + string(field.Name())
		if choice := field.ContainingOneof(); choice != nil && !choice.IsSynthetic() && choice.Fields().Get(f.pick(choice.Fields().Len())) != field {
			continue
		}
		// A plain number that is left out is only a zero.
		if f.round == 0 && (field.HasPresence() || field.IsList() || field.IsMap() || field.Kind() == protoreflect.StringKind) {
			f.paths = append(f.paths, at)
		}
		if at == f.without || field.Message() != nil && depth == 0 {
			continue
		}
		switch {
		case field.IsList():
			list := message.Mutable(field).List()
			list.Append(f.value(field, list.NewElement, at, depth))
		case field.IsMap():
			entries := message.Mutable(field).Map()
			entries.Set(f.value(field.MapKey(), nil, at, depth).MapKey(), f.value(field.MapValue(), entries.NewValue, at, depth))
		default:
			message.Set(field, f.value(field, func() protoreflect.Value { return message.NewField(field) }, at, depth))
		}
	}
}

func (f *answerFiller) value(field protoreflect.FieldDescriptor, empty func() protoreflect.Value, path string, depth int) protoreflect.Value {
	switch field.Kind() {
	case protoreflect.StringKind:
		return protoreflect.ValueOfString(forged)
	case protoreflect.BytesKind:
		return protoreflect.ValueOfBytes([]byte(forged))
	case protoreflect.BoolKind:
		return protoreflect.ValueOfBool(true)
	case protoreflect.EnumKind:
		values := field.Enum().Values()
		return protoreflect.ValueOfEnum(values.Get(f.pick(values.Len())).Number())
	case protoreflect.Int32Kind, protoreflect.Sint32Kind, protoreflect.Sfixed32Kind:
		return protoreflect.ValueOfInt32(1)
	case protoreflect.Int64Kind, protoreflect.Sint64Kind, protoreflect.Sfixed64Kind:
		return protoreflect.ValueOfInt64(1)
	case protoreflect.Uint32Kind, protoreflect.Fixed32Kind:
		return protoreflect.ValueOfUint32(1)
	case protoreflect.Uint64Kind, protoreflect.Fixed64Kind:
		return protoreflect.ValueOfUint64(1)
	case protoreflect.FloatKind:
		return protoreflect.ValueOfFloat32(1)
	case protoreflect.DoubleKind:
		return protoreflect.ValueOfFloat64(1)
	}
	filled := empty()
	f.fill(filled.Message(), path, depth-1)
	return filled
}

func (f *answerFiller) answers(call commandCase) apiAnswers {
	f.paths = nil
	filled := apiAnswers{}
	for procedure, answer := range call.answers {
		message := answer.ProtoReflect().New()
		f.fill(message, string(message.Descriptor().Name()), 6)
		filled[procedure] = message.Interface()
	}
	if found, ok := filled[tsunev1connect.JobServiceFindJobsByCommitProcedure].(*tsunev1.FindJobsByCommitResponse); ok && len(found.Commits) > 0 {
		found.Commits[0].Commit = call.answers[tsunev1connect.JobServiceFindJobsByCommitProcedure].(*tsunev1.FindJobsByCommitResponse).Commits[0].Commit
	}
	if log, ok := filled[tsunev1connect.RunServiceListRunEventsProcedure].(*tsunev1.ListRunEventsResponse); ok && len(log.Events) > 0 {
		// The lines of the output are those of the agent, so only the line of the step is a line of the command.
		log.Events[0].Type, log.Events[0].Data = "step.started", nil
	}
	return filled
}

func runWithAnswers(t *testing.T, call commandCase, answers apiAnswers, more ...string) (got commandRun) {
	t.Helper()
	server := serveAnswers(t, answers, refuseWith(connect.CodeUnimplemented, "no such method"))
	defer server.Close()
	var stdout, stderr bytes.Buffer
	defer func() {
		if problem := recover(); problem != nil {
			t.Errorf("the command panics: %v", problem)
		}
	}()
	code := Execute(t.Context(), call.at(server.URL, more...), strings.NewReader(""), &stdout, &stderr, "test")
	return commandRun{code, stdout.String(), stderr.String()}
}

func requireNoForgedLine(t *testing.T, text string) {
	t.Helper()
	requireNoControls(t, text)
	for line := range strings.Lines(text) {
		if strings.HasPrefix(line, "forged") {
			t.Errorf("text of the answer starts a line of its own: %q", text)
		}
	}
}

func TestNoTextOfAnAnswerControlsTheTerminal(t *testing.T) {
	for path, call := range serverCases(t) {
		filler := &answerFiller{rounds: 1}
		for ; filler.round < filler.rounds; filler.round++ {
			answers := filler.answers(call)
			t.Run(fmt.Sprint(path, "/", filler.round), func(t *testing.T) {
				got := runWithAnswers(t, call, answers)
				if got.code != 0 || got.stderr != "" && !addsNotes[path] || !printsNoTextOfTheServer[path] && !strings.Contains(got.stdout, forgedStart) {
					t.Errorf("got %+v, want an answer with %q", got, forgedStart)
				}
				requireNoForgedLine(t, got.stdout)
				requireNoForgedLine(t, got.stderr)
				if call.message != nil {
					for _, answer := range answers {
						if proto.MessageName(answer) == proto.MessageName(call.message) {
							requireMessage(t, runWithAnswers(t, call, answers, "--json").stdout, answer)
						}
					}
				}
			})
		}
	}
}

func TestAnAnswerWithoutOneFieldIsNoPanic(t *testing.T) {
	for path, call := range serverCases(t) {
		all := &answerFiller{}
		all.answers(call)
		for _, without := range all.paths {
			t.Run(path+"/"+without, func(t *testing.T) {
				got := runWithAnswers(t, call, (&answerFiller{without: without}).answers(call))
				requireNoForgedLine(t, got.stdout)
				requireNoForgedLine(t, got.stderr)
			})
		}
	}
}

func TestAReportWithNoTotalsIsAReport(t *testing.T) {
	call := serverCases(t)["eval report"]
	for name, answer := range map[string]*tsunev1.GetEvalResponse{
		"an empty answer":    {},
		"an eval and no row": {Eval: &tsunev1.Eval{Name: "9c1e"}},
		"a row with no jobs": {Rows: []*tsunev1.EvalComparison{{Trial: 1}}},
	} {
		t.Run(name, func(t *testing.T) {
			for _, form := range textAndJSON {
				got := runWithAnswers(t, call, apiAnswers{tsunev1connect.EvalServiceGetEvalProcedure: answer}, form...)
				if got.code != 0 || got.stdout == "" || got.stderr != "" {
					t.Errorf("%q: got %+v, want an answer", form, got)
				}
			}
		})
	}
}
