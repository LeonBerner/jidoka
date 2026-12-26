package controlplane_test

import (
	"net/http"
	"testing"

	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/reflect/protopath"
	"google.golang.org/protobuf/reflect/protorange"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/reflect/protoregistry"

	tsunev1 "github.com/LeonBerner/tsune/api/tsune/v1"
	"github.com/LeonBerner/tsune/internal/controlplane/planetest"
	"github.com/LeonBerner/tsune/internal/identity"
)

func serverIDOf(t *testing.T, p *planetest.Plane) string {
	t.Helper()
	id, err := p.Stores.Database.ServerID(t.Context())
	if err != nil || id == "" {
		t.Fatalf("the database has the server ID %q, err = %v, want one", id, err)
	}
	return id
}

func TestGetMeNamesTheServer(t *testing.T) {
	p := planetest.Start(t, planetest.Options{})
	other := p.Beside(t, planetest.Options{})
	want := serverIDOf(t, p)
	for name, caller := range map[string]*planetest.Client{
		"an operator token":                     p.Operator,
		"a token for reading":                   p.HostToken(t, "ci-read", identity.ScopeRead),
		"a session":                             p.SignIn(t, p.Operator.Token),
		"another control plane on the database": other.Operator,
	} {
		if got := planetest.Must(t, caller.Identity.GetMe, &tsunev1.GetMeRequest{}).ServerId; got != want {
			t.Errorf("%s: GetMe names the server %q, want %q", name, got, want)
		}
	}
}

func TestACallerCannotSetTheServerOfAJob(t *testing.T) {
	p := planetest.Start(t, planetest.Options{})
	want := serverIDOf(t, p)
	answer := p.Operator.Post(t, "/api/tsune.v1.JobService/CreateJob", map[string]any{
		"key": "mine", "repository": planetest.Repository, "pipeline": "default", "prompt": "Do it", "serverId": "mine", "server_id": "mine",
	})
	var created tsunev1.CreateJobResponse
	if err := protojson.Unmarshal([]byte(answer.Body), &created); answer.Status != http.StatusOK || err != nil {
		t.Fatalf("CreateJob = %d: %s, want a job", answer.Status, answer.Body)
	}
	if got := p.Job(t, created.Job.Id).Job.ServerId; got != want {
		t.Fatalf("the job names the server %q, want %q", got, want)
	}
}

var jobMessage = (*tsunev1.Job)(nil).ProtoReflect().Descriptor()

func holdsAJob(message protoreflect.MessageDescriptor, seen map[protoreflect.FullName]bool) bool {
	if message.FullName() == jobMessage.FullName() {
		return true
	}
	if seen[message.FullName()] {
		return false
	}
	seen[message.FullName()] = true
	for i := range message.Fields().Len() {
		if field := message.Fields().Get(i); field.Message() != nil && holdsAJob(field.Message(), seen) {
			return true
		}
	}
	return false
}

func jobsIn(t *testing.T, method protoreflect.MethodDescriptor, answer planetest.Answer) []*tsunev1.Job {
	t.Helper()
	kind, err := protoregistry.GlobalTypes.FindMessageByName(method.Output().FullName())
	if err != nil {
		t.Fatal(err)
	}
	message := kind.New()
	if err := protojson.Unmarshal([]byte(answer.Body), message.Interface()); answer.Status != http.StatusOK || err != nil {
		t.Fatalf("%s = %d: %s, want an answer", method.Name(), answer.Status, answer.Body)
	}
	var found []*tsunev1.Job
	err = protorange.Range(message, func(values protopath.Values) error {
		if value, ok := values.Index(-1).Value.Interface().(protoreflect.Message); ok {
			if job, ok := value.Interface().(*tsunev1.Job); ok {
				found = append(found, job)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return found
}

func eachAnswerWithAJob(t *testing.T, check func(*testing.T, *place, []*tsunev1.Job)) {
	t.Helper()
	ranOnce := func(t *testing.T, at *place) {
		at.saveAutomation(t)
		planetest.Must(t, at.Operator.Automations.RunAutomation, &tsunev1.RunAutomationRequest{Name: "nightly"})
	}
	// The set-up of the access tests leaves no job in these answers, or only one of several.
	setUps := map[string]func(*testing.T, *place) map[string]any{
		"tsune.v1.JobService.GetJob": func(t *testing.T, at *place) map[string]any {
			id := at.changed(t, false).Id
			planetest.Must(t, at.Operator.Jobs.ForkJob, &tsunev1.ForkJobRequest{Key: "fork", JobId: id})
			return map[string]any{"jobId": id}
		},
		"tsune.v1.AutomationService.ListAutomations": func(t *testing.T, at *place) map[string]any {
			ranOnce(t, at)
			return map[string]any{}
		},
		"tsune.v1.AutomationService.UpdateAutomation": func(t *testing.T, at *place) map[string]any {
			ranOnce(t, at)
			return map[string]any{"name": "nightly", "spec": map[string]any{"repository": at.repository, "pipeline": "default", "prompt": "Look again"}}
		},
	}
	for _, method := range planetest.Methods() {
		name := string(method.FullName())
		// No job of an automation can exist before the automation does.
		if name == "tsune.v1.AutomationService.CreateAutomation" || !holdsAJob(method.Output(), map[protoreflect.FullName]bool{}) {
			continue
		}
		t.Run(string(method.Name()), func(t *testing.T) {
			at := newPlace(t, planetest.Repository)
			body := map[string]any{}
			switch {
			case setUps[name] != nil:
				body = setUps[name](t, at)
			case writeCalls[name] != nil:
				body = writeCalls[name](t, at)
			case readCalls[name] != nil:
				if call := readCalls[name](t, at); call.body != nil {
					body = call.body
				}
			default:
				t.Fatalf("%s answers with a job, and no test calls it", name)
			}
			jobs := jobsIn(t, method, at.Operator.Post(t, planetest.PathOf(method), body))
			if len(jobs) == 0 {
				t.Fatal("the answer has no job, so this test checks nothing")
			}
			check(t, at, jobs)
		})
	}
}

func TestEachJobInAnAnswerNamesItsServer(t *testing.T) {
	eachAnswerWithAJob(t, func(t *testing.T, at *place, jobs []*tsunev1.Job) {
		want := serverIDOf(t, at.Plane)
		for _, job := range jobs {
			if job.ServerId != want {
				t.Errorf("job %s names the server %q, want %q", job.Id, job.ServerId, want)
			}
		}
	})
}
